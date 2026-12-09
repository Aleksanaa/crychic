// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
	"crychic/internal/uiprof"
)

const (
	// vlistPadTop is the fixed height of the top-of-history status header
	// ("Loading earlier messages…" / "No earlier messages") above topSpacer.
	vlistPadTop             = core.Points(44)
	vlistPadBottom          = core.Points(10)
	vlistOverscanScreens    = core.Points(1.5)
	vlistRefillScreens      = core.Points(0.5)
	vlistLoadMoreScreens    = core.Points(1.5)
	vlistWidthResetDelta    = core.Points(2)
	vlistHeightEpsilon      = core.Points(0.5)
	vlistMinEstimatedHeight = core.Points(44)
	vlistMinCompactHeight   = core.Points(24)
	// vlistPageFraction is GTK's page_increment: a page step keeps the
	// previous screen's last tenth in view as context.
	vlistPageFraction = core.Points(0.9)
	// avatarStickyInset is how far a group's avatar pins below the viewport top.
	avatarStickyInset = core.Points(8)
)

// avatarGroup places one message group's sender avatar in scroll content
// coordinates: top is where the head row shows it and bottom is the group's
// last content edge, so the avatar can pin to the viewport top in between.
type avatarGroup struct {
	key    string
	index  int
	top    core.Points
	bottom core.Points
}

// visibleRow is rendered by core.Each in normal flex flow between topSpacer
// and bottomSpacer so core.Scroll{AnchorContent: true} keeps the first visible
// message anchored via ItemScrollBy without interrupting wheel/touchpad glide.
type visibleRow struct {
	key   string
	index int
}

// vlistPin holds a programmatic scroll target (ScrollToIndexAt or ScrollToEnd)
// that survives concurrent timeline splices until visible rows finish measuring
// or the user takes over scrolling.
type vlistPin struct {
	end        bool
	key        string
	index      int
	viewPos    float32
	viewOffset core.Points
}

// chatVirtualList is a Telegram-style virtualized chat timeline built on
// core.Scroll{AnchorContent: true} with top/bottom spacers and in-flow rows.
type chatVirtualList struct {
	mu   sync.Mutex
	ref  *core.Ref
	prof *uiprof.Recorder

	roomID     id.RoomID
	msgs       []*state.Message
	keys       []string
	keyIndex   map[string]int
	heights    map[string]core.Points
	rowCompact map[string]bool
	avatarTop  map[string]core.Points
	rowOrigins map[string]core.Points
	offsets    []core.Points
	rowH       []core.Points
	totalH     core.Points
	viewportW  core.Points
	viewportH  core.Points
	scrollY    core.Points

	pin *vlistPin

	// Single in-flight target/echo + platform scroll offset.
	expectedY         core.Points
	hasExpectedY      bool
	lastPlatformY     core.Points
	hasPlatformScroll bool

	// In-flight Page Up/Down scroll, so a repeated press during its animation
	// steps on from its target instead of the offset it has reached midway.
	pageFromY, pageToY core.Points
	hasPageScroll      bool

	userMoved        bool
	lastLoadStartKey string
	onLoadMoreAtTop  func(id.RoomID)

	topSpacerSig    *core.Signal[core.Points]
	totalHSig       *core.Signal[core.Points]
	visibleItemsSig *core.Signal[[]visibleRow]
	avatarGroupsSig *core.Signal[[]avatarGroup]
	postFn          func(func())
	syncSeq         uint64
	needsSync       bool
	targetTopSpacer core.Points
	winFirst        int
	winLast         int
}

func newChatVirtualList(ref *core.Ref) *chatVirtualList {
	return &chatVirtualList{
		ref:        ref,
		keyIndex:   make(map[string]int),
		heights:    make(map[string]core.Points),
		rowCompact: make(map[string]bool),
		avatarTop:  make(map[string]core.Points),
		rowOrigins: make(map[string]core.Points),
		winFirst:   -1,
		winLast:    -1,
	}
}

func (v *chatVirtualList) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.topSpacerSig = core.NewSignal(cx, core.Points(0))
	v.totalHSig = core.NewSignal(cx, core.Points(0))
	v.visibleItemsSig = core.NewSignalFunc(cx, []visibleRow(nil), visibleRowsEqual)
	v.avatarGroupsSig = core.NewSignalFunc(cx, []avatarGroup(nil), slices.Equal[[]avatarGroup])
	v.postFn = cx.Post
	v.mu.Unlock()
	v.publishWindow()
}

func (v *chatVirtualList) SetOnLoadMoreAtStart(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtTop = fn
	v.mu.Unlock()
}

// RearmLoadMoreAtStart lets roomID's current earliest row load older history
// again after a failed load, so the next scroll or timeline change retries.
func (v *chatVirtualList) RearmLoadMoreAtStart(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadStartKey = ""
	}
	v.mu.Unlock()
}

// loadMoreAtTopLocked claims a load of older history when the top of the
// timeline is within reach: the user scrolled near it, or the rows do not fill
// the viewport, so no scroll can get there. Each earliest row claims at most
// one load. The returned func, if any, must run after unlocking.
func (v *chatVirtualList) loadMoreAtTopLocked(caller string) func() {
	if v.onLoadMoreAtTop == nil || len(v.msgs) == 0 || v.viewportH <= 0 {
		return nil
	}
	nearTop := v.userMoved && v.scrollY <= v.viewportH*vlistLoadMoreScreens
	if !nearTop && v.maxScrollYLocked() > 0 {
		return nil
	}
	key := v.keys[0]
	if key == "" || key == v.lastLoadStartKey {
		return nil
	}
	v.lastLoadStartKey = key
	load, roomID, prof := v.onLoadMoreAtTop, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "earliest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.viewportH), "total_h": float32(v.totalH),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_top", string(roomID), data)
		load(roomID)
	}
}

func messageRowKey(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.TransactionID != "" {
		return "txn:" + m.TransactionID
	}
	return string(m.EventID)
}

func estimateMessageHeight(m *state.Message, width core.Points, compact bool) core.Points {
	minH := vlistMinEstimatedHeight
	baseH := core.Points(32)
	if compact {
		minH = vlistMinCompactHeight
		baseH = 4
	}
	if m == nil {
		return minH
	}
	if m.IsStatus {
		if len(m.StatusGroup) > 0 {
			return 36
		}
		charsPerLine := max(20, int(max(core.Points(180), width-64)/7.0))
		estRunes := len([]rune(m.Body))
		if estRunes == 0 {
			estRunes = 32 + len([]rune(m.SenderName)) + len([]rune(m.StatusTargetName)) +
				len([]rune(m.StatusValue)) + len([]rune(m.StatusPrevValue)) + len([]rune(m.StatusReason))
		}
		lines := max(1, (estRunes+charsPerLine-1)/charsPerLine)
		return 14 + core.Points(lines)*20
	}
	h := baseH
	if m.ReplyTo != nil {
		h += 26
	}
	if isImageMessage(m) {
		_, imgH := inlineImageBoxSize(m.MediaWidth, m.MediaHeight, m.IsSticker)
		h += imgH + 8
	} else if isAttachmentMessage(m) {
		h += 64
	}
	if showMessageBodyText(m) && m.Body != "" {
		charsPerLine := max(20, int(max(core.Points(180), width-96)/7.5))
		lines := 0
		for _, para := range strings.Split(m.Body, "\n") {
			lines += max(1, (len([]rune(para))+charsPerLine-1)/charsPerLine)
		}
		h += core.Points(max(1, lines)) * 21
	}
	if len(m.Reactions) > 0 {
		h += 30
	}
	return max(h, minH)
}

func (v *chatVirtualList) maxScrollYLocked() core.Points {
	return max(core.Points(0), v.totalH-v.viewportH)
}

func (v *chatVirtualList) clampYLocked(y core.Points) core.Points {
	return max(core.Points(0), min(y, v.maxScrollYLocked()))
}

func (v *chatVirtualList) rebuildLayoutLocked() {
	n := len(v.msgs)
	if cap(v.offsets) < n {
		v.offsets = make([]core.Points, n)
		v.rowH = make([]core.Points, n)
	} else {
		v.offsets, v.rowH = v.offsets[:n], v.rowH[:n]
	}
	y := vlistPadTop
	var headSender id.UserID
	var headTS time.Time
	for i, m := range v.msgs {
		compact := false
		if m != nil && !m.IsStatus && m.Sender != "" && !m.Timestamp.IsZero() {
			if m.ReplyTo == nil && m.Sender == headSender && !headTS.IsZero() {
				if d := m.Timestamp.Sub(headTS); d >= 0 && d <= messageGroupWindow {
					compact = true
				}
			}
			if !compact {
				headSender = m.Sender
				headTS = m.Timestamp
			}
		} else {
			headSender = ""
			headTS = time.Time{}
		}
		key := v.keys[i]
		if prevCompact, ok := v.rowCompact[key]; ok && prevCompact != compact {
			delete(v.heights, key)
		}
		v.rowCompact[key] = compact

		v.offsets[i] = y
		h := v.heights[key]
		if h <= 0 {
			h = estimateMessageHeight(m, v.viewportW, compact)
		}
		v.rowH[i] = h
		y += h
	}
	if n == 0 {
		v.totalH = 0
	} else {
		v.totalH = y + vlistPadBottom
	}
}

func (v *chatVirtualList) compactAtLocked(i int) bool {
	return v.rowCompact[v.keys[i]]
}

// avatarGroupsLocked returns the avatar placement of every group with a row
// in the mounted window, including a group whose head scrolled out above it.
// Status rows are neither compact nor group heads: they render without an
// avatar gutter.
func (v *chatVirtualList) avatarGroupsLocked() []avatarGroup {
	first, last := v.winFirst, v.winLast
	if first < 0 || last < first || last >= len(v.msgs) {
		return nil
	}
	for first > 0 && v.compactAtLocked(first) {
		first--
	}
	var groups []avatarGroup
	for i := first; i <= last; i++ {
		if m := v.msgs[i]; m == nil || m.IsStatus || v.compactAtLocked(i) {
			continue
		}
		end := i
		for end+1 < len(v.msgs) && v.compactAtLocked(end+1) {
			end++
		}
		top := v.rowOriginLocked(i) + v.avatarTopInRowLocked(i)
		bottom := max(top+messageAvatarSize, v.rowBottomLocked(end)-messageRowPadBottom)
		groups = append(groups, avatarGroup{key: v.keys[i], index: i, top: top, bottom: bottom})
	}
	return groups
}

// rowOriginLocked returns a mounted row's last laid-out Y in the scroll
// content wrapper, falling back to the accumulated offset when unmounted.
func (v *chatVirtualList) rowOriginLocked(i int) core.Points {
	if i >= v.winFirst && i <= v.winLast {
		if y, ok := v.rowOrigins[v.keys[i]]; ok {
			return y
		}
	}
	return v.offsets[i]
}

func (v *chatVirtualList) rowBottomLocked(i int) core.Points {
	h := v.rowH[i]
	if mh, ok := v.heights[v.keys[i]]; ok && mh > 0 {
		h = mh
	}
	return v.rowOriginLocked(i) + h
}

// avatarTopInRowLocked falls back to a head row without a reply preview until
// the row is measured; an unmeasured head row is far above the viewport, where
// its avatar is pinned anyway.
func (v *chatVirtualList) avatarTopInRowLocked(i int) core.Points {
	if y, ok := v.avatarTop[v.keys[i]]; ok {
		return y
	}
	return messageRowPadTop + messageAvatarMarginTop
}

// OnAvatarLayout records where a group head row shows its avatar, measured
// from the row's top.
func (v *chatVirtualList) OnAvatarLayout(key string, y core.Points) {
	if key == "" {
		return
	}
	v.mu.Lock()
	prev, ok := v.avatarTop[key]
	changed := !ok || math.Abs(float64(y-prev)) >= float64(vlistHeightEpsilon)
	if changed {
		v.avatarTop[key] = y
	}
	v.mu.Unlock()
	if changed {
		v.publishWindow()
	}
}

func (v *chatVirtualList) indexAtYLocked(y core.Points) int {
	n := len(v.offsets)
	if n == 0 {
		return -1
	}
	if y <= v.offsets[0] {
		return 0
	}
	return min(n-1, sort.Search(n, func(i int) bool { return v.offsets[i]+v.rowH[i] > y }))
}

// topAnchorLocked snapshots the first fully-visible row (or top row) and its
// screen-relative Y so prepends, resizes, and row measurements preserve it.
func (v *chatVirtualList) topAnchorLocked() (key string, screenY core.Points, ok bool) {
	if len(v.msgs) == 0 || v.viewportH <= 0 {
		return "", 0, false
	}
	idx := v.indexAtYLocked(v.scrollY)
	if idx < 0 || idx >= len(v.keys) {
		return "", 0, false
	}
	if v.offsets[idx] < v.scrollY && idx+1 < len(v.keys) {
		idx++
	}
	return v.keys[idx], v.offsets[idx] - v.scrollY, true
}

func (v *chatVirtualList) targetForPinLocked(p *vlistPin) (core.Points, bool) {
	if p == nil || len(v.msgs) == 0 {
		return 0, false
	}
	if p.end {
		return v.maxScrollYLocked(), true
	}
	idx := p.index
	if p.key != "" {
		if resolved, ok := v.keyIndex[p.key]; ok {
			idx, p.index = resolved, resolved
		}
	}
	idx = max(0, min(idx, len(v.msgs)-1))
	free := v.viewportH - v.rowH[idx]
	return v.clampYLocked(v.offsets[idx] - core.Points(p.viewPos)*free - p.viewOffset), true
}

func (v *chatVirtualList) viewportMeasuredLocked() bool {
	if len(v.msgs) == 0 || v.viewportH <= 0 {
		return false
	}
	first := v.indexAtYLocked(v.scrollY)
	last := v.indexAtYLocked(v.scrollY + v.viewportH)
	if first < 0 || last < first {
		return false
	}
	for i := first; i <= last && i < len(v.keys); i++ {
		if _, ok := v.heights[v.keys[i]]; !ok {
			return false
		}
	}
	return true
}

func (v *chatVirtualList) setExpectedYLocked(y core.Points) {
	v.expectedY = y
	v.hasExpectedY = true
	v.hasPageScroll = false
}

func (v *chatVirtualList) issueScrollToLocked(y core.Points, animated bool) (core.Points, bool) {
	y = v.clampYLocked(y)
	v.scrollY = y
	v.hasPageScroll = false
	if !animated {
		v.setExpectedYLocked(y)
	}
	return y, v.ref != nil
}

func (v *chatVirtualList) computeWindowLocked() (topSpacer, bottomSpacer core.Points, rows []visibleRow) {
	n := len(v.msgs)
	if n == 0 {
		v.winFirst, v.winLast = -1, -1
		clear(v.rowOrigins)
		return 0, 0, nil
	}
	vpH := v.viewportH
	if vpH <= 0 {
		vpH = 600
	}
	first, last := v.winFirst, v.winLast
	refill := vpH * vlistRefillScreens
	valid := first >= 0 && last >= first && last < n &&
		(first == 0 || v.scrollY-v.offsets[first] >= refill) &&
		(last == n-1 || (v.offsets[last]+v.rowH[last])-(v.scrollY+vpH) >= refill)
	if !valid {
		overscan := vpH * vlistOverscanScreens
		first = v.indexAtYLocked(max(core.Points(0), v.scrollY-overscan))
		last = min(n-1, v.indexAtYLocked(v.scrollY+vpH+overscan))
		if first < 0 {
			v.winFirst, v.winLast = -1, -1
			clear(v.rowOrigins)
			return 0, 0, nil
		}
		v.winFirst, v.winLast = first, last
		for k := range v.rowOrigins {
			if idx, ok := v.keyIndex[k]; !ok || idx < first || idx > last {
				delete(v.rowOrigins, k)
			}
		}
	}
	topSpacer = max(core.Points(0), v.offsets[first]-vlistPadTop)
	bottomSpacer = max(core.Points(0), v.totalH-(v.offsets[last]+v.rowH[last]))
	rows = make([]visibleRow, 0, last-first+1)
	for i := first; i <= last; i++ {
		rows = append(rows, visibleRow{key: v.keys[i], index: i})
	}
	return topSpacer, bottomSpacer, rows
}

func visibleRowsEqual(a, b []visibleRow) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (v *chatVirtualList) publishWindow() {
	v.mu.Lock()
	topH, botH, rows := v.computeWindowLocked()
	groups := v.avatarGroupsLocked()
	v.targetTopSpacer = topH
	scrollY, totalH, topSig, totalSig, vSig, prof := v.scrollY, v.totalH, v.topSpacerSig, v.totalHSig, v.visibleItemsSig, v.prof
	groupsSig := v.avatarGroupsSig
	v.mu.Unlock()

	if prof != nil {
		keys := make([]string, len(rows))
		for i, r := range rows {
			keys[i] = r.key
		}
		prof.NoteWindow(float32(topH), float32(botH), float32(scrollY), keys)
	}
	// Use GetUntracked so calling publishWindow inside OnTimelineChanged's
	// cx.Effect never subscribes that effect to its own output signals.
	if topSig != nil && topSig.GetUntracked() != topH {
		topSig.Set(topH)
	}
	if totalSig != nil && totalSig.GetUntracked() != totalH {
		totalSig.Set(totalH)
	}
	if vSig != nil && !visibleRowsEqual(vSig.GetUntracked(), rows) {
		vSig.Set(rows)
	}
	if groupsSig != nil && !slices.Equal(groupsSig.GetUntracked(), groups) {
		groupsSig.Set(groups)
	}
}

func (v *chatVirtualList) scheduleSync() {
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

func (v *chatVirtualList) applyScrollTo(prof *uiprof.Recorder, caller string, roomID id.RoomID, targetY core.Points, animated, sync bool, extra map[string]any) {
	if v.ref == nil {
		return
	}
	prof.NoteScrollTo(caller, string(roomID), float32(targetY), animated, extra)
	v.ref.ScrollTo(core.Point{Y: targetY}, animated)
	if sync && !animated {
		v.scheduleSync()
	}
}

// OnTopSpacerLayout re-syncs any pending ScrollTo once GTK commits topSpacer's height.
func (v *chatVirtualList) OnTopSpacerLayout(laidOutH core.Points) {
	v.mu.Lock()
	matched := math.Abs(float64(laidOutH-v.targetTopSpacer)) <= 2
	shouldSync := matched && (v.needsSync || (!v.hasPlatformScroll && v.scrollY > 1))
	v.mu.Unlock()
	if shouldSync {
		v.scheduleSync()
	}
}

func (v *chatVirtualList) resetRoomStateLocked(nextRoomID id.RoomID) {
	v.roomID = nextRoomID
	v.heights = make(map[string]core.Points)
	v.rowCompact = make(map[string]bool)
	v.avatarTop = make(map[string]core.Points)
	v.rowOrigins = make(map[string]core.Points)
	v.scrollY, v.expectedY, v.lastPlatformY, v.targetTopSpacer = 0, 0, 0, 0
	v.hasExpectedY, v.hasPlatformScroll, v.needsSync, v.userMoved, v.hasPageScroll = false, false, false, false, false
	v.pin, v.lastLoadStartKey = nil, ""
	v.winFirst, v.winLast = -1, -1
}

// InvalidateHeights clears measured row heights (e.g. after a live locale
// switch) and rebuilds layout while preserving the current scroll anchor or
// bottom-follow state.
func (v *chatVirtualList) InvalidateHeights(keepBottom bool) {
	var scrollTo *core.Points
	v.mu.Lock()
	if len(v.msgs) == 0 {
		v.mu.Unlock()
		return
	}
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if !keepBottom && v.pin == nil {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
	}
	clear(v.heights)
	clear(v.avatarTop)
	v.rebuildLayoutLocked()
	if v.pin != nil {
		if target, ok := v.targetForPinLocked(v.pin); ok {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if keepBottom {
		target := v.maxScrollYLocked()
		if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if hasAnchor {
		if newIdx, ok := v.keyIndex[anchorKey]; ok {
			newY := v.clampYLocked(v.offsets[newIdx] - anchorScreenY)
			if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(vlistHeightEpsilon) {
				v.scrollY = newY
				v.setExpectedYLocked(newY)
			}
		}
	} else {
		v.scrollY = v.clampYLocked(v.scrollY)
	}
	prof, roomID := v.prof, v.roomID
	v.mu.Unlock()

	v.publishWindow()
	if scrollTo != nil {
		v.applyScrollTo(prof, "vlist.invalidate_heights", roomID, *scrollTo, false, true, nil)
	}
}

// ResetForRoom clears per-room state when switching rooms.
func (v *chatVirtualList) ResetForRoom(nextRoomID id.RoomID) {
	v.mu.Lock()
	v.resetRoomStateLocked(nextRoomID)
	v.msgs, v.keys, v.totalH = nil, nil, 0
	v.keyIndex = make(map[string]int)
	v.offsets, v.rowH = v.offsets[:0], v.rowH[:0]
	prof := v.prof
	v.mu.Unlock()
	prof.OnRoomReset(string(nextRoomID))
	v.publishWindow()
}

// SetMessages updates the rendered message slice. When scrolled up with no
// active pin (e.g. PaginateOlder prepending older history), AnchorContent
// shifts the viewport via ItemScrollBy without interrupting wheel/glide.
func (v *chatVirtualList) SetMessages(roomID id.RoomID, msgs []*state.Message, keepBottom bool) {
	var scrollTo *core.Points

	v.mu.Lock()
	oldCount, sameRoom := len(v.msgs), v.roomID == roomID
	if !sameRoom {
		v.resetRoomStateLocked(roomID)
	}
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sameRoom && !keepBottom && v.pin == nil {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
	}

	v.msgs = msgs
	if len(msgs) != oldCount || !sameRoom {
		v.winFirst, v.winLast = -1, -1
	}
	if cap(v.keys) < len(msgs) {
		v.keys = make([]string, len(msgs))
	} else {
		v.keys = v.keys[:len(msgs)]
	}
	clear(v.keyIndex)
	for i, m := range msgs {
		if k := messageRowKey(m); k != "" {
			v.keys[i], v.keyIndex[k] = k, i
		} else {
			v.keys[i] = ""
		}
	}
	v.rebuildLayoutLocked()

	var anchorShift core.Points
	prevTargetTopSpacer := v.targetTopSpacer
	lastPlatY, hasPlat := v.lastPlatformY, v.hasPlatformScroll

	if v.pin != nil {
		if target, ok := v.targetForPinLocked(v.pin); ok {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if keepBottom {
		target := v.maxScrollYLocked()
		if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if hasAnchor {
		if newIdx, ok := v.keyIndex[anchorKey]; ok {
			newY := v.clampYLocked(v.offsets[newIdx] - anchorScreenY)
			if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(vlistHeightEpsilon) {
				anchorShift = shift
				// AnchorContent (with NoScrollAnchor on the top header and topSpacer)
				// shifts the platform scroll atomically via ItemScrollBy without
				// interrupting active wheel/touchpad glides or scrollbar drags.
				v.scrollY = newY
				v.setExpectedYLocked(newY)
			}
		}
	} else {
		v.scrollY = v.clampYLocked(v.scrollY)
	}
	prof, totalH, curY, hasPin := v.prof, v.totalH, v.scrollY, v.pin != nil
	topH, botH, rows := v.computeWindowLocked()
	loadMore := v.loadMoreAtTopLocked("SetMessages")
	v.mu.Unlock()

	if prof != nil {
		visFirst, visLast := -1, -1
		if len(rows) > 0 {
			visFirst, visLast = rows[0].index, rows[len(rows)-1].index
		}
		prof.NoteSetMessages(string(roomID), len(msgs), float32(topH), float32(botH), float32(curY))
		prof.Record(uiprof.ActorUI, "vlist.set_messages", string(roomID), map[string]any{
			"old_count": oldCount, "new_count": len(msgs), "same_room": sameRoom,
			"keep_bottom": keepBottom, "has_pin": hasPin, "total_h": float32(totalH),
			"top_spacer": float32(topH), "prev_top_spacer": float32(prevTargetTopSpacer),
			"bot_spacer": float32(botH), "vis_first": visFirst, "vis_last": visLast,
			"vis_count": len(rows), "scroll_y": float32(curY), "will_scroll": scrollTo != nil,
			"has_anchor": hasAnchor, "anchor_key": anchorKey, "anchor_screen_y": float32(anchorScreenY),
			"anchor_shift": float32(anchorShift), "has_platform_scroll": hasPlat,
			"last_platform_y": float32(lastPlatY),
		})
	}

	v.publishWindow()
	if scrollTo != nil {
		v.applyScrollTo(prof, "SetMessages", roomID, *scrollTo, false, true, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
}

// OnViewportLayout records viewport dimensions and preserves the current view.
func (v *chatVirtualList) OnViewportLayout(w, h core.Points, keepBottom bool) {
	if h <= 0 {
		return
	}
	var scrollTo *core.Points

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	widthChanged := v.viewportW > 0 && math.Abs(float64(w-v.viewportW)) > float64(vlistWidthResetDelta)
	sizeChanged := widthChanged || math.Abs(float64(h-v.viewportH)) >= float64(vlistHeightEpsilon)

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sizeChanged && len(v.msgs) > 0 && v.pin == nil && !keepBottom {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
	}

	v.viewportW, v.viewportH = w, h
	if widthChanged {
		clear(v.heights)
		clear(v.rowOrigins)
	}
	if sizeChanged && len(v.msgs) > 0 {
		v.rebuildLayoutLocked()
		if v.pin != nil {
			if target, ok := v.targetForPinLocked(v.pin); ok {
				if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
					scrollTo = &y
				}
			}
		} else if keepBottom {
			if y, hasRef := v.issueScrollToLocked(v.maxScrollYLocked(), false); hasRef {
				scrollTo = &y
			}
		} else {
			prevY, nextY := v.scrollY, v.scrollY
			if hasAnchor {
				if idx, ok := v.keyIndex[anchorKey]; ok {
					nextY = v.offsets[idx] - anchorScreenY
				}
			}
			nextY = v.clampYLocked(nextY)
			if math.Abs(float64(nextY-prevY)) >= float64(vlistHeightEpsilon) || (!v.hasPlatformScroll && nextY > 1) {
				if y, hasRef := v.issueScrollToLocked(nextY, false); hasRef {
					scrollTo = &y
				}
			} else {
				v.scrollY = nextY
			}
		}
	}
	totalH, hasPost := v.totalH, v.postFn != nil
	var loadMore func()
	if sizeChanged {
		loadMore = v.loadMoreAtTopLocked("OnViewportLayout")
	}
	v.mu.Unlock()

	if sizeChanged {
		prof.NoteViewportLayout(string(roomID), float32(w), float32(h), keepBottom)
		v.publishWindow()
	}
	if scrollTo != nil {
		if hasPost {
			v.scheduleSync()
		} else {
			v.applyScrollTo(prof, "OnViewportLayout", roomID, *scrollTo, false, true, map[string]any{"total_h": float32(totalH)})
		}
	}
	if loadMore != nil {
		loadMore()
	}
}

// OnRowMeasured records a mounted row's laid-out height and updates internal
// scrollY when a row strictly above the viewport changes height; AnchorContent
// shifts the platform scroll atomically via ItemScrollBy.
func (v *chatVirtualList) OnRowMeasured(key string, originY, h core.Points, keepBottom bool) {
	if key == "" || h <= 0 {
		return
	}
	var scrollTo *core.Points

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	idx, ok := v.keyIndex[key]
	if !ok || idx < 0 || idx >= len(v.rowH) {
		v.mu.Unlock()
		return
	}
	originChanged := false
	if originY > 0 {
		prevOrigin, hadOrigin := v.rowOrigins[key]
		if !hadOrigin || math.Abs(float64(originY-prevOrigin)) >= float64(vlistHeightEpsilon) {
			v.rowOrigins[key] = originY
			originChanged = true
		}
	}
	prevH := v.rowH[idx]
	v.heights[key] = h
	if math.Abs(float64(h-prevH)) < float64(vlistHeightEpsilon) {
		if v.pin != nil && v.viewportMeasuredLocked() {
			v.pin = nil
		}
		v.mu.Unlock()
		prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
		if originChanged {
			v.publishWindow()
		}
		return
	}

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if v.pin == nil && !keepBottom {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
		if hasAnchor && v.keyIndex[anchorKey] <= idx {
			hasAnchor = false
		}
	}

	v.rebuildLayoutLocked()

	if v.pin != nil {
		if target, ok := v.targetForPinLocked(v.pin); ok && math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
		if v.viewportMeasuredLocked() {
			v.pin = nil
		}
	} else if keepBottom {
		if target := v.maxScrollYLocked(); math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if hasAnchor {
		if aIdx, ok := v.keyIndex[anchorKey]; ok {
			if newY := v.clampYLocked(v.offsets[aIdx] - anchorScreenY); math.Abs(float64(newY-v.scrollY)) >= float64(vlistHeightEpsilon) {
				v.scrollY = newY
				v.setExpectedYLocked(newY)
			}
		}
	}
	totalH, hasPost := v.totalH, v.postFn != nil
	loadMore := v.loadMoreAtTopLocked("OnRowMeasured")
	v.mu.Unlock()

	prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
	v.publishWindow()
	if scrollTo != nil && v.ref != nil {
		if hasPost {
			// Coalesce all row measurements in the same layout pass into one ScrollTo.
			v.scheduleSync()
		} else {
			v.applyScrollTo(prof, "OnRowMeasured", roomID, *scrollTo, false, false, map[string]any{"key": key, "idx": idx, "total_h": float32(totalH)})
		}
	}
	if loadMore != nil {
		loadMore()
	}
}

// OnPlatformScroll updates scrollY from a native core.ScrollEvent.
func (v *chatVirtualList) OnPlatformScroll(ev core.ScrollEvent) (isEcho bool, firstVis, lastVis int, visOK bool) {
	if ev.Stale {
		v.mu.Lock()
		firstVis, lastVis, visOK = v.viewableRangeLocked()
		v.mu.Unlock()
		return false, firstVis, lastVis, visOK
	}
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	expectedQueued := 0
	if v.hasExpectedY {
		expectedQueued = 1
	}
	if ev.Size.Height > 0 {
		v.viewportH = ev.Size.Height
	}
	v.lastPlatformY, v.hasPlatformScroll = ev.Offset.Y, true
	if v.hasExpectedY && math.Abs(float64(ev.Offset.Y-v.expectedY)) <= 2 {
		isEcho, v.hasExpectedY = true, false
		v.scrollY = v.clampYLocked(ev.Offset.Y)
	} else {
		v.hasExpectedY, v.needsSync, v.userMoved = false, false, true
		v.syncSeq++
		v.scrollY = v.clampYLocked(ev.Offset.Y)
	}
	pinActive := v.pin != nil
	var topEvID string
	var topOff float32
	if len(v.msgs) > 0 && len(v.offsets) == len(v.msgs) {
		if idx := v.indexAtYLocked(v.scrollY); idx >= 0 && idx < len(v.msgs) && v.msgs[idx] != nil {
			topEvID, topOff = string(v.msgs[idx].EventID), float32(v.scrollY-v.offsets[idx])
		}
	}
	firstVis, lastVis, visOK = v.viewableRangeLocked()

	loadMore := v.loadMoreAtTopLocked("OnPlatformScroll")
	v.mu.Unlock()

	prof.NotePlatformScroll(string(roomID), float32(ev.Offset.Y), float32(ev.ContentSize.Height), float32(ev.Size.Height), isEcho, false, pinActive, expectedQueued, topEvID, topOff)
	v.publishWindow()
	if loadMore != nil {
		loadMore()
	}
	return isEcho, firstVis, lastVis, visOK
}

// HasPin reports whether a programmatic scroll pin (restore/jump) is active.
func (v *chatVirtualList) HasPin() bool {
	v.mu.Lock()
	active := v.pin != nil
	v.mu.Unlock()
	return active
}

// HasPendingScrollTo reports whether a programmatic ScrollTo (pin or sync) is in flight.
func (v *chatVirtualList) HasPendingScrollTo() bool {
	v.mu.Lock()
	pending := v.pin != nil || v.needsSync
	v.mu.Unlock()
	return pending
}

// ClearPin cancels any active restore/jump pin (called immediately on user drag/scroll).
func (v *chatVirtualList) ClearPin() {
	v.mu.Lock()
	v.pin, v.needsSync, v.userMoved = nil, false, true
	v.syncSeq++
	v.mu.Unlock()
}

// ScrollToIndexAt scrolls to show message index at viewPosition (0=top, 1=bottom)
// shifted by viewOffset, holding a splice-proof pin until visible rows measure.
func (v *chatVirtualList) ScrollToIndexAt(index int, viewPos float32, viewOffset core.Points, animated bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if len(v.msgs) == 0 {
		v.mu.Unlock()
		return
	}
	index = max(0, min(index, len(v.msgs)-1))
	pin := &vlistPin{key: v.keys[index], index: index, viewPos: viewPos, viewOffset: viewOffset}
	v.pin, v.userMoved = pin, true
	var targetY core.Points
	var ok bool
	if target, valid := v.targetForPinLocked(pin); valid {
		targetY, ok = v.issueScrollToLocked(target, animated)
		if !animated && v.viewportMeasuredLocked() {
			v.pin = nil
		}
	}
	totalH := v.totalH
	v.mu.Unlock()

	v.publishWindow()
	if ok {
		v.applyScrollTo(prof, "ScrollToIndexAt", roomID, targetY, animated, true, map[string]any{
			"index": index, "key": pin.key, "view_pos": viewPos, "view_offset": float32(viewOffset), "total_h": float32(totalH),
		})
	}
}

// ScrollByPage scrolls one page up (dir < 0) or down (dir > 0) as user input:
// it cancels any pin or pending sync and expects no echo, so the platform
// scroll events it causes update follow, read and anchor state as a wheel does.
func (v *chatVirtualList) ScrollByPage(dir int, animated bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	if dir == 0 || len(v.msgs) == 0 || v.viewportH <= 0 {
		v.mu.Unlock()
		return
	}
	from := v.scrollY
	if v.pageInFlightLocked(dir) {
		from = v.pageToY
	}
	step := v.viewportH * vlistPageFraction
	if dir < 0 {
		step = -step
	}
	target := v.clampYLocked(from + step)
	v.pin, v.needsSync, v.userMoved, v.hasExpectedY = nil, false, true, false
	v.syncSeq++
	moves := math.Abs(float64(target-v.scrollY)) > 1
	v.pageFromY, v.pageToY, v.hasPageScroll = v.scrollY, target, moves
	totalH := v.totalH
	v.mu.Unlock()

	if moves {
		v.applyScrollTo(prof, "ScrollByPage", roomID, target, animated, false, map[string]any{
			"dir": dir, "from_y": float32(from), "total_h": float32(totalH),
		})
	}
}

// pageInFlightLocked reports whether a page scroll in direction dir is still
// on its way: the offset lies between where it started and its target.
func (v *chatVirtualList) pageInFlightLocked(dir int) bool {
	if !v.hasPageScroll || (dir < 0) != (v.pageToY < v.pageFromY) {
		return false
	}
	lo, hi := min(v.pageFromY, v.pageToY), max(v.pageFromY, v.pageToY)
	return v.scrollY >= lo-1 && v.scrollY <= hi+1 && math.Abs(float64(v.pageToY-v.scrollY)) > 1
}

// ScrollToEnd scrolls to the bottom of the timeline.
func (v *chatVirtualList) ScrollToEnd(animated bool) {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.pin = &vlistPin{end: true}
	targetY, ok := v.issueScrollToLocked(v.maxScrollYLocked(), animated)
	if !animated && v.viewportMeasuredLocked() {
		v.pin = nil
	}
	totalH := v.totalH
	v.mu.Unlock()

	v.publishWindow()
	if ok {
		v.applyScrollTo(prof, "ScrollToEnd", roomID, targetY, animated, true, map[string]any{"total_h": float32(totalH)})
	}
}

// SyncScrollTo re-issues the current pinned (or target) ScrollTo once GTK
// commits the spacer + row content height.
func (v *chatVirtualList) SyncScrollTo() {
	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	v.needsSync = false
	if len(v.msgs) == 0 {
		v.mu.Unlock()
		return
	}
	hadPin, desired, hasDesired := v.pin != nil, v.scrollY, true
	if v.pin != nil {
		desired, hasDesired = v.targetForPinLocked(v.pin)
	}
	var targetY core.Points
	var ok bool
	if hasDesired {
		desired = v.clampYLocked(desired)
		alreadyThere := v.hasPlatformScroll && math.Abs(float64(v.lastPlatformY-desired)) <= 1.0
		if !alreadyThere {
			targetY, ok = v.issueScrollToLocked(desired, false)
		}
	}
	totalH := v.totalH
	v.mu.Unlock()

	if ok {
		v.applyScrollTo(prof, "SyncScrollTo", roomID, targetY, false, false, map[string]any{"had_pin": hadPin, "total_h": float32(totalH)})
	}
}

// TopPosition returns the exact top-visible message and sub-row pixel offset
// (Telegram's ScrollTopState). Always succeeds while msgs is non-empty, even
// after the UI tree is torn down on app exit.
func (v *chatVirtualList) TopPosition() (index int, eventID id.EventID, offset core.Points, ok bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.msgs) == 0 || len(v.offsets) != len(v.msgs) {
		return 0, "", 0, false
	}
	idx := v.indexAtYLocked(v.scrollY)
	if idx < 0 || idx >= len(v.msgs) {
		return 0, "", 0, false
	}
	if m := v.msgs[idx]; m != nil && !m.IsPending && m.EventID != "" {
		return idx, m.EventID, v.scrollY - v.offsets[idx], true
	}
	return idx, "", v.scrollY - v.offsets[idx], true
}

func (v *chatVirtualList) viewableRangeLocked() (first, last int, ok bool) {
	if len(v.msgs) == 0 || v.viewportH <= 0 {
		return -1, -1, false
	}
	vpStart, vpEnd := v.scrollY, v.scrollY+v.viewportH
	first, last = -1, -1
	startIdx := v.indexAtYLocked(vpStart)
	if startIdx < 0 {
		return -1, -1, false
	}
	for i := startIdx; i < len(v.msgs); i++ {
		top, h := v.offsets[i], v.rowH[i]
		if top >= vpEnd {
			break
		}
		if h > 0 && (min(top+h, vpEnd)-max(top, vpStart))/h >= 0.30 {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	return first, last, first >= 0
}

// Metrics returns the current (offsetY, contentH, viewportH).
func (v *chatVirtualList) Metrics() (offsetY, contentH, viewportH core.Points) {
	v.mu.Lock()
	offsetY, contentH, viewportH = v.scrollY, v.totalH, v.viewportH
	v.mu.Unlock()
	return
}
