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
	"crychic/internal/uiprof"
)

const (
	autoFollowMaxUnread  = 8
	atBottomThreshold    = core.Points(8)
	momentumWaitTimeout  = 1500 * time.Millisecond
	scrollAnimDuration   = 170 * time.Millisecond
	scrollAnimFrameStep  = 16 * time.Millisecond
	scrollSaveDebounce   = 400 * time.Millisecond
	minHydrationMsgCount = 5
)

// chatScrollController coordinates chat timeline restoration, focus-aware
// auto-follow, read-position persistence, and user-priority cancellation on
// top of chatVirtualList (Telegram-style virtualized core.Scroll).
type chatScrollController struct {
	app   *App
	ref   core.Ref
	vlist *chatVirtualList
	prof  *uiprof.Recorder

	mu sync.Mutex

	roomID           id.RoomID
	roomGen          uint64
	restored         bool // true once initial room restore has run (or user took over)
	followBottom     bool // true iff resting at bottom and allowed to auto-follow live messages
	userDragging     bool
	inMomentum       bool
	momentumDone     chan struct{}
	lastSeenTailID   id.EventID
	viewportReady    bool
	pendingSnap      *timelineSnapshot
	anchorLoadingGen uint64

	// Cached anchor for exit flush if vlist was reset or unmounted
	cachedAnchorID     id.EventID
	cachedAnchorOffset float32

	// Active snappyCurve animation & async jump cancellation
	animGen    uint64
	animCancel chan struct{}
	jumpSeq    uint64

	// Debounced SQLite persistence
	pendingSave map[id.RoomID]state.ReadPosition
	saveTimer   *time.Timer
	saveWG      sync.WaitGroup
}

func newChatScrollController(app *App) *chatScrollController {
	c := &chatScrollController{app: app}
	c.vlist = newChatVirtualList(&c.ref)
	return c
}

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
	c.endMomentumLocked()
	c.roomGen++
	c.roomID = nextRoomID
	c.restored = false
	c.followBottom = false
	c.userDragging = false
	c.lastSeenTailID = ""
	c.pendingSnap = nil
	c.anchorLoadingGen = 0
	c.cachedAnchorID = ""
	c.cachedAnchorOffset = 0
	c.jumpSeq++
}

// SnapshotAndLeaveRoom saves the leaving room's top-visible anchor and resets
// the controller for nextRoomID.
func (c *chatScrollController) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" {
		c.snapshotRoomAnchor(prevRoomID, false)
		c.FlushAsync()
	}
	c.mu.Lock()
	c.resetForRoomLocked(nextRoomID)
	c.mu.Unlock()
	c.vlist.ResetForRoom(nextRoomID)
}

func (c *chatScrollController) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	c.mu.Lock()
	if c.roomID != roomID || !c.restored {
		c.mu.Unlock()
		return
	}
	atBottom := c.followBottom
	cachedID := c.cachedAnchorID
	cachedOff := c.cachedAnchorOffset
	c.mu.Unlock()

	var anchorID id.EventID
	var anchorOff float32
	if !atBottom {
		if _, evID, off, ok := c.vlist.TopPosition(); ok && evID != "" {
			anchorID = evID
			anchorOff = float32(off)
			c.mu.Lock()
			if c.roomID == roomID && !c.followBottom {
				c.cachedAnchorID = anchorID
				c.cachedAnchorOffset = anchorOff
			}
			c.mu.Unlock()
		} else if cachedID != "" {
			anchorID = cachedID
			anchorOff = cachedOff
		} else {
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
	c.prof.Record(uiprof.ActorUI, "anchor.snapshot", string(roomID), map[string]any{
		"anchor_id":     string(anchorID),
		"anchor_offset": anchorOff,
		"at_bottom":     atBottom,
		"queue_only":    queueOnly,
	})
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

// OnLayout records viewport dimensions and kicks off any deferred restore.
func (c *chatScrollController) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	c.mu.Lock()
	wasReady := c.viewportReady
	c.viewportReady = true
	snap := c.pendingSnap
	c.pendingSnap = nil
	needRestore := !c.restored
	keepBottom := c.restored && c.followBottom && !c.userDragging
	c.mu.Unlock()

	c.vlist.OnViewportLayout(b.Size.Width, b.Size.Height, keepBottom)

	if !wasReady && needRestore && snap != nil {
		postCx := c.rootScope(cx)
		if postCx != nil {
			s := *snap
			postCx.Post(func() {
				c.mu.Lock()
				stillNeed := !c.restored
				c.mu.Unlock()
				if stillNeed {
					c.OnTimelineChanged(postCx, s)
				}
			})
		}
	}
}

// OnRowMeasured records a row's laid-out originY and height in chatVirtualList.
func (c *chatScrollController) OnRowMeasured(key string, originY, h core.Points) {
	c.mu.Lock()
	keepBottom := c.restored && c.followBottom && !c.userDragging
	c.mu.Unlock()
	c.vlist.OnRowMeasured(key, originY, h, keepBottom)
}

// OnTimelineChanged updates the virtualized timeline and runs either the
// one-shot initial room restore or live incoming message auto-follow.
func (c *chatScrollController) OnTimelineChanged(cx *core.Scope, snap timelineSnapshot) {
	if snap.roomID == "" {
		c.vlist.ResetForRoom("")
		return
	}
	if len(snap.msgs) == 0 {
		c.vlist.SetMessages(snap.roomID, nil, false)
		return
	}

	rid := snap.roomID
	tailID := snap.msgs[len(snap.msgs)-1].EventID

	c.mu.Lock()
	if c.roomID != rid {
		c.resetForRoomLocked(rid)
	}
	gen := c.roomGen
	restored := c.restored
	follow := c.followBottom
	dragging := c.userDragging
	prevTailID := c.lastSeenTailID
	vpReady := c.viewportReady
	if !restored && !vpReady {
		cp := snap
		c.pendingSnap = &cp
	}
	keepBottom := restored && follow && !dragging && (prevTailID == "" || tailID == prevTailID)
	c.mu.Unlock()

	c.prof.Record(uiprof.ActorUI, "scroll.timeline_changed", string(rid), map[string]any{
		"msg_count":      len(snap.msgs),
		"restored":       restored,
		"follow_bottom":  follow,
		"viewport_ready": vpReady,
		"keep_bottom":    keepBottom,
		"tail_id":        string(tailID),
	})

	c.vlist.SetMessages(rid, snap.msgs, keepBottom)

	// Phase 1: One-shot room restore.
	if !restored {
		if !vpReady {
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

		// Saved scrolled-up anchor not yet loaded -> hydrate via LoadMessageContext.
		if pos.ScrollAnchorID != "" && anchorIdx < 0 && c.app.matrix != nil {
			c.mu.Lock()
			already := c.anchorLoadingGen == gen
			if !already && c.roomGen == gen && !c.restored {
				c.anchorLoadingGen = gen
			}
			c.mu.Unlock()
			if !already {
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
						stillWaiting := c.roomGen == gen && !c.restored && !c.userDragging
						c.mu.Unlock()
						if !stillWaiting {
							return
						}
						var latestPos state.ReadPosition
						var latestHas bool
						var curUnread, curLastRead, curAnchorIdx int
						var latest *state.Message
						var curMsgs []*state.Message
						c.app.store.WithRLock(func(st *state.Store) {
							latestPos, latestHas = st.ReadPositions[rid]
							curUnread, curLastRead = st.UnreadCountAfterReadLocked(rid)
							curAnchorIdx = st.MessageIndexLocked(rid, latestPos.ScrollAnchorID)
							if tl := st.Timelines[rid]; len(tl) > 0 {
								curMsgs = append([]*state.Message(nil), tl...)
								latest = tl[len(tl)-1]
							}
						})
						if len(curMsgs) > 0 {
							c.vlist.SetMessages(rid, curMsgs, false)
						}
						if !found || curAnchorIdx < 0 {
							latestPos.ScrollAnchorID = ""
							latestPos.ScrollAnchorOffset = 0
							curAnchorIdx = -1
						}
						c.applyOneShotRestore(postCx, gen, rid, latestPos, latestHas, curAnchorIdx, curUnread, curLastRead, latest)
					})
				}()
			}
			return
		}

		// Tiny initial-sync stub (< 5 msgs) missing saved anchor/read -> wait for EnsureRoomLoaded.
		if hasPos && len(snap.msgs) < minHydrationMsgCount {
			if (pos.ScrollAnchorID != "" && anchorIdx < 0) || (pos.EventID != "" && lastReadIdx < 0) {
				c.prof.Record(uiprof.ActorUI, "scroll.restore_deferred", string(rid), map[string]any{
					"reason":    "hydration_stub",
					"msg_count": len(snap.msgs),
					"anchor_id": string(pos.ScrollAnchorID),
					"read_id":   string(pos.EventID),
				})
				return
			}
		}

		c.applyOneShotRestore(cx, gen, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, snap.msgs[len(snap.msgs)-1])
		return
	}

	// Phase 2: Live new message(s) at tail.
	if tailID == "" || tailID == prevTailID {
		return
	}
	c.mu.Lock()
	if c.roomGen != gen {
		c.mu.Unlock()
		return
	}
	c.lastSeenTailID = tailID
	follow = c.followBottom
	dragging = c.userDragging
	c.mu.Unlock()

	if !follow || dragging || !c.isChatFocused(cx, rid) {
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
		c.ScrollToBottomAndMarkRead(cx, rid, true)
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomGen == gen {
			c.followBottom = false
		}
		c.mu.Unlock()
		c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
	}
}

func (c *chatScrollController) applyOneShotRestore(
	cx *core.Scope,
	gen uint64,
	rid id.RoomID,
	pos state.ReadPosition,
	hasPos bool,
	anchorIdx, unread, lastReadIdx int,
	latest *state.Message,
) {
	c.mu.Lock()
	if c.roomGen != gen || c.restored || c.userDragging {
		c.mu.Unlock()
		return
	}
	c.restored = true
	if latest != nil {
		c.lastSeenTailID = latest.EventID
	}

	switch {
	case pos.ScrollAnchorID != "" && anchorIdx >= 0:
		c.followBottom = false
		c.cachedAnchorID = pos.ScrollAnchorID
		c.cachedAnchorOffset = pos.ScrollAnchorOffset
		c.mu.Unlock()
		c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
			"branch":        "saved_anchor",
			"anchor_idx":    anchorIdx,
			"anchor_id":     string(pos.ScrollAnchorID),
			"anchor_offset": pos.ScrollAnchorOffset,
			"unread":        unread,
		})
		c.vlist.ScrollToIndexAt(anchorIdx, 0, -core.Points(pos.ScrollAnchorOffset), false)
	case unread >= autoFollowMaxUnread && lastReadIdx >= 0:
		c.followBottom = false
		c.mu.Unlock()
		c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
			"branch":        "unread_marker",
			"last_read_idx": lastReadIdx,
			"unread":        unread,
		})
		c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
	case unread > 0 && unread < autoFollowMaxUnread:
		if c.isChatFocused(cx, rid) {
			c.followBottom = true
			c.mu.Unlock()
			c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
				"branch": "unread_auto_follow",
				"unread": unread,
			})
			c.ScrollToBottomAndMarkRead(cx, rid, true)
		} else if lastReadIdx >= 0 {
			c.followBottom = false
			c.mu.Unlock()
			c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
				"branch":        "unread_unfocused",
				"last_read_idx": lastReadIdx,
				"unread":        unread,
			})
			c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		} else {
			c.followBottom = true
			c.mu.Unlock()
			c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
				"branch": "unread_bottom_fallback",
				"unread": unread,
			})
			c.vlist.ScrollToEnd(false)
		}
	default:
		c.followBottom = true
		c.mu.Unlock()
		c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), map[string]any{
			"branch":  "bottom",
			"has_pos": hasPos,
			"unread":  unread,
		})
		c.vlist.ScrollToEnd(false)
		if !hasPos && latest != nil && c.isChatFocused(cx, rid) {
			c.markRoomReadUpTo(rid, latest, true)
		}
	}
}

// OnFocusRegained applies the < 8 auto-follow vs >= 8 boundary rule when
// Crychic regains window focus while resting at the bottom.
func (c *chatScrollController) OnFocusRegained(cx *core.Scope, rid id.RoomID) {
	if rid == "" {
		return
	}
	c.mu.Lock()
	gen := c.roomGen
	ok := c.roomID == rid && c.restored && c.followBottom && !c.userDragging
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
		c.ScrollToBottomAndMarkRead(cx, rid, true)
	} else if lastReadIdx >= 0 {
		c.mu.Lock()
		if c.roomGen == gen {
			c.followBottom = false
		}
		c.mu.Unlock()
		c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
	}
}

// OnScroll processes native core.Scroll events. Programmatic echoes are ignored
// for user-intent transitions; user scrolling immediately cancels pins/animations
// and updates followBottom + read watermark + debounced top-anchor persistence.
func (c *chatScrollController) OnScroll(cx *core.Scope, roomID id.RoomID, msgs []*state.Message, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	isEcho, _, lastVis, visOK := c.vlist.OnPlatformScroll(ev)
	if isEcho {
		return
	}

	distFromBottom := ev.ContentSize.Height - ev.Size.Height - ev.Offset.Y
	if distFromBottom < 0 {
		distFromBottom = 0
	}
	atBottom := distFromBottom <= atBottomThreshold

	var reachedBottom bool
	c.mu.Lock()
	if !atBottom {
		c.cancelAnimLocked()
		c.vlist.ClearPin()
		c.restored = true
		c.followBottom = false
		c.jumpSeq++
	} else if c.restored && c.animCancel == nil {
		if !c.followBottom {
			reachedBottom = true
		}
		c.followBottom = true
		c.cachedAnchorID = ""
		c.cachedAnchorOffset = 0
	}
	restored := c.restored
	follow := c.followBottom
	c.mu.Unlock()

	if !restored {
		return
	}

	if !follow && roomID != "" {
		if _, evID, off, ok := c.vlist.TopPosition(); ok && evID != "" {
			c.mu.Lock()
			if c.roomID == roomID && !c.followBottom {
				c.cachedAnchorID = evID
				c.cachedAnchorOffset = float32(off)
			}
			c.mu.Unlock()
			var pos state.ReadPosition
			var changed bool
			c.app.store.WithLock(func(st *state.Store) {
				if st.SetScrollAnchorLocked(roomID, evID, float32(off)) {
					pos = st.ReadPositions[roomID]
					changed = true
				}
			})
			if changed {
				c.queueSave(roomID, pos, false)
			}
		}
	}

	if visOK && lastVis >= 0 && lastVis < len(msgs) && c.isChatFocused(cx, roomID) {
		c.markRoomReadUpTo(roomID, msgs[lastVis], follow && lastVis >= len(msgs)-1)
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

func (c *chatScrollController) OnMomentumStart() {
	c.mu.Lock()
	rid := c.roomID
	if !c.inMomentum {
		c.inMomentum = true
		c.momentumDone = make(chan struct{})
	}
	c.mu.Unlock()
	c.prof.Record(uiprof.ActorUser, "user.momentum_start", string(rid), nil)
}

func (c *chatScrollController) OnMomentumEnd() {
	c.mu.Lock()
	rid := c.roomID
	c.endMomentumLocked()
	c.mu.Unlock()
	c.prof.Record(uiprof.ActorUser, "user.momentum_end", string(rid), nil)
}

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

// OnDragStart immediately yields any automatic transition to the user.
func (c *chatScrollController) OnDragStart(roomID id.RoomID) {
	c.prof.Record(uiprof.ActorUser, "user.drag_start", string(roomID), nil)
	c.vlist.ClearPin()
	c.mu.Lock()
	c.cancelAnimLocked()
	c.endMomentumLocked()
	c.userDragging = true
	c.restored = true
	c.followBottom = false
	c.jumpSeq++
	if c.roomID == "" && roomID != "" {
		c.roomID = roomID
	}
	c.mu.Unlock()
}

// OnScrollEnd clears drag/momentum flags, snapshots the top-visible anchor, and
// flushes pending writes to SQLite.
func (c *chatScrollController) OnScrollEnd() {
	c.mu.Lock()
	c.userDragging = false
	c.endMomentumLocked()
	rid := c.roomID
	c.mu.Unlock()
	c.prof.Record(uiprof.ActorUser, "user.scroll_end", string(rid), nil)
	if rid != "" {
		c.snapshotRoomAnchor(rid, false)
	}
	c.FlushAsync()
}

// ScrollToBottomAndMarkRead smoothly scrolls to the bottom (snappyCurve) and
// marks the room read up to the latest message.
func (c *chatScrollController) ScrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	c.mu.Lock()
	c.restored = true
	c.cachedAnchorID = ""
	c.cachedAnchorOffset = 0
	c.mu.Unlock()

	if animated {
		c.animateToBottom(cx)
	} else {
		c.mu.Lock()
		c.cancelAnimLocked()
		c.followBottom = true
		c.mu.Unlock()
		c.vlist.ScrollToEnd(false)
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
	c.mu.Unlock()

	startY, contentH, viewportH := c.vlist.Metrics()
	if postCx == nil || postCx.Env().ReduceMotion() {
		c.mu.Lock()
		c.followBottom = true
		c.mu.Unlock()
		c.vlist.ScrollToEnd(false)
		return
	}

	targetY := contentH - viewportH
	if viewportH <= 0 || targetY <= 0 || targetY-startY <= 1 {
		c.mu.Lock()
		c.followBottom = true
		c.mu.Unlock()
		c.vlist.ScrollToEnd(true)
		return
	}

	c.vlist.ClearPin()
	c.mu.Lock()
	cancel := make(chan struct{})
	c.animCancel = cancel
	c.animGen++
	gen := c.animGen
	c.mu.Unlock()

	startTime := time.Now()
	go func() {
		ticker := time.NewTicker(scrollAnimFrameStep)
		defer ticker.Stop()
		defer func() {
			c.mu.Lock()
			if c.animCancel == cancel {
				c.animCancel = nil
				c.followBottom = true
			}
			c.mu.Unlock()
		}()
		for {
			select {
			case <-cancel:
				return
			case now := <-ticker.C:
				t := float64(now.Sub(startTime)) / float64(scrollAnimDuration)
				if t >= 1 {
					postCx.Post(func() {
						c.mu.Lock()
						ok := c.animGen == gen
						c.mu.Unlock()
						if ok {
							c.vlist.ScrollToEnd(false)
						}
					})
					return
				}
				y := startY + (targetY-startY)*core.Points(evalCubicBezier(snappyCurve, t))
				postCx.Post(func() {
					c.mu.Lock()
					ok := c.animGen == gen && c.animCancel == cancel
					c.mu.Unlock()
					if ok {
						c.vlist.ScrollToY(y, false)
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
		c.followBottom = idx >= lastIdx
		if c.followBottom {
			c.cachedAnchorID = ""
			c.cachedAnchorOffset = 0
		}
		c.mu.Unlock()
		c.vlist.ScrollToIndexAt(idx, 0.4, 0, true)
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

// FlushSync snapshots the active room's top-visible anchor and synchronously
// persists all pending read positions to SQLite before shutdown.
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

func (a *App) FlushReadPositions() {
	a.chatScroll.FlushSync()
}
