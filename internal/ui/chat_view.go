// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"maps"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

const (
	chatAutoFollowMaxUnread     = 8
	chatAtBottomThreshold       = core.Points(8)
	chatAwayFromBottomThreshold = core.Points(24)
	chatMinHydrationMsgCount    = 5
	// chatUnreadDividerViewPos places the unread divider a quarter down the
	// viewport, keeping a few read messages above it as context.
	chatUnreadDividerViewPos = 0.25
)

// chatScrollMode is the single mutually exclusive scroll state of a chatView.
type chatScrollMode uint8

const (
	// chatModeFreeScroll is user-controlled reading (or focused history mode,
	// or an active pointer drag). AnchorContent + ItemScrollBy keeps the top
	// visible row pinned across prepends and row measurements.
	chatModeFreeScroll chatScrollMode = iota
	// chatModeFollowBottom rests at the live timeline bottom and auto-follows
	// incoming messages, resizes, and row height changes. Valid only when
	// focusedSession == 0 and !userDragging.
	chatModeFollowBottom
	// chatModePinned holds an instant programmatic scroll target across
	// concurrent timeline splices until visible rows finish measuring or the
	// user takes over.
	chatModePinned
	// chatModeAnimatingJump tracks a smooth programmatic jump (<= 2 viewports)
	// without unmounting the current window or flashing the bottom pill.
	chatModeAnimatingJump
	// chatModePageScroll tracks an in-flight Page Up / Page Down animation so
	// repeated key presses step from the in-flight target instead of mid-flight.
	chatModePageScroll
)

// chatPinTarget describes the destination of chatModePinned or chatModeAnimatingJump.
type chatPinTarget struct {
	end            bool
	key            string
	rowHint        int
	viewPos        float32
	viewOffset     core.Points
	followOnSettle bool
}

type chatAnimState struct {
	started bool
	fromY   core.Points
	targetY core.Points
	lastY   core.Points
}

func (a *chatAnimState) shift(delta core.Points) {
	if delta == 0 {
		return
	}
	a.fromY += delta
	a.targetY += delta
	a.lastY += delta
}

func (a *chatAnimState) acceptOffset(y core.Points) bool {
	const tol = core.Points(2)
	if !a.started {
		if a.targetY > a.fromY {
			if y > a.targetY+tol {
				return false
			}
			a.fromY = min(a.fromY, y)
		} else {
			if y < a.targetY-tol {
				return false
			}
			a.fromY = max(a.fromY, y)
		}
		a.started = true
		a.lastY = y
		return true
	}
	if a.targetY > a.fromY {
		if y < a.lastY-tol || y > a.targetY+tol {
			return false
		}
	} else {
		if y > a.lastY+tol || y < a.targetY-tol {
			return false
		}
	}
	a.lastY = y
	return true
}

type chatPageState struct {
	fromY core.Points
	toY   core.Points
}

// chatSourceStamp identifies the store state last compiled into chatView.model
// so unrelated App.rev updates skip model reconstruction in O(1).
type chatSourceStamp struct {
	valid          bool
	roomID         id.RoomID
	focusedSession uint64
	rev            uint64
	rawLen         int
	hasMoreOlder   bool
	hasEndFooter   bool
	threadsRev     uint64
}

func stampFromSource(src chatTimelineSource) chatSourceStamp {
	return chatSourceStamp{
		valid:          true,
		roomID:         src.RoomID,
		focusedSession: src.FocusedSession,
		rev:            src.Rev,
		rawLen:         len(src.Raw),
		hasMoreOlder:   src.HasMoreOlder,
		hasEndFooter:   src.HasEndFooter,
	}
}

// chatGroupSlot holds the per-group reactive signals for one mounted group box.
type chatGroupSlot struct {
	rowKeysSig *core.Signal[[]string]
	headSig    *core.Signal[chatHeadSnapshot]
	active     bool
	mounts     int
}

// chatRowSlot holds the per-row reactive snapshot signal for one mounted row.
type chatRowSlot struct {
	sig    *core.Signal[chatRowSnapshot]
	active bool
	mounts int
	// inThread marks rows of the thread view, whose actions use its composer.
	inThread bool
}

// chatView is the single authoritative controller for the chat timeline: it
// owns the compiled display projection, Fenwick layout engine, explicit scroll
// state machine, fine-grained mounted-window signals, and read-position saving.
type chatView struct {
	host chatHost
	ref  core.Ref
	prof *chatTraceMonitor

	mu sync.Mutex

	layout    *chatLayout
	model     *chatTimelineModel
	lastStamp chatSourceStamp
	// rowSnaps memoizes publishWindow's row snapshots for snapModel. Store
	// edits that rows must show bump TimelineRev, which installs a new model,
	// so scrolling and measuring within one model never re-clone a row.
	snapModel *chatTimelineModel
	rowSnaps  map[string]chatRowSnapshot

	roomID           id.RoomID
	focusedSession   uint64
	roomGen          uint64
	restored         bool
	userDragging     bool
	dragging         bool
	userMoved        bool
	viewportReady    bool
	pendingRestore   bool
	lastSeenTailID   id.EventID
	anchorLoadingGen uint64
	jumpSeq          uint64
	jumpCancel       context.CancelFunc

	// divider is the unread divider frozen when the user entered dividerRoom.
	divider     chatUnreadDivider
	dividerRoom id.RoomID
	// markerFocusPending holds while the divider's surrounding history loads
	// outside the live window; the focused timeline that arrives scrolls to
	// the divider instead of highlighting a jump target.
	markerFocusPending bool

	scrollY core.Points
	mode    chatScrollMode
	pin     chatPinTarget
	anim    chatAnimState
	page    chatPageState

	expectedY         core.Points
	hasExpectedY      bool
	lastPlatformY     core.Points
	hasPlatformScroll bool
	targetTopSpacer   core.Points
	syncSeq           uint64
	needsSync         bool

	lastLoadStartKey string
	onLoadMoreAtTop  func(id.RoomID)
	lastLoadEndKey   string
	onLoadMoreAtEnd  func(id.RoomID)

	// Optional hooks used in tests to simulate async history loads without Matrix.
	loadMessageContextFn func(ctx context.Context, roomID id.RoomID, target id.EventID) bool
	focusReadMarkerFn    func(ctx context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool)

	// Reactive signals owned and mutated exclusively on the UI thread.
	bindCx            *core.Scope
	postFn            func(func())
	topSpacerSig      *core.Signal[core.Points]
	totalHSig         *core.Signal[core.Points]
	groupsSig         *core.Signal[[]chatGroupItem]
	emptySig          *core.Signal[bool]
	hasMoreOlderSig   *core.Signal[bool]
	hasEndFooterSig   *core.Signal[bool]
	focusedSig        *core.Signal[bool]
	awayFromBottomSig *core.Signal[bool]
	// dragHeldSig is true while a pointer or finger holds the scroll view.
	// Store changes wait for its release: growing the content mid-drag would
	// move the scroll bar thumb away from the pointer that holds it.
	dragHeldSig *core.Signal[bool]
	dayPill     *chatDayPill
	groupSlots  map[string]*chatGroupSlot
	rowSlots    map[string]*chatRowSlot
}

func newChatView(host chatHost) *chatView {
	layout := newChatLayout()
	if host != nil {
		layout.peekLinkPreview = func(m *state.Message) bool {
			svc := host.chatMatrix()
			return svc != nil && svc.PeekURLPreview(m) != nil
		}
	}
	return &chatView{
		host:       host,
		layout:     layout,
		groupSlots: make(map[string]*chatGroupSlot),
		rowSlots:   make(map[string]*chatRowSlot),
	}
}

// BindSignals attaches chatView's reactive signals to the chat pane scope.
func (v *chatView) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.bindCx = cx
	v.postFn = cx.Post
	v.topSpacerSig = core.NewSignal(cx, core.Points(0))
	v.totalHSig = core.NewSignal(cx, core.Points(0))
	v.groupsSig = core.NewSignalFunc(cx, []chatGroupItem(nil), slices.Equal[[]chatGroupItem])
	v.emptySig = core.NewSignal(cx, true)
	v.hasMoreOlderSig = core.NewSignal(cx, false)
	v.hasEndFooterSig = core.NewSignal(cx, false)
	v.focusedSig = core.NewSignal(cx, false)
	v.awayFromBottomSig = core.NewSignal(cx, false)
	v.dragHeldSig = core.NewSignal(cx, false)
	v.dayPill = newChatDayPill(cx)
	v.groupSlots = make(map[string]*chatGroupSlot)
	v.rowSlots = make(map[string]*chatRowSlot)
	v.mu.Unlock()
	v.publishWindow()
}

// BindGroupSlot acquires the mounted group's reactive signals and releases
// them automatically when groupCx is disposed by core.Each.
func (v *chatView) BindGroupSlot(groupCx *core.Scope, key string) *chatGroupSlot {
	slot := v.groupSlots[key]
	if slot == nil {
		slot = &chatGroupSlot{
			rowKeysSig: core.NewSignalFunc(groupCx, []string(nil), slices.Equal[[]string]),
			headSig:    core.NewSignal(groupCx, chatHeadSnapshot{}),
		}
		v.groupSlots[key] = slot
	}
	slot.mounts++
	groupCx.Cleanup(func() {
		slot.mounts--
		if !slot.active && slot.mounts <= 0 && v.groupSlots[key] == slot {
			delete(v.groupSlots, key)
		}
	})
	return slot
}

// BindRowSlot acquires the mounted row's reactive snapshot signal and releases
// it automatically when rowCx is disposed by core.Each.
func (v *chatView) BindRowSlot(rowCx *core.Scope, key string) *chatRowSlot {
	slot := v.rowSlots[key]
	if slot == nil {
		slot = &chatRowSlot{
			sig: core.NewSignalFunc(rowCx, chatRowSnapshot{Key: key}, chatRowSnapshotEqual),
		}
		v.rowSlots[key] = slot
	}
	slot.mounts++
	rowCx.Cleanup(func() {
		slot.mounts--
		if !slot.active && slot.mounts <= 0 && v.rowSlots[key] == slot {
			delete(v.rowSlots, key)
		}
	})
	return slot
}

func (v *chatView) IsEmpty() bool {
	if v.emptySig == nil {
		return true
	}
	return v.emptySig.Get()
}

func (v *chatView) HasMoreOlder() bool {
	if v.hasMoreOlderSig == nil {
		return false
	}
	return v.hasMoreOlderSig.Get()
}

func (v *chatView) HasEndFooter() bool {
	if v.hasEndFooterSig == nil {
		return false
	}
	return v.hasEndFooterSig.Get()
}

func (v *chatView) IsFocused() bool {
	if v.focusedSig == nil {
		return false
	}
	return v.focusedSig.Get()
}

func (v *chatView) IsAwayFromBottom() bool {
	if v.awayFromBottomSig == nil {
		return false
	}
	return v.awayFromBottomSig.Get()
}

func (v *chatView) SetOnLoadMoreAtStart(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtTop = fn
	v.mu.Unlock()
}

func (v *chatView) RearmLoadMoreAtStart(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadStartKey = ""
	}
	v.mu.Unlock()
}

func (v *chatView) SetOnLoadMoreAtEnd(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtEnd = fn
	v.mu.Unlock()
}

func (v *chatView) RearmLoadMoreAtEnd(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadEndKey = ""
	}
	v.mu.Unlock()
}

func (v *chatView) rootScope(fallback *core.Scope) *core.Scope {
	if v.host != nil {
		if cx := v.host.chatRootScope(); cx != nil {
			return cx
		}
	}
	return fallback
}

func (v *chatView) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if v.host == nil || roomID == "" || v.host.chatSelectedRoomSignal() == nil || v.host.chatSelectedRoomSignal().Get() != roomID {
		return false
	}
	if v.host.isCompact() && v.host.chatMobilePaneSignal() != nil && v.host.chatMobilePaneSignal().Get() != "chat" {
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

func (v *chatView) isFollowBottomLocked() bool {
	if v.focusedSession != 0 || v.userDragging {
		return false
	}
	switch v.mode {
	case chatModeFollowBottom:
		return true
	case chatModePinned, chatModeAnimatingJump:
		return v.pin.followOnSettle
	default:
		return false
	}
}

func (v *chatView) computeAwayFromBottomLocked() bool {
	if v.focusedSession != 0 {
		return true
	}
	if !v.restored || v.isFollowBottomLocked() {
		return false
	}
	maxY := v.layout.MaxScrollY()
	dist := max(core.Points(0), maxY-v.scrollY)
	return maxY > chatAwayFromBottomThreshold && dist > chatAwayFromBottomThreshold
}

func (v *chatView) syncAwayFromBottom() {
	v.mu.Lock()
	cx := v.bindCx
	awaySig := v.awayFromBottomSig
	focusedSig := v.focusedSig
	away := v.computeAwayFromBottomLocked()
	focused := v.focusedSession != 0
	v.mu.Unlock()
	if cx == nil {
		return
	}
	cx.Untrack(func() {
		cx.Batch(func() {
			if focusedSig != nil && focusedSig.GetUntracked() != focused {
				focusedSig.Set(focused)
			}
			if awaySig != nil && awaySig.GetUntracked() != away {
				awaySig.Set(away)
			}
		})
	})
}

func (v *chatView) cancelJumpLocked() {
	v.jumpSeq++
	v.markerFocusPending = false
	if v.jumpCancel != nil {
		v.jumpCancel()
		v.jumpCancel = nil
	}
}

func (v *chatView) resetRoomStateLocked(nextRoomID id.RoomID) {
	v.roomGen++
	v.roomID = nextRoomID
	v.focusedSession = 0
	v.restored = false
	v.userDragging = false
	v.dragging = false
	v.userMoved = false
	v.pendingRestore = false
	v.lastSeenTailID = ""
	v.anchorLoadingGen = 0
	v.cancelJumpLocked()

	v.layout.Reset()
	v.model = nil
	v.lastStamp = chatSourceStamp{}
	v.mode = chatModeFreeScroll
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.scrollY, v.expectedY, v.lastPlatformY, v.targetTopSpacer = 0, 0, 0, 0
	v.hasExpectedY, v.hasPlatformScroll, v.needsSync = false, false, false
	v.lastLoadStartKey, v.lastLoadEndKey = "", ""
	v.syncSeq++
}

func (v *chatView) setExpectedYLocked(y core.Points) {
	v.expectedY = y
	v.hasExpectedY = true
}

func (v *chatView) shouldAnimateLocked(target core.Points, animated bool) bool {
	if !animated || v.layout.viewportH <= 0 || !v.hasPlatformScroll {
		return false
	}
	dist := core.Points(math.Abs(float64(target - v.scrollY)))
	return dist > 1 && dist <= v.layout.viewportH*chatMaxAnimatedScreens
}

func (v *chatView) targetForPinLocked() (core.Points, bool) {
	if (v.mode != chatModePinned && v.mode != chatModeAnimatingJump) || v.model.Len() == 0 {
		return 0, false
	}
	if v.pin.end {
		return v.layout.MaxScrollY(), true
	}
	idx := v.pin.rowHint
	if v.pin.key != "" {
		if resolved := v.model.IndexByKey(v.pin.key); resolved >= 0 {
			idx, v.pin.rowHint = resolved, resolved
		}
	}
	idx = max(0, min(idx, v.model.Len()-1))
	free := v.layout.viewportH - v.layout.RowHeight(idx)
	return v.layout.ClampY(v.layout.OffsetAt(idx) - core.Points(v.pin.viewPos)*free - v.pin.viewOffset), true
}

func (v *chatView) settlePinLocked() {
	if v.mode != chatModePinned {
		return
	}
	if v.pin.followOnSettle && v.focusedSession == 0 && !v.userDragging {
		v.mode = chatModeFollowBottom
	} else {
		v.mode = chatModeFreeScroll
	}
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
}

func (v *chatView) issueScrollToLocked(y core.Points, animated bool) (core.Points, bool) {
	y = v.layout.ClampY(y)
	if animated {
		v.hasExpectedY = false
		if v.mode == chatModePinned || v.mode == chatModeAnimatingJump {
			v.mode = chatModeAnimatingJump
			v.anim = chatAnimState{
				started: false,
				fromY:   v.scrollY,
				targetY: y,
				lastY:   v.scrollY,
			}
		}
		return y, true
	}
	v.scrollY = y
	v.setExpectedYLocked(y)
	if v.mode == chatModeAnimatingJump {
		v.mode = chatModePinned
		v.anim = chatAnimState{}
	}
	return y, true
}

type chatLayoutReconcile struct {
	hasAnchor         bool
	anchorKey         string
	anchorScreenY     core.Points
	keepBottom        bool
	clampIfNoAnchor   bool
	settlePinIfReady  bool
	issueAnchorScroll bool
}

func (v *chatView) reconcileScrollAfterLayoutLocked(opts chatLayoutReconcile) (anchorShift core.Points, scrollTo *core.Points, scrollToAnim, scheduleRetarget bool) {
	switch v.mode {
	case chatModeAnimatingJump:
		if opts.hasAnchor {
			if idx := v.model.IndexByKey(opts.anchorKey); idx >= 0 {
				newY := v.layout.ClampY(v.layout.OffsetAt(idx) - opts.anchorScreenY)
				if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(chatHeightEpsilon) {
					anchorShift = shift
					v.scrollY = newY
					v.anim.shift(shift)
				}
			}
		} else if opts.clampIfNoAnchor {
			v.scrollY = v.layout.ClampY(v.scrollY)
		}
		if target, ok := v.targetForPinLocked(); ok && math.Abs(float64(target-v.anim.targetY)) > 2 {
			if v.postFn != nil {
				scheduleRetarget = true
			} else {
				scrollToAnim = v.shouldAnimateLocked(target, true)
				if y, ok := v.issueScrollToLocked(target, scrollToAnim); ok {
					scrollTo = &y
				}
			}
		}
	case chatModePinned:
		if target, ok := v.targetForPinLocked(); ok {
			if !opts.settlePinIfReady || math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if y, ok := v.issueScrollToLocked(target, false); ok {
					scrollTo = &y
				}
			}
		}
		if opts.settlePinIfReady && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
	default:
		if opts.keepBottom {
			target := v.layout.MaxScrollY()
			if opts.issueAnchorScroll || math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if y, ok := v.issueScrollToLocked(target, false); ok {
					scrollTo = &y
				}
			}
		} else if opts.issueAnchorScroll {
			prevY, nextY := v.scrollY, v.scrollY
			if opts.hasAnchor {
				if idx := v.model.IndexByKey(opts.anchorKey); idx >= 0 {
					nextY = v.layout.OffsetAt(idx) - opts.anchorScreenY
				}
			}
			nextY = v.layout.ClampY(nextY)
			if math.Abs(float64(nextY-prevY)) >= float64(chatHeightEpsilon) || (!v.hasPlatformScroll && nextY > 1) {
				if y, ok := v.issueScrollToLocked(nextY, false); ok {
					scrollTo = &y
				}
			} else {
				v.scrollY = nextY
			}
		} else if opts.hasAnchor {
			if idx := v.model.IndexByKey(opts.anchorKey); idx >= 0 {
				newY := v.layout.ClampY(v.layout.OffsetAt(idx) - opts.anchorScreenY)
				if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(chatHeightEpsilon) {
					anchorShift = shift
					v.scrollY = newY
					v.setExpectedYLocked(newY)
				}
			}
		} else if opts.clampIfNoAnchor {
			v.scrollY = v.layout.ClampY(v.scrollY)
		}
	}
	return anchorShift, scrollTo, scrollToAnim, scheduleRetarget
}

func (v *chatView) pageInFlightLocked(dir int) bool {
	if v.mode != chatModePageScroll || (dir < 0) != (v.page.toY < v.page.fromY) {
		return false
	}
	return v.pageInFlightAtLocked(v.scrollY)
}

func (v *chatView) pageInFlightAtLocked(y core.Points) bool {
	if v.mode != chatModePageScroll {
		return false
	}
	lo, hi := min(v.page.fromY, v.page.toY), max(v.page.fromY, v.page.toY)
	return y >= lo-1 && y <= hi+1 && math.Abs(float64(v.page.toY-y)) > 1
}

func (v *chatView) loadMoreAtTopLocked(caller string) func() {
	if v.onLoadMoreAtTop == nil || v.model.Len() == 0 || v.layout.viewportH <= 0 {
		return nil
	}
	nearTop := v.userMoved && v.scrollY <= v.layout.viewportH*chatLoadMoreScreens
	if !nearTop && v.layout.MaxScrollY() > 0 {
		return nil
	}
	key := v.model.Rows[0].Key
	if key == "" || key == v.lastLoadStartKey {
		return nil
	}
	v.lastLoadStartKey = key
	load, roomID, prof := v.onLoadMoreAtTop, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "earliest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.layout.viewportH), "total_h": float32(v.layout.TotalHeight()),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_top", string(roomID), data)
		load(roomID)
	}
}

func (v *chatView) loadMoreAtEndLocked(caller string) func() {
	if v.focusedSession == 0 || v.onLoadMoreAtEnd == nil || v.model.Len() == 0 || v.layout.viewportH <= 0 {
		return nil
	}
	maxY := v.layout.MaxScrollY()
	nearEnd := v.userMoved && maxY-v.scrollY <= v.layout.viewportH*chatLoadMoreScreens
	if !nearEnd && maxY > 0 {
		return nil
	}
	key := v.model.Rows[v.model.Len()-1].Key
	if key == "" || key == v.lastLoadEndKey {
		return nil
	}
	v.lastLoadEndKey = key
	load, roomID, prof := v.onLoadMoreAtEnd, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "latest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.layout.viewportH), "total_h": float32(v.layout.TotalHeight()),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_end", string(roomID), data)
		load(roomID)
	}
}

type groupPublishPlan struct {
	key       string
	hasAvatar bool
	headSnap  chatHeadSnapshot
	rowKeys   []string
}

func (v *chatView) rowSnapshotLocked(m *chatTimelineModel, row chatRow) chatRowSnapshot {
	if v.snapModel != m {
		v.snapModel, v.rowSnaps = m, make(map[string]chatRowSnapshot)
	}
	snap, ok := v.rowSnaps[row.Key]
	if !ok {
		snap = snapshotChatRow(row)
		v.rowSnaps[row.Key] = snap
	}
	return snap
}

func (v *chatView) publishWindow() {
	v.mu.Lock()
	win := v.layout.ComputeWindow(v.scrollY)
	v.targetTopSpacer = win.TopSpacer
	m := v.model
	scrollY := v.scrollY
	totalH := v.layout.TotalHeight()
	empty := m.Len() == 0
	var hasMoreOlder, hasEndFooter bool
	if m != nil {
		hasMoreOlder = m.Source.HasMoreOlder
		hasEndFooter = m.Source.HasEndFooter
	}
	focused := v.focusedSession != 0
	away := v.computeAwayFromBottomLocked()

	cx := v.bindCx
	topSig := v.topSpacerSig
	totalSig := v.totalHSig
	groupsSig := v.groupsSig
	emptySig := v.emptySig
	hasMoreSig := v.hasMoreOlderSig
	endFooterSig := v.hasEndFooterSig
	focusedSig := v.focusedSig
	awaySig := v.awayFromBottomSig
	prof := v.prof

	var activeKeys []string
	var groupItems []chatGroupItem
	var groupPlans []groupPublishPlan
	var rowSnaps map[string]chatRowSnapshot

	if m != nil && win.First >= 0 && win.Last >= win.First && win.Last < m.Len() {
		count := win.Last - win.First + 1
		if prof != nil {
			activeKeys = make([]string, count)
			for i := 0; i < count; i++ {
				activeKeys[i] = m.Rows[win.First+i].Key
			}
		}
		if cx != nil {
			groupItems = make([]chatGroupItem, len(win.Groups))
			groupPlans = make([]groupPublishPlan, len(win.Groups))
			rowSnaps = make(map[string]chatRowSnapshot, count)
			for gi, g := range win.Groups {
				hasAvatar := g.HeadIdx >= 0 && g.HeadIdx < m.Len()
				groupItems[gi] = chatGroupItem{Key: g.Key, HasAvatar: hasAvatar}
				rkeys := make([]string, len(g.RowIndices))
				for ri, rowIdx := range g.RowIndices {
					row := m.Rows[rowIdx]
					rkeys[ri] = row.Key
					rowSnaps[row.Key] = v.rowSnapshotLocked(m, row)
				}
				var headSnap chatHeadSnapshot
				if hasAvatar {
					headSnap = snapshotChatHead(m.Rows[g.HeadIdx])
				}
				groupPlans[gi] = groupPublishPlan{
					key:       g.Key,
					hasAvatar: hasAvatar,
					headSnap:  headSnap,
					rowKeys:   rkeys,
				}
			}
		}
	}
	v.mu.Unlock()

	if prof != nil {
		prof.NoteWindow(float32(win.TopSpacer), float32(win.BottomSpacer), float32(scrollY), activeKeys)
	}
	if cx == nil {
		return
	}

	cx.Untrack(func() {
		for _, slot := range v.groupSlots {
			slot.active = false
		}
		for _, slot := range v.rowSlots {
			slot.active = false
		}

		cx.Batch(func() {
			for key, snap := range rowSnaps {
				slot := v.rowSlots[key]
				if slot == nil {
					slot = &chatRowSlot{
						sig: core.NewSignalFunc(cx, snap, chatRowSnapshotEqual),
					}
					v.rowSlots[key] = slot
				} else {
					slot.sig.Set(snap)
				}
				slot.active = true
			}

			for _, gp := range groupPlans {
				slot := v.groupSlots[gp.key]
				if slot == nil {
					slot = &chatGroupSlot{
						rowKeysSig: core.NewSignalFunc(cx, gp.rowKeys, slices.Equal[[]string]),
						headSig:    core.NewSignal(cx, gp.headSnap),
					}
					v.groupSlots[gp.key] = slot
				} else {
					slot.headSig.Set(gp.headSnap)
					slot.rowKeysSig.Set(gp.rowKeys)
				}
				slot.active = true
			}

			if topSig != nil && topSig.GetUntracked() != win.TopSpacer {
				topSig.Set(win.TopSpacer)
			}
			if totalSig != nil && totalSig.GetUntracked() != totalH {
				totalSig.Set(totalH)
			}
			if emptySig != nil && emptySig.GetUntracked() != empty {
				emptySig.Set(empty)
			}
			if hasMoreSig != nil && hasMoreSig.GetUntracked() != hasMoreOlder {
				hasMoreSig.Set(hasMoreOlder)
			}
			if endFooterSig != nil && endFooterSig.GetUntracked() != hasEndFooter {
				endFooterSig.Set(hasEndFooter)
			}
			if focusedSig != nil && focusedSig.GetUntracked() != focused {
				focusedSig.Set(focused)
			}
			if awaySig != nil && awaySig.GetUntracked() != away {
				awaySig.Set(away)
			}
			if groupsSig != nil && !slices.Equal(groupsSig.GetUntracked(), groupItems) {
				groupsSig.Set(groupItems)
			}
		})

		for key, slot := range v.groupSlots {
			if !slot.active && slot.mounts <= 0 {
				delete(v.groupSlots, key)
			}
		}
		for key, slot := range v.rowSlots {
			if !slot.active && slot.mounts <= 0 {
				delete(v.rowSlots, key)
			}
		}
	})
}

func (v *chatView) scheduleSync() {
	v.mu.Lock()
	post := v.postFn
	v.needsSync = true
	v.syncSeq++
	seq := v.syncSeq
	v.mu.Unlock()
	if post == nil {
		return
	}
	post(func() {
		v.mu.Lock()
		ok := v.syncSeq == seq
		v.mu.Unlock()
		if ok {
			v.SyncScrollTo()
		}
	})
}

func (v *chatView) applyScrollTo(prof *chatTraceMonitor, caller string, roomID id.RoomID, targetY core.Points, animated, sync bool, extra map[string]any) {
	prof.NoteScrollTo(caller, string(roomID), float32(targetY), animated, extra)
	v.ref.ScrollTo(core.Point{Y: targetY}, animated)
	if sync && !animated {
		v.scheduleSync()
	}
}

// OnTopSpacerLayout re-syncs any pending ScrollTo once native layout commits
// topSpacer's height.
func (v *chatView) OnTopSpacerLayout(laidOutH core.Points) {
	v.mu.Lock()
	matched := math.Abs(float64(laidOutH-v.targetTopSpacer)) <= 2
	shouldSync := matched && (v.needsSync || (!v.hasPlatformScroll && v.scrollY > 1))
	v.mu.Unlock()
	if shouldSync {
		v.scheduleSync()
	}
}

// ResetForRoom clears all per-room state and resets the mounted window.
func (v *chatView) ResetForRoom(nextRoomID id.RoomID) {
	v.mu.Lock()
	v.resetRoomStateLocked(nextRoomID)
	v.dividerRoom, v.divider = "", chatUnreadDivider{}
	prof := v.prof
	v.mu.Unlock()
	prof.OnRoomReset(string(nextRoomID))
	v.publishWindow()
}

// SnapshotAndLeaveRoom saves the leaving room's top-visible anchor, exits any
// focused timeline, and resets chatView for nextRoomID.
func (v *chatView) SnapshotAndLeaveRoom(prevRoomID, nextRoomID id.RoomID) {
	if prevRoomID != "" {
		v.snapshotRoomAnchor(prevRoomID, false)
		v.FlushAsync()
		v.clearFocusedTimeline(prevRoomID)
	}
	v.ResetForRoom(nextRoomID)
}

func (v *chatView) snapshotRoomAnchor(roomID id.RoomID, queueOnly bool) {
	v.mu.Lock()
	if v.roomID != roomID || !v.restored || v.focusedSession != 0 {
		v.mu.Unlock()
		return
	}
	atBottom := v.isFollowBottomLocked()
	v.mu.Unlock()

	var anchorID id.EventID
	var anchorOff float32
	if !atBottom {
		_, evID, off, ok := v.TopPosition()
		if !ok || evID == "" {
			return
		}
		anchorID, anchorOff = evID, float32(off)
	}

	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	if !v.setScrollAnchor(roomID, anchorID, anchorOff, !queueOnly) {
		return
	}
	v.prof.Record(uiprof.ActorUI, "anchor.snapshot", string(roomID), map[string]any{
		"anchor_id": string(anchorID), "anchor_offset": anchorOff, "at_bottom": atBottom, "queue_only": queueOnly,
	})
}

func readRoomSourceLocked(st *state.Store, rid id.RoomID) (chatTimelineSource, chatSourceStamp) {
	src := chatTimelineSource{RoomID: rid}
	if rid == "" || st == nil {
		return src, stampFromSource(src)
	}
	if ft := st.FocusedTimelines[rid]; ft != nil {
		src.FocusedSession = ft.Session
		src.FocusTargetID = ft.TargetEventID
		src.Rev = ft.Rev
		src.HasMoreOlder = ft.LoadingOlder || ft.HistoryStart != state.HistoryReached
		src.HasEndFooter = ft.LoadingNewer || ft.HistoryEnd != state.HistoryReached
		stamp := stampFromSource(src)
		stamp.rawLen = len(ft.Messages)
		stamp.threadsRev = st.ThreadsRev[rid]
		return src, stamp
	}
	src.Rev = st.TimelineRev[rid]
	if r := st.Rooms[rid]; r != nil {
		src.HasMoreOlder = r.LoadingOlder || r.HistoryStart != state.HistoryReached
	}
	stamp := stampFromSource(src)
	stamp.rawLen = len(st.Timelines[rid])
	stamp.threadsRev = st.ThreadsRev[rid]
	return src, stamp
}

// SyncFromStore is the single reactive entry point driven by App.selectedRoom
// and App.rev. Unrelated store updates return in O(1) without rebuilding.
func (v *chatView) SyncFromStore(cx *core.Scope) {
	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	if v.host.chatRevSignal() != nil {
		_ = v.host.chatRevSignal().Get()
	}
	var rid id.RoomID
	hasSelectedSig := v.host.chatSelectedRoomSignal() != nil
	if hasSelectedSig {
		rid = v.host.chatSelectedRoomSignal().Get()
	}

	if !hasSelectedSig {
		rid = v.host.chatInitialRoom()
	}
	held := v.dragHeldSig != nil && v.dragHeldSig.Get()

	v.mu.Lock()
	prevStamp := v.lastStamp
	deferred := held && rid == v.roomID && v.model.Len() > 0
	needDivider := rid != "" && v.dividerRoom != rid
	v.mu.Unlock()
	if deferred {
		return
	}

	var src chatTimelineSource
	var stamp chatSourceStamp
	var divider chatUnreadDivider
	froze := false
	unchanged := false
	v.host.chatStore().WithRLock(func(st *state.Store) {
		src, stamp = readRoomSourceLocked(st, rid)
		if needDivider && len(st.Timelines[rid]) > 0 {
			divider, froze = unreadDividerLocked(st, rid), true
		}
		if prevStamp.valid && prevStamp == stamp && !froze {
			unchanged = true
			return
		}
		if src.FocusedSession != 0 {
			if ft := st.FocusedTimelines[rid]; ft != nil && len(ft.Messages) > 0 {
				src.Raw = slices.Clone(ft.Messages)
			}
		} else if tl := st.Timelines[rid]; len(tl) > 0 {
			src.Raw = slices.Clone(tl)
		}
		src.Threads = maps.Clone(st.Threads[rid])
		src.ThreadUnread = maps.Clone(st.ThreadUnread[rid])
	})
	if unchanged {
		return
	}
	if froze {
		v.mu.Lock()
		if v.dividerRoom != rid {
			v.dividerRoom, v.divider = rid, divider
		}
		v.mu.Unlock()
	}
	model := v.buildModel(src)
	if cx != nil {
		cx.Untrack(func() { v.ApplyModel(cx, model) })
	} else {
		v.ApplyModel(cx, model)
	}
}

// unreadDividerLocked freezes rid's unread divider after its effective last
// read message, or returns none when the room has nothing unread.
func unreadDividerLocked(st *state.Store, rid id.RoomID) chatUnreadDivider {
	count, lastReadID := st.UnreadSummaryLocked(rid)
	if count == 0 {
		return chatUnreadDivider{}
	}
	if idx := st.MessageIndexLocked(rid, lastReadID); idx >= 0 {
		return chatUnreadDivider{AfterID: lastReadID, AfterTS: st.Timelines[rid][idx].Timestamp}
	}
	pos := st.ReadPositions[rid]
	return chatUnreadDivider{AfterID: pos.EventID, AfterTS: pos.Timestamp}
}

// buildModel compiles src with the unread divider frozen for its room.
func (v *chatView) buildModel(src chatTimelineSource) *chatTimelineModel {
	v.mu.Lock()
	if v.dividerRoom == src.RoomID {
		src.UnreadDivider = v.divider
	}
	v.mu.Unlock()
	return buildChatTimelineModel(src)
}

// ApplyModel applies a newly compiled chatTimelineModel and runs one-shot
// room restoration or live incoming-message auto-follow.
func (v *chatView) ApplyModel(cx *core.Scope, model *chatTimelineModel) {
	if model == nil || model.Source.RoomID == "" {
		v.ResetForRoom("")
		return
	}
	rid := model.Source.RoomID
	if model.Len() == 0 {
		v.mu.Lock()
		if v.roomID != rid || v.focusedSession != model.Source.FocusedSession {
			v.resetRoomStateLocked(rid)
			v.focusedSession = model.Source.FocusedSession
		}
		v.lastStamp = stampFromSource(model.Source)
		v.mu.Unlock()
		v.installModel(model, false)
		return
	}

	if model.Source.FocusedSession != 0 {
		v.mu.Lock()
		if v.roomID != rid {
			v.resetRoomStateLocked(rid)
		}
		switched := v.focusedSession != model.Source.FocusedSession
		v.focusedSession = model.Source.FocusedSession
		v.restored = true
		v.pendingRestore = false
		if v.mode == chatModeFollowBottom {
			v.mode = chatModeFreeScroll
		}
		v.lastStamp = stampFromSource(model.Source)
		markerFocus := switched && v.markerFocusPending
		if markerFocus {
			v.markerFocusPending = false
		}
		v.mu.Unlock()

		target := model.Source.FocusTargetID
		if markerFocus {
			model = v.withMarkerDivider(model, target)
		}
		v.installModel(model, false)
		switch {
		case markerFocus:
			v.scrollToDivider(model, target)
		case switched && target != "":
			if idx := model.IndexByEventID(target); idx >= 0 {
				v.ScrollToIndexAt(idx, 0.4, 0, false, false)
				if v.host != nil {
					v.host.highlightMessage(target)
				}
			}
		}
		v.syncAwayFromBottom()
		return
	}

	var tailID id.EventID
	var ownTail bool
	if model.LatestReal != nil {
		tailID = model.LatestReal.EventID
		ownTail = model.LatestReal.IsPending
		if !ownTail && model.LatestReal.Sender != "" && v.host != nil && v.host.chatStore() != nil {
			var selfID id.UserID
			v.host.chatStore().WithRLock(func(st *state.Store) {
				selfID = st.Account.UserID
			})
			ownTail = selfID != "" && model.LatestReal.Sender == selfID
		}
	}

	v.mu.Lock()
	if v.roomID != rid {
		v.resetRoomStateLocked(rid)
	}
	if v.focusedSession != 0 {
		v.focusedSession = 0
		v.restored = true
	}
	gen := v.roomGen
	restored := v.restored
	follow := v.isFollowBottomLocked()
	dragging := v.userDragging
	prevTailID := v.lastSeenTailID
	vpReady := v.viewportReady
	if !restored && !vpReady {
		v.pendingRestore = true
	}
	keepBottom := restored && follow && !dragging && (prevTailID == "" || tailID == prevTailID || ownTail)
	v.lastStamp = stampFromSource(model.Source)
	v.mu.Unlock()

	v.prof.Record(uiprof.ActorUI, "scroll.timeline_changed", string(rid), map[string]any{
		"msg_count": model.Len(), "restored": restored, "follow_bottom": follow,
		"viewport_ready": vpReady, "keep_bottom": keepBottom, "tail_id": string(tailID),
	})
	v.installModel(model, keepBottom)

	// Phase 1: One-shot room restore.
	if !restored {
		if !vpReady {
			return
		}
		v.runOneShotRestore(cx, gen, rid, model)
		return
	}

	// Phase 2: Live new message(s) at tail.
	if tailID == "" || tailID == prevTailID {
		return
	}
	v.mu.Lock()
	if v.roomGen != gen {
		v.mu.Unlock()
		return
	}
	v.lastSeenTailID = tailID
	follow, dragging = v.isFollowBottomLocked(), v.userDragging
	v.mu.Unlock()

	if follow && !dragging && v.isChatFocused(cx, rid) {
		v.applyUnreadAutoFollow(cx, gen, rid)
	}
}

// installModel installs model into chatLayout, reconciles scroll position and
// active pin/animation/anchor invariants, publishes the mounted window, and
// issues any required ScrollTo or pagination load.
func (v *chatView) installModel(model *chatTimelineModel, keepBottom bool) {
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	prevModel := v.model
	oldCount := prevModel.Len()
	rid := model.Source.RoomID
	sameRoom := v.roomID == rid && v.focusedSession == model.Source.FocusedSession
	if !sameRoom {
		v.resetRoomStateLocked(rid)
		v.focusedSession = model.Source.FocusedSession
		v.lastStamp = stampFromSource(model.Source)
	}
	sameTimeline := sameRoom && (prevModel == nil || (prevModel.Source.RoomID == rid && prevModel.Source.FocusedSession == model.Source.FocusedSession))

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sameTimeline && ((v.mode != chatModePinned && !keepBottom) || v.mode == chatModeAnimatingJump) {
		anchorKey, anchorScreenY, hasAnchor = v.layout.TopAnchor(v.scrollY)
	}

	v.model = model
	v.layout.SetModel(model, !sameTimeline)

	prevTargetTopSpacer := v.targetTopSpacer
	lastPlatY, hasPlat := v.lastPlatformY, v.hasPlatformScroll
	anchorShift, scrollTo, scrollToAnim, scheduleRetarget := v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
		hasAnchor:       hasAnchor,
		anchorKey:       anchorKey,
		anchorScreenY:   anchorScreenY,
		keepBottom:      keepBottom,
		clampIfNoAnchor: true,
	})

	prof := v.prof
	totalH := v.layout.TotalHeight()
	curY := v.scrollY
	hasPin := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	win := v.layout.ComputeWindow(v.scrollY)
	loadMore := v.loadMoreAtTopLocked("SetMessages")
	loadMoreEnd := v.loadMoreAtEndLocked("SetMessages")
	v.mu.Unlock()

	if prof != nil {
		visCount := 0
		if win.First >= 0 && win.Last >= win.First {
			visCount = win.Last - win.First + 1
		}
		prof.NoteSetMessages(string(rid), model.Len(), float32(win.TopSpacer), float32(win.BottomSpacer), float32(curY))
		prof.Record(uiprof.ActorUI, "vlist.set_messages", string(rid), map[string]any{
			"old_count": oldCount, "new_count": model.Len(), "same_room": sameRoom,
			"keep_bottom": keepBottom, "has_pin": hasPin, "total_h": float32(totalH),
			"top_spacer": float32(win.TopSpacer), "prev_top_spacer": float32(prevTargetTopSpacer),
			"bot_spacer": float32(win.BottomSpacer), "vis_first": win.First, "vis_last": win.Last,
			"vis_count": visCount, "scroll_y": float32(curY), "will_scroll": scrollTo != nil,
			"has_anchor": hasAnchor, "anchor_key": anchorKey, "anchor_screen_y": float32(anchorScreenY),
			"anchor_shift": float32(anchorShift), "has_platform_scroll": hasPlat,
			"last_platform_y": float32(lastPlatY),
		})
	}

	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "SetMessages", rid, *scrollTo, scrollToAnim, !scrollToAnim, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

func (v *chatView) runOneShotRestore(cx *core.Scope, gen uint64, rid id.RoomID, model *chatTimelineModel) {
	if v.host == nil || v.host.chatStore() == nil || model == nil || model.Len() == 0 {
		return
	}
	var pos state.ReadPosition
	var hasPos bool
	var unread int
	var lastReadEvID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) {
		pos, hasPos = st.ReadPositions[rid]
		unread, lastReadEvID = st.UnreadSummaryLocked(rid)
	})

	anchorIdx := model.IndexByEventID(pos.ScrollAnchorID)
	savedReadIdx := model.IndexByEventID(pos.EventID)
	lastReadIdx := model.IndexByEventID(lastReadEvID)
	if lastReadIdx < 0 && savedReadIdx >= 0 {
		lastReadIdx = savedReadIdx
	}

	hasContextLoader := v.loadMessageContextFn != nil || v.host.chatMatrix() != nil
	if pos.ScrollAnchorID != "" && anchorIdx < 0 && hasContextLoader {
		v.loadAnchorContextAsync(cx, gen, rid, normalizeAnchorEventID(pos.ScrollAnchorID))
		return
	}
	if hasPos && model.Len() < chatMinHydrationMsgCount &&
		((pos.ScrollAnchorID != "" && anchorIdx < 0) || (pos.EventID != "" && savedReadIdx < 0)) {
		v.prof.Record(uiprof.ActorUI, "scroll.restore_deferred", string(rid), map[string]any{
			"reason": "hydration_stub", "msg_count": model.Len(),
			"anchor_id": string(pos.ScrollAnchorID), "read_id": string(pos.EventID),
		})
		return
	}

	v.restoreOrFocusMarker(cx, gen, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model)
}

// restoreOrFocusMarker runs the one-shot restore, first loading the history
// around the unread divider when many messages are unread and the divider
// lies outside the loaded window.
func (v *chatView) restoreOrFocusMarker(
	cx *core.Scope, gen uint64, rid id.RoomID,
	pos state.ReadPosition, hasPos bool, anchorIdx, unread, lastReadIdx int, model *chatTimelineModel,
) {
	savedAnchor := pos.ScrollAnchorID != "" && anchorIdx >= 0
	if !savedAnchor && unread >= chatAutoFollowMaxUnread && model.UnreadDividerRow < 0 && lastReadIdx < 0 {
		marker := pos.EventID
		v.mu.Lock()
		if v.dividerRoom == rid {
			marker = v.divider.AfterID
		}
		v.mu.Unlock()
		if marker != "" && v.focusReadMarkerAsync(cx, gen, rid, marker) {
			return
		}
	}
	v.applyOneShotRestore(cx, gen, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model)
}

// focusReadMarkerAsync loads the history around marker as a focused timeline,
// which ApplyModel then scrolls to the unread divider. It reports whether the
// restore now waits for that load.
func (v *chatView) focusReadMarkerAsync(cx *core.Scope, gen uint64, rid id.RoomID, marker id.EventID) bool {
	loader := v.focusReadMarkerFn
	if loader == nil && v.host != nil && v.host.chatMatrix() != nil {
		loader = v.host.chatMatrix().FocusReadMarker
	}
	postCx := v.rootScope(cx)
	if loader == nil || postCx == nil {
		return false
	}
	v.mu.Lock()
	if v.markerFocusPending {
		v.mu.Unlock()
		return true
	}
	if v.roomGen != gen || v.restored || v.userDragging {
		v.mu.Unlock()
		return false
	}
	v.cancelJumpLocked()
	ctx, cancel := context.WithCancel(context.Background())
	v.markerFocusPending = true
	v.jumpCancel = cancel
	seq := v.jumpSeq
	v.mu.Unlock()
	v.prof.Record(uiprof.ActorUI, "scroll.restore_marker_focus", string(rid), map[string]any{"marker": string(marker)})

	go func() {
		defer cancel()
		resolved, found := loader(ctx, rid, marker)
		postCx.Post(func() {
			v.mu.Lock()
			waiting := v.jumpSeq == seq && v.markerFocusPending && v.roomGen == gen
			if waiting {
				v.markerFocusPending = false
				v.jumpCancel = nil
				v.restored = true
				v.pendingRestore = false
			}
			model := v.model
			v.mu.Unlock()
			if !waiting || model == nil {
				return
			}
			if !found {
				// Stay as close to the unread messages as the window allows.
				v.ScrollToIndexAt(0, 0, 0, false, false)
				v.syncAwayFromBottom()
				if v.host != nil {
					v.host.showToast(locales.ChatUnreadLoadFailed(postCx))
				}
				return
			}
			// The marker resolved inside the live window, so no focused
			// timeline arrived to consume the pending scroll.
			model = v.withMarkerDivider(model, resolved)
			v.installModel(model, false)
			v.scrollToDivider(model, resolved)
		})
	}()
	return true
}

// withMarkerDivider returns model with the unread divider placed just above
// resolved, the rendered message a non-rendered read marker resolved to, when
// the frozen divider found no place in model.
func (v *chatView) withMarkerDivider(model *chatTimelineModel, resolved id.EventID) *chatTimelineModel {
	if model == nil || model.UnreadDividerRow >= 0 {
		return model
	}
	raw := model.Source.Raw
	idx := state.MessageIndexInSlice(raw, resolved)
	prev := -1
	for k := idx - 1; k >= 0; k-- {
		if raw[k] != nil {
			prev = k
			break
		}
	}
	if prev < 0 {
		return model
	}
	v.mu.Lock()
	ok := v.dividerRoom == model.Source.RoomID
	if ok {
		v.divider = chatUnreadDivider{AfterID: raw[prev].EventID, AfterTS: raw[prev].Timestamp}
	}
	v.mu.Unlock()
	if !ok {
		return model
	}
	return v.buildModel(model.Source)
}

// scrollToDivider pins model's unread divider, or resolved when model has
// none, at the reading position.
func (v *chatView) scrollToDivider(model *chatTimelineModel, resolved id.EventID) {
	idx := model.UnreadDividerRow
	if idx < 0 {
		idx = model.IndexByEventID(resolved)
	}
	if idx >= 0 {
		v.ScrollToIndexAt(idx, chatUnreadDividerViewPos, 0, false, false)
	}
	v.syncAwayFromBottom()
}

func (v *chatView) loadAnchorContextAsync(cx *core.Scope, gen uint64, rid id.RoomID, anchorTarget id.EventID) {
	v.mu.Lock()
	already := v.anchorLoadingGen == gen
	if !already && v.roomGen == gen && !v.restored {
		v.anchorLoadingGen = gen
	}
	loader := v.loadMessageContextFn
	v.mu.Unlock()
	if already {
		return
	}
	if loader == nil && v.host != nil && v.host.chatMatrix() != nil {
		loader = v.host.chatMatrix().LoadMessageContext
	}
	if loader == nil {
		return
	}
	postCx := v.rootScope(cx)
	go func() {
		found := loader(context.Background(), rid, anchorTarget)
		if postCx == nil {
			return
		}
		postCx.Post(func() {
			v.mu.Lock()
			if v.anchorLoadingGen == gen {
				v.anchorLoadingGen = 0
			}
			stillWaiting := v.roomGen == gen && !v.restored && !v.userDragging
			v.mu.Unlock()
			if !stillWaiting || v.host == nil || v.host.chatStore() == nil {
				return
			}

			var pos state.ReadPosition
			var hasPos bool
			var unread int
			var lastReadEvID id.EventID
			var src chatTimelineSource
			v.host.chatStore().WithRLock(func(st *state.Store) {
				pos, hasPos = st.ReadPositions[rid]
				unread, lastReadEvID = st.UnreadSummaryLocked(rid)
				src, _ = readRoomSourceLocked(st, rid)
				if tl := st.Timelines[rid]; len(tl) > 0 {
					src.FocusedSession = 0
					src.HasEndFooter = false
					src.Raw = slices.Clone(tl)
				}
			})

			model := v.buildModel(src)
			if model.Len() > 0 {
				v.mu.Lock()
				if v.roomGen != gen || v.restored || v.userDragging {
					v.mu.Unlock()
					return
				}
				v.lastStamp = stampFromSource(src)
				v.mu.Unlock()
				v.installModel(model, false)
			}

			anchorIdx := model.IndexByEventID(pos.ScrollAnchorID)
			lastReadIdx := model.IndexByEventID(lastReadEvID)
			if lastReadIdx < 0 && pos.EventID != "" {
				lastReadIdx = model.IndexByEventID(pos.EventID)
			}
			if !found || anchorIdx < 0 {
				pos.ScrollAnchorID, pos.ScrollAnchorOffset, anchorIdx = "", 0, -1
			}
			v.restoreOrFocusMarker(postCx, gen, rid, pos, hasPos, anchorIdx, unread, lastReadIdx, model)
		})
	}()
}

func (v *chatView) applyUnreadAutoFollow(cx *core.Scope, gen uint64, rid id.RoomID) {
	if v.host == nil || v.host.chatStore() == nil {
		return
	}
	var unread int
	var lastReadEvID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) {
		unread, lastReadEvID = st.UnreadSummaryLocked(rid)
	})
	if unread == 0 {
		return
	}
	if unread < chatAutoFollowMaxUnread {
		v.ScrollToBottomAndMarkRead(cx, rid, true)
		return
	}
	v.mu.Lock()
	if v.roomGen != gen || v.model == nil {
		v.mu.Unlock()
		return
	}
	lastReadIdx := v.model.IndexByEventID(lastReadEvID)
	v.mu.Unlock()
	if lastReadIdx >= 0 {
		v.ScrollToIndexAt(lastReadIdx, 1.0, 0, false, false)
	}
}

func (v *chatView) applyOneShotRestore(
	cx *core.Scope, gen uint64, rid id.RoomID,
	pos state.ReadPosition, hasPos bool, anchorIdx, unread, lastReadIdx int, model *chatTimelineModel,
) {
	latest := model.LatestReal
	v.mu.Lock()
	if v.roomGen != gen || v.restored || v.userDragging || v.markerFocusPending {
		v.mu.Unlock()
		return
	}
	v.restored = true
	v.pendingRestore = false
	if latest != nil {
		v.lastSeenTailID = latest.EventID
	}
	v.mu.Unlock()

	logRestore := func(branch string, extra map[string]any) {
		extra["branch"], extra["unread"] = branch, unread
		v.prof.Record(uiprof.ActorUI, "scroll.restore", string(rid), extra)
	}

	switch {
	case pos.ScrollAnchorID != "" && anchorIdx >= 0:
		logRestore("saved_anchor", map[string]any{"anchor_idx": anchorIdx, "anchor_id": string(pos.ScrollAnchorID), "anchor_offset": pos.ScrollAnchorOffset})
		v.ScrollToIndexAt(anchorIdx, 0, -core.Points(pos.ScrollAnchorOffset), false, false)
	case unread >= chatAutoFollowMaxUnread && model.UnreadDividerRow >= 0:
		logRestore("unread_divider", map[string]any{"divider_idx": model.UnreadDividerRow})
		v.ScrollToIndexAt(model.UnreadDividerRow, chatUnreadDividerViewPos, 0, false, false)
	case unread >= chatAutoFollowMaxUnread && lastReadIdx >= 0:
		logRestore("unread_marker", map[string]any{"last_read_idx": lastReadIdx})
		v.ScrollToIndexAt(lastReadIdx, 1.0, 0, false, false)
	case unread > 0 && unread < chatAutoFollowMaxUnread && v.isChatFocused(cx, rid):
		logRestore("unread_auto_follow", map[string]any{})
		v.ScrollToBottomAndMarkRead(cx, rid, false)
	case unread > 0 && unread < chatAutoFollowMaxUnread && lastReadIdx >= 0:
		logRestore("unread_unfocused", map[string]any{"last_read_idx": lastReadIdx})
		v.ScrollToIndexAt(lastReadIdx, 1.0, 0, false, false)
	default:
		logRestore("bottom", map[string]any{"has_pos": hasPos})
		v.ScrollToEnd(false, true)
		if !hasPos && latest != nil && v.isChatFocused(cx, rid) {
			v.markRoomReadUpTo(rid, latest, true)
		}
	}
	v.syncAwayFromBottom()
}

// OnFocusRegained applies the < 8 auto-follow vs >= 8 boundary rule when
// Crychic regains window focus while resting at the bottom.
func (v *chatView) OnFocusRegained(cx *core.Scope, rid id.RoomID) {
	if rid == "" {
		return
	}
	v.mu.Lock()
	gen := v.roomGen
	ok := v.roomID == rid && v.focusedSession == 0 && v.restored && v.isFollowBottomLocked() && !v.userDragging
	v.mu.Unlock()
	if ok {
		v.applyUnreadAutoFollow(cx, gen, rid)
	}
}

// OnLayout records viewport dimensions and kicks off any deferred restore.
func (v *chatView) OnLayout(cx *core.Scope, b core.Bounds) {
	if b.Size.Height <= 0 {
		return
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	wasReady := v.viewportReady
	v.viewportReady = true
	needRestore := !v.restored && v.pendingRestore && v.model.Len() > 0
	keepBottom := v.restored && v.isFollowBottomLocked()
	roomID, prof := v.roomID, v.prof

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if v.model.Len() > 0 && ((v.mode != chatModePinned && !keepBottom) || v.mode == chatModeAnimatingJump) {
		anchorKey, anchorScreenY, hasAnchor = v.layout.TopAnchor(v.scrollY)
	}

	_, sizeChanged := v.layout.SetViewport(b.Size.Width, b.Size.Height)
	if sizeChanged && v.model.Len() > 0 {
		_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
			hasAnchor:         hasAnchor,
			anchorKey:         anchorKey,
			anchorScreenY:     anchorScreenY,
			keepBottom:        keepBottom,
			clampIfNoAnchor:   true,
			issueAnchorScroll: true,
		})
	}
	totalH, hasPost := v.layout.TotalHeight(), v.postFn != nil
	var loadMore, loadMoreEnd func()
	if sizeChanged {
		loadMore = v.loadMoreAtTopLocked("OnViewportLayout")
		loadMoreEnd = v.loadMoreAtEndLocked("OnViewportLayout")
	}
	v.mu.Unlock()

	if sizeChanged {
		prof.NoteViewportLayout(string(roomID), float32(b.Size.Width), float32(b.Size.Height), keepBottom)
		v.publishWindow()
	}
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		if hasPost {
			v.scheduleSync()
		} else {
			v.applyScrollTo(prof, "OnViewportLayout", roomID, *scrollTo, scrollToAnim, !scrollToAnim, map[string]any{"total_h": float32(totalH)})
		}
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}

	if !wasReady && needRestore {
		if postCx := v.rootScope(cx); postCx != nil {
			postCx.Post(func() {
				v.mu.Lock()
				stillNeed := !v.restored && v.focusedSession == 0 && v.model.Len() > 0
				gen, rid, m := v.roomGen, v.roomID, v.model
				v.mu.Unlock()
				if stillNeed {
					v.runOneShotRestore(postCx, gen, rid, m)
				}
			})
		}
	}
}

// OnLanguageChanged drops unmounted row heights after a live locale switch
// while preserving the current scroll anchor or bottom-follow state.
func (v *chatView) OnLanguageChanged() {
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	if v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	keepBottom := v.restored && v.isFollowBottomLocked()
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if (v.mode != chatModePinned && !keepBottom) || v.mode == chatModeAnimatingJump {
		anchorKey, anchorScreenY, hasAnchor = v.layout.TopAnchor(v.scrollY)
	}
	v.layout.InvalidateUnmountedHeights()
	_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
		hasAnchor:       hasAnchor,
		anchorKey:       anchorKey,
		anchorScreenY:   anchorScreenY,
		keepBottom:      keepBottom,
		clampIfNoAnchor: true,
	})
	prof, roomID := v.prof, v.roomID
	v.mu.Unlock()

	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "vlist.invalidate_heights", roomID, *scrollTo, scrollToAnim, !scrollToAnim, nil)
	}
}

// OnRowMeasured records a mounted row's laid-out height in O(log N) and
// reconciles scrollY for active pins, bottom-follow, or above-viewport growth.
func (v *chatView) OnRowMeasured(key string, originY, h core.Points) {
	if key == "" || h <= 0 {
		return
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if v.model == nil {
		v.mu.Unlock()
		return
	}
	idx := v.model.IndexByKey(key)
	if idx < 0 {
		v.mu.Unlock()
		return
	}
	prevH := v.layout.RowHeight(idx)
	if math.Abs(float64(h-prevH)) < float64(chatHeightEpsilon) {
		v.layout.MeasureRow(key, h)
		if v.mode == chatModePinned && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
		v.mu.Unlock()
		prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
		return
	}

	keepBottom := v.restored && v.isFollowBottomLocked()
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if (v.mode != chatModePinned && !keepBottom) || v.mode == chatModeAnimatingJump {
		anchorKey, anchorScreenY, hasAnchor = v.layout.TopAnchor(v.scrollY)
		if hasAnchor && v.model.IndexByKey(anchorKey) <= idx {
			hasAnchor = false
		}
	}

	v.layout.MeasureRow(key, h)
	_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileScrollAfterLayoutLocked(chatLayoutReconcile{
		hasAnchor:        hasAnchor,
		anchorKey:        anchorKey,
		anchorScreenY:    anchorScreenY,
		keepBottom:       keepBottom,
		settlePinIfReady: true,
	})
	totalH, hasPost := v.layout.TotalHeight(), v.postFn != nil
	loadMore := v.loadMoreAtTopLocked("OnRowMeasured")
	loadMoreEnd := v.loadMoreAtEndLocked("OnRowMeasured")
	v.mu.Unlock()

	prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		if hasPost {
			v.scheduleSync()
		} else {
			v.applyScrollTo(prof, "OnRowMeasured", roomID, *scrollTo, scrollToAnim, false, map[string]any{"key": key, "idx": idx, "total_h": float32(totalH)})
		}
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

// OnScroll processes native core.Scroll events directly against chatView's
// single authoritative model.
func (v *chatView) OnScroll(cx *core.Scope, ev core.ScrollEvent) {
	if ev.Stale {
		v.mu.Lock()
		scrollY, rid := v.scrollY, v.roomID
		v.mu.Unlock()
		if diff := ev.Offset.Y - scrollY; diff < -1 || diff > 1 {
			v.prof.Record(uiprof.ActorPlatform, "platform.scroll_stale", string(rid), map[string]any{
				"offset_y":   float32(ev.Offset.Y),
				"content_h":  float32(ev.ContentSize.Height),
				"viewport_h": float32(ev.Size.Height),
			})
		}
		return
	}

	var fallbackRoomID id.RoomID
	if v.host != nil && v.host.chatSelectedRoomSignal() != nil {
		fallbackRoomID = v.host.chatSelectedRoomSignal().GetUntracked()
	}

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if roomID == "" {
		roomID = fallbackRoomID
	}
	expectedQueued := 0
	if v.hasExpectedY {
		expectedQueued = 1
	}
	if ev.Size.Height > 0 {
		v.layout.viewportH = ev.Size.Height
	}
	v.lastPlatformY, v.hasPlatformScroll = ev.Offset.Y, true

	var isEcho bool
	var settleSync bool
	var settleTo *core.Points
	switch {
	case v.hasExpectedY && math.Abs(float64(ev.Offset.Y-v.expectedY)) <= 2:
		isEcho, v.hasExpectedY = true, false
		v.scrollY = v.layout.ClampY(ev.Offset.Y)
	case v.mode == chatModeAnimatingJump:
		y := v.layout.ClampY(ev.Offset.Y)
		v.scrollY = y
		arrived := math.Abs(float64(ev.Offset.Y-v.anim.targetY)) <= 2 ||
			math.Abs(float64(y-v.anim.targetY)) <= 2
		if arrived {
			isEcho = true
			v.mode = chatModePinned
			v.anim = chatAnimState{}
			if target, ok := v.targetForPinLocked(); ok && math.Abs(float64(target-v.scrollY)) >= float64(chatHeightEpsilon) {
				if v.postFn != nil {
					settleSync = true
				} else if stY, hasRef := v.issueScrollToLocked(target, false); hasRef {
					settleTo = &stY
				}
			} else if v.layout.ViewportMeasured(v.scrollY) {
				v.settlePinLocked()
			}
		} else if v.anim.acceptOffset(ev.Offset.Y) {
			isEcho = true
		} else {
			v.mode = chatModeFreeScroll
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.hasExpectedY, v.needsSync, v.userMoved = false, false, true
			v.syncSeq++
			v.noteUserScroll()
		}
	default:
		v.hasExpectedY, v.needsSync, v.userMoved = false, false, true
		v.syncSeq++
		v.noteUserScroll()
		v.scrollY = v.layout.ClampY(ev.Offset.Y)
		if v.mode == chatModePinned {
			v.mode = chatModeFreeScroll
			v.pin = chatPinTarget{}
		} else if v.mode == chatModePageScroll && !v.pageInFlightAtLocked(v.scrollY) {
			v.mode = chatModeFreeScroll
			v.page = chatPageState{}
		}
	}

	pinActive := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	var topEvID string
	var topOff float32
	if _, evID, off, ok := v.layout.TopPosition(v.scrollY); ok {
		topEvID, topOff = string(evID), float32(off)
	}
	_, lastVis, visOK := v.layout.ViewableRange(v.scrollY)
	var lastVisReadMsg *state.Message
	var lastVisAtEnd bool
	var latestReal *state.Message
	if v.model != nil {
		latestReal = v.model.LatestReal
		if visOK && lastVis >= 0 && lastVis < v.model.Len() {
			lastVisReadMsg = v.model.Rows[lastVis].ReadMsg
			lastVisAtEnd = lastVis >= v.model.Len()-1
		}
	}

	var focused, restored, follow, reachedBottom, tryReturnToLive bool
	var pillDay time.Time
	if !isEcho {
		if v.dayPill != nil {
			pillDay = v.dayUnderPillLocked(v.bindCx.WallTime().Location())
		}
		distFromBottom := max(core.Points(0), ev.ContentSize.Height-ev.Size.Height-ev.Offset.Y)
		atBottom := distFromBottom <= chatAtBottomThreshold
		focused = v.focusedSession != 0
		if focused {
			v.restored = true
			if v.mode != chatModePageScroll {
				v.mode = chatModeFreeScroll
			}
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.cancelJumpLocked()
			if atBottom && roomID != "" {
				tryReturnToLive = true
			}
		} else {
			if !atBottom {
				v.restored = true
				if v.mode != chatModePageScroll {
					v.mode = chatModeFreeScroll
				}
				v.pin = chatPinTarget{}
				v.anim = chatAnimState{}
				v.cancelJumpLocked()
			} else if v.restored {
				reachedBottom = !v.isFollowBottomLocked()
				v.mode = chatModeFollowBottom
				v.pin = chatPinTarget{}
				v.anim = chatAnimState{}
				v.page = chatPageState{}
			}
		}
		restored = v.restored
		follow = v.isFollowBottomLocked()
	}

	loadMore := v.loadMoreAtTopLocked("OnPlatformScroll")
	loadMoreEnd := v.loadMoreAtEndLocked("OnPlatformScroll")
	v.mu.Unlock()

	prof.NotePlatformScroll(string(roomID), float32(ev.Offset.Y), float32(ev.ContentSize.Height), float32(ev.Size.Height), isEcho, false, pinActive, expectedQueued, topEvID, topOff)
	v.publishWindow()
	if settleSync {
		v.scheduleSync()
	} else if settleTo != nil {
		v.applyScrollTo(prof, "OnPlatformScroll.settle", roomID, *settleTo, false, false, nil)
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
	if isEcho {
		return
	}
	if !pillDay.IsZero() {
		v.dayPill.Show(pillDay)
	}
	if tryReturnToLive && v.trySeamlessReturnToLive(roomID) {
		return
	}
	if !restored {
		return
	}
	if focused {
		if visOK && lastVisReadMsg != nil && v.isChatFocused(cx, roomID) && v.focusedContinuesReading(roomID) {
			v.markRoomReadUpTo(roomID, lastVisReadMsg, false)
		}
		return
	}

	if !follow && roomID != "" && v.host != nil && v.host.chatStore() != nil {
		if _, evID, off, ok := v.TopPosition(); ok && evID != "" {
			v.setScrollAnchor(roomID, evID, float32(off), false)
		}
	}

	if visOK && lastVisReadMsg != nil && v.isChatFocused(cx, roomID) {
		v.markRoomReadUpTo(roomID, lastVisReadMsg, follow && lastVisAtEnd)
	}

	if reachedBottom && roomID != "" {
		if latestReal == nil && v.host != nil && v.host.chatStore() != nil {
			v.host.chatStore().WithRLock(func(st *state.Store) {
				if tl := st.Timelines[roomID]; len(tl) > 0 {
					latestReal = tl[len(tl)-1]
				}
			})
		}
		if latestReal != nil {
			v.markRoomReadUpTo(roomID, latestReal, true)
		}
	}
}

func (v *chatView) OnMomentumStart() {
	v.mu.Lock()
	rid := v.roomID
	v.mu.Unlock()
	v.prof.Record(uiprof.ActorUser, "user.momentum_start", string(rid), nil)
}

func (v *chatView) OnMomentumEnd() {
	v.mu.Lock()
	rid := v.roomID
	v.mu.Unlock()
	v.prof.Record(uiprof.ActorUser, "user.momentum_end", string(rid), nil)
}

// noteUserScroll counts a user scroll as input for auto-away.
func (v *chatView) noteUserScroll() {
	if v.host != nil {
		v.host.noteInput()
	}
}

// IsDragging reports whether the user is actively dragging the scroll bar or
// scroll view (between OnDragStart and OnDragEnd / OnScrollEnd).
func (v *chatView) IsDragging() bool {
	if v == nil {
		return false
	}
	v.mu.Lock()
	dragging := v.dragging
	v.mu.Unlock()
	return dragging
}

// OnDragStart immediately yields any automatic transition to the user.
func (v *chatView) OnDragStart(roomID id.RoomID) {
	v.prof.Record(uiprof.ActorUser, "user.drag_start", string(roomID), nil)
	v.mu.Lock()
	v.userDragging = true
	v.dragging = true
	v.userMoved = true
	v.noteUserScroll()
	v.restored = true
	v.mode = chatModeFreeScroll
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.needsSync = false
	v.syncSeq++
	v.cancelJumpLocked()
	if v.roomID == "" && roomID != "" {
		v.roomID = roomID
	}
	v.mu.Unlock()
	v.setDragHeld(true)
}

// OnDragEnd releases the store changes held back during the drag.
func (v *chatView) OnDragEnd(roomID id.RoomID, ev core.ScrollEvent) {
	v.prof.Record(uiprof.ActorUser, "user.drag_end", string(roomID), map[string]any{
		"offset_y":  float32(ev.Offset.Y),
		"content_h": float32(ev.ContentSize.Height),
		"stale":     ev.Stale,
	})
	v.mu.Lock()
	v.dragging = false
	v.mu.Unlock()
	v.setDragHeld(false)
}

func (v *chatView) setDragHeld(held bool) {
	if v.dragHeldSig != nil {
		v.dragHeldSig.Set(held)
	}
}

// OnScrollEnd clears dragging, finalizes any interrupted scroll animation,
// snapshots the top-visible anchor, and flushes to SQLite.
func (v *chatView) OnScrollEnd() {
	v.setDragHeld(false)
	v.mu.Lock()
	v.userDragging = false
	v.dragging = false
	rid := v.roomID
	switch v.mode {
	case chatModeAnimatingJump:
		target, ok := v.targetForPinLocked()
		atTarget := math.Abs(float64(v.scrollY-v.anim.targetY)) <= 2 ||
			(ok && math.Abs(float64(v.scrollY-target)) <= 2)
		if atTarget {
			v.mode = chatModePinned
			v.anim = chatAnimState{}
			if (!ok || math.Abs(float64(target-v.scrollY)) < float64(chatHeightEpsilon)) && v.layout.ViewportMeasured(v.scrollY) {
				v.settlePinLocked()
			}
		} else {
			atBottom := v.focusedSession == 0 && max(core.Points(0), v.layout.MaxScrollY()-v.scrollY) <= chatAtBottomThreshold
			if atBottom && v.pin.followOnSettle {
				v.mode = chatModeFollowBottom
			} else {
				v.mode = chatModeFreeScroll
			}
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
			v.needsSync = false
			v.syncSeq++
			v.cancelJumpLocked()
		}
	case chatModePageScroll:
		v.page = chatPageState{}
		atBottom := v.focusedSession == 0 && v.restored && max(core.Points(0), v.layout.MaxScrollY()-v.scrollY) <= chatAtBottomThreshold
		if atBottom {
			v.mode = chatModeFollowBottom
		} else {
			v.mode = chatModeFreeScroll
		}
	}
	v.mu.Unlock()

	v.syncAwayFromBottom()
	v.prof.Record(uiprof.ActorUser, "user.scroll_end", string(rid), nil)
	if rid != "" {
		v.snapshotRoomAnchor(rid, false)
	}
	v.FlushAsync()
}

// PageScroll scrolls the timeline one page up (dir < 0) or down (dir > 0) as
// user input, stepping from the in-flight page target when repeated mid-flight.
func (v *chatView) PageScroll(cx *core.Scope, dir int) {
	if dir == 0 {
		return
	}
	animated := true
	if postCx := v.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}

	v.mu.Lock()
	rid, prof := v.roomID, v.prof
	v.restored = true
	v.userMoved = true
	v.hasExpectedY = false
	v.needsSync = false
	v.syncSeq++
	v.cancelJumpLocked()
	if v.model.Len() == 0 || v.layout.viewportH <= 0 {
		if dir < 0 {
			v.mode = chatModeFreeScroll
			v.pin = chatPinTarget{}
			v.anim = chatAnimState{}
		}
		v.mu.Unlock()
		return
	}
	from := v.scrollY
	if v.pageInFlightLocked(dir) {
		from = v.page.toY
	}
	step := v.layout.viewportH * chatPageFraction
	if dir < 0 {
		step = -step
	}
	target := v.layout.ClampY(from + step)
	moves := math.Abs(float64(target-v.scrollY)) > 1
	v.pin = chatPinTarget{}
	v.anim = chatAnimState{}
	if moves {
		v.mode = chatModePageScroll
		v.page = chatPageState{fromY: v.scrollY, toY: target}
	} else if dir < 0 {
		v.mode = chatModeFreeScroll
		v.page = chatPageState{}
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	prof.Record(uiprof.ActorUser, "user.page_scroll", string(rid), map[string]any{"dir": dir})
	if moves {
		v.applyScrollTo(prof, "ScrollByPage", rid, target, animated, false, map[string]any{
			"dir": dir, "from_y": float32(from), "total_h": float32(totalH),
		})
	}
	v.syncAwayFromBottom()
}

// NudgeScroll scrolls the timeline by deltaY points as user input (used by
// edge auto-scrolling during multi-message drag selection).
func (v *chatView) NudgeScroll(deltaY core.Points) bool {
	if deltaY == 0 {
		return false
	}
	v.mu.Lock()
	rid, prof := v.roomID, v.prof
	if v.model.Len() == 0 || v.layout.viewportH <= 0 {
		v.mu.Unlock()
		return false
	}
	v.restored = true
	v.userMoved = true
	v.hasExpectedY = false
	v.needsSync = false
	v.syncSeq++
	v.cancelJumpLocked()
	target := v.layout.ClampY(v.scrollY + deltaY)
	moves := math.Abs(float64(target-v.scrollY)) > 0.5
	if moves {
		v.mode = chatModeFreeScroll
		v.pin = chatPinTarget{}
		v.anim = chatAnimState{}
		v.page = chatPageState{}
		v.scrollY = target
	}
	v.mu.Unlock()
	if !moves {
		return false
	}
	v.applyScrollTo(prof, "SelectAutoScroll", rid, target, false, false, nil)
	v.syncAwayFromBottom()
	return true
}

// ClearPin cancels any active programmatic pin or animated jump.
func (v *chatView) ClearPin() {
	v.mu.Lock()
	if v.mode == chatModePinned || v.mode == chatModeAnimatingJump {
		v.mode = chatModeFreeScroll
		v.pin = chatPinTarget{}
		v.anim = chatAnimState{}
	}
	v.needsSync = false
	v.userMoved = true
	v.syncSeq++
	v.mu.Unlock()
}

// ScrollToIndexAt pins row index at viewPos (0=top, 1=bottom) shifted by
// viewOffset. Long animated jumps (> 2 viewports) automatically downgrade to an
// instant commit so rows do not churn every animation frame.
func (v *chatView) ScrollToIndexAt(index int, viewPos float32, viewOffset core.Points, animated, followOnSettle bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	index = max(0, min(index, v.model.Len()-1))
	v.mode = chatModePinned
	v.pin = chatPinTarget{
		key:            v.model.Rows[index].Key,
		rowHint:        index,
		viewPos:        viewPos,
		viewOffset:     viewOffset,
		followOnSettle: followOnSettle && v.focusedSession == 0,
	}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	v.userMoved = true

	var targetY core.Points
	var ok bool
	if target, valid := v.targetForPinLocked(); valid {
		animated = v.shouldAnimateLocked(target, animated)
		targetY, ok = v.issueScrollToLocked(target, animated)
		if !animated && v.layout.ViewportMeasured(v.scrollY) {
			v.settlePinLocked()
		}
	} else {
		animated = false
	}
	pinKey := v.pin.key
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	if !animated {
		v.publishWindow()
	} else {
		v.syncAwayFromBottom()
	}
	if ok {
		v.applyScrollTo(prof, "ScrollToIndexAt", roomID, targetY, animated, !animated, map[string]any{
			"index": index, "key": pinKey, "view_pos": viewPos, "view_offset": float32(viewOffset), "total_h": float32(totalH),
		})
	}
}

// ScrollToEnd scrolls to the bottom of the timeline.
func (v *chatView) ScrollToEnd(animated, followOnSettle bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.mode = chatModePinned
	v.pin = chatPinTarget{
		end:            true,
		followOnSettle: followOnSettle && v.focusedSession == 0,
	}
	v.anim = chatAnimState{}
	v.page = chatPageState{}
	target := v.layout.MaxScrollY()
	animated = v.shouldAnimateLocked(target, animated)
	targetY, ok := v.issueScrollToLocked(target, animated)
	if !animated && v.layout.ViewportMeasured(v.scrollY) {
		v.settlePinLocked()
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	if !animated {
		v.publishWindow()
	} else {
		v.syncAwayFromBottom()
	}
	if ok {
		v.applyScrollTo(prof, "ScrollToEnd", roomID, targetY, animated, !animated, map[string]any{"total_h": float32(totalH)})
	}
}

// SyncScrollTo re-issues the current pinned/animated/target ScrollTo once
// native layout commits the spacer and row content heights.
func (v *chatView) SyncScrollTo() {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.needsSync = false
	if v.model.Len() == 0 {
		v.mu.Unlock()
		return
	}
	hadPin := v.mode == chatModePinned || v.mode == chatModeAnimatingJump
	animating := v.mode == chatModeAnimatingJump
	desired, hasDesired := v.scrollY, true
	if hadPin {
		desired, hasDesired = v.targetForPinLocked()
	}
	var targetY core.Points
	var ok bool
	var animated bool
	if hasDesired {
		desired = v.layout.ClampY(desired)
		if animating {
			if math.Abs(float64(desired-v.anim.targetY)) > 2 {
				animated = v.shouldAnimateLocked(desired, true)
				targetY, ok = v.issueScrollToLocked(desired, animated)
				if !animated && v.layout.ViewportMeasured(v.scrollY) {
					v.settlePinLocked()
				}
			}
		} else {
			alreadyThere := v.hasPlatformScroll && math.Abs(float64(v.lastPlatformY-desired)) <= 1.0
			if !alreadyThere {
				targetY, ok = v.issueScrollToLocked(desired, false)
			}
		}
	}
	totalH := v.layout.TotalHeight()
	v.mu.Unlock()

	if ok && !animated {
		v.publishWindow()
	}
	if ok {
		v.applyScrollTo(prof, "SyncScrollTo", roomID, targetY, animated, false, map[string]any{"had_pin": hadPin, "total_h": float32(totalH)})
	}
}

// trySeamlessReturnToLive exits focused mode into the live timeline when
// forward pagination has caught up and the top visible event exists in live.
func (v *chatView) trySeamlessReturnToLive(roomID id.RoomID) bool {
	if v.host == nil || v.host.chatStore() == nil {
		return false
	}
	_, topID, topOff, ok := v.TopPosition()
	if !ok || topID == "" {
		return false
	}
	switched, caughtUp := v.promoteFocusedToLive(roomID, topID)
	if !switched {
		return false
	}
	var liveSrc chatTimelineSource
	v.host.chatStore().WithRLock(func(st *state.Store) {
		liveSrc, _ = readRoomSourceLocked(st, roomID)
		liveSrc.Raw = slices.Clone(st.Timelines[roomID])
	})

	liveModel := v.buildModel(liveSrc)
	liveTopIdx := liveModel.IndexByEventID(topID)
	if liveTopIdx < 0 {
		return false
	}

	v.mu.Lock()
	v.focusedSession = 0
	v.restored = true
	v.lastStamp = stampFromSource(liveSrc)
	if liveModel.LatestReal != nil {
		v.lastSeenTailID = liveModel.LatestReal.EventID
	}
	if caughtUp {
		v.mode = chatModeFollowBottom
	} else {
		v.mode = chatModeFreeScroll
	}
	v.mu.Unlock()

	v.installModel(liveModel, false)
	if caughtUp {
		v.ScrollToEnd(false, true)
		if liveModel.LatestReal != nil && v.isChatFocused(v.rootScope(nil), roomID) {
			v.markRoomReadUpTo(roomID, liveModel.LatestReal, true)
		}
	} else {
		v.ScrollToIndexAt(liveTopIdx, 0, -topOff, false, false)
	}
	v.syncAwayFromBottom()
	if v.host.chatRevSignal() != nil {
		v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
	}
	return true
}

// ScrollToBottomAndMarkRead smoothly scrolls to the live bottom (respecting
// ReduceMotion), exits any focused history view, and marks the room read.
func (v *chatView) ScrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	var exitedFocused bool
	var liveSrc chatTimelineSource
	var latest *state.Message
	if v.host != nil && v.host.chatStore() != nil {
		exitedFocused = v.clearFocusedTimeline(roomID)
		v.host.chatStore().WithRLock(func(st *state.Store) {
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latest = tl[len(tl)-1]
				if exitedFocused {
					liveSrc, _ = readRoomSourceLocked(st, roomID)
					liveSrc.Raw = slices.Clone(tl)
				}
			}
		})
	}

	v.mu.Lock()
	v.focusedSession = 0
	v.restored = true
	v.cancelJumpLocked()
	if latest != nil {
		v.lastSeenTailID = latest.EventID
	}
	v.mu.Unlock()

	if exitedFocused {
		animated = false
		liveModel := v.buildModel(liveSrc)
		v.mu.Lock()
		v.lastStamp = stampFromSource(liveSrc)
		v.mu.Unlock()
		v.installModel(liveModel, false)
		if v.host != nil && v.host.chatRevSignal() != nil {
			v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
		}
	}

	if postCx := v.rootScope(cx); postCx != nil && postCx.Env().ReduceMotion() {
		animated = false
	}
	v.ScrollToEnd(animated, true)

	if latest != nil {
		v.markRoomReadUpTo(roomID, latest, true)
	}
}

// JumpToMessage scrolls to eventID in roomID (loading a detached /context
// timeline when outside the loaded window) and highlights it briefly.
func (v *chatView) JumpToMessage(roomID id.RoomID, eventID id.EventID) {
	if eventID == "" || v.host == nil {
		return
	}
	if roomID == "" && v.host.chatSelectedRoomSignal() != nil {
		roomID = v.host.chatSelectedRoomSignal().Get()
	}
	if roomID == "" {
		return
	}
	if v.host.chatSelectedRoomSignal() != nil && v.host.chatSelectedRoomSignal().Get() != roomID {
		v.host.navigateRoom(roomID)
	}
	if v.host.isCompact() && v.host.chatMobilePaneSignal() != nil {
		v.host.chatMobilePaneSignal().Set("chat")
	}

	v.mu.Lock()
	v.restored = true
	v.cancelJumpLocked()
	seq := v.jumpSeq
	v.mu.Unlock()

	scrollIfPresent := func(target id.EventID, animateSameContext bool) bool {
		var session uint64
		var src chatTimelineSource
		var found bool
		var switchedFromFocused bool

		var needClearFocused bool
		v.host.chatStore().WithRLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil {
				if state.MessageIndexInSlice(ft.Messages, target) >= 0 {
					session = ft.Session
					src, _ = readRoomSourceLocked(st, roomID)
					src.Raw = slices.Clone(ft.Messages)
					found = true
					return
				}
			}
			live := st.Timelines[roomID]
			if state.MessageIndexInSlice(live, target) >= 0 {
				needClearFocused = st.FocusedTimelines[roomID] != nil
				session = 0
				src, _ = readRoomSourceLocked(st, roomID)
				src.Raw = slices.Clone(live)
				found = true
			}
		})
		if needClearFocused {
			switchedFromFocused = v.clearFocusedTimeline(roomID)
			v.host.chatStore().WithRLock(func(st *state.Store) {
				src, _ = readRoomSourceLocked(st, roomID)
				src.Raw = slices.Clone(st.Timelines[roomID])
			})
		}
		if !found {
			return false
		}

		v.mu.Lock()
		sameContext := v.roomID == roomID && v.focusedSession == session
		currentModel := v.model
		v.mu.Unlock()

		var model *chatTimelineModel
		if sameContext && currentModel != nil && currentModel.IndexByEventID(target) >= 0 {
			model = currentModel
		} else {
			model = v.buildModel(src)
		}
		idx := model.IndexByEventID(target)
		if idx < 0 {
			return false
		}
		followOnSettle := session == 0 && idx >= model.Len()-1

		v.mu.Lock()
		v.roomID = roomID
		v.focusedSession = session
		v.restored = true
		if session == 0 && model.LatestReal != nil {
			v.lastSeenTailID = model.LatestReal.EventID
		}
		if model != currentModel {
			v.lastStamp = stampFromSource(src)
		}
		v.mu.Unlock()

		if model != currentModel {
			v.installModel(model, false)
		}
		animated := animateSameContext && sameContext
		if postCx := v.rootScope(nil); postCx != nil && postCx.Env().ReduceMotion() {
			animated = false
		}
		v.ScrollToIndexAt(idx, 0.4, 0, animated, followOnSettle)
		v.syncAwayFromBottom()
		v.host.highlightMessage(target)
		if switchedFromFocused && v.host.chatRevSignal() != nil {
			v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
		}
		return true
	}

	if scrollIfPresent(eventID, true) {
		return
	}
	postCx := v.rootScope(nil)
	if v.host.chatMatrix() == nil {
		msgs := locales.In("")
		if postCx != nil {
			msgs = locales.For(postCx)
		}
		v.host.showToast(msgs.ChatOrigMsgNotLoaded())
		return
	}

	jumpCtx, cancel := context.WithCancel(context.Background())
	v.mu.Lock()
	if v.jumpSeq != seq {
		v.mu.Unlock()
		cancel()
		return
	}
	v.jumpCancel = cancel
	v.mu.Unlock()

	go func() {
		defer cancel()
		resolvedID, found := v.host.chatMatrix().FocusMessage(jumpCtx, roomID, eventID)
		if postCx == nil {
			return
		}
		postCx.Post(func() {
			v.mu.Lock()
			stillCurrent := v.jumpSeq == seq
			if stillCurrent {
				v.jumpCancel = nil
			}
			v.mu.Unlock()
			if !stillCurrent || v.host.chatSelectedRoomSignal() == nil || v.host.chatSelectedRoomSignal().Get() != roomID {
				return
			}
			if found && scrollIfPresent(resolvedID, false) {
				return
			}
			v.host.showToast(locales.ChatOrigMsgNotFound(postCx))
		})
	}()
}

// focusedContinuesReading reports whether the focused history on screen holds
// roomID's read position or the unread divider, so scrolling it reads on from
// there instead of skipping past unread messages.
func (v *chatView) focusedContinuesReading(roomID id.RoomID) bool {
	if v.host == nil || v.host.chatStore() == nil {
		return false
	}
	var readID id.EventID
	v.host.chatStore().WithRLock(func(st *state.Store) {
		readID = st.ReadPositions[roomID].EventID
	})
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.model != nil && (v.model.UnreadDividerRow >= 0 || v.model.IndexByEventID(readID) >= 0)
}

func (v *chatView) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if v.host == nil || v.host.chatStore() == nil || roomID == "" || msg == nil || msg.EventID == "" {
		return
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		if svc.AdvanceReadPosition(context.Background(), roomID, msg, atBottom) && v.host.chatMatrix() == nil && v.host.chatRevSignal() != nil {
			v.host.chatRevSignal().Update(func(n uint64) uint64 { return n + 1 })
		}
	}
}

func (v *chatView) setScrollAnchor(roomID id.RoomID, anchorID id.EventID, offset float32, immediate bool) bool {
	if v.host == nil || roomID == "" {
		return false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.SetScrollAnchor(roomID, anchorID, offset, immediate)
	}
	return false
}

func (v *chatView) clearFocusedTimeline(roomID id.RoomID) bool {
	if v.host == nil || roomID == "" {
		return false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.ClearFocusedTimeline(roomID)
	}
	return false
}

func (v *chatView) promoteFocusedToLive(roomID id.RoomID, topID id.EventID) (switched, caughtUp bool) {
	if v.host == nil || roomID == "" || topID == "" {
		return false, false
	}
	if svc := v.host.chatLocalMatrix(); svc != nil {
		return svc.PromoteFocusedToLive(roomID, topID)
	}
	return false, false
}

func (v *chatView) FlushAsync() {
	if v.host == nil || v.host.chatMatrix() == nil {
		return
	}
	v.host.chatMatrix().FlushReadPositionsAsync()
}

// SnapshotActiveAnchor records the active room's top-visible scroll anchor
// into state and queues it for persistence without blocking on SQLite I/O.
func (v *chatView) SnapshotActiveAnchor() {
	v.mu.Lock()
	rid := v.roomID
	v.mu.Unlock()
	if rid == "" && v.host != nil && v.host.chatSelectedRoomSignal() != nil {
		rid = v.host.chatSelectedRoomSignal().GetUntracked()
	}
	if rid != "" {
		v.snapshotRoomAnchor(rid, true)
	}
}

// TopPosition returns the top-visible row index, its real persistable Matrix
// EventID (empty for pending rows), and sub-row pixel offset.
func (v *chatView) TopPosition() (index int, eventID id.EventID, offset core.Points, ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.layout.TopPosition(v.scrollY)
}

// Metrics returns the current (offsetY, contentH, viewportH).
func (v *chatView) Metrics() (offsetY, contentH, viewportH core.Points) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.scrollY, v.layout.TotalHeight(), v.layout.viewportH
}

// HasPin reports whether a programmatic scroll pin or animated jump is active.
func (v *chatView) HasPin() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode == chatModePinned || v.mode == chatModeAnimatingJump
}

// HasPendingScrollTo reports whether a programmatic scroll or layout sync is in flight.
func (v *chatView) HasPendingScrollTo() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode == chatModePinned || v.mode == chatModeAnimatingJump || v.needsSync
}

// IsFollowingBottom reports whether chatView is following the live timeline bottom.
func (v *chatView) IsFollowingBottom() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.isFollowBottomLocked()
}

// IsRestored reports whether initial room restoration has finished.
func (v *chatView) IsRestored() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.restored
}

// Mode returns the current mutually exclusive scroll state.
func (v *chatView) Mode() chatScrollMode {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.mode
}

// jumpToMessage shows eventID: in its thread when it is a thread event, else
// in the main timeline.
func (a *App) jumpToMessage(roomID id.RoomID, eventID id.EventID) {
	if a.matrix == nil || roomID == "" || eventID == "" {
		a.chatView.JumpToMessage(roomID, eventID)
		return
	}
	var inOpenThread bool
	a.store.WithRLock(func(st *state.Store) {
		if tt := st.ThreadTimelines[roomID]; tt != nil {
			idx := state.MessageIndexInSlice(tt.Messages, eventID)
			inOpenThread = idx >= 0 && tt.Messages[idx].ThreadRoot != ""
		}
	})
	if inOpenThread && a.threadRoot.GetUntracked() != "" {
		a.highlightMessage(eventID)
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	go func() {
		root := a.matrix.ThreadRootOf(context.Background(), roomID, eventID)
		post := func() {
			if root == "" {
				a.chatView.JumpToMessage(roomID, eventID)
				return
			}
			a.openThread(roomID, root)
			a.highlightMessage(eventID)
		}
		if cx == nil {
			post()
			return
		}
		cx.Post(post)
	}()
}

// SnapshotActiveAnchor captures the active room's viewport anchor before
// matrix.Service.Stop flushes queued read positions to SQLite.
func (a *App) SnapshotActiveAnchor() {
	a.chatView.SnapshotActiveAnchor()
}
