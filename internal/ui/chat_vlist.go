// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"sort"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	vlistPadTop             = core.Points(10)
	vlistPadBottom          = core.Points(10)
	vlistOverscanScreens    = core.Points(1.2)
	vlistLoadMoreScreens    = core.Points(1.5)
	vlistWidthResetDelta    = core.Points(2)
	vlistHeightEpsilon      = core.Points(0.5)
	vlistMinEstimatedHeight = core.Points(44)
)

// visibleRow is a plain-value struct rendered by core.Each so nsgo updates
// individual rows only when their (key, index, top) actually changes.
type visibleRow struct {
	key   string
	index int
	top   core.Points
}

// vlistPin holds a programmatic scroll target (ScrollToIndexAt or ScrollToEnd)
// that survives concurrent timeline splices/prepends until visible rows finish
// measuring or the user takes over scrolling.
type vlistPin struct {
	end        bool
	key        string
	index      int
	viewPos    float32
	viewOffset core.Points
}

// chatVirtualList is a Telegram-style virtualized chat timeline built directly
// on core.Scroll. It owns:
//   - a per-message measured height cache with smart content-aware estimates
//   - O(log N) prefix-sum row offsets
//   - straddling-row-safe top-anchor compensation (zero visible jump on measure or prepend)
//   - splice-proof restore pins
//   - exact top-visible ScrollTopState calculation (available even after UI teardown)
type chatVirtualList struct {
	mu sync.Mutex

	ref *core.Ref

	roomID    id.RoomID
	msgs      []*state.Message
	keys      []string
	keyIndex  map[string]int
	heights   map[string]core.Points
	offsets   []core.Points
	rowH      []core.Points
	totalH    core.Points
	viewportW core.Points
	viewportH core.Points
	scrollY   core.Points

	// Programmatic scroll echo tracking (FIFO of in-flight ScrollTo targets so
	// rapid consecutive adjustments never misclassify an earlier echo as user scroll)
	expectedYs []core.Points

	// Deferred layout flag: while the user is actively wheel/touchpad scrolling,
	// measured heights are cached without calling ScrollTo (which would interrupt
	// GTK momentum glide or drag against the wheel), then flushed once at rest.
	layoutDirty bool

	// Active restore/jump pin (survives splices until measured or cancelled by user)
	pin *vlistPin

	// Pagination at start deduplication
	userMoved        bool
	lastLoadStartKey string
	onLoadMoreAtTop  func()

	// Reactive signals driving the core.Scroll canvas & visible window
	totalHeightSig  *core.Signal[core.Points]
	visibleItemsSig *core.Signal[[]visibleRow]
}

func newChatVirtualList(ref *core.Ref) *chatVirtualList {
	return &chatVirtualList{
		ref:      ref,
		keyIndex: make(map[string]int),
		heights:  make(map[string]core.Points),
	}
}

func (v *chatVirtualList) BindSignals(cx *core.Scope) {
	v.mu.Lock()
	v.totalHeightSig = core.NewSignal(cx, v.totalH)
	v.visibleItemsSig = core.NewSignalFunc(cx, []visibleRow(nil), visibleRowsEqual)
	v.mu.Unlock()
	v.publishWindow()
}

func (v *chatVirtualList) SetOnLoadMoreAtStart(fn func()) {
	v.mu.Lock()
	v.onLoadMoreAtTop = fn
	v.mu.Unlock()
}

func messageRowKey(m *state.Message, fallbackIdx int) string {
	if m == nil {
		return ""
	}
	if m.TransactionID != "" {
		return "txn:" + m.TransactionID
	}
	if m.EventID != "" {
		return string(m.EventID)
	}
	return ""
}

// estimateMessageHeight computes a tight initial height estimate from message
// metadata so rows start very close to their measured size even before mounting.
func estimateMessageHeight(m *state.Message, width core.Points) core.Points {
	if m == nil {
		return vlistMinEstimatedHeight
	}
	h := core.Points(36) // outer padding + sender header
	if m.ReplyTo != nil {
		h += 24
	}
	if isImageMessage(m) {
		_, imgH := inlineImageBoxSize(m.MediaWidth, m.MediaHeight, m.IsSticker)
		h += imgH + 8
	} else if isAttachmentMessage(m) {
		h += 64
	}
	if showMessageBodyText(m) && m.Body != "" {
		textW := width - 96
		if textW < 180 {
			textW = 180
		}
		charsPerLine := int(textW / 7.5)
		if charsPerLine < 20 {
			charsPerLine = 20
		}
		lines := 0
		for _, para := range strings.Split(m.Body, "\n") {
			n := len([]rune(para))
			if n == 0 {
				lines++
			} else {
				lines += (n + charsPerLine - 1) / charsPerLine
			}
		}
		if lines < 1 {
			lines = 1
		}
		h += core.Points(lines) * 20
	}
	if len(m.Reactions) > 0 {
		h += 30
	}
	if h < vlistMinEstimatedHeight {
		h = vlistMinEstimatedHeight
	}
	return h
}

func (v *chatVirtualList) maxScrollYLocked() core.Points {
	if v.totalH <= v.viewportH {
		return 0
	}
	return v.totalH - v.viewportH
}

func (v *chatVirtualList) clampYLocked(y core.Points) core.Points {
	if y < 0 {
		return 0
	}
	if hi := v.maxScrollYLocked(); y > hi {
		return hi
	}
	return y
}

func (v *chatVirtualList) rebuildLayoutLocked() {
	n := len(v.msgs)
	if cap(v.offsets) < n {
		v.offsets = make([]core.Points, n)
		v.rowH = make([]core.Points, n)
	} else {
		v.offsets = v.offsets[:n]
		v.rowH = v.rowH[:n]
	}
	y := vlistPadTop
	for i, m := range v.msgs {
		v.offsets[i] = y
		key := v.keys[i]
		h, ok := v.heights[key]
		if !ok || h <= 0 {
			h = estimateMessageHeight(m, v.viewportW)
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

// indexAtYLocked returns the index of the row containing content coordinate y.
func (v *chatVirtualList) indexAtYLocked(y core.Points) int {
	n := len(v.offsets)
	if n == 0 {
		return -1
	}
	if y <= v.offsets[0] {
		return 0
	}
	idx := sort.Search(n, func(i int) bool {
		return v.offsets[i]+v.rowH[i] > y
	})
	if idx >= n {
		return n - 1
	}
	return idx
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
			idx = resolved
			p.index = resolved
		}
	}
	if idx < 0 {
		idx = 0
	}
	if idx >= len(v.msgs) {
		idx = len(v.msgs) - 1
	}
	at := v.offsets[idx]
	size := v.rowH[idx]
	free := v.viewportH - size
	target := at - core.Points(p.viewPos)*free - p.viewOffset
	return v.clampYLocked(target), true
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

func (v *chatVirtualList) issueScrollToLocked(y core.Points, animated bool) (core.Points, bool) {
	y = v.clampYLocked(y)
	v.scrollY = y
	if !animated {
		v.expectedYs = append(v.expectedYs, y)
		if len(v.expectedYs) > 16 {
			v.expectedYs = v.expectedYs[len(v.expectedYs)-16:]
		}
	}
	return y, v.ref != nil
}

func (v *chatVirtualList) matchExpectedYLocked(y core.Points) bool {
	for i, exp := range v.expectedYs {
		if math.Abs(float64(y-exp)) <= 2 {
			v.expectedYs = v.expectedYs[i+1:]
			return true
		}
	}
	return false
}

func (v *chatVirtualList) computeWindowLocked() (core.Points, []visibleRow) {
	totalH := v.totalH
	if len(v.msgs) == 0 {
		return 0, nil
	}
	vpH := v.viewportH
	if vpH <= 0 {
		vpH = 600
	}
	overscan := vpH * vlistOverscanScreens
	startY := v.scrollY - overscan
	if startY < 0 {
		startY = 0
	}
	endY := v.scrollY + vpH + overscan

	first := v.indexAtYLocked(startY)
	last := v.indexAtYLocked(endY)
	if first < 0 {
		return totalH, nil
	}
	if last >= len(v.msgs) {
		last = len(v.msgs) - 1
	}
	rows := make([]visibleRow, 0, last-first+1)
	for i := first; i <= last; i++ {
		rows = append(rows, visibleRow{
			key:   v.keys[i],
			index: i,
			top:   v.offsets[i],
		})
	}
	return totalH, rows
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
	totalH, rows := v.computeWindowLocked()
	hSig := v.totalHeightSig
	vSig := v.visibleItemsSig
	v.mu.Unlock()

	if hSig != nil && hSig.Get() != totalH {
		hSig.Set(totalH)
	}
	if vSig != nil && !visibleRowsEqual(vSig.Get(), rows) {
		vSig.Set(rows)
	}
}

// ResetForRoom clears per-room state when switching rooms.
func (v *chatVirtualList) ResetForRoom(nextRoomID id.RoomID) {
	v.mu.Lock()
	v.roomID = nextRoomID
	v.msgs = nil
	v.keys = nil
	v.keyIndex = make(map[string]int)
	v.heights = make(map[string]core.Points)
	v.offsets = v.offsets[:0]
	v.rowH = v.rowH[:0]
	v.totalH = 0
	v.scrollY = 0
	v.expectedYs = v.expectedYs[:0]
	v.layoutDirty = false
	v.pin = nil
	v.userMoved = false
	v.lastLoadStartKey = ""
	v.mu.Unlock()
	v.publishWindow()
}

// SetMessages updates the rendered message slice while keeping the visible
// anchor pinned (zero jump on older-history prepends) or following bottom.
func (v *chatVirtualList) SetMessages(roomID id.RoomID, msgs []*state.Message, keepBottom bool) {
	var scrollTo *core.Points

	v.mu.Lock()
	sameRoom := v.roomID == roomID
	if !sameRoom {
		v.roomID = roomID
		v.heights = make(map[string]core.Points)
		v.pin = nil
		v.userMoved = false
		v.lastLoadStartKey = ""
		v.scrollY = 0
	}

	// Capture current top-visible anchor BEFORE mutating the slice (for prepends/updates).
	var anchorKey string
	var anchorScreenY core.Points
	hasAnchor := false
	if sameRoom && !keepBottom && v.pin == nil && len(v.msgs) > 0 && v.viewportH > 0 {
		topIdx := v.indexAtYLocked(v.scrollY)
		if topIdx >= 0 && topIdx < len(v.keys) {
			// If topIdx straddles the top edge, prefer the first fully-visible row below it.
			if v.offsets[topIdx] < v.scrollY && topIdx+1 < len(v.keys) {
				topIdx++
			}
			anchorKey = v.keys[topIdx]
			anchorScreenY = v.offsets[topIdx] - v.scrollY
			hasAnchor = true
		}
	}

	// Update slice & key index map.
	v.msgs = msgs
	if cap(v.keys) < len(msgs) {
		v.keys = make([]string, len(msgs))
	} else {
		v.keys = v.keys[:len(msgs)]
	}
	clear(v.keyIndex)
	for i, m := range msgs {
		k := messageRowKey(m, i)
		v.keys[i] = k
		if k != "" {
			v.keyIndex[k] = i
		}
	}
	v.rebuildLayoutLocked()

	// Re-apply pin, keepBottom, or top-visible anchor compensation.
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
			if math.Abs(float64(newY-v.scrollY)) >= float64(vlistHeightEpsilon) {
				if y, hasRef := v.issueScrollToLocked(newY, false); hasRef {
					scrollTo = &y
				}
			}
		}
	} else {
		v.scrollY = v.clampYLocked(v.scrollY)
	}
	v.mu.Unlock()

	v.publishWindow()
	if scrollTo != nil && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: *scrollTo}, false)
	}
}

// OnViewportLayout records the scroll viewport's exact width and height.
func (v *chatVirtualList) OnViewportLayout(w, h core.Points, keepBottom bool) {
	if h <= 0 {
		return
	}
	var scrollTo *core.Points

	v.mu.Lock()
	widthChanged := v.viewportW > 0 && math.Abs(float64(w-v.viewportW)) > float64(vlistWidthResetDelta)
	sizeChanged := widthChanged || math.Abs(float64(h-v.viewportH)) >= float64(vlistHeightEpsilon)
	v.viewportW = w
	v.viewportH = h
	if widthChanged {
		clear(v.heights)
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
			target := v.maxScrollYLocked()
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		} else {
			v.scrollY = v.clampYLocked(v.scrollY)
		}
	}
	v.mu.Unlock()

	if sizeChanged {
		v.publishWindow()
	}
	if scrollTo != nil && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: *scrollTo}, false)
	}
}

// OnRowMeasured records a row's exact laid-out height. When deferAdjust is
// true (user is actively wheel/touchpad scrolling or gliding), the height is
// cached and layout/ScrollTo compensation is deferred until the scroll rests
// so GTK momentum glide is never interrupted or dragged backward.
func (v *chatVirtualList) OnRowMeasured(key string, h core.Points, keepBottom, deferAdjust bool) {
	if key == "" || h <= 0 {
		return
	}
	var scrollTo *core.Points

	v.mu.Lock()
	idx, ok := v.keyIndex[key]
	if !ok || idx < 0 || idx >= len(v.rowH) {
		v.mu.Unlock()
		return
	}
	prevH := v.rowH[idx]
	v.heights[key] = h
	if math.Abs(float64(h-prevH)) < float64(vlistHeightEpsilon) {
		if v.pin != nil && v.viewportMeasuredLocked() {
			v.pin = nil
		}
		v.mu.Unlock()
		return
	}

	if deferAdjust && v.pin == nil {
		v.layoutDirty = true
		v.mu.Unlock()
		return
	}

	// Choose the visual anchor BEFORE rebuilding offsets.
	anchorIdx := -1
	var anchorScreenY core.Points
	if v.pin == nil && !keepBottom && v.viewportH > 0 {
		topIdx := v.indexAtYLocked(v.scrollY)
		if topIdx >= 0 && topIdx < len(v.offsets) {
			if idx == topIdx && v.offsets[topIdx] < v.scrollY && topIdx+1 < len(v.offsets) {
				anchorIdx = topIdx + 1
			} else if idx < topIdx {
				anchorIdx = topIdx
			}
			if anchorIdx >= 0 {
				anchorScreenY = v.offsets[anchorIdx] - v.scrollY
			}
		}
	}

	v.rebuildLayoutLocked()
	v.layoutDirty = false

	if v.pin != nil {
		if target, ok := v.targetForPinLocked(v.pin); ok {
			if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
				if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
					scrollTo = &y
				}
			}
		}
		if v.viewportMeasuredLocked() {
			v.pin = nil
		}
	} else if keepBottom {
		target := v.maxScrollYLocked()
		if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if anchorIdx >= 0 && anchorIdx < len(v.offsets) {
		newY := v.clampYLocked(v.offsets[anchorIdx] - anchorScreenY)
		if math.Abs(float64(newY-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(newY, false); hasRef {
				scrollTo = &y
			}
		}
	}
	v.mu.Unlock()

	v.publishWindow()
	if scrollTo != nil && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: *scrollTo}, false)
	}
}

// FlushDeferredLayout applies any row-height updates that were cached while
// the user was actively scrolling, anchoring to the first fully-visible row so
// the viewport stays visually motionless.
func (v *chatVirtualList) FlushDeferredLayout(keepBottom bool) {
	var scrollTo *core.Points

	v.mu.Lock()
	if !v.layoutDirty || len(v.msgs) == 0 {
		v.layoutDirty = false
		v.mu.Unlock()
		return
	}
	v.layoutDirty = false

	anchorIdx := -1
	var anchorScreenY core.Points
	if v.pin == nil && !keepBottom && v.viewportH > 0 {
		topIdx := v.indexAtYLocked(v.scrollY)
		if topIdx >= 0 && topIdx < len(v.offsets) {
			if v.offsets[topIdx] < v.scrollY && topIdx+1 < len(v.offsets) {
				anchorIdx = topIdx + 1
			} else {
				anchorIdx = topIdx
			}
			anchorScreenY = v.offsets[anchorIdx] - v.scrollY
		}
	}

	v.rebuildLayoutLocked()

	if v.pin != nil {
		if target, ok := v.targetForPinLocked(v.pin); ok {
			if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
				if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
					scrollTo = &y
				}
			}
		}
	} else if keepBottom {
		target := v.maxScrollYLocked()
		if math.Abs(float64(target-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(target, false); hasRef {
				scrollTo = &y
			}
		}
	} else if anchorIdx >= 0 && anchorIdx < len(v.offsets) {
		newY := v.clampYLocked(v.offsets[anchorIdx] - anchorScreenY)
		if math.Abs(float64(newY-v.scrollY)) >= float64(vlistHeightEpsilon) {
			if y, hasRef := v.issueScrollToLocked(newY, false); hasRef {
				scrollTo = &y
			}
		}
	}
	v.mu.Unlock()

	v.publishWindow()
	if scrollTo != nil && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: *scrollTo}, false)
	}
}

// OnPlatformScroll updates scrollY from a native core.ScrollEvent. Returns
// isEcho=true when the event is simply the platform echoing one of our own
// programmatic ScrollTo adjustments.
func (v *chatVirtualList) OnPlatformScroll(ev core.ScrollEvent) (isEcho bool, firstVis, lastVis int, visOK bool) {
	var loadMoreFn func()

	v.mu.Lock()
	if ev.Size.Height > 0 {
		v.viewportH = ev.Size.Height
	}
	if v.matchExpectedYLocked(ev.Offset.Y) {
		isEcho = true
		if len(v.expectedYs) == 0 {
			v.scrollY = v.clampYLocked(ev.Offset.Y)
		}
	} else {
		v.expectedYs = v.expectedYs[:0]
		v.userMoved = true
		v.scrollY = v.clampYLocked(ev.Offset.Y)
	}
	firstVis, lastVis, visOK = v.viewableRangeLocked()

	// Trigger OnLoadMoreAtStart when scrolled within 1.5 viewports of the top.
	if v.userMoved && v.onLoadMoreAtTop != nil && len(v.msgs) > 0 && v.viewportH > 0 {
		if v.scrollY <= v.viewportH*vlistLoadMoreScreens {
			earliestKey := v.keys[0]
			if earliestKey != "" && earliestKey != v.lastLoadStartKey {
				v.lastLoadStartKey = earliestKey
				loadMoreFn = v.onLoadMoreAtTop
			}
		}
	}
	v.mu.Unlock()

	v.publishWindow()
	if loadMoreFn != nil {
		loadMoreFn()
	}
	return isEcho, firstVis, lastVis, visOK
}

// ClearPin cancels any active restore/jump pin (called immediately on user drag/scroll).
func (v *chatVirtualList) ClearPin() {
	v.mu.Lock()
	v.pin = nil
	v.userMoved = true
	v.mu.Unlock()
}

// ScrollToIndexAt scrolls to show message index at viewPosition (0=top, 1=bottom)
// shifted by viewOffset, holding a splice-proof pin until visible rows measure.
func (v *chatVirtualList) ScrollToIndexAt(index int, viewPos float32, viewOffset core.Points, animated bool) {
	var targetY core.Points
	var ok bool

	v.mu.Lock()
	if len(v.msgs) == 0 {
		v.mu.Unlock()
		return
	}
	if index < 0 {
		index = 0
	}
	if index >= len(v.msgs) {
		index = len(v.msgs) - 1
	}
	pin := &vlistPin{
		key:        v.keys[index],
		index:      index,
		viewPos:    viewPos,
		viewOffset: viewOffset,
	}
	v.pin = pin
	v.userMoved = true
	if target, valid := v.targetForPinLocked(pin); valid {
		targetY, ok = v.issueScrollToLocked(target, animated)
		if !animated && v.viewportMeasuredLocked() {
			v.pin = nil
		}
	}
	v.mu.Unlock()

	v.publishWindow()
	if ok && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: targetY}, animated)
	}
}

// ScrollToEnd scrolls to the bottom of the timeline.
func (v *chatVirtualList) ScrollToEnd(animated bool) {
	var targetY core.Points
	var ok bool

	v.mu.Lock()
	pin := &vlistPin{end: true}
	v.pin = pin
	target := v.maxScrollYLocked()
	targetY, ok = v.issueScrollToLocked(target, animated)
	if !animated && v.viewportMeasuredLocked() {
		v.pin = nil
	}
	v.mu.Unlock()

	v.publishWindow()
	if ok && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: targetY}, animated)
	}
}

// ScrollToY moves directly to content offset y (used by snappyCurve animation).
func (v *chatVirtualList) ScrollToY(y core.Points, animated bool) {
	v.mu.Lock()
	targetY, ok := v.issueScrollToLocked(y, animated)
	v.mu.Unlock()

	v.publishWindow()
	if ok && v.ref != nil {
		v.ref.ScrollTo(core.Point{Y: targetY}, animated)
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
	m := v.msgs[idx]
	if m == nil || m.IsPending || m.EventID == "" {
		return idx, "", v.scrollY - v.offsets[idx], true
	}
	return idx, m.EventID, v.scrollY - v.offsets[idx], true
}

func (v *chatVirtualList) viewableRangeLocked() (first, last int, ok bool) {
	if len(v.msgs) == 0 || v.viewportH <= 0 {
		return -1, -1, false
	}
	vpStart := v.scrollY
	vpEnd := v.scrollY + v.viewportH
	first = -1
	last = -1
	startIdx := v.indexAtYLocked(vpStart)
	if startIdx < 0 {
		return -1, -1, false
	}
	for i := startIdx; i < len(v.msgs); i++ {
		top := v.offsets[i]
		h := v.rowH[i]
		if top >= vpEnd {
			break
		}
		visTop := max(top, vpStart)
		visBot := min(top+h, vpEnd)
		if h > 0 && (visBot-visTop)/h >= 0.30 {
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
