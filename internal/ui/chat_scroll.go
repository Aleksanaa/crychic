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
	autoFollowMaxUnread = 8
	atBottomThreshold   = core.Points(8)
	upwardScrollGrace   = 1200 * time.Millisecond
	scrollAnimDuration  = 170 * time.Millisecond
	scrollAnimFrameStep = 16 * time.Millisecond
)

type scrollMode uint8

const (
	modeFollowBottom scrollMode = iota // At the bottom; live <8 messages auto-follow with animation
	modeScrolledUp                     // Scrolled away from bottom; never auto-follow
	modeRestoring                      // Waiting to apply saved anchor / read position once
	modeAnimating                      // Playing snappyCurve scroll-to-bottom animation
)

// chatScrollController encapsulates the chat timeline's scroll state machine,
// viewport anchor restoration, monotonic read-position persistence, and
// user-priority auto-follow animations.
type chatScrollController struct {
	app *App
	ref core.Ref

	mu sync.Mutex

	roomID             id.RoomID
	mode               scrollMode
	restored           bool
	userInteracted     bool
	userScrolling      bool
	inMomentum         bool
	momentumDone       chan struct{}
	lastUpwardScrollAt time.Time
	lastSeenTailID     id.EventID
	lastMaxVisibleIdx  int

	// Scroll viewport metrics reported by OnScroll
	metricsValid bool
	offsetY      core.Points
	contentH     core.Points
	viewportH    core.Points

	// Active downward animation & async jump cancellation
	animGen       uint64
	animLastY     core.Points
	animCancel    chan struct{}
	jumpSeq       uint64
	anchorLoading id.RoomID

	// Pending startup/switch restore target (re-applied on first real layout
	// or if EnsureRoomLoaded splices before the initial restore settles).
	viewportReady    bool
	pendingAnchorID  id.EventID
	pendingScrollEnd bool

	// Restoring guard timer (suppresses transient viewability callbacks right after ScrollToIndexAt)
	restoreGuardRoom  id.RoomID
	restoreGuardTimer *time.Timer

	// Debounced SQLite persistence queue
	pendingSave map[id.RoomID]state.ReadPosition
	saveTimer   *time.Timer
}

func newChatScrollController(app *App) *chatScrollController {
	return &chatScrollController{
		app:               app,
		mode:              modeRestoring,
		lastMaxVisibleIdx: -1,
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
	if c.mode == modeAnimating {
		c.mode = modeScrolledUp
	}
}

func (c *chatScrollController) beginRestoreGuardLocked(roomID id.RoomID) {
	c.restoreGuardRoom = roomID
	if c.restoreGuardTimer != nil {
		c.restoreGuardTimer.Stop()
	}
	c.restoreGuardTimer = time.AfterFunc(500*time.Millisecond, func() {
		c.mu.Lock()
		if c.restoreGuardRoom == roomID {
			c.restoreGuardRoom = ""
			if c.viewportReady {
				c.pendingAnchorID = ""
				c.pendingScrollEnd = false
			}
		}
		c.mu.Unlock()
	})
}

func (c *chatScrollController) clearRestoreGuardLocked() {
	c.restoreGuardRoom = ""
	c.pendingAnchorID = ""
	c.pendingScrollEnd = false
	if c.restoreGuardTimer != nil {
		c.restoreGuardTimer.Stop()
		c.restoreGuardTimer = nil
	}
}

func (c *chatScrollController) isUserActiveLocked() bool {
	return c.userScrolling || (!c.lastUpwardScrollAt.IsZero() && time.Since(c.lastUpwardScrollAt) < upwardScrollGrace)
}

// SnapshotAndLeaveRoom saves the leaving room's exact viewport anchor and
// prepares the controller for nextRoomID.
func (c *chatScrollController) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" {
		c.snapshotRoomAnchor(prevRoomID, false)
		c.FlushAsync()
	}

	c.mu.Lock()
	c.cancelAnimLocked()
	c.clearRestoreGuardLocked()
	c.roomID = nextRoomID
	c.mode = modeRestoring
	c.restored = false
	c.userInteracted = false
	c.userScrolling = false
	c.endMomentumLocked()
	c.lastUpwardScrollAt = time.Time{}
	c.lastSeenTailID = ""
	c.lastMaxVisibleIdx = -1
	c.metricsValid = false
	c.offsetY = 0
	c.contentH = 0
	c.viewportH = 0
	c.anchorLoading = ""
	c.jumpSeq++
	if nextRoomID != "" {
		c.beginRestoreGuardLocked(nextRoomID)
	}
	c.mu.Unlock()
}

func (c *chatScrollController) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	c.mu.Lock()
	if c.roomID != roomID || !c.restored {
		c.mu.Unlock()
		return
	}
	mode := c.mode
	maxVis := c.lastMaxVisibleIdx
	c.mu.Unlock()

	var anchorID id.EventID
	var pos state.ReadPosition
	var changed bool
	c.app.store.WithLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if len(tl) == 0 {
			return
		}
		if mode == modeFollowBottom {
			anchorID = ""
		} else if maxVis >= 0 && maxVis < len(tl)-1 {
			if m := tl[maxVis]; m != nil && !m.IsPending && m.EventID != "" {
				anchorID = m.EventID
			}
		} else if lp, ok := c.ref.ListPosition(); ok && lp.Index >= 0 && lp.Index < len(tl)-1 {
			if m := tl[lp.Index]; m != nil && !m.IsPending && m.EventID != "" {
				anchorID = m.EventID
			}
		}
		if st.SetScrollAnchorLocked(roomID, anchorID) {
			pos = st.ReadPositions[roomID]
			changed = true
		}
	})
	if changed {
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
}

// OnTimelineChanged handles initial room restoration (waiting for hydration when
// needed) and live incoming messages while obeying user priority.
func (c *chatScrollController) OnTimelineChanged(cx *core.Scope, snap timelineSnapshot) {
	if snap.roomID == "" {
		return
	}
	if len(snap.msgs) == 0 {
		return
	}

	rid := snap.roomID
	tailID := snap.msgs[len(snap.msgs)-1].EventID

	c.mu.Lock()
	if c.roomID != rid {
		c.cancelAnimLocked()
		c.clearRestoreGuardLocked()
		c.roomID = rid
		c.mode = modeRestoring
		c.restored = false
		c.userInteracted = false
		c.lastSeenTailID = ""
		c.lastMaxVisibleIdx = -1
		c.metricsValid = false
	}
	restored := c.restored
	userInteracted := c.userInteracted
	userActive := c.isUserActiveLocked()
	mode := c.mode
	prevTailID := c.lastSeenTailID
	c.mu.Unlock()

	// Phase 1: Initial room restoration.
	if !restored {
		if userInteracted || userActive {
			c.mu.Lock()
			if c.roomID == rid {
				c.restored = true
				c.lastSeenTailID = tailID
				if c.mode == modeRestoring {
					c.mode = modeScrolledUp
				}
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

		// If we have a saved scrolled-up anchor that isn't in the loaded timeline yet,
		// hydrate older history from local DB / server until it appears (unless the
		// user already took over scrolling).
		if pos.ScrollAnchorID != "" && anchorIdx < 0 && c.app.matrix != nil {
			c.mu.Lock()
			alreadyLoading := c.anchorLoading == rid
			if !alreadyLoading && c.roomID == rid {
				c.anchorLoading = rid
				c.beginRestoreGuardLocked(rid)
			}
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
						if c.anchorLoading == rid {
							c.anchorLoading = ""
						}
						stillWaiting := c.roomID == rid && !c.restored && !c.userInteracted && !c.isUserActiveLocked()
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
							curAnchorIdx = -1
						}
						c.mu.Lock()
						if c.roomID != rid || c.restored || c.userInteracted || c.isUserActiveLocked() {
							c.mu.Unlock()
							return
						}
						c.restored = true
						if latest != nil {
							c.lastSeenTailID = latest.EventID
						}
						c.mu.Unlock()
						c.applyRoomRestore(postCx, rid, latestPos, latestHas, curAnchorIdx, curUnread, curLastRead, latest)
					})
				}()
			}
			return
		}

		// If the room only has a tiny initial-sync preview stub (< 5 msgs) and our
		// saved anchor/read event isn't in it yet, wait for EnsureRoomLoaded to hydrate.
		if hasPos && len(snap.msgs) < 5 {
			needAnchor := pos.ScrollAnchorID != "" && anchorIdx < 0
			needRead := pos.EventID != "" && lastReadIdx < 0
			if needAnchor || needRead {
				c.mu.Lock()
				if c.roomID == rid {
					c.beginRestoreGuardLocked(rid)
				}
				c.mu.Unlock()
				return
			}
		}

		c.mu.Lock()
		if c.roomID != rid || c.userInteracted || c.isUserActiveLocked() {
			c.mu.Unlock()
			return
		}
		c.restored = true
		c.lastSeenTailID = tailID
		c.mu.Unlock()

		c.applyRoomRestore(cx, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, snap.msgs[len(snap.msgs)-1])
		return
	}

	// If EnsureRoomLoaded spliced older messages while our initial restore pin
	// was still settling, re-apply the pending restore target at its new index.
	c.mu.Lock()
	pendAnchor := c.pendingAnchorID
	pendEnd := c.pendingScrollEnd
	pendUserBusy := c.userInteracted || c.isUserActiveLocked()
	c.mu.Unlock()
	if !pendUserBusy && (pendAnchor != "" || pendEnd) {
		c.reapplyPendingRestore(cx, rid, pendAnchor, pendEnd)
	}

	// Phase 2: Live new message(s) appended to the tail of the open room.
	if tailID == "" || tailID == prevTailID {
		return
	}
	c.mu.Lock()
	if c.roomID != rid {
		c.mu.Unlock()
		return
	}
	c.lastSeenTailID = tailID
	mode = c.mode
	userActive = c.isUserActiveLocked()
	c.mu.Unlock()

	if mode != modeFollowBottom || userActive || !c.isChatFocused(cx, rid) {
		return
	}

	var unread, lastReadIdx int
	c.app.store.WithRLock(func(st *state.Store) {
		unread, lastReadIdx = st.UnreadCountAfterReadLocked(rid)
	})
	if unread == 0 {
		return
	}
	if unread < autoFollowMaxUnread {
		cx.Post(func() {
			c.mu.Lock()
			ok := c.roomID == rid && c.mode == modeFollowBottom && !c.isUserActiveLocked()
			c.mu.Unlock()
			if ok && c.isChatFocused(cx, rid) {
				c.ScrollToBottomAndMarkRead(cx, rid, true)
			}
		})
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomID == rid {
			c.mode = modeScrolledUp
			c.beginRestoreGuardLocked(rid)
		}
		c.mu.Unlock()
		cx.Post(func() {
			c.mu.Lock()
			ok := c.roomID == rid && !c.isUserActiveLocked()
			c.mu.Unlock()
			if ok {
				c.ref.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
			}
		})
	}
}

func (c *chatScrollController) applyRoomRestore(
	cx *core.Scope,
	rid id.RoomID,
	pos state.ReadPosition,
	hasPos bool,
	anchorIdx int,
	unread int,
	lastReadIdx int,
	latest *state.Message,
) {
	// 1. User left this room scrolled up reading older history -> restore exact viewport.
	if pos.ScrollAnchorID != "" && anchorIdx >= 0 {
		c.mu.Lock()
		c.mode = modeScrolledUp
		c.pendingAnchorID = pos.ScrollAnchorID
		c.pendingScrollEnd = false
		c.beginRestoreGuardLocked(rid)
		c.mu.Unlock()
		c.reapplyPendingRestore(cx, rid, pos.ScrollAnchorID, false)
		return
	}

	// 2. User was at the bottom and >= 8 new messages arrived -> anchor at last read boundary.
	if unread >= autoFollowMaxUnread && lastReadIdx >= 0 {
		var anchorID id.EventID
		c.app.store.WithRLock(func(st *state.Store) {
			if tl := st.Timelines[rid]; lastReadIdx < len(tl) && tl[lastReadIdx] != nil {
				anchorID = tl[lastReadIdx].EventID
			}
		})
		c.mu.Lock()
		c.mode = modeScrolledUp
		c.pendingAnchorID = anchorID
		c.pendingScrollEnd = false
		c.beginRestoreGuardLocked(rid)
		c.mu.Unlock()
		c.reapplyPendingRestore(cx, rid, anchorID, false)
		return
	}

	// 3. User was at the bottom and 1..7 new messages arrived -> auto-follow with animation if focused.
	if unread > 0 && unread < autoFollowMaxUnread {
		if c.isChatFocused(cx, rid) {
			c.mu.Lock()
			c.mode = modeFollowBottom
			c.clearRestoreGuardLocked()
			c.mu.Unlock()
			c.ScrollToBottomAndMarkRead(cx, rid, true)
		} else if lastReadIdx >= 0 {
			var anchorID id.EventID
			c.app.store.WithRLock(func(st *state.Store) {
				if tl := st.Timelines[rid]; lastReadIdx < len(tl) && tl[lastReadIdx] != nil {
					anchorID = tl[lastReadIdx].EventID
				}
			})
			c.mu.Lock()
			c.mode = modeScrolledUp
			c.pendingAnchorID = anchorID
			c.pendingScrollEnd = false
			c.beginRestoreGuardLocked(rid)
			c.mu.Unlock()
			c.reapplyPendingRestore(cx, rid, anchorID, false)
		}
		return
	}

	// 4. Caught up at bottom (0 unread).
	c.mu.Lock()
	c.mode = modeFollowBottom
	c.pendingAnchorID = ""
	c.pendingScrollEnd = true
	c.beginRestoreGuardLocked(rid)
	c.mu.Unlock()
	c.reapplyPendingRestore(cx, rid, "", true)
	if !hasPos && latest != nil && c.isChatFocused(cx, rid) {
		c.markRoomReadUpTo(rid, latest, true)
	}
}

// OnFocusRegained handles bringing the Crychic window back to the foreground.
func (c *chatScrollController) OnFocusRegained(cx *core.Scope, rid id.RoomID) {
	if rid == "" {
		return
	}
	c.mu.Lock()
	ok := c.roomID == rid && c.restored && c.mode == modeFollowBottom && !c.isUserActiveLocked()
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
	if unread < autoFollowMaxUnread {
		cx.Post(func() {
			c.mu.Lock()
			stillOK := c.roomID == rid && c.mode == modeFollowBottom && !c.isUserActiveLocked()
			c.mu.Unlock()
			if stillOK && c.isChatFocused(cx, rid) {
				c.ScrollToBottomAndMarkRead(cx, rid, true)
			}
		})
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomID == rid {
			c.mode = modeScrolledUp
			c.beginRestoreGuardLocked(rid)
		}
		c.mu.Unlock()
		cx.Post(func() {
			c.mu.Lock()
			stillOK := c.roomID == rid && !c.isUserActiveLocked()
			c.mu.Unlock()
			if stillOK {
				c.ref.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
			}
		})
	}
}

// OnScroll processes native scroll events, detecting upward wheel/touchpad
// scrolls to immediately yield any automatic transition to the user.
func (c *chatScrollController) OnScroll(roomID id.RoomID, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	var reachedBottom bool
	c.mu.Lock()
	prevY := c.offsetY
	wasValid := c.metricsValid
	c.offsetY = ev.Offset.Y
	c.contentH = ev.ContentSize.Height
	c.viewportH = ev.Size.Height
	c.metricsValid = true

	scrolledUp := false
	if c.mode == modeAnimating && ev.Offset.Y < c.animLastY-2 {
		c.cancelAnimLocked()
		scrolledUp = true
	} else if c.mode != modeAnimating && wasValid && ev.Offset.Y < prevY-1 {
		scrolledUp = true
	}

	if scrolledUp {
		c.mode = modeScrolledUp
		c.restored = true
		c.userInteracted = true
		c.lastUpwardScrollAt = time.Now()
		c.jumpSeq++
		c.clearRestoreGuardLocked()
	} else if c.mode != modeAnimating && c.mode != modeRestoring && c.restoreGuardRoom != roomID {
		maxOffset := ev.ContentSize.Height - ev.Size.Height
		if maxOffset <= 0 || (maxOffset-ev.Offset.Y) <= atBottomThreshold {
			if c.mode != modeFollowBottom {
				reachedBottom = true
			}
			c.mode = modeFollowBottom
		} else {
			c.mode = modeScrolledUp
		}
	}
	c.mu.Unlock()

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

func (c *chatScrollController) endMomentumLocked() {
	c.inMomentum = false
	if c.momentumDone != nil {
		close(c.momentumDone)
		c.momentumDone = nil
	}
}

// OnLayout tracks when the list has a real non-zero viewport height and
// re-applies any pending initial restore target once layout is ready.
func (c *chatScrollController) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	c.mu.Lock()
	wasReady := c.viewportReady
	c.viewportReady = true
	rid := c.roomID
	anchorID := c.pendingAnchorID
	scrollEnd := c.pendingScrollEnd
	userBusy := c.userInteracted || c.isUserActiveLocked()
	c.mu.Unlock()

	if wasReady || userBusy || rid == "" || (anchorID == "" && !scrollEnd) {
		return
	}
	c.reapplyPendingRestore(cx, rid, anchorID, scrollEnd)
}

func (c *chatScrollController) reapplyPendingRestore(cx *core.Scope, rid id.RoomID, anchorID id.EventID, scrollEnd bool) {
	postCx := c.rootScope(cx)
	if postCx == nil {
		return
	}
	if anchorID != "" {
		idx := -1
		c.app.store.WithRLock(func(st *state.Store) {
			idx = st.MessageIndexLocked(rid, anchorID)
		})
		if idx >= 0 {
			postCx.Post(func() {
				c.mu.Lock()
				ok := c.roomID == rid && c.pendingAnchorID == anchorID && !c.userInteracted && !c.isUserActiveLocked()
				c.mu.Unlock()
				if ok {
					c.ref.ScrollToIndexAt(idx, 1.0, 0, false)
				}
			})
		}
		return
	}
	if scrollEnd {
		postCx.Post(func() {
			c.mu.Lock()
			ok := c.roomID == rid && c.pendingScrollEnd && c.mode == modeFollowBottom && !c.userInteracted && !c.isUserActiveLocked()
			c.mu.Unlock()
			if ok {
				c.ref.ScrollToEnd(false)
			}
		})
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
	timer := time.NewTimer(600 * time.Millisecond)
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
	c.userScrolling = true
	c.userInteracted = true
	c.restored = true
	c.jumpSeq++
	if c.roomID == "" && roomID != "" {
		c.roomID = roomID
	}
	c.mu.Unlock()
}

// OnScrollEnd clears the drag/momentum flags, snapshots the current viewport
// anchor, and flushes pending read/anchor writes to SQLite.
func (c *chatScrollController) OnScrollEnd() {
	c.mu.Lock()
	c.userScrolling = false
	c.endMomentumLocked()
	rid := c.roomID
	c.mu.Unlock()
	if rid != "" {
		c.snapshotRoomAnchor(rid, false)
	}
	c.FlushAsync()
}

// OnViewableItemsChange advances the monotonic read watermark and records the
// scrolled-up viewport anchor without ever fighting the user's scroll mode.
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
	c.lastMaxVisibleIdx = maxIdx
	guarded := c.restoreGuardRoom == rid || c.mode == modeRestoring
	mode := c.mode
	c.mu.Unlock()

	if guarded || !c.isChatFocused(cx, rid) {
		return
	}

	atBottom := mode == modeFollowBottom && maxIdx >= len(msgs)-1
	c.markRoomReadUpTo(rid, msgs[maxIdx], atBottom)

	if mode == modeScrolledUp && maxIdx < len(msgs)-1 {
		if m := msgs[maxIdx]; m != nil && !m.IsPending && m.EventID != "" {
			var pos state.ReadPosition
			var changed bool
			c.app.store.WithLock(func(st *state.Store) {
				if st.SetScrollAnchorLocked(rid, m.EventID) {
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
	c.restored = true
	c.mu.Unlock()

	if animated {
		c.animateToBottom(cx)
	} else {
		c.mu.Lock()
		c.cancelAnimLocked()
		c.mode = modeFollowBottom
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
		c.mode = modeFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(false)
		return
	}

	if !metricsValid {
		c.mu.Lock()
		c.mode = modeFollowBottom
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
		c.mode = modeFollowBottom
		c.mu.Unlock()
		c.ref.ScrollToEnd(true)
		return
	}

	c.mu.Lock()
	cancel := make(chan struct{})
	c.animCancel = cancel
	c.mode = modeAnimating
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
				if c.mode == modeAnimating {
					c.mode = modeFollowBottom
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
						ok := c.animGen == gen && (c.mode == modeAnimating || c.mode == modeFollowBottom)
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
					ok := c.mode == modeAnimating && c.animGen == gen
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
	c.restored = true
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
			c.mode = modeFollowBottom
		} else {
			c.mode = modeScrolledUp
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
			anchorCleared = st.SetScrollAnchorLocked(roomID, "")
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
		c.mu.Unlock()
		go c.writeBatch(batch)
		return
	}
	if c.saveTimer != nil {
		c.saveTimer.Stop()
	}
	c.saveTimer = time.AfterFunc(400*time.Millisecond, func() {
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
	c.mu.Unlock()
	go c.writeBatch(batch)
}

// FlushSync snapshots the active room's viewport anchor and synchronously
// persists all pending read positions to SQLite (used on app shutdown).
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
