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
	autoFollowMaxUnread     = 8
	atBottomThreshold       = core.Points(8)
	awayFromBottomThreshold = core.Points(24)
	scrollSaveDebounce      = 400 * time.Millisecond
	minHydrationMsgCount    = 5
)

// chatScrollController coordinates chat timeline restoration, focus-aware
// auto-follow, read-position persistence, and user-priority cancellation on
// top of chatVirtualList.
type chatScrollController struct {
	app   *App
	ref   core.Ref
	vlist *chatVirtualList
	prof  *uiprof.Recorder

	awayFromBottomSig *core.Signal[bool]

	mu               sync.Mutex
	roomID           id.RoomID
	roomGen          uint64
	restored         bool // true once initial room restore has run (or user took over)
	followBottom     bool // true iff resting at bottom and allowed to auto-follow live messages
	userDragging     bool
	lastUserScrollAt time.Time
	momentumDone     chan struct{} // non-nil while touchpad momentum glide is active (nsgo v0.5.0 scrollBy doesn't rebase v.glide)
	lastSeenTailID   id.EventID
	viewportReady    bool
	pendingSnap      *timelineSnapshot
	anchorLoadingGen uint64
	jumpSeq          uint64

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

func (c *chatScrollController) BindSignals(cx *core.Scope) {
	c.awayFromBottomSig = core.NewSignal(cx, false)
	c.vlist.BindSignals(cx)
}

func (c *chatScrollController) IsAwayFromBottom() bool {
	if c.awayFromBottomSig == nil {
		return false
	}
	return c.awayFromBottomSig.Get()
}

func (c *chatScrollController) setAwayFromBottom(away bool) {
	if c.awayFromBottomSig != nil {
		c.awayFromBottomSig.Set(away)
	}
}

func (c *chatScrollController) syncAwayFromBottom() {
	c.mu.Lock()
	restored, follow := c.restored, c.followBottom
	c.mu.Unlock()
	if !restored || follow {
		c.setAwayFromBottom(false)
		return
	}
	scrollY, contentH, viewportH := c.vlist.Metrics()
	maxY := max(core.Points(0), contentH-viewportH)
	dist := max(core.Points(0), maxY-scrollY)
	c.setAwayFromBottom(maxY > awayFromBottomThreshold && dist > awayFromBottomThreshold)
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

func (c *chatScrollController) endMomentumLocked() {
	if c.momentumDone != nil {
		close(c.momentumDone)
		c.momentumDone = nil
	}
}

func (c *chatScrollController) resetForRoomLocked(nextRoomID id.RoomID) {
	c.endMomentumLocked()
	c.roomGen++
	c.roomID = nextRoomID
	c.restored, c.followBottom, c.userDragging = false, false, false
	c.lastSeenTailID, c.pendingSnap, c.anchorLoadingGen = "", nil, 0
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
	c.setAwayFromBottom(false)
	c.vlist.ResetForRoom(nextRoomID)
}

func (c *chatScrollController) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	c.mu.Lock()
	if c.roomID != roomID || !c.restored {
		c.mu.Unlock()
		return
	}
	atBottom := c.followBottom
	c.mu.Unlock()

	var anchorID id.EventID
	var anchorOff float32
	if !atBottom {
		_, evID, off, ok := c.vlist.TopPosition()
		if !ok || evID == "" {
			return
		}
		anchorID, anchorOff = evID, float32(off)
	}

	var pos state.ReadPosition
	var changed bool
	c.app.store.WithLock(func(st *state.Store) {
		if st.SetScrollAnchorLocked(roomID, anchorID, anchorOff) {
			pos, changed = st.ReadPositions[roomID], true
		}
	})
	if !changed {
		return
	}
	c.prof.Record(uiprof.ActorUI, "anchor.snapshot", string(roomID), map[string]any{
		"anchor_id": string(anchorID), "anchor_offset": anchorOff, "at_bottom": atBottom, "queue_only": queueOnly,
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
		if postCx := c.rootScope(cx); postCx != nil {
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
	allowAnchorScroll := !c.userDragging && c.momentumDone == nil && time.Since(c.lastUserScrollAt) > 150*time.Millisecond
	c.mu.Unlock()
	c.vlist.OnRowMeasured(key, originY, h, keepBottom, allowAnchorScroll)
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
	gen, restored, follow, dragging := c.roomGen, c.restored, c.followBottom, c.userDragging
	prevTailID, vpReady := c.lastSeenTailID, c.viewportReady
	if !restored && !vpReady {
		cp := snap
		c.pendingSnap = &cp
	}
	keepBottom := restored && follow && !dragging && (prevTailID == "" || tailID == prevTailID)
	c.mu.Unlock()

	c.prof.Record(uiprof.ActorUI, "scroll.timeline_changed", string(rid), map[string]any{
		"msg_count": len(snap.msgs), "restored": restored, "follow_bottom": follow,
		"viewport_ready": vpReady, "keep_bottom": keepBottom, "tail_id": string(tailID),
	})
	c.vlist.SetMessages(rid, snap.msgs, keepBottom)

	// Phase 1: One-shot room restore.
	if !restored {
		if !vpReady {
			return
		}
		var pos state.ReadPosition
		var hasPos bool
		var unread int
		c.app.store.WithRLock(func(st *state.Store) {
			pos, hasPos = st.ReadPositions[rid]
			unread, _ = st.UnreadCountAfterReadLocked(rid)
		})
		// Resolve anchorIdx and lastReadIdx against snap.msgs (the exact slice
		// currently loaded in vlist) so a concurrent background store update
		// can never cause ScrollToIndexAt to index into the wrong message.
		anchorIdx, lastReadIdx := -1, -1
		for i, m := range snap.msgs {
			if m == nil {
				continue
			}
			if pos.ScrollAnchorID != "" && m.EventID == pos.ScrollAnchorID {
				anchorIdx = i
			}
			if pos.EventID != "" && m.EventID == pos.EventID {
				lastReadIdx = i
			}
		}

		if pos.ScrollAnchorID != "" && anchorIdx < 0 && c.app.matrix != nil {
			c.loadAnchorContextAsync(cx, gen, rid, pos.ScrollAnchorID)
			return
		}
		if hasPos && len(snap.msgs) < minHydrationMsgCount &&
			((pos.ScrollAnchorID != "" && anchorIdx < 0) || (pos.EventID != "" && lastReadIdx < 0)) {
			c.prof.Record(uiprof.ActorUI, "scroll.restore_deferred", string(rid), map[string]any{
				"reason": "hydration_stub", "msg_count": len(snap.msgs),
				"anchor_id": string(pos.ScrollAnchorID), "read_id": string(pos.EventID),
			})
			return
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
	follow, dragging = c.followBottom, c.userDragging
	c.mu.Unlock()

	if follow && !dragging && c.isChatFocused(cx, rid) {
		c.applyUnreadAutoFollow(cx, gen, rid)
	}
}

func (c *chatScrollController) loadAnchorContextAsync(cx *core.Scope, gen uint64, rid id.RoomID, anchorTarget id.EventID) {
	c.mu.Lock()
	already := c.anchorLoadingGen == gen
	if !already && c.roomGen == gen && !c.restored {
		c.anchorLoadingGen = gen
	}
	c.mu.Unlock()
	if already {
		return
	}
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
			var pos state.ReadPosition
			var hasPos bool
			var unread, lastRead, anchorIdx int
			var latest *state.Message
			var curMsgs []*state.Message
			c.app.store.WithRLock(func(st *state.Store) {
				pos, hasPos = st.ReadPositions[rid]
				unread, lastRead = st.UnreadCountAfterReadLocked(rid)
				anchorIdx = st.MessageIndexLocked(rid, pos.ScrollAnchorID)
				if tl := st.Timelines[rid]; len(tl) > 0 {
					curMsgs = append([]*state.Message(nil), tl...)
					latest = tl[len(tl)-1]
				}
			})
			if len(curMsgs) > 0 {
				c.vlist.SetMessages(rid, curMsgs, false)
			}
			if !found || anchorIdx < 0 {
				pos.ScrollAnchorID, pos.ScrollAnchorOffset, anchorIdx = "", 0, -1
			}
			c.applyOneShotRestore(postCx, gen, rid, pos, hasPos, anchorIdx, unread, lastRead, latest)
		})
	}()
}

func (c *chatScrollController) applyUnreadAutoFollow(cx *core.Scope, gen uint64, rid id.RoomID) {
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
	cx *core.Scope, gen uint64, rid id.RoomID,
	pos state.ReadPosition, hasPos bool, anchorIdx, unread, lastReadIdx int, latest *state.Message,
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

	logRestore := func(branch string, extra map[string]any) {
		extra["branch"], extra["unread"] = branch, unread
		c.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), extra)
	}

	switch {
	case pos.ScrollAnchorID != "" && anchorIdx >= 0:
		c.followBottom = false
		c.mu.Unlock()
		logRestore("saved_anchor", map[string]any{"anchor_idx": anchorIdx, "anchor_id": string(pos.ScrollAnchorID), "anchor_offset": pos.ScrollAnchorOffset})
		c.vlist.ScrollToIndexAt(anchorIdx, 0, -core.Points(pos.ScrollAnchorOffset), false)
	case unread >= autoFollowMaxUnread && lastReadIdx >= 0:
		c.followBottom = false
		c.mu.Unlock()
		logRestore("unread_marker", map[string]any{"last_read_idx": lastReadIdx})
		c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
	case unread > 0 && unread < autoFollowMaxUnread && c.isChatFocused(cx, rid):
		c.followBottom = true
		c.mu.Unlock()
		logRestore("unread_auto_follow", map[string]any{})
		c.ScrollToBottomAndMarkRead(cx, rid, true)
	case unread > 0 && unread < autoFollowMaxUnread && lastReadIdx >= 0:
		c.followBottom = false
		c.mu.Unlock()
		logRestore("unread_unfocused", map[string]any{"last_read_idx": lastReadIdx})
		c.vlist.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
	default:
		c.followBottom = true
		c.mu.Unlock()
		logRestore("bottom", map[string]any{"has_pos": hasPos})
		c.vlist.ScrollToEnd(false)
		if !hasPos && latest != nil && c.isChatFocused(cx, rid) {
			c.markRoomReadUpTo(rid, latest, true)
		}
	}
	c.syncAwayFromBottom()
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
	if ok {
		c.applyUnreadAutoFollow(cx, gen, rid)
	}
}

// OnScroll processes native core.Scroll events. Programmatic echoes are ignored
// for user-intent transitions; user scrolling immediately cancels pins and
// updates followBottom + read watermark + debounced top-anchor persistence.
func (c *chatScrollController) OnScroll(cx *core.Scope, roomID id.RoomID, msgs []*state.Message, ev core.ScrollEvent) {
	if ev.Stale {
		scrollY, _, _ := c.vlist.Metrics()
		if diff := ev.Offset.Y - scrollY; diff < -1 || diff > 1 {
			c.prof.Record(uiprof.ActorPlatform, "platform.scroll_stale", string(roomID), map[string]any{
				"offset_y":   float32(ev.Offset.Y),
				"content_h":  float32(ev.ContentSize.Height),
				"viewport_h": float32(ev.Size.Height),
			})
			if !c.vlist.HasPin() {
				c.vlist.OnPlatformScroll(ev)
			}
		}
		return
	}
	isEcho, _, lastVis, visOK := c.vlist.OnPlatformScroll(ev)
	if isEcho {
		return
	}

	distFromBottom := max(core.Points(0), ev.ContentSize.Height-ev.Size.Height-ev.Offset.Y)
	atBottom := distFromBottom <= atBottomThreshold

	var reachedBottom bool
	c.mu.Lock()
	c.lastUserScrollAt = time.Now()
	if !atBottom {
		c.vlist.ClearPin()
		c.restored, c.followBottom = true, false
		c.jumpSeq++
	} else if c.restored {
		reachedBottom = !c.followBottom
		c.followBottom = true
	}
	restored, follow := c.restored, c.followBottom
	c.mu.Unlock()

	if !restored {
		return
	}
	c.syncAwayFromBottom()

	if !follow && roomID != "" {
		if _, evID, off, ok := c.vlist.TopPosition(); ok && evID != "" {
			var pos state.ReadPosition
			var changed bool
			c.app.store.WithLock(func(st *state.Store) {
				if st.SetScrollAnchorLocked(roomID, evID, float32(off)) {
					pos, changed = st.ReadPositions[roomID], true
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

// OnMomentumStart / OnMomentumEnd / WaitForMomentumEnd defer PaginateOlder
// commits until touchpad momentum finishes because nsgo v0.5.0's Linux scrollBy
// does not rebase v.glide, which otherwise snaps offset back on the next tick.
func (c *chatScrollController) OnMomentumStart() {
	c.mu.Lock()
	rid := c.roomID
	if c.momentumDone == nil {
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
	timer := time.NewTimer(1500 * time.Millisecond)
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
	c.endMomentumLocked()
	c.userDragging, c.restored, c.followBottom = true, true, false
	c.jumpSeq++
	if c.roomID == "" && roomID != "" {
		c.roomID = roomID
	}
	c.mu.Unlock()
}

func (c *chatScrollController) OnDragEnd(roomID id.RoomID, ev core.ScrollEvent) {
	c.prof.Record(uiprof.ActorUser, "user.drag_end", string(roomID), map[string]any{
		"offset_y":  float32(ev.Offset.Y),
		"content_h": float32(ev.ContentSize.Height),
		"stale":     ev.Stale,
	})
}

// OnScrollEnd clears dragging, snapshots the top-visible anchor, and flushes to SQLite.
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

// ScrollToBottomAndMarkRead smoothly scrolls to the bottom (respecting ReduceMotion)
// and marks the room read up to the latest message.
func (c *chatScrollController) ScrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	c.mu.Lock()
	c.restored, c.followBottom = true, true
	c.mu.Unlock()
	c.setAwayFromBottom(false)

	if postCx := c.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}
	c.vlist.ScrollToEnd(animated)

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
	c.restored = true
	c.jumpSeq++
	seq := c.jumpSeq
	c.mu.Unlock()

	scrollIfPresent := func() bool {
		idx, lastIdx := -1, -1
		c.app.store.WithRLock(func(st *state.Store) {
			idx = st.MessageIndexLocked(roomID, eventID)
			lastIdx = len(st.Timelines[roomID]) - 1
		})
		if idx < 0 {
			return false
		}
		c.mu.Lock()
		c.followBottom = idx >= lastIdx
		c.mu.Unlock()
		c.vlist.ScrollToIndexAt(idx, 0.4, 0, true)
		c.syncAwayFromBottom()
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
				r.UnreadMessages, r.UnreadNotifs, r.MarkedUnread = 0, 0, false
				clearedUnread = true
				st.RebuildSpacesLocked()
			}
		}
		pos = st.ReadPositions[roomID]
	})
	if (advanced || anchorCleared || clearedUnread) && c.app.rev != nil {
		c.app.rev.Update(func(n uint64) uint64 { return n + 1 })
	}
	if advanced || anchorCleared {
		c.queueSave(roomID, pos, atBottom)
	}
	if atBottom && (advanced || clearedUnread) && c.app.matrix != nil {
		c.app.matrix.MarkRead(context.Background(), roomID, msg.EventID)
	}
}

func (c *chatScrollController) drainBatchLocked() map[id.RoomID]state.ReadPosition {
	if c.saveTimer != nil {
		c.saveTimer.Stop()
		c.saveTimer = nil
	}
	batch := c.pendingSave
	c.pendingSave = nil
	return batch
}

func (c *chatScrollController) flushBatchAsync(batch map[id.RoomID]state.ReadPosition) {
	if len(batch) == 0 {
		return
	}
	c.saveWG.Add(1)
	go func() {
		defer c.saveWG.Done()
		c.writeBatch(batch)
	}()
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
		batch := c.drainBatchLocked()
		c.mu.Unlock()
		c.flushBatchAsync(batch)
		return
	}
	if c.saveTimer != nil {
		c.saveTimer.Stop()
	}
	c.saveTimer = time.AfterFunc(scrollSaveDebounce, c.FlushAsync)
	c.mu.Unlock()
}

func (c *chatScrollController) FlushAsync() {
	if c.app.matrix == nil {
		return
	}
	c.mu.Lock()
	batch := c.drainBatchLocked()
	c.mu.Unlock()
	c.flushBatchAsync(batch)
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
	batch := c.drainBatchLocked()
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
