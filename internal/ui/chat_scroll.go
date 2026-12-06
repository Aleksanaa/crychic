// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	autoFollowMaxUnread = 8
	atBottomThreshold   = core.Points(48)
	scrollAnimDuration  = 170 * time.Millisecond
	scrollAnimFrameStep = 16 * time.Millisecond
)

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
	if eventID == "" {
		return
	}
	if roomID == "" && a.selectedRoom != nil {
		roomID = a.selectedRoom.Get()
	}
	if roomID == "" {
		return
	}
	if a.selectedRoom != nil && a.selectedRoom.Get() != roomID {
		a.selectRoom(roomID)
	}
	if a.isCompact() && a.mobilePane != nil {
		a.mobilePane.Set("chat")
	}

	// Mark user intent in this room so pending read-position restoration never
	// overrides the user's explicit jump target.
	seq := a.markUserActedInRoom(roomID)

	scrollIfPresent := func() bool {
		idx := -1
		var lastIdx int
		a.store.WithRLock(func(st *state.Store) {
			idx = st.MessageIndexLocked(roomID, eventID)
			lastIdx = len(st.Timelines[roomID]) - 1
		})
		if idx < 0 {
			return false
		}
		a.clearRestoringRoom()
		a.cancelScrollAnimation()
		a.setChatAtBottom(idx >= lastIdx)
		a.chatListRef.ScrollToIndexAt(idx, 0.4, 0, true)
		a.highlightMessage(eventID)
		return true
	}

	if scrollIfPresent() {
		return
	}
	if a.matrix == nil {
		a.showToast("Original message not loaded")
		return
	}

	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	go func() {
		found := a.matrix.LoadMessageContext(context.Background(), roomID, eventID)
		if cx == nil {
			return
		}
		cx.Post(func() {
			// If the user scrolled, switched rooms, or initiated another jump
			// while history was loading, do not yank their viewport.
			if !a.isJumpCurrent(seq) || a.selectedRoom == nil || a.selectedRoom.Get() != roomID {
				return
			}
			if found && scrollIfPresent() {
				return
			}
			a.showToast("Original message not found in history")
		})
	}()
}

func (a *App) beginRestoringRoom(roomID id.RoomID) {
	a.readPosMu.Lock()
	a.restoringRoom = roomID
	if a.restoreTimer != nil {
		a.restoreTimer.Stop()
	}
	a.restoreTimer = time.AfterFunc(350*time.Millisecond, func() {
		a.readPosMu.Lock()
		if a.restoringRoom == roomID {
			a.restoringRoom = ""
		}
		a.readPosMu.Unlock()
	})
	a.readPosMu.Unlock()
}

func (a *App) isRestoringRoom(roomID id.RoomID) bool {
	a.readPosMu.Lock()
	defer a.readPosMu.Unlock()
	return a.restoringRoom != "" && a.restoringRoom == roomID
}

func (a *App) clearRestoringRoom() {
	a.readPosMu.Lock()
	a.restoringRoom = ""
	if a.restoreTimer != nil {
		a.restoreTimer.Stop()
		a.restoreTimer = nil
	}
	a.readPosMu.Unlock()
}

func (a *App) persistReadPosition(roomID id.RoomID, pos state.ReadPosition, immediate bool) {
	if a.matrix == nil || roomID == "" || pos.EventID == "" {
		return
	}
	a.readPosMu.Lock()
	if a.pendingReadPos == nil {
		a.pendingReadPos = make(map[id.RoomID]state.ReadPosition)
	}
	a.pendingReadPos[roomID] = pos
	if immediate {
		if a.readSaveTimer != nil {
			a.readSaveTimer.Stop()
			a.readSaveTimer = nil
		}
		batch := a.pendingReadPos
		a.pendingReadPos = nil
		a.readPosMu.Unlock()
		go a.writeReadPositionsBatch(batch)
		return
	}
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
	}
	a.readSaveTimer = time.AfterFunc(400*time.Millisecond, func() {
		a.flushReadPositions()
	})
	a.readPosMu.Unlock()
}

func (a *App) flushReadPositions() {
	if a.matrix == nil {
		return
	}
	a.readPosMu.Lock()
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
		a.readSaveTimer = nil
	}
	if len(a.pendingReadPos) == 0 {
		a.readPosMu.Unlock()
		return
	}
	batch := a.pendingReadPos
	a.pendingReadPos = nil
	a.readPosMu.Unlock()

	go a.writeReadPositionsBatch(batch)
}

// FlushReadPositions synchronously persists any pending debounced room read positions.
func (a *App) FlushReadPositions() {
	if a.matrix == nil {
		return
	}
	a.readPosMu.Lock()
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
		a.readSaveTimer = nil
	}
	batch := a.pendingReadPos
	a.pendingReadPos = nil
	a.readPosMu.Unlock()
	a.writeReadPositionsBatch(batch)
}

func (a *App) writeReadPositionsBatch(batch map[id.RoomID]state.ReadPosition) {
	if a.matrix == nil || len(batch) == 0 {
		return
	}
	ctx := context.Background()
	for rid, pos := range batch {
		_ = a.matrix.SaveReadPosition(ctx, rid, pos.EventID, pos.Timestamp)
	}
}

func (a *App) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if roomID == "" || msg == nil || msg.EventID == "" {
		return
	}
	var advanced bool
	var clearedUnread bool
	a.store.WithLock(func(st *state.Store) {
		advanced = st.AdvanceReadPositionLocked(roomID, msg)
		if atBottom {
			if r, ok := st.Rooms[roomID]; ok && (r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.MarkedUnread) {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.MarkedUnread = false
				clearedUnread = true
				st.RebuildSpacesLocked()
			}
		}
	})
	if advanced || clearedUnread {
		if a.rev != nil {
			a.rev.Update(func(n uint64) uint64 { return n + 1 })
		}
	}
	if advanced {
		a.persistReadPosition(roomID, state.ReadPosition{
			EventID:   msg.EventID,
			Timestamp: msg.Timestamp,
		}, atBottom)
	}
	if atBottom && (advanced || clearedUnread) && a.matrix != nil {
		a.matrix.MarkRead(context.Background(), roomID, msg.EventID)
	}
}

func (a *App) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if roomID == "" || a.selectedRoom == nil || a.selectedRoom.Get() != roomID {
		return false
	}
	if a.isCompact() && a.mobilePane != nil && a.mobilePane.Get() != "chat" {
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

func (a *App) resetScrollState(atBottom bool) {
	a.scrollMu.Lock()
	if a.scrollAnimCancel != nil {
		close(a.scrollAnimCancel)
		a.scrollAnimCancel = nil
	}
	a.scrollAnimating = false
	a.scrollAnimLastY = 0
	a.scrollMetricsValid = false
	a.scrollOffsetY = 0
	a.scrollContentH = 0
	a.scrollViewportH = 0
	a.userScrolling = false
	a.userActedRoom = ""
	a.jumpSeq++
	a.chatAtBottom = atBottom
	a.scrollMu.Unlock()
}

func (a *App) markUserActedInRoom(roomID id.RoomID) uint64 {
	a.scrollMu.Lock()
	a.userActedRoom = roomID
	a.jumpSeq++
	seq := a.jumpSeq
	a.scrollMu.Unlock()
	return seq
}

func (a *App) hasUserActedInRoom(roomID id.RoomID) bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return roomID != "" && a.userActedRoom == roomID
}

func (a *App) isJumpCurrent(seq uint64) bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return a.jumpSeq == seq
}

func (a *App) beginUserScroll(roomID id.RoomID) {
	a.scrollMu.Lock()
	if a.scrollAnimCancel != nil {
		close(a.scrollAnimCancel)
		a.scrollAnimCancel = nil
	}
	a.scrollAnimating = false
	a.userScrolling = true
	if roomID != "" {
		a.userActedRoom = roomID
	}
	a.jumpSeq++
	a.scrollMu.Unlock()
	a.clearRestoringRoom()
}

func (a *App) endUserScroll() {
	a.scrollMu.Lock()
	a.userScrolling = false
	a.scrollMu.Unlock()
}

func (a *App) isUserScrolling() bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return a.userScrolling
}

func (a *App) updateScrollMetrics(roomID id.RoomID, ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	a.scrollMu.Lock()
	prevY := a.scrollOffsetY
	wasValid := a.scrollMetricsValid
	a.scrollOffsetY = ev.Offset.Y
	a.scrollContentH = ev.ContentSize.Height
	a.scrollViewportH = ev.Size.Height
	a.scrollMetricsValid = true

	// If the user scrolls upward (e.g. mouse wheel / touchpad) while our
	// downward auto-follow animation is running, yield immediately to the user.
	if a.scrollAnimating && ev.Offset.Y < a.scrollAnimLastY-4 {
		if a.scrollAnimCancel != nil {
			close(a.scrollAnimCancel)
			a.scrollAnimCancel = nil
		}
		a.scrollAnimating = false
		if roomID != "" {
			a.userActedRoom = roomID
		}
		a.jumpSeq++
	} else if !a.scrollAnimating && wasValid && ev.Offset.Y < prevY-2 {
		if roomID != "" {
			a.userActedRoom = roomID
		}
		a.jumpSeq++
	}

	if !a.scrollAnimating {
		maxOffset := ev.ContentSize.Height - ev.Size.Height
		if maxOffset <= 0 {
			a.chatAtBottom = true
		} else {
			a.chatAtBottom = (maxOffset - ev.Offset.Y) <= atBottomThreshold
		}
	}
	a.scrollMu.Unlock()
}

func (a *App) setChatAtBottom(atBottom bool) {
	a.scrollMu.Lock()
	a.chatAtBottom = atBottom
	a.scrollMu.Unlock()
}

func (a *App) isChatAtBottom() bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return a.chatAtBottom
}

func (a *App) isScrollAnimating() bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return a.scrollAnimating
}

func (a *App) cancelScrollAnimation() {
	a.scrollMu.Lock()
	if a.scrollAnimCancel != nil {
		close(a.scrollAnimCancel)
		a.scrollAnimCancel = nil
	}
	a.scrollAnimating = false
	a.scrollMu.Unlock()
}

// animateScrollToBottom scrolls the chat list to the bottom using Crychic's
// non-linear snappyCurve easing, falling back to an instant jump when already
// at the bottom or when reduced motion is enabled.
func (a *App) animateScrollToBottom(cx *core.Scope) {
	a.cancelScrollAnimation()
	a.setChatAtBottom(true)

	// Always post animation frames on the persistent root scope so disposing a
	// transient child scope (like the new-messages pill's core.Show) never drops frames.
	a.scopeMu.RLock()
	postCx := a.rootCx
	a.scopeMu.RUnlock()
	if postCx == nil {
		postCx = cx
	}

	if postCx == nil || postCx.Env().ReduceMotion() {
		a.chatListRef.ScrollToEnd(false)
		return
	}

	a.scrollMu.Lock()
	metricsValid := a.scrollMetricsValid
	startY := a.scrollOffsetY
	contentH := a.scrollContentH
	viewportH := a.scrollViewportH
	a.scrollMu.Unlock()

	if !metricsValid {
		a.chatListRef.ScrollToEnd(true)
		return
	}

	if cb, ok := a.chatListRef.ContentBounds(); ok && cb.Size.Height > contentH {
		contentH = cb.Size.Height
	}
	if vb, ok := a.chatListRef.Bounds(); ok && vb.Size.Height > 0 {
		viewportH = vb.Size.Height
	}

	targetY := contentH - viewportH
	if targetY <= 0 || targetY-startY <= 1 {
		a.chatListRef.ScrollToEnd(true)
		return
	}

	a.scrollMu.Lock()
	cancel := make(chan struct{})
	a.scrollAnimCancel = cancel
	a.scrollAnimating = true
	a.scrollAnimLastY = startY
	a.scrollMu.Unlock()

	startTime := time.Now()
	go func() {
		ticker := time.NewTicker(scrollAnimFrameStep)
		defer ticker.Stop()
		defer func() {
			a.scrollMu.Lock()
			if a.scrollAnimCancel == cancel {
				a.scrollAnimCancel = nil
				a.scrollAnimating = false
			}
			a.scrollMu.Unlock()
		}()
		for {
			select {
			case <-cancel:
				return
			case now := <-ticker.C:
				elapsed := now.Sub(startTime)
				t := float64(elapsed) / float64(scrollAnimDuration)
				if t >= 1 {
					a.scrollMu.Lock()
					a.scrollAnimLastY = targetY
					a.scrollMu.Unlock()
					postCx.Post(func() {
						a.chatListRef.ScrollToEnd(false)
					})
					return
				}
				eased := evalCubicBezier(snappyCurve, t)
				y := startY + (targetY-startY)*core.Points(eased)
				a.scrollMu.Lock()
				a.scrollAnimLastY = y
				a.scrollMu.Unlock()
				postCx.Post(func() {
					a.chatListRef.ScrollTo(core.Point{Y: y}, false)
				})
			}
		}
	}()
}

func (a *App) scrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	a.clearRestoringRoom()
	if animated {
		a.animateScrollToBottom(cx)
	} else {
		a.cancelScrollAnimation()
		a.setChatAtBottom(true)
		a.chatListRef.ScrollToEnd(false)
	}
	var latest *state.Message
	a.store.WithRLock(func(st *state.Store) {
		if tl := st.Timelines[roomID]; len(tl) > 0 {
			latest = tl[len(tl)-1]
		}
	})
	if latest != nil {
		a.markRoomReadUpTo(roomID, latest, true)
	}
}

func (a *App) restoreRoomReadPosition(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" || a.hasUserActedInRoom(roomID) || a.isUserScrolling() {
		return
	}
	var count, lastReadIdx int
	var hasSaved bool
	var latest *state.Message
	a.store.WithRLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if len(tl) == 0 {
			return
		}
		latest = tl[len(tl)-1]
		_, hasSaved = st.ReadPositions[roomID]
		count, lastReadIdx = st.UnreadCountAfterReadLocked(roomID)
	})
	if latest == nil {
		return
	}
	if count >= autoFollowMaxUnread && lastReadIdx >= 0 {
		a.beginRestoringRoom(roomID)
		a.setChatAtBottom(false)
		a.chatListRef.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		return
	}
	if count > 0 && count < autoFollowMaxUnread {
		if a.isChatFocused(cx, roomID) {
			a.scrollToBottomAndMarkRead(cx, roomID, true)
		} else if lastReadIdx >= 0 {
			a.beginRestoringRoom(roomID)
			a.setChatAtBottom(false)
			a.chatListRef.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		}
		return
	}
	if count == 0 && !hasSaved && a.isChatFocused(cx, roomID) {
		a.markRoomReadUpTo(roomID, latest, true)
	}
}
