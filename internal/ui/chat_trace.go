// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"sync"
	"time"

	"crychic/internal/uiprof"
)

// chatTraceGeometry tracks chatView's laid-out spacer/row geometry vs target
// state so scroll glitches are detected automatically during flight traces.
type chatTraceGeometry struct {
	RoomID            string
	MsgCount          int
	TargetTopSpacerH  float32
	TargetBotSpacerH  float32
	LaidOutTopSpacerY float32
	LaidOutTopSpacerH float32
	LaidOutBotSpacerY float32
	LaidOutBotSpacerH float32
	ViewportW         float32
	ViewportH         float32
	LastScrollY       float32
	LastPlatformY     float32
	LastPlatformContH float32
	LastPlatformVpH   float32
	HasPlatformScroll bool
	RowBounds         map[string][2]float32
	LastMutationAt    time.Time
	LastBlankReportAt time.Time
	FirstPaintLogged  bool
}

// chatTraceMonitor adapts chatView's spacer-based virtual list instrumentation
// onto a generic uiprof.Sink. All methods are nil-safe.
type chatTraceMonitor struct {
	sink         uiprof.Sink
	mu           sync.Mutex
	geom         chatTraceGeometry
	closed       bool
	stopWatchdog chan struct{}
}

func newChatTraceMonitor(sink uiprof.Sink) *chatTraceMonitor {
	if sink == nil {
		return nil
	}
	m := &chatTraceMonitor{
		sink:         sink,
		geom:         chatTraceGeometry{RowBounds: make(map[string][2]float32)},
		stopWatchdog: make(chan struct{}),
	}
	go m.blankViewportWatchdog()
	return m
}

func (m *chatTraceMonitor) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	m.closed = true
	close(m.stopWatchdog)
	m.mu.Unlock()
}

func (m *chatTraceMonitor) Record(actor uiprof.Actor, name, room string, data map[string]any) {
	if m == nil || m.sink == nil {
		return
	}
	m.sink.Record(actor, name, room, data)
}

func (m *chatTraceMonitor) OnRoomReset(nextRoom string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.geom.RoomID = nextRoom
	m.geom.MsgCount = 0
	m.geom.TargetTopSpacerH = 0
	m.geom.TargetBotSpacerH = 0
	m.geom.LaidOutTopSpacerH = 0
	m.geom.LaidOutBotSpacerH = 0
	m.geom.LastScrollY = 0
	m.geom.LastPlatformY = 0
	m.geom.HasPlatformScroll = false
	clear(m.geom.RowBounds)
	m.geom.LastMutationAt = time.Now()
	m.geom.LastBlankReportAt = time.Time{}
}

func (m *chatTraceMonitor) NoteSetMessages(room string, msgCount int, targetTop, targetBot, scrollY float32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.geom.RoomID != room {
		clear(m.geom.RowBounds)
		m.geom.RoomID = room
		m.geom.HasPlatformScroll = false
		m.geom.LastPlatformY = 0
	}
	m.geom.MsgCount = msgCount
	m.geom.TargetTopSpacerH = targetTop
	m.geom.TargetBotSpacerH = targetBot
	m.geom.LastScrollY = scrollY
	m.geom.LastMutationAt = time.Now()
}

func (m *chatTraceMonitor) NoteWindow(targetTop, targetBot, scrollY float32, activeKeys []string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.geom.TargetTopSpacerH = targetTop
	m.geom.TargetBotSpacerH = targetBot
	m.geom.LastScrollY = scrollY
	if len(m.geom.RowBounds) > 0 {
		if len(activeKeys) == 0 {
			clear(m.geom.RowBounds)
		} else {
			keep := make(map[string]struct{}, len(activeKeys))
			for _, k := range activeKeys {
				keep[k] = struct{}{}
			}
			for k := range m.geom.RowBounds {
				if _, ok := keep[k]; !ok {
					delete(m.geom.RowBounds, k)
				}
			}
		}
	}
}

func (m *chatTraceMonitor) NoteScrollTo(caller, room string, targetY float32, animated bool, extra map[string]any) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.geom.LastScrollY = targetY
	m.geom.LastMutationAt = time.Now()
	targetTop := m.geom.TargetTopSpacerH
	laidTop := m.geom.LaidOutTopSpacerH
	vpH := m.geom.ViewportH
	m.mu.Unlock()

	lag := targetTop - laidTop
	if extra == nil {
		extra = make(map[string]any)
	}
	extra["caller"] = caller
	extra["target_y"] = traceRound2(targetY)
	extra["animated"] = animated
	extra["target_top_spacer"] = traceRound2(targetTop)
	extra["laid_out_top_spacer"] = traceRound2(laidTop)
	extra["viewport_h"] = traceRound2(vpH)
	m.sink.Record(uiprof.ActorUI, "vlist.scroll_to", room, extra)

	if math.Abs(float64(lag)) > 2 && targetY > 1 {
		m.sink.RecordAnomaly("spacer_layout_lag", room, map[string]any{
			"caller":              caller,
			"target_y":            traceRound2(targetY),
			"target_top_spacer":   traceRound2(targetTop),
			"laid_out_top_spacer": traceRound2(laidTop),
			"lag_px":              traceRound2(lag),
		})
	}
}

func (m *chatTraceMonitor) NoteViewportLayout(room string, w, h float32, keepBottom bool) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.geom.ViewportW = w
	m.geom.ViewportH = h
	m.mu.Unlock()
	m.sink.Record(uiprof.ActorPlatform, "viewport.layout", room, map[string]any{
		"w":           traceRound2(w),
		"h":           traceRound2(h),
		"keep_bottom": keepBottom,
	})
}

func (m *chatTraceMonitor) NoteSpacerLayout(room, which string, originY, h float32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	var target float32
	if which == "top" {
		m.geom.LaidOutTopSpacerY = originY
		m.geom.LaidOutTopSpacerH = h
		target = m.geom.TargetTopSpacerH
	} else {
		m.geom.LaidOutBotSpacerY = originY
		m.geom.LaidOutBotSpacerH = h
		target = m.geom.TargetBotSpacerH
	}
	m.mu.Unlock()
	m.sink.Record(uiprof.ActorPlatform, "spacer."+which+".layout", room, map[string]any{
		"origin_y": traceRound2(originY),
		"h":        traceRound2(h),
		"target_h": traceRound2(target),
		"diff_px":  traceRound2(h - target),
	})
}

func (m *chatTraceMonitor) NoteRowLayout(room, key string, idx int, originY, h, prevH float32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.geom.RowBounds[key] = [2]float32{originY, h}
	firstPaint := false
	if !m.geom.FirstPaintLogged && h > 0 {
		m.geom.FirstPaintLogged = true
		firstPaint = true
	}
	m.mu.Unlock()
	if firstPaint {
		m.sink.Record(uiprof.ActorUI, "startup.first_row_layout", room, map[string]any{
			"key":      key,
			"idx":      idx,
			"origin_y": traceRound2(originY),
			"h":        traceRound2(h),
		})
	}
	delta := h - prevH
	if math.Abs(float64(delta)) >= 0.5 || prevH == 0 {
		m.sink.Record(uiprof.ActorPlatform, "row.layout", room, map[string]any{
			"key":      key,
			"idx":      idx,
			"origin_y": traceRound2(originY),
			"h":        traceRound2(h),
			"prev_h":   traceRound2(prevH),
			"delta_h":  traceRound2(delta),
		})
	}
}

func (m *chatTraceMonitor) NotePlatformScroll(room string, offsetY, contentH, viewportH float32, isEcho, clampedZero, pinActive bool, expectedCount int, topEventID string, topOffset float32) {
	if m == nil {
		return
	}
	m.mu.Lock()
	prevY := m.geom.LastPlatformY
	hadPrev := m.geom.HasPlatformScroll
	deltaY := float32(0)
	if hadPrev {
		deltaY = offsetY - prevY
	}
	m.geom.LastPlatformY = offsetY
	m.geom.LastPlatformContH = contentH
	m.geom.LastPlatformVpH = viewportH
	m.geom.HasPlatformScroll = true
	if !isEcho {
		m.geom.LastMutationAt = time.Now()
	}
	if viewportH > 0 {
		m.geom.ViewportH = viewportH
	}
	wantedY := m.geom.LastScrollY
	targetTop := m.geom.TargetTopSpacerH
	laidTop := m.geom.LaidOutTopSpacerH
	m.mu.Unlock()

	actor := uiprof.ActorUser
	name := "user.scroll"
	if isEcho {
		actor = uiprof.ActorPlatform
		name = "scroll.echo"
	}

	m.sink.Record(actor, name, room, map[string]any{
		"offset_y":        traceRound2(offsetY),
		"delta_y":         traceRound2(deltaY),
		"content_h":       traceRound2(contentH),
		"viewport_h":      traceRound2(viewportH),
		"is_echo":         isEcho,
		"clamped_zero":    clampedZero,
		"pin_active":      pinActive,
		"expected_queued": expectedCount,
		"top_event_id":    topEventID,
		"top_offset":      traceRound2(topOffset),
		"vlist_scroll_y":  traceRound2(wantedY),
	})

	if clampedZero || (!isEcho && pinActive && expectedCount > 0 && math.Abs(float64(offsetY-wantedY)) > 8) {
		m.sink.RecordAnomaly("scroll_clamped", room, map[string]any{
			"reported_y":          traceRound2(offsetY),
			"wanted_y":            traceRound2(wantedY),
			"content_h":           traceRound2(contentH),
			"viewport_h":          traceRound2(viewportH),
			"target_top_spacer":   traceRound2(targetTop),
			"laid_out_top_spacer": traceRound2(laidTop),
		})
	}
}

func (m *chatTraceMonitor) blankViewportWatchdog() {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopWatchdog:
			return
		case <-ticker.C:
			m.checkBlankViewport()
		}
	}
}

func (m *chatTraceMonitor) checkBlankViewport() {
	m.mu.Lock()
	if m.closed || m.geom.MsgCount == 0 || m.geom.ViewportH <= 0 {
		m.mu.Unlock()
		return
	}
	if time.Since(m.geom.LastMutationAt) < 200*time.Millisecond {
		m.mu.Unlock()
		return
	}
	if !m.geom.LastBlankReportAt.IsZero() && time.Since(m.geom.LastBlankReportAt) < 1500*time.Millisecond {
		m.mu.Unlock()
		return
	}
	actualY := m.geom.LastPlatformY
	if !m.geom.HasPlatformScroll {
		actualY = 0
	}
	vpTop := actualY
	vpBot := actualY + m.geom.ViewportH
	minRowY := float32(math.MaxFloat32)
	maxRowY := float32(0)
	visibleRows := 0
	for _, b := range m.geom.RowBounds {
		ry, rh := b[0], b[1]
		if rh <= 0 {
			continue
		}
		if ry < minRowY {
			minRowY = ry
		}
		if ry+rh > maxRowY {
			maxRowY = ry + rh
		}
		if ry+rh > vpTop && ry < vpBot {
			visibleRows++
		}
	}
	if visibleRows != 0 {
		m.mu.Unlock()
		return
	}
	m.geom.LastBlankReportAt = time.Now()
	if minRowY == float32(math.MaxFloat32) {
		minRowY = -1
	}
	room := m.geom.RoomID
	payload := map[string]any{
		"msg_count":           m.geom.MsgCount,
		"actual_platform_y":   traceRound2(actualY),
		"has_platform_scroll": m.geom.HasPlatformScroll,
		"vlist_scroll_y":      traceRound2(m.geom.LastScrollY),
		"viewport_h":          traceRound2(m.geom.ViewportH),
		"platform_content_h":  traceRound2(m.geom.LastPlatformContH),
		"target_top_spacer":   traceRound2(m.geom.TargetTopSpacerH),
		"laid_out_top_spacer": traceRound2(m.geom.LaidOutTopSpacerH),
		"laid_out_rows":       len(m.geom.RowBounds),
		"min_row_y":           traceRound2(minRowY),
		"max_row_y":           traceRound2(maxRowY),
	}
	m.mu.Unlock()
	m.sink.RecordAnomaly("blank_viewport", room, payload)
}

func traceRound2(v float32) float64 {
	return math.Round(float64(v)*100) / 100
}
