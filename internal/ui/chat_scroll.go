// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	autoFollowMaxUnread  = 8
	atBottomThreshold    = core.Points(8)
	upwardScrollGrace    = 1200 * time.Millisecond
	restoreGuardDuration = 250 * time.Millisecond
	momentumWaitTimeout  = 1500 * time.Millisecond
	scrollAnimDuration   = 170 * time.Millisecond
	scrollAnimFrameStep  = 16 * time.Millisecond
	scrollSaveDebounce   = 400 * time.Millisecond
	minHydrationMsgCount = 5
)

// scrollPhase is the explicit 4-state lifecycle of the chat timeline viewport.
type scrollPhase uint8

const (
	// phasePendingRestore: room was just opened or switched to; waiting for
	// layout and (if needed) history hydration to execute the ONE-SHOT restore.
	phasePendingRestore scrollPhase = iota
	// phaseFollowBottom: viewport rests at the bottom; focused rooms auto-follow
	// live messages (< autoFollowMaxUnread) with snappyCurve animation.
	phaseFollowBottom
	// phaseScrolledUp: user is reading older history or anchored at >= 8 unread;
	// never auto-follows and continuously tracks the top-visible ScrollAnchor.
	phaseScrolledUp
	// phaseAnimatingToBottom: playing snappyCurve scroll-to-bottom animation;
	// any user drag or upward scroll cancels it immediately.
	phaseAnimatingToBottom
)

// chatScrollController implements the chat timeline's scroll & read-position
// state machine, modeled after Telegram Desktop's one-shot ScrollTopState:
//
//   - Anchors scrolled-up position to the top-visible item + sub-row pixel
//     offset (`core.List.ListPosition()`), restored via
//     `ScrollToIndexAt(idx, 0, -offset, false)`.
//   - Executes room restoration strictly once per room visit (`roomGen`) after
//     the list has a real viewport height and its target anchor is loaded.
//   - Distinguishes genuine user upward scroll from layout/measurement/prepend
//     offset shifts via the `ΔdistFromBottom` invariant.
//   - Never fights active user input (drag, upward scroll, momentum glide).
type chatScrollController struct {
	app *App
	ref core.Ref

	mu sync.Mutex

	roomID     id.RoomID
	roomGen    uint64 // incremented on every room switch
	restoreGen uint64 // incremented to invalidate in-flight restore/hydration callbacks
	phase      scrollPhase

	// User-intent tracking
	userInteracted     bool
	userDragging       bool
	inMomentum         bool
	momentumDone       chan struct{}
	lastUpwardScrollAt time.Time
	lastSeenTailID     id.EventID

	// Cached top-visible anchor while scrolled up (survives Tree teardown on app exit)
	lastAnchorID     id.EventID
	lastAnchorOffset float32

	// Viewport metrics reported by OnScroll
	metricsValid bool
	offsetY      core.Points
	contentH     core.Points
	viewportH    core.Points

	// Viewport readiness (defer one-shot restore until first non-zero OnLayout)
	viewportReady bool
	pendingSnap   *timelineSnapshot

	// Active downward animation & async jump cancellation
	animGen          uint64
	animLastY        core.Points
	animCancel       chan struct{}
	jumpSeq          uint64
	anchorLoadingGen uint64

	// Post-restore guard (suppresses transient scroll/viewability callbacks right
	// after ScrollToIndexAt settles)
	restoreGuardGen   uint64
	restoreGuardTimer *time.Timer

	// Debounced SQLite persistence queue
	pendingSave map[id.RoomID]state.ReadPosition
	saveTimer   *time.Timer
	saveWG      sync.WaitGroup
}

func newChatScrollController(app *App) *chatScrollController {
	return &chatScrollController{
		app:   app,
		phase: phasePendingRestore,
	}
}

// evalCubicBezier evaluates a unit cubic Bézier curve (0,0)-(c.X1,c.Y1)-(c.X2,c.Y2)-(1,1) at x = t.
func evalCubicBezier(c core.Curve, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	x1, y1, x2, y2 := float64(c.X1), float64(c.Y1), float64(c.X2), float64(c.Y2)
	sampleX := func(u float64) float64 {
		inv := 1 - u
		return 3*inv*inv*u*x1 + 3*inv*u*u*x2 + u*u*u
	}
	sampleY := func(u float64) float64 {
		inv := 1 - u
		return 3*inv*inv*u*y1 + 3*inv*u*u*y2 + u*u*u
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 16; i++ {
		mid := (lo + hi) * 0.5
		if sampleX(mid) < t {
			lo = mid
		} else {
			hi = mid
		}
	}
	return sampleY((lo + hi) * 0.5)
}

func scrollDistFromBottom(contentH, viewportH, offsetY core.Points) core.Points {
	d := contentH - viewportH - offsetY
	if d < 0 {
		return 0
	}
	return d
}

// isUserUpwardScroll returns true iff an OnScroll update represents genuine
// upward user scrolling rather than a row above the viewport measuring shorter
// (where contentH and offsetY decrease by the same delta, leaving
// distFromBottom unchanged) or a new message arriving at the bottom (where
// offsetY does not decrease).
func isUserUpwardScroll(ev core.ScrollEvent, prevY, prevContentH, prevViewportH core.Points, wasValid bool) bool {
	if !wasValid {
		return false
	}
	if ev.Offset.Y >= prevY-1 {
		return false
	}
	prevDist := scrollDistFromBottom(prevContentH, prevViewportH, prevY)
	curDist := scrollDistFromBottom(ev.ContentSize.Height, ev.Size.Height, ev.Offset.Y)
	return curDist > prevDist+1
}

func (c *chatScrollController) rootScope(fallback *core.Scope) *core.Scope {
	c.app.scopeMu.RLock()
	cx := c.app.rootCx
	c.app.scopeMu.RUnlock()
	if cx != nil {
		return cx
	}
	return fallback
}

func (c *chatScrollController) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if roomID == "" || c.app.selectedRoom == nil || c.app.selectedRoom.Get() != roomID {
		return false
	}
	if c.app.isCompact() && c.app.mobilePane != nil && c.app.mobilePane.Get() != "chat" {
		return false
	}
	if cx != nil {
		env := cx.Env()
		if env.Lifecycle() != core.LifecycleActive || env.Minimized() {
			return false
		}
	}
	return true
}

func (c *chatScrollController) cancelAnimLocked() {
	if c.animCancel != nil {
		close(c.animCancel)
		c.animCancel = nil
	}
	c.animGen++
	if c.phase == phaseAnimatingToBottom {
		c.phase = phaseScrolledUp
	}
}

func (c *chatScrollController) beginRestoreGuardLocked(gen uint64) {
	c.restoreGuardGen = gen
	if c.restoreGuardTimer != nil {
		c.restoreGuardTimer.Stop()
	}
	c.restoreGuardTimer = time.AfterFunc(restoreGuardDuration, func() {
		c.mu.Lock()
		if c.restoreGuardGen == gen {
			c.restoreGuardGen = 0
		}
		c.mu.Unlock()
	})
}

func (c *chatScrollController) clearRestoreGuardLocked() {
	c.restoreGuardGen = 0
	if c.restoreGuardTimer != nil {
		c.restoreGuardTimer.Stop()
		c.restoreGuardTimer = nil
	}
}

func (c *chatScrollController) isRestoreGuardedLocked() bool {
	return c.restoreGuardGen != 0 && c.restoreGuardGen == c.roomGen
}

func (c *chatScrollController) isUserUpwardGraceLocked() bool {
	return !c.lastUpwardScrollAt.IsZero() && time.Since(c.lastUpwardScrollAt) < upwardScrollGrace
}

func (c *chatScrollController) isUserActiveLocked() bool {
	return c.userDragging || c.isUserUpwardGraceLocked()
}

func (c *chatScrollController) endMomentumLocked() {
	c.inMomentum = false
	if c.momentumDone != nil {
		close(c.momentumDone)
		c.momentumDone = nil
	}
}

func (c *chatScrollController) resetForRoomLocked(nextRoomID id.RoomID) {
	c.cancelAnimLocked()
	c.clearRestoreGuardLocked()
	c.endMomentumLocked()
	c.roomGen++
	c.restoreGen++
	c.roomID = nextRoomID
	c.phase = phasePendingRestore
	c.userInteracted = false
	c.userDragging = false
	c.lastUpwardScrollAt = time.Time{}
	c.lastSeenTailID = ""
	c.lastAnchorID = ""
	c.lastAnchorOffset = 0
	c.metricsValid = false
	c.offsetY = 0
	c.contentH = 0
	c.viewportH = 0
	c.pendingSnap = nil
	c.anchorLoadingGen = 0
	c.jumpSeq++
	if nextRoomID != "" {
		c.beginRestoreGuardLocked(c.roomGen)
	}
}

// SnapshotAndLeaveRoom saves the leaving room's exact top-visible viewport
// anchor and resets the state machine for nextRoomID.
func (c *chatScrollController) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" {
		c.snapshotRoomAnchor(prevRoomID, false)
		c.FlushAsync()
	}
	c.mu.Lock()
	c.resetForRoomLocked(nextRoomID)
	c.mu.Unlock()
}

// readLiveTopAnchor reads the current top-visible message and sub-row pixel
// offset from core.List.ListPosition(). Returns ("", 0, false) if the list is
// unmounted, empty, or the top row is a pending local echo.
func (c *chatScrollController) readLiveTopAnchor(roomID id.RoomID) (id.EventID, float32, bool) {
	lp, ok := c.ref.ListPosition()
	if !ok || lp.Index < 0 {
		return "", 0, false
	}
	var anchorID id.EventID
	c.app.store.WithRLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if lp.Index >= len(tl) {
			return
		}
		if m := tl[lp.Index]; m != nil && !m.IsPending && m.EventID != "" {
			anchorID = m.EventID
		}
	})
	if anchorID == "" {
		return "", 0, false
	}
	return anchorID, float32(lp.Offset), true
}

// refreshLiveAnchor updates the in-memory cached top-visible anchor while the
// user is scrolled up so it remains accurate even if the Tree is torn down
// before FlushSync runs on app exit.
func (c *chatScrollController) refreshLiveAnchor(roomID id.RoomID) (id.EventID, float32, bool) {
	c.mu.Lock()
	canRead := c.roomID == roomID && c.phase == phaseScrolledUp && !c.isRestoreGuardedLocked()
	c.mu.Unlock()
	if !canRead {
		return "", 0, false
	}
	anchorID, offset, ok := c.readLiveTopAnchor(roomID)
	if !ok {
		return "", 0, false
	}
	c.mu.Lock()
	if c.roomID == roomID && c.phase == phaseScrolledUp {
		c.lastAnchorID = anchorID
		c.lastAnchorOffset = offset
	}
	c.mu.Unlock()
	return anchorID, offset, true
}

// snapshotRoomAnchor persists the current room's viewport state:
//   - phaseFollowBottom -> clears ScrollAnchor ("", 0)
//   - phaseScrolledUp   -> saves live ListPosition() if not restore-guarded,
//     falling back to the cached (lastAnchorID, lastAnchorOffset).
//   - phasePendingRestore -> no-op (never clobber a saved anchor before restore).
func (c *chatScrollController) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	c.mu.Lock()
	if c.roomID != roomID || c.phase == phasePendingRestore {
		c.mu.Unlock()
		return
	}
	phase := c.phase
	guarded := c.isRestoreGuardedLocked()
	cachedID := c.lastAnchorID
	cachedOff := c.lastAnchorOffset
	c.mu.Unlock()

	var anchorID id.EventID
	var anchorOff float32

	switch phase {
	case phaseFollowBottom, phaseAnimatingToBottom:
		anchorID = ""
		anchorOff = 0
	case phaseScrolledUp:
		if !guarded {
			if liveID, liveOff, ok := c.readLiveTopAnchor(roomID); ok {
				anchorID = liveID
				anchorOff = liveOff
				c.mu.Lock()
				if c.roomID == roomID && c.phase == phaseScrolledUp {
					c.lastAnchorID = liveID
					c.lastAnchorOffset = liveOff
				}
				c.mu.Unlock()
			}
		}
		if anchorID == "" && cachedID != "" {
			anchorID = cachedID
			anchorOff = cachedOff
		}
		if anchorID == "" {
			return
		}
	}

	var pos state.ReadPosition
	var changed bool
	c.app.store.WithLock(func(st *state.Store) {
		if st.SetScrollAnchorLocked(roomID, anchorID, anchorOff) {
			pos = st.ReadPositions[roomID]
			changed = true
		}
	})
	if !changed {
		return
	}
	if queueOnly {
		c.mu.Lock()
		if c.pendingSave == nil {
			c.pendingSave = make(map[id.RoomID]state.ReadPosition)
		}
		c.pendingSave[roomID] = pos
		c.mu.Unlock()
	} else {
		c.queueSave(roomID, pos, true)
	}
}

// OnLayout marks the list viewport as ready (non-zero height) and kicks off any
// deferred one-shot room restore.
func (c *chatScrollController) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	c.mu.Lock()
	wasReady := c.viewportReady
	c.viewportReady = true
	snap := c.pendingSnap
	c.pendingSnap = nil
	pending := c.phase == phasePendingRestore
	c.mu.Unlock()

	if !wasReady && pending && snap != nil {
		postCx := c.rootScope(cx)
		if postCx != nil {
			s := *snap
			postCx.Post(func() {
				c.mu.Lock()
				stillPending := c.phase == phasePendingRestore
				c.mu.Unlock()
				if stillPending {
					c.OnTimelineChanged(postCx, s)
				}
			})
		}
	}
}

// OnTimelineChanged drives:
//   - Phase 1 (phasePendingRestore): one-shot room restoration once layout and
//     target anchor / initial history are ready.
//   - Phase 2 (phaseFollowBottom): live incoming message auto-follow (< 8) or
//     boundary anchor (>= 8), always yielding to active user input.
func (c *chatScrollController) OnTimelineChanged(cx *core.Scope, snap timelineSnapshot) {
	if snap.roomID == "" || len(snap.msgs) == 0 {
		return
	}

	rid := snap.roomID
	tailID := snap.msgs[len(snap.msgs)-1].EventID

	c.mu.Lock()
	if c.roomID != rid {
		c.resetForRoomLocked(rid)
	}
	gen := c.roomGen
	phase := c.phase
	userInteracted := c.userInteracted
	userActive := c.isUserActiveLocked()
	prevTailID := c.lastSeenTailID
	vpReady := c.viewportReady
	if phase == phasePendingRestore && !vpReady {
		cp := snap
		c.pendingSnap = &cp
	}
	c.mu.Unlock()

	// Phase 1: One-shot initial room restoration.
	if phase == phasePendingRestore {
		if !vpReady {
			return
		}
		if userInteracted || userActive {
			c.mu.Lock()
			if c.roomGen == gen && c.phase == phasePendingRestore {
				c.phase = phaseScrolledUp
				c.lastSeenTailID = tailID
			}
			c.mu.Unlock()
			return
		}

		var pos state.ReadPosition
		var hasPos bool
		var unread, lastReadIdx, anchorIdx int
		c.app.store.WithRLock(func(st *state.Store) {
			pos, hasPos = st.ReadPositions[rid]
			unread, lastReadIdx = st.UnreadCountAfterReadLocked(rid)
			anchorIdx = st.MessageIndexLocked(rid, pos.ScrollAnchorID)
		})

		// If a saved scrolled-up anchor isn't in the loaded timeline yet, hydrate
		// older history from local DB / server until it appears.
		if pos.ScrollAnchorID != "" && anchorIdx < 0 && c.app.matrix != nil {
			c.mu.Lock()
			alreadyLoading := c.anchorLoadingGen == gen
			if !alreadyLoading && c.roomGen == gen && c.phase == phasePendingRestore {
				c.anchorLoadingGen = gen
				c.beginRestoreGuardLocked(gen)
			}
			rgen := c.restoreGen
			c.mu.Unlock()
			if !alreadyLoading {
				anchorTarget := pos.ScrollAnchorID
				postCx := c.rootScope(cx)
				go func() {
					found := c.app.matrix.LoadMessageContext(context.Background(), rid, anchorTarget)
					if postCx == nil {
						return
					}
					postCx.Post(func() {
						c.mu.Lock()
						if c.anchorLoadingGen == gen {
							c.anchorLoadingGen = 0
						}
						stillWaiting := c.roomGen == gen && c.restoreGen == rgen &&
							c.phase == phasePendingRestore && !c.userInteracted && !c.isUserActiveLocked()
						c.mu.Unlock()
						if !stillWaiting {
							return
						}
						var latestPos state.ReadPosition
						var latestHas bool
						var curUnread, curLastRead, curAnchorIdx int
						var latest *state.Message
						c.app.store.WithRLock(func(st *state.Store) {
							latestPos, latestHas = st.ReadPositions[rid]
							curUnread, curLastRead = st.UnreadCountAfterReadLocked(rid)
							curAnchorIdx = st.MessageIndexLocked(rid, latestPos.ScrollAnchorID)
							if tl := st.Timelines[rid]; len(tl) > 0 {
								latest = tl[len(tl)-1]
							}
						})
						if !found || curAnchorIdx < 0 {
							latestPos.ScrollAnchorID = ""
							latestPos.ScrollAnchorOffset = 0
							curAnchorIdx = -1
						}
						c.commitOneShotRestore(postCx, gen, rgen, rid, latestPos, latestHas, curAnchorIdx, curUnread, curLastRead, latest)
					})
				}()
			}
			return
		}

		// If only a tiny initial-sync preview stub is loaded (< 5 msgs) and our
		// saved anchor/read event isn't in it yet, wait for EnsureRoomLoaded.
		if hasPos && len(snap.msgs) < minHydrationMsgCount {
			needAnchor := pos.ScrollAnchorID != "" && anchorIdx < 0
			needRead := pos.EventID != "" && lastReadIdx < 0
			if needAnchor || needRead {
				c.mu.Lock()
				if c.roomGen == gen {
					c.beginRestoreGuardLocked(gen)
				}
				c.mu.Unlock()
				return
			}
		}

		c.mu.Lock()
		rgen := c.restoreGen
		c.mu.Unlock()
		c.commitOneShotRestore(cx, gen, rgen, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, snap.msgs[len(snap.msgs)-1])
		return
	}

	// Phase 2: Live new message(s) appended to the tail of the open room.
	if tailID == "" || tailID == prevTailID {
		return
	}
	c.mu.Lock()
	if c.roomGen != gen {
		c.mu.Unlock()
		return
	}
	c.lastSeenTailID = tailID
	phase = c.phase
	userActive = c.isUserActiveLocked()
	c.mu.Unlock()

	if phase != phaseFollowBottom || userActive || !c.isChatFocused(cx, rid) {
		return
	}

	var unread, lastReadIdx int
	c.app.store.WithRLock(func(st *state.Store) {
		unread, lastReadIdx = st.UnreadCountAfterReadLocked(rid)
	})
	if unread == 0 {
		return
	}
	postCx := c.rootScope(cx)
	if postCx == nil {
		return
	}
	if unread < autoFollowMaxUnread {
		postCx.Post(func() {
			c.mu.Lock()
			ok := c.roomGen == gen && c.phase == phaseFollowBottom && !c.isUserActiveLocked()
			c.mu.Unlock()
			if ok && c.isChatFocused(postCx, rid) {
				c.ScrollToBottomAndMarkRead(postCx, rid, true)
			}
		})
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomGen == gen {
			c.phase = phaseScrolledUp
			c.beginRestoreGuardLocked(gen)
		}
		c.mu.Unlock()
		postCx.Post(func() {
			c.mu.Lock()
			ok := c.roomGen == gen && !c.isUserActiveLocked()
			c.mu.Unlock()
			if ok {
				c.ref.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
			}
		})
	}
}

// commitOneShotRestore transitions out of phasePendingRestore exactly once for
// (gen, rgen) and dispatches the scroll command on the next UI tick (after
// core.List has committed the new timeline slice).
func (c *chatScrollController) commitOneShotRestore(
	cx *core.Scope,
	gen, rgen uint64,
	rid id.RoomID,
	pos state.ReadPosition,
	hasPos bool,
	anchorIdx, unread, lastReadIdx int,
	latest *state.Message,
) {
	c.mu.Lock()
	if c.roomGen != gen || c.restoreGen != rgen || c.phase != phasePendingRestore || c.userInteracted || c.isUserActiveLocked() {
		c.mu.Unlock()
		return
	}
	if latest != nil {
		c.lastSeenTailID = latest.EventID
	}

	// Decide target phase synchronously so OnTimelineChanged never re-enters Phase 1.
	type restoreKind uint8
	const (
		restoreSavedAnchor restoreKind = iota
		restoreUnreadBoundary
		restoreAutoFollow
		restoreBottom
	)
	var kind restoreKind
	switch {
	case pos.ScrollAnchorID != "" && anchorIdx >= 0:
		kind = restoreSavedAnchor
		c.phase = phaseScrolledUp
		c.lastAnchorID = pos.ScrollAnchorID
		c.lastAnchorOffset = pos.ScrollAnchorOffset
		c.beginRestoreGuardLocked(gen)
	case unread >= autoFollowMaxUnread && lastReadIdx >= 0:
		kind = restoreUnreadBoundary
		c.phase = phaseScrolledUp
		c.beginRestoreGuardLocked(gen)
	case unread > 0 && unread < autoFollowMaxUnread:
		if c.isChatFocused(cx, rid) {
			kind = restoreAutoFollow
			c.phase = phaseFollowBottom
			c.clearRestoreGuardLocked()
		} else if lastReadIdx >= 0 {
			kind = restoreUnreadBoundary
			c.phase = phaseScrolledUp
			c.beginRestoreGuardLocked(gen)
		} else {
			kind = restoreBottom
			c.phase = phaseFollowBottom
			c.clearRestoreGuardLocked()
		}
	default:
		kind = restoreBottom
		c.phase = phaseFollowBottom
		c.clearRestoreGuardLocked()
	}
	c.mu.Unlock()

	run := func() {
		c.mu.Lock()
		stillValid := c.roomGen == gen && c.restoreGen == rgen && !c.userInteracted && !c.isUserActiveLocked()
		c.mu.Unlock()
		if !stillValid {
			return
		}
		switch kind {
		case restoreSavedAnchor:
			// Re-resolve index in case older/newer items arrived before Post ran.
			idx := anchorIdx
			c.app.store.WithRLock(func(st *state.Store) {
				if cur := st.MessageIndexLocked(rid, pos.ScrollAnchorID); cur >= 0 {
					idx = cur
				}
			})
			c.ref.ScrollToIndexAt(idx, 0, -core.Points(pos.ScrollAnchorOffset), false)
		case restoreUnreadBoundary:
			c.ref.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		case restoreAutoFollow:
			c.ScrollToBottomAndMarkRead(cx, rid, true)
		case restoreBottom:
			c.ref.ScrollToEnd(false)
			if !hasPos && latest != nil && c.isChatFocused(cx, rid) {
				c.markRoomReadUpTo(rid, latest, true)
			}
		}
	}

	if postCx := c.rootScope(cx); postCx != nil {
		postCx.Post(run)
	} else {
		run()
	}
}

// OnFocusRegained handles bringing the Crychic window back to the foreground.
func (c *chatScrollController) OnFocusRegained(cx *core.Scope, rid id.RoomID) {
	if rid == "" {
		return
	}
	c.mu.Lock()
	gen := c.roomGen
	ok := c.roomID == rid && c.phase == phaseFollowBottom && !c.isUserActiveLocked()
	c.mu.Unlock()
	if !ok {
		return
	}

	var unread, lastReadIdx int
	c.app.store.WithRLock(func(st *state.Store) {
		unread, lastReadIdx = st.UnreadCountAfterReadLocked(rid)
	})
	if unread == 0 {
		return
	}
	postCx := c.rootScope(cx)
	if postCx == nil {
		return
	}
	if unread < autoFollowMaxUnread {
		postCx.Post(func() {
			c.mu.Lock()
			stillOK := c.roomGen == gen && c.phase == phaseFollowBottom && !c.isUserActiveLocked()
			c.mu.Unlock()
			if stillOK && c.isChatFocused(postCx, rid) {
				c.ScrollToBottomAndMarkRead(postCx, rid, true)
			}
		})
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomGen == gen {
			c.phase = phaseScrolledUp
			c.beginRestoreGuardLocked(gen)
		}
		c.mu.Unlock()
		postCx.Post(func() {
			c.mu.Lock()
			stillOK := c.roomGen == gen && !c.isUserActiveLocked()
			c.mu.Unlock()
			if stillOK {
				c.ref.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
			}
		})
	}
}

// OnScroll processes native scroll events, distinguishing genuine upward user
// scrolls from row-measurement/prepend adjustments via ΔdistFromBottom.
func (c *chatScrollController) OnScroll(roomID id.RoomID, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	var reachedBottom bool
	var trackAnchor bool

	c.mu.Lock()
	prevY := c.offsetY
	prevContentH := c.contentH
	prevViewportH := c.viewportH
	wasValid := c.metricsValid

	c.offsetY = ev.Offset.Y
	c.contentH = ev.ContentSize.Height
	c.viewportH = ev.Size.Height
	c.metricsValid = true

	distFromBottom := scrollDistFromBottom(ev.ContentSize.Height, ev.Size.Height, ev.Offset.Y)
	userUp := isUserUpwardScroll(ev, prevY, prevContentH, prevViewportH, wasValid)

	if c.phase == phaseAnimatingToBottom {
		if userUp || (ev.Offset.Y < c.animLastY-2 && wasValid && distFromBottom > scrollDistFromBottom(prevContentH, prevViewportH, prevY)+1) {
			c.cancelAnimLocked()
			c.phase = phaseScrolledUp
			c.userInteracted = true
			c.restoreGen++
			c.lastUpwardScrollAt = time.Now()
			c.jumpSeq++
			c.clearRestoreGuardLocked()
		}
	} else if userUp && !c.isRestoreGuardedLocked() {
		c.phase = phaseScrolledUp
		c.userInteracted = true
		c.restoreGen++
		c.lastUpwardScrollAt = time.Now()
		c.jumpSeq++
		c.clearRestoreGuardLocked()
	} else if c.phase != phasePendingRestore && !c.isRestoreGuardedLocked() {
		if distFromBottom <= atBottomThreshold {
			if !c.isUserUpwardGraceLocked() {
				if c.phase != phaseFollowBottom {
					reachedBottom = true
				}
				c.phase = phaseFollowBottom
				c.lastAnchorID = ""
				c.lastAnchorOffset = 0
			}
		} else {
			c.phase = phaseScrolledUp
		}
	}
	trackAnchor = c.roomID == roomID && c.phase == phaseScrolledUp && !c.isRestoreGuardedLocked()
	c.mu.Unlock()

	if trackAnchor {
		c.refreshLiveAnchor(roomID)
	}

	if reachedBottom && roomID != "" {
		var latest *state.Message
		c.app.store.WithRLock(func(st *state.Store) {
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latest = tl[len(tl)-1]
			}
		})
		if latest != nil {
			c.markRoomReadUpTo(roomID, latest, true)
		}
	}
}

// OnMomentumStart records that a touchpad momentum glide is in flight.
func (c *chatScrollController) OnMomentumStart() {
	c.mu.Lock()
	if !c.inMomentum {
		c.inMomentum = true
		c.momentumDone = make(chan struct{})
	}
	c.mu.Unlock()
}

// OnMomentumEnd records that touchpad momentum glide has finished.
func (c *chatScrollController) OnMomentumEnd() {
	c.mu.Lock()
	c.endMomentumLocked()
	c.mu.Unlock()
}

// WaitForMomentumEnd blocks until any active touchpad momentum glide finishes
// (or until ctx/timeout elapses). Prepending older history while a Linux
// touchpad glide is active would otherwise be overwritten by the next glide
// frame, jumping the viewport into early history.
func (c *chatScrollController) WaitForMomentumEnd(ctx context.Context) {
	c.mu.Lock()
	ch := c.momentumDone
	c.mu.Unlock()
	if ch == nil {
		return
	}
	timer := time.NewTimer(momentumWaitTimeout)
	defer timer.Stop()
	select {
	case <-ch:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// OnDragStart immediately cancels any automatic scroll when the user begins dragging.
func (c *chatScrollController) OnDragStart(roomID id.RoomID) {
	c.mu.Lock()
	c.cancelAnimLocked()
	c.clearRestoreGuardLocked()
	c.endMomentumLocked()
	c.userDragging = true
	c.userInteracted = true
	c.restoreGen++
	c.jumpSeq++
	if c.roomID == "" && roomID != "" {
		c.roomID = roomID
	}
	if c.phase == phasePendingRestore {
		c.phase = phaseScrolledUp
	}
	c.mu.Unlock()
}

// OnScrollEnd clears drag/momentum flags, snapshots the exact top-visible
// viewport anchor, and flushes pending writes to SQLite.
func (c *chatScrollController) OnScrollEnd() {
	c.mu.Lock()
	c.userDragging = false
	c.endMomentumLocked()
	rid := c.roomID
	c.mu.Unlock()
	if rid != "" {
		c.snapshotRoomAnchor(rid, false)
	}
	c.FlushAsync()
}

// OnViewableItemsChange advances the monotonic read watermark and debounces
// saving the top-visible ScrollAnchor while scrolled up.
func (c *chatScrollController) OnViewableItemsChange(cx *core.Scope, rid id.RoomID, msgs []*state.Message, vi core.ViewableItems) {
	if rid == "" || len(msgs) == 0 {
		return
	}
	maxIdx := -1
	for _, tok := range vi.Viewable {
		if tok.IsViewable && tok.Index > maxIdx {
			maxIdx = tok.Index
		}
	}
	if maxIdx < 0 || maxIdx >= len(msgs) {
		return
	}

	c.mu.Lock()
	guarded := c.isRestoreGuardedLocked() || c.phase == phasePendingRestore
	phase := c.phase
	c.mu.Unlock()

	if guarded || !c.isChatFocused(cx, rid) {
		return
	}

	atBottom := phase == phaseFollowBottom && maxIdx >= len(msgs)-1
	c.markRoomReadUpTo(rid, msgs[maxIdx], atBottom)

	if phase == phaseScrolledUp {
		if anchorID, anchorOff, ok := c.refreshLiveAnchor(rid); ok {
			var pos state.ReadPosition
			var changed bool
			c.app.store.WithLock(func(st *state.Store) {
				if st.SetScrollAnchorLocked(rid, anchorID, anchorOff) {
					pos = st.ReadPositions[rid]
					changed = true
				}
			})
			if changed {
				c.queueSave(rid, pos, false)
			}
		}
	}
}

// ScrollToBottomAndMarkRead smoothly scrolls to the bottom (using snappyCurve)
// and marks the room read up to the latest message.
func (c *chatScrollController) ScrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	c.mu.Lock()
	c.clearRestoreGuardLocked()
	c.lastUpwardScrollAt = time.Time{}
	c.lastAnchorID = ""
	c.lastAnchorOffset = 0
	c.restoreGen++
	c.mu.Unlock()

	if animated {
		c.animateToBottom(cx)
	} else {
		c.mu.Lock()
		c.cancelAnimLocked()
		c.phase = phaseFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(false)
	}

	var latest *state.Message
	c.app.store.WithRLock(func(st *state.Store) {
		if tl := st.Timelines[roomID]; len(tl) > 0 {
			latest = tl[len(tl)-1]
		}
	})
	if latest != nil {
		c.markRoomReadUpTo(roomID, latest, true)
	}
}

func (c *chatScrollController) animateToBottom(cx *core.Scope) {
	postCx := c.rootScope(cx)

	c.mu.Lock()
	c.cancelAnimLocked()
	metricsValid := c.metricsValid
	startY := c.offsetY
	contentH := c.contentH
	viewportH := c.viewportH
	c.mu.Unlock()

	if postCx == nil || postCx.Env().ReduceMotion() {
		c.mu.Lock()
		c.phase = phaseFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(false)
		return
	}

	if !metricsValid {
		c.mu.Lock()
		c.phase = phaseFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(true)
		return
	}

	if cb, ok := c.ref.ContentBounds(); ok && cb.Size.Height > contentH {
		contentH = cb.Size.Height
	}
	if vb, ok := c.ref.Bounds(); ok && vb.Size.Height > 0 {
		viewportH = vb.Size.Height
	}

	targetY := contentH - viewportH
	if targetY <= 0 || targetY-startY <= 1 {
		c.mu.Lock()
		c.phase = phaseFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(true)
		return
	}

	c.mu.Lock()
	cancel := make(chan struct{})
	c.animCancel = cancel
	c.phase = phaseAnimatingToBottom
	c.animGen++
	gen := c.animGen
	c.animLastY = startY
	c.mu.Unlock()

	startTime := time.Now()
	go func() {
		ticker := time.NewTicker(scrollAnimFrameStep)
		defer ticker.Stop()
		defer func() {
			c.mu.Lock()
			if c.animCancel == cancel {
				c.animCancel = nil
				if c.phase == phaseAnimatingToBottom {
					c.phase = phaseFollowBottom
				}
			}
			c.mu.Unlock()
		}()
		for {
			select {
			case <-cancel:
				return
			case now := <-ticker.C:
				elapsed := now.Sub(startTime)
				t := float64(elapsed) / float64(scrollAnimDuration)
				if t >= 1 {
					c.mu.Lock()
					if c.animGen != gen {
						c.mu.Unlock()
						return
					}
					c.animLastY = targetY
					c.mu.Unlock()
					postCx.Post(func() {
						c.mu.Lock()
						ok := c.animGen == gen && (c.phase == phaseAnimatingToBottom || c.phase == phaseFollowBottom)
						c.mu.Unlock()
						if ok {
							c.ref.ScrollToEnd(false)
						}
					})
					return
				}
				eased := evalCubicBezier(snappyCurve, t)
				y := startY + (targetY-startY)*core.Points(eased)
				c.mu.Lock()
				if c.animGen != gen {
					c.mu.Unlock()
					return
				}
				c.animLastY = y
				c.mu.Unlock()
				postCx.Post(func() {
					c.mu.Lock()
					ok := c.phase == phaseAnimatingToBottom && c.animGen == gen
					c.mu.Unlock()
					if ok {
						c.ref.ScrollTo(core.Point{Y: y}, false)
					}
				})
			}
		}
	}()
}

// JumpToMessage scrolls to eventID in roomID (loading older history if needed)
// and highlights it briefly, cancelling if the user takes over scrolling.
func (c *chatScrollController) JumpToMessage(roomID id.RoomID, eventID id.EventID) {
	if eventID == "" {
		return
	}
	if roomID == "" && c.app.selectedRoom != nil {
		roomID = c.app.selectedRoom.Get()
	}
	if roomID == "" {
		return
	}
	if c.app.selectedRoom != nil && c.app.selectedRoom.Get() != roomID {
		c.app.selectRoom(roomID)
	}
	if c.app.isCompact() && c.app.mobilePane != nil {
		c.app.mobilePane.Set("chat")
	}

	c.mu.Lock()
	c.cancelAnimLocked()
	c.clearRestoreGuardLocked()
	c.userInteracted = true
	c.restoreGen++
	c.jumpSeq++
	seq := c.jumpSeq
	c.mu.Unlock()

	scrollIfPresent := func() bool {
		idx := -1
		var lastIdx int
		c.app.store.WithRLock(func(st *state.Store) {
			idx = st.MessageIndexLocked(roomID, eventID)
			lastIdx = len(st.Timelines[roomID]) - 1
		})
		if idx < 0 {
			return false
		}
		c.mu.Lock()
		if idx >= lastIdx {
			c.phase = phaseFollowBottom
			c.lastAnchorID = ""
			c.lastAnchorOffset = 0
		} else {
			c.phase = phaseScrolledUp
		}
		c.mu.Unlock()
		c.ref.ScrollToIndexAt(idx, 0.4, 0, true)
		c.app.highlightMessage(eventID)
		return true
	}

	if scrollIfPresent() {
		return
	}
	if c.app.matrix == nil {
		c.app.showToast("Original message not loaded")
		return
	}

	postCx := c.rootScope(nil)
	go func() {
		found := c.app.matrix.LoadMessageContext(context.Background(), roomID, eventID)
		if postCx == nil {
			return
		}
		postCx.Post(func() {
			c.mu.Lock()
			stillCurrent := c.jumpSeq == seq
			c.mu.Unlock()
			if !stillCurrent || c.app.selectedRoom == nil || c.app.selectedRoom.Get() != roomID {
				return
			}
			if found && scrollIfPresent() {
				return
			}
			c.app.showToast("Original message not found in history")
		})
	}()
}

func (c *chatScrollController) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if roomID == "" || msg == nil || msg.EventID == "" {
		return
	}
	var advanced, anchorCleared, clearedUnread bool
	var pos state.ReadPosition
	c.app.store.WithLock(func(st *state.Store) {
		advanced = st.AdvanceReadPositionLocked(roomID, msg)
		if atBottom {
			anchorCleared = st.SetScrollAnchorLocked(roomID, "", 0)
			if r, ok := st.Rooms[roomID]; ok && (r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.MarkedUnread) {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.MarkedUnread = false
				clearedUnread = true
				st.RebuildSpacesLocked()
			}
		}
		pos = st.ReadPositions[roomID]
	})
	if advanced || anchorCleared || clearedUnread {
		if c.app.rev != nil {
			c.app.rev.Update(func(n uint64) uint64 { return n + 1 })
		}
	}
	if advanced || anchorCleared {
		c.queueSave(roomID, pos, atBottom)
	}
	if atBottom && (advanced || clearedUnread) && c.app.matrix != nil {
		c.app.matrix.MarkRead(context.Background(), roomID, msg.EventID)
	}
}

func (c *chatScrollController) queueSave(roomID id.RoomID, pos state.ReadPosition, immediate bool) {
	if c.app.matrix == nil || roomID == "" || (pos.EventID == "" && pos.ScrollAnchorID == "") {
		return
	}
	c.mu.Lock()
	if c.pendingSave == nil {
		c.pendingSave = make(map[id.RoomID]state.ReadPosition)
	}
	c.pendingSave[roomID] = pos
	if immediate {
		if c.saveTimer != nil {
			c.saveTimer.Stop()
			c.saveTimer = nil
		}
		batch := c.pendingSave
		c.pendingSave = nil
		c.saveWG.Add(1)
		c.mu.Unlock()
		go func() {
			defer c.saveWG.Done()
			c.writeBatch(batch)
		}()
		return
	}
	if c.saveTimer != nil {
		c.saveTimer.Stop()
	}
	c.saveTimer = time.AfterFunc(scrollSaveDebounce, func() {
		c.FlushAsync()
	})
	c.mu.Unlock()
}

// FlushAsync persists any pending debounced read positions in the background.
func (c *chatScrollController) FlushAsync() {
	if c.app.matrix == nil {
		return
	}
	c.mu.Lock()
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	if len(c.pendingSave) == 0 {
		c.mu.Unlock()
		return
	}
	batch := c.pendingSave
	c.pendingSave = nil
	c.saveWG.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.saveWG.Done()
		c.writeBatch(batch)
	}()
}

// FlushSync snapshots the active room's viewport anchor (falling back to the
// cached top-visible anchor if the UI Tree has already been torn down) and
// synchronously persists all pending read positions to SQLite.
func (c *chatScrollController) FlushSync() {
	c.mu.Lock()
	rid := c.roomID
	c.mu.Unlock()
	if rid == "" && c.app.selectedRoom != nil {
		rid = c.app.selectedRoom.Get()
	}
	if rid != "" {
		c.snapshotRoomAnchor(rid, true)
	}
	if c.app.matrix == nil {
		return
	}
	c.mu.Lock()
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	batch := c.pendingSave
	c.pendingSave = nil
	c.mu.Unlock()
	c.saveWG.Wait()
	c.writeBatch(batch)
}

func (c *chatScrollController) writeBatch(batch map[id.RoomID]state.ReadPosition) {
	if c.app.matrix == nil || len(batch) == 0 {
		return
	}
	ctx := context.Background()
	for rid, pos := range batch {
		_ = c.app.matrix.SaveReadPosition(ctx, rid, pos)
	}
}

func (a *App) highlightMessage(eventID id.EventID) {
	if eventID == "" || a.highlightedEvent == nil {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()

	a.highlightedEvent.Set(eventID)

	a.highlightMu.Lock()
	if a.highlightTimer != nil {
		a.highlightTimer.Stop()
	}
	a.highlightTimer = time.AfterFunc(1800*time.Millisecond, func() {
		if cx != nil {
			cx.Post(func() {
				if a.highlightedEvent != nil && a.highlightedEvent.Get() == eventID {
					a.highlightedEvent.Set("")
				}
			})
		}
	})
	a.highlightMu.Unlock()
}

func (a *App) jumpToMessage(roomID id.RoomID, eventID id.EventID) {
	a.chatScroll.JumpToMessage(roomID, eventID)
}

// FlushReadPositions synchronously persists the active viewport anchor and any
// pending debounced room read positions.
func (a *App) FlushReadPositions() {
	a.chatScroll.FlushSync()
}
