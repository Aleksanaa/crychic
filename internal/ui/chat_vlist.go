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
	// vlistMaxAnimatedScreens caps programmatic animated jumps so long cross-window
	// jumps switch in one commit instead of churning rows every animation frame.
	vlistMaxAnimatedScreens = core.Points(2)
	// avatarStickyInset is how far a group's avatar pins below the viewport top.
	avatarStickyInset = core.Points(8)
)

// visibleRow is rendered by core.Each in normal flex flow between topSpacer
// and bottomSpacer so core.Scroll{AnchorContent: true} keeps the first visible
// message anchored via ItemScrollBy without interrupting wheel/touchpad glide.
type visibleRow struct {
	key   string
	index int
}

// visibleGroup is a message group's mounted rows, rendered in one box so its
// sender avatar pins by sticky layout. head is the group's head row index,
// which may be above the mounted window, or -1 for a status row, which has no
// avatar.
type visibleGroup struct {
	key  string
	head int
	rows []visibleRow
}

func visibleGroupsEqual(a, b []visibleGroup) bool {
	return slices.EqualFunc(a, b, func(x, y visibleGroup) bool {
		return x.key == y.key && x.head == y.head && slices.Equal(x.rows, y.rows)
	})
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

	animating   bool
	animStarted bool
	animFromY   core.Points
	animTargetY core.Points
	animLastY   core.Points
}

func (p *vlistPin) shiftAnim(delta core.Points) {
	if p == nil || !p.animating || delta == 0 {
		return
	}
	p.animFromY += delta
	p.animTargetY += delta
	p.animLastY += delta
}

func (p *vlistPin) acceptAnimOffset(y core.Points) bool {
	if p == nil || !p.animating {
		return false
	}
	const tol = core.Points(2)
	if !p.animStarted {
		if p.animTargetY > p.animFromY {
			if y > p.animTargetY+tol {
				return false
			}
			p.animFromY = min(p.animFromY, y)
		} else {
			if y < p.animTargetY-tol {
				return false
			}
			p.animFromY = max(p.animFromY, y)
		}
		p.animStarted = true
		p.animLastY = y
		return true
	}
	if p.animTargetY > p.animFromY {
		if y < p.animLastY-tol || y > p.animTargetY+tol {
			return false
		}
	} else {
		if y > p.animLastY+tol || y < p.animTargetY-tol {
			return false
		}
	}
	p.animLastY = y
	return true
}

// chatVirtualList is a Telegram-style virtualized chat timeline built on
// core.Scroll{AnchorContent: true} with top/bottom spacers and in-flow rows.
type chatVirtualList struct {
	mu   sync.Mutex
	ref  *core.Ref
	prof *uiprof.Recorder

	roomID         id.RoomID
	focusedSession uint64
	hasEndFooter   bool
	msgs           []*state.Message
	keys           []string
	keyIndex       map[string]int
	heights        map[string]core.Points
	rowCompact     map[string]bool
	// rowGroup maps each mounted row to the key of the group box it is in.
	rowGroup  map[string]string
	offsets   []core.Points
	rowH      []core.Points
	totalH    core.Points
	viewportW core.Points
	viewportH core.Points
	scrollY   core.Points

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
	lastLoadEndKey   string
	onLoadMoreAtEnd  func(id.RoomID)

	topSpacerSig     *core.Signal[core.Points]
	totalHSig        *core.Signal[core.Points]
	visibleGroupsSig *core.Signal[[]visibleGroup]
	postFn           func(func())
	syncSeq          uint64
	needsSync        bool
	targetTopSpacer  core.Points
	winFirst         int
	winLast          int
}

func newChatVirtualList(ref *core.Ref) *chatVirtualList {
	return &chatVirtualList{
		ref:        ref,
		keyIndex:   make(map[string]int),
		heights:    make(map[string]core.Points),
		rowCompact: make(map[string]bool),
		rowGroup:   make(map[string]string),
		winFirst:   -1,
		winLast:    -1,
	}
}

func (v *chatVirtualList) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.topSpacerSig = core.NewSignal(cx, core.Points(0))
	v.totalHSig = core.NewSignal(cx, core.Points(0))
	v.visibleGroupsSig = core.NewSignalFunc(cx, []visibleGroup(nil), visibleGroupsEqual)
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

func (v *chatVirtualList) SetOnLoadMoreAtEnd(fn func(id.RoomID)) {
	v.mu.Lock()
	v.onLoadMoreAtEnd = fn
	v.mu.Unlock()
}

// RearmLoadMoreAtEnd lets roomID's current newest focused row load newer
// history again after a failed forward load.
func (v *chatVirtualList) RearmLoadMoreAtEnd(roomID id.RoomID) {
	v.mu.Lock()
	if v.roomID == roomID {
		v.lastLoadEndKey = ""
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

// loadMoreAtEndLocked claims a forward load when viewing a detached focused
// timeline near its bottom (or when its rows do not fill the viewport).
func (v *chatVirtualList) loadMoreAtEndLocked(caller string) func() {
	if v.focusedSession == 0 || v.onLoadMoreAtEnd == nil || len(v.msgs) == 0 || v.viewportH <= 0 {
		return nil
	}
	maxY := v.maxScrollYLocked()
	nearEnd := v.userMoved && maxY-v.scrollY <= v.viewportH*vlistLoadMoreScreens
	if !nearEnd && maxY > 0 {
		return nil
	}
	key := v.keys[len(v.keys)-1]
	if key == "" || key == v.lastLoadEndKey {
		return nil
	}
	v.lastLoadEndKey = key
	load, roomID, prof := v.onLoadMoreAtEnd, v.roomID, v.prof
	data := map[string]any{
		"caller": caller, "latest_key": key, "scroll_y": float32(v.scrollY),
		"viewport_h": float32(v.viewportH), "total_h": float32(v.totalH),
	}
	return func() {
		prof.Record(uiprof.ActorUI, "vlist.load_more_end", string(roomID), data)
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
		padBottom := vlistPadBottom
		if v.hasEndFooter {
			padBottom = vlistPadTop
		}
		v.totalH = y + padBottom
	}
}

// dropUnmountedHeightsLocked forgets the measured heights of rows outside the
// mounted window after a width or text change made them stale. Mounted rows
// keep theirs: OnLayout reports only a row whose frame changed, so a mounted
// row that kept its size would never be measured again.
func (v *chatVirtualList) dropUnmountedHeightsLocked() {
	for k := range v.heights {
		if i, ok := v.keyIndex[k]; !ok || i < v.winFirst || i > v.winLast {
			delete(v.heights, k)
		}
	}
}

func (v *chatVirtualList) compactAtLocked(i int) bool {
	return v.rowCompact[v.keys[i]]
}

// groupRowsLocked splits the mounted rows into message groups: a head row and
// the compact rows after it, or a lone status row.
//
// A group keeps the key of the box its first already mounted row was in, so
// a regroup moves as few rows as possible to another box: moving a row
// remounts it, and AnchorContent passes over views made in the same commit.
// History prepended to a group would otherwise remount the whole group under
// a new head while the reader is on it.
func (v *chatVirtualList) groupRowsLocked(rows []visibleRow) []visibleGroup {
	var groups []visibleGroup
	for _, r := range rows {
		m := v.msgs[r.index]
		status := m == nil || m.IsStatus
		if n := len(groups); n > 0 && !status && groups[n-1].head >= 0 && v.compactAtLocked(r.index) {
			groups[n-1].rows = append(groups[n-1].rows, r)
			continue
		}
		head := -1
		if !status {
			head = r.index
			for head > 0 && v.compactAtLocked(head) {
				head--
			}
		}
		groups = append(groups, visibleGroup{head: head, rows: []visibleRow{r}})
	}

	prev := v.rowGroup
	next := make(map[string]string, len(rows))
	taken := make(map[string]bool, len(groups))
	for gi := range groups {
		g := &groups[gi]
		candidates := make([]string, 0, len(g.rows)+2)
		for _, r := range g.rows {
			if k, ok := prev[r.key]; ok {
				candidates = append(candidates, k)
				break
			}
		}
		if g.head >= 0 {
			candidates = append(candidates, v.keys[g.head])
		}
		for _, r := range g.rows {
			candidates = append(candidates, r.key)
		}
		for _, k := range candidates {
			if k != "" && !taken[k] {
				g.key = k
				break
			}
		}
		taken[g.key] = true
		for _, r := range g.rows {
			next[r.key] = g.key
		}
	}
	v.rowGroup = next
	return groups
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

func (v *chatVirtualList) reconcileAnimatingPinLocked(
	hasAnchor bool, anchorKey string, anchorScreenY core.Points, clampIfNoAnchor bool,
) (anchorShift core.Points, scrollTo *core.Points, scrollToAnim, scheduleRetarget bool) {
	if hasAnchor {
		if idx, ok := v.keyIndex[anchorKey]; ok {
			newY := v.clampYLocked(v.offsets[idx] - anchorScreenY)
			if shift := newY - v.scrollY; math.Abs(float64(shift)) >= float64(vlistHeightEpsilon) {
				anchorShift = shift
				v.scrollY = newY
				v.pin.shiftAnim(shift)
			}
		}
	} else if clampIfNoAnchor {
		v.scrollY = v.clampYLocked(v.scrollY)
	}
	if target, ok := v.targetForPinLocked(v.pin); ok && math.Abs(float64(target-v.pin.animTargetY)) > 2 {
		if v.postFn != nil {
			scheduleRetarget = true
		} else {
			scrollToAnim = v.shouldAnimateLocked(target, true)
			if y, hasRef := v.issueScrollToLocked(target, scrollToAnim); hasRef {
				scrollTo = &y
			}
		}
	}
	return anchorShift, scrollTo, scrollToAnim, scheduleRetarget
}

func (v *chatVirtualList) shouldAnimateLocked(target core.Points, animated bool) bool {
	if !animated || v.ref == nil || v.viewportH <= 0 || !v.hasPlatformScroll {
		return false
	}
	dist := core.Points(math.Abs(float64(target - v.scrollY)))
	return dist > 1 && dist <= v.viewportH*vlistMaxAnimatedScreens
}

func (v *chatVirtualList) issueScrollToLocked(y core.Points, animated bool) (core.Points, bool) {
	y = v.clampYLocked(y)
	v.hasPageScroll = false
	if animated {
		v.hasExpectedY = false
		if v.pin != nil {
			v.pin.animating = true
			v.pin.animStarted = false
			v.pin.animFromY = v.scrollY
			v.pin.animTargetY = y
			v.pin.animLastY = v.scrollY
		}
		return y, v.ref != nil
	}
	v.scrollY = y
	v.setExpectedYLocked(y)
	if v.pin != nil {
		v.pin.animating = false
	}
	return y, v.ref != nil
}

func (v *chatVirtualList) computeWindowLocked() (topSpacer, bottomSpacer core.Points, rows []visibleRow) {
	n := len(v.msgs)
	if n == 0 {
		v.winFirst, v.winLast = -1, -1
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
			return 0, 0, nil
		}
		v.winFirst, v.winLast = first, last
	}
	topSpacer = max(core.Points(0), v.offsets[first]-vlistPadTop)
	bottomSpacer = max(core.Points(0), v.totalH-(v.offsets[last]+v.rowH[last]))
	rows = make([]visibleRow, 0, last-first+1)
	for i := first; i <= last; i++ {
		rows = append(rows, visibleRow{key: v.keys[i], index: i})
	}
	return topSpacer, bottomSpacer, rows
}

func (v *chatVirtualList) publishWindow() {
	v.mu.Lock()
	topH, botH, rows := v.computeWindowLocked()
	groups := v.groupRowsLocked(rows)
	v.targetTopSpacer = topH
	scrollY, totalH, topSig, totalSig, groupsSig, prof := v.scrollY, v.totalH, v.topSpacerSig, v.totalHSig, v.visibleGroupsSig, v.prof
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
	if groupsSig != nil && !visibleGroupsEqual(groupsSig.GetUntracked(), groups) {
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
	v.rowGroup = make(map[string]string)
	v.scrollY, v.expectedY, v.lastPlatformY, v.targetTopSpacer = 0, 0, 0, 0
	v.hasExpectedY, v.hasPlatformScroll, v.needsSync, v.userMoved, v.hasPageScroll = false, false, false, false, false
	v.focusedSession, v.hasEndFooter = 0, false
	v.pin, v.lastLoadStartKey, v.lastLoadEndKey = nil, "", ""
	v.winFirst, v.winLast = -1, -1
}

// InvalidateHeights drops measured row heights that a live locale switch made
// stale and rebuilds layout while preserving the current scroll anchor or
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
	v.dropUnmountedHeightsLocked()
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
	v.SetTimeline(roomID, 0, false, msgs, keepBottom)
}

// SetTimeline updates the rendered message slice for roomID and timeline
// context focusedSession (0 for live, >0 for a detached focused view).
func (v *chatVirtualList) SetTimeline(roomID id.RoomID, focusedSession uint64, hasEndFooter bool, msgs []*state.Message, keepBottom bool) {
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	oldCount := len(v.msgs)
	sameRoom := v.roomID == roomID && v.focusedSession == focusedSession
	if !sameRoom {
		v.resetRoomStateLocked(roomID)
		v.focusedSession = focusedSession
	}
	v.hasEndFooter = hasEndFooter
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sameRoom && ((v.pin == nil && !keepBottom) || (v.pin != nil && v.pin.animating)) {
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

	if v.pin != nil && v.pin.animating {
		anchorShift, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileAnimatingPinLocked(hasAnchor, anchorKey, anchorScreenY, true)
	} else if v.pin != nil {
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
	loadMoreEnd := v.loadMoreAtEndLocked("SetMessages")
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
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil {
		v.applyScrollTo(prof, "SetMessages", roomID, *scrollTo, scrollToAnim, !scrollToAnim, map[string]any{"total_h": float32(totalH)})
	}
	if loadMore != nil {
		loadMore()
	}
	if loadMoreEnd != nil {
		loadMoreEnd()
	}
}

// OnViewportLayout records viewport dimensions and preserves the current view.
func (v *chatVirtualList) OnViewportLayout(w, h core.Points, keepBottom bool) {
	if h <= 0 {
		return
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	widthChanged := v.viewportW > 0 && math.Abs(float64(w-v.viewportW)) > float64(vlistWidthResetDelta)
	sizeChanged := widthChanged || math.Abs(float64(h-v.viewportH)) >= float64(vlistHeightEpsilon)

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sizeChanged && len(v.msgs) > 0 && ((v.pin == nil && !keepBottom) || (v.pin != nil && v.pin.animating)) {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
	}

	v.viewportW, v.viewportH = w, h
	if widthChanged {
		v.dropUnmountedHeightsLocked()
	}
	if sizeChanged && len(v.msgs) > 0 {
		v.rebuildLayoutLocked()
		if v.pin != nil && v.pin.animating {
			_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileAnimatingPinLocked(hasAnchor, anchorKey, anchorScreenY, true)
		} else if v.pin != nil {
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
	var loadMore, loadMoreEnd func()
	if sizeChanged {
		loadMore = v.loadMoreAtTopLocked("OnViewportLayout")
		loadMoreEnd = v.loadMoreAtEndLocked("OnViewportLayout")
	}
	v.mu.Unlock()

	if sizeChanged {
		prof.NoteViewportLayout(string(roomID), float32(w), float32(h), keepBottom)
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
}

// OnRowMeasured records a mounted row's laid-out height and updates internal
// scrollY when a row strictly above the viewport changes height; AnchorContent
// shifts the platform scroll atomically via ItemScrollBy.
func (v *chatVirtualList) OnRowMeasured(key string, originY, h core.Points, keepBottom bool) {
	if key == "" || h <= 0 {
		return
	}
	var scrollTo *core.Points
	var scrollToAnim bool
	var scheduleRetarget bool

	v.mu.Lock()
	roomID, prof := v.roomID, v.prof
	idx, ok := v.keyIndex[key]
	if !ok || idx < 0 || idx >= len(v.rowH) {
		v.mu.Unlock()
		return
	}
	prevH := v.rowH[idx]
	v.heights[key] = h
	if math.Abs(float64(h-prevH)) < float64(vlistHeightEpsilon) {
		if v.pin != nil && !v.pin.animating && v.viewportMeasuredLocked() {
			v.pin = nil
		}
		v.mu.Unlock()
		prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
		return
	}

	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if (v.pin == nil && !keepBottom) || (v.pin != nil && v.pin.animating) {
		anchorKey, anchorScreenY, hasAnchor = v.topAnchorLocked()
		if hasAnchor && v.keyIndex[anchorKey] <= idx {
			hasAnchor = false
		}
	}

	v.rebuildLayoutLocked()

	if v.pin != nil && v.pin.animating {
		_, scrollTo, scrollToAnim, scheduleRetarget = v.reconcileAnimatingPinLocked(hasAnchor, anchorKey, anchorScreenY, false)
	} else if v.pin != nil {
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
	loadMoreEnd := v.loadMoreAtEndLocked("OnRowMeasured")
	v.mu.Unlock()

	prof.NoteRowLayout(string(roomID), key, idx, float32(originY), float32(h), float32(prevH))
	v.publishWindow()
	if scheduleRetarget {
		v.scheduleSync()
	} else if scrollTo != nil && v.ref != nil {
		if hasPost {
			// Coalesce all row measurements in the same layout pass into one ScrollTo.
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
	var settleSync bool
	var settleTo *core.Points
	if v.hasExpectedY && math.Abs(float64(ev.Offset.Y-v.expectedY)) <= 2 {
		isEcho, v.hasExpectedY = true, false
		v.scrollY = v.clampYLocked(ev.Offset.Y)
	} else if v.pin != nil && v.pin.animating {
		y := v.clampYLocked(ev.Offset.Y)
		v.scrollY = y
		arrived := math.Abs(float64(ev.Offset.Y-v.pin.animTargetY)) <= 2 ||
			math.Abs(float64(y-v.pin.animTargetY)) <= 2
		if arrived {
			isEcho = true
			v.pin.animating = false
			if target, ok := v.targetForPinLocked(v.pin); ok && math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
				if v.postFn != nil {
					settleSync = true
				} else if stY, hasRef := v.issueScrollToLocked(target, false); hasRef {
					settleTo = &stY
				}
			} else if v.viewportMeasuredLocked() {
				v.pin = nil
			}
		} else if v.pin.acceptAnimOffset(ev.Offset.Y) {
			isEcho = true
		} else {
			v.pin = nil
			v.hasExpectedY, v.needsSync, v.userMoved = false, false, true
			v.syncSeq++
		}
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
	return isEcho, firstVis, lastVis, visOK
}

// OnScrollEnd finalizes any in-flight animated pin once the platform scroll
// comes to rest. It returns true when the scroll rested away from the pin's
// target (for example, a same-direction wheel scroll interrupted it partway).
func (v *chatVirtualList) OnScrollEnd() (interruptedAnim bool) {
	v.mu.Lock()
	if v.pin != nil && v.pin.animating {
		target, ok := v.targetForPinLocked(v.pin)
		atTarget := math.Abs(float64(v.scrollY-v.pin.animTargetY)) <= 2 ||
			(ok && math.Abs(float64(v.scrollY-target)) <= 2)
		if atTarget {
			v.pin.animating = false
			if (!ok || math.Abs(float64(target-v.scrollY)) < float64(vlistHeightEpsilon)) && v.viewportMeasuredLocked() {
				v.pin = nil
			}
		} else {
			v.pin = nil
			v.needsSync = false
			v.syncSeq++
			interruptedAnim = true
		}
	}
	v.mu.Unlock()
	return interruptedAnim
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
		animated = v.shouldAnimateLocked(target, animated)
		targetY, ok = v.issueScrollToLocked(target, animated)
		if !animated && v.viewportMeasuredLocked() {
			v.pin = nil
		}
	} else {
		animated = false
	}
	totalH := v.totalH
	v.mu.Unlock()

	if !animated {
		v.publishWindow()
	}
	if ok {
		v.applyScrollTo(prof, "ScrollToIndexAt", roomID, targetY, animated, !animated, map[string]any{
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
	target := v.maxScrollYLocked()
	animated = v.shouldAnimateLocked(target, animated)
	targetY, ok := v.issueScrollToLocked(target, animated)
	if !animated && v.viewportMeasuredLocked() {
		v.pin = nil
	}
	totalH := v.totalH
	v.mu.Unlock()

	if !animated {
		v.publishWindow()
	}
	if ok {
		v.applyScrollTo(prof, "ScrollToEnd", roomID, targetY, animated, !animated, map[string]any{"total_h": float32(totalH)})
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
	animating := v.pin != nil && v.pin.animating
	if v.pin != nil {
		desired, hasDesired = v.targetForPinLocked(v.pin)
	}
	var targetY core.Points
	var ok bool
	var animated bool
	if hasDesired {
		desired = v.clampYLocked(desired)
		if animating {
			if math.Abs(float64(desired-v.pin.animTargetY)) > 2 {
				animated = v.shouldAnimateLocked(desired, true)
				targetY, ok = v.issueScrollToLocked(desired, animated)
				if !animated && v.viewportMeasuredLocked() {
					v.pin = nil
				}
			}
		} else {
			alreadyThere := v.hasPlatformScroll && math.Abs(float64(v.lastPlatformY-desired)) <= 1.0
			if !alreadyThere {
				targetY, ok = v.issueScrollToLocked(desired, false)
			}
		}
	}
	totalH := v.totalH
	v.mu.Unlock()

	if ok && !animated {
		v.publishWindow()
	}
	if ok {
		v.applyScrollTo(prof, "SyncScrollTo", roomID, targetY, animated, false, map[string]any{"had_pin": hadPin, "total_h": float32(totalH)})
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
