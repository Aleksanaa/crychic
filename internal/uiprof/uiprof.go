// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package uiprof provides a lightweight JSONL flight recorder and automatic
// glitch detector for Crychic's UI. It complements `nsgo dev -trace` by
// interleaving user actions, Crychic's scroll/restore state decisions, GTK's
// actual OnScroll/OnLayout feedback, and automatic UI glitch flags
// (blank_viewport, scroll_clamped, spacer_layout_lag, unexpected_jump).
package uiprof

import (
	"bufio"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Actor identifies who originated a recorded event.
type Actor string

const (
	ActorUser     Actor = "user"
	ActorUI       Actor = "ui"
	ActorPlatform Actor = "platform"
	ActorAnomaly  Actor = "anomaly"
)

// Event is a single line in the JSONL flight recorder trace.
type Event struct {
	Seq   uint64         `json:"seq"`
	TsMS  float64        `json:"ts_ms"`
	Wall  string         `json:"wall"`
	Actor Actor          `json:"actor"`
	Name  string         `json:"event"`
	Room  string         `json:"room,omitempty"`
	Data  map[string]any `json:"data,omitempty"`
}

// Geometry tracks the ground-truth GTK laid-out geometry vs Crychic's
// target state so glitches (blank viewport, clamped ScrollTo, spacer lag)
// are caught automatically in real time.
type Geometry struct {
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
	RowBounds         map[string][2]float32 // key -> [originY, height]
	LastMutationAt    time.Time
	LastBlankReportAt time.Time
	FirstPaintLogged  bool
}

// Recorder writes structured UI trace events to a JSONL file.
// All methods are nil-safe so profiling has zero cost when disabled.
type Recorder struct {
	mu           sync.Mutex
	start        time.Time
	file         *os.File
	bw           *bufio.Writer
	path         string
	seq          uint64
	counts       map[Actor]int
	anomalies    map[string]int
	geom         Geometry
	closed       bool
	stopWatchdog chan struct{}
}

// Open creates a new flight recorder writing to path. If path is empty, a
// timestamped file is created under filepath.Join(traceDir, "traces").
func Open(traceDir, path string) (*Recorder, error) {
	if path == "" {
		dir := filepath.Join(traceDir, "traces")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("create trace dir: %w", err)
		}
		name := fmt.Sprintf("trace-%s.jsonl", time.Now().Format("20060102-150405"))
		path = filepath.Join(dir, name)
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("create trace parent dir: %w", err)
		}
	}

	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return nil, fmt.Errorf("open trace file: %w", err)
	}

	// Best-effort latest.jsonl symlink alongside timestamped traces.
	latest := filepath.Join(filepath.Dir(path), "latest.jsonl")
	_ = os.Remove(latest)
	_ = os.Symlink(filepath.Base(path), latest)

	start := core.ProcessStart()
	if start.IsZero() {
		start = time.Now()
	}

	r := &Recorder{
		start:        start,
		file:         f,
		bw:           bufio.NewWriterSize(f, 32*1024),
		path:         path,
		counts:       make(map[Actor]int),
		anomalies:    make(map[string]int),
		geom:         Geometry{RowBounds: make(map[string][2]float32)},
		stopWatchdog: make(chan struct{}),
	}

	r.Record(ActorUI, "session.start", "", map[string]any{
		"path": path,
		"pid":  os.Getpid(),
	})

	go r.blankViewportWatchdog()
	return r, nil
}

// Path returns the trace file path, or "" if r is nil.
func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// Record appends a single event to the trace and flushes it so traces survive
// abrupt termination.
func (r *Recorder) Record(actor Actor, name, room string, data map[string]any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recordLocked(actor, name, room, data)
}

func (r *Recorder) recordLocked(actor Actor, name, room string, data map[string]any) {
	if r.closed {
		return
	}
	now := time.Now()
	r.seq++
	r.counts[actor]++
	if actor == ActorAnomaly {
		r.anomalies[name]++
	}
	ev := Event{
		Seq:   r.seq,
		TsMS:  math.Round(float64(now.Sub(r.start).Microseconds())) / 1000.0,
		Wall:  now.Format(time.RFC3339Nano),
		Actor: actor,
		Name:  name,
		Room:  room,
		Data:  data,
	}
	b, err := json.Marshal(ev)
	if err != nil {
		return
	}
	_, _ = r.bw.Write(b)
	_ = r.bw.WriteByte('\n')
	_ = r.bw.Flush()
}

// RecordAnomaly records a detected UI glitch.
func (r *Recorder) RecordAnomaly(name, room string, data map[string]any) {
	r.Record(ActorAnomaly, name, room, data)
}

// OnRoomReset clears per-room laid-out geometry tracking.
func (r *Recorder) OnRoomReset(nextRoom string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.geom.RoomID = nextRoom
	r.geom.MsgCount = 0
	r.geom.TargetTopSpacerH = 0
	r.geom.TargetBotSpacerH = 0
	r.geom.LaidOutTopSpacerH = 0
	r.geom.LaidOutBotSpacerH = 0
	r.geom.LastScrollY = 0
	r.geom.LastPlatformY = 0
	r.geom.HasPlatformScroll = false
	clear(r.geom.RowBounds)
	r.geom.LastMutationAt = time.Now()
	r.geom.LastBlankReportAt = time.Time{}
}

// NoteSetMessages updates tracked message count and target scroll position.
func (r *Recorder) NoteSetMessages(room string, msgCount int, targetTop, targetBot, scrollY float32) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.geom.RoomID != room {
		clear(r.geom.RowBounds)
		r.geom.RoomID = room
		r.geom.HasPlatformScroll = false
		r.geom.LastPlatformY = 0
	}
	r.geom.MsgCount = msgCount
	r.geom.TargetTopSpacerH = targetTop
	r.geom.TargetBotSpacerH = targetBot
	r.geom.LastScrollY = scrollY
	r.geom.LastMutationAt = time.Now()
}

// NoteWindow updates target spacer heights whenever publishWindow runs and
// prunes RowBounds to currently mounted visible keys so unmounted rows never
// mask blank_viewport detection.
func (r *Recorder) NoteWindow(targetTop, targetBot, scrollY float32, activeKeys []string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.geom.TargetTopSpacerH = targetTop
	r.geom.TargetBotSpacerH = targetBot
	r.geom.LastScrollY = scrollY
	if len(r.geom.RowBounds) > 0 {
		if len(activeKeys) == 0 {
			clear(r.geom.RowBounds)
		} else {
			keep := make(map[string]struct{}, len(activeKeys))
			for _, k := range activeKeys {
				keep[k] = struct{}{}
			}
			for k := range r.geom.RowBounds {
				if _, ok := keep[k]; !ok {
					delete(r.geom.RowBounds, k)
				}
			}
		}
	}
}

// NoteScrollTo checks whether ScrollTo was issued while GTK's laid-out
// topSpacer still lags behind topSpacerSig (a classic clamping root cause).
func (r *Recorder) NoteScrollTo(caller, room string, targetY float32, animated bool, extra map[string]any) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.geom.LastScrollY = targetY
	r.geom.LastMutationAt = time.Now()

	lag := r.geom.TargetTopSpacerH - r.geom.LaidOutTopSpacerH
	if extra == nil {
		extra = make(map[string]any)
	}
	extra["caller"] = caller
	extra["target_y"] = round2(targetY)
	extra["animated"] = animated
	extra["target_top_spacer"] = round2(r.geom.TargetTopSpacerH)
	extra["laid_out_top_spacer"] = round2(r.geom.LaidOutTopSpacerH)
	extra["viewport_h"] = round2(r.geom.ViewportH)
	r.recordLocked(ActorUI, "vlist.scroll_to", room, extra)

	if math.Abs(float64(lag)) > 2 && targetY > 1 {
		r.recordLocked(ActorAnomaly, "spacer_layout_lag", room, map[string]any{
			"caller":              caller,
			"target_y":            round2(targetY),
			"target_top_spacer":   round2(r.geom.TargetTopSpacerH),
			"laid_out_top_spacer": round2(r.geom.LaidOutTopSpacerH),
			"lag_px":              round2(lag),
		})
	}
}

// NoteViewportLayout records GTK's laid-out viewport dimensions.
func (r *Recorder) NoteViewportLayout(room string, w, h float32, keepBottom bool) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.geom.ViewportW = w
	r.geom.ViewportH = h
	r.recordLocked(ActorPlatform, "viewport.layout", room, map[string]any{
		"w":           round2(w),
		"h":           round2(h),
		"keep_bottom": keepBottom,
	})
}

// NoteSpacerLayout records GTK's actual laid-out top/bottom spacer bounds.
func (r *Recorder) NoteSpacerLayout(room, which string, originY, h float32) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var target float32
	if which == "top" {
		r.geom.LaidOutTopSpacerY = originY
		r.geom.LaidOutTopSpacerH = h
		target = r.geom.TargetTopSpacerH
	} else {
		r.geom.LaidOutBotSpacerY = originY
		r.geom.LaidOutBotSpacerH = h
		target = r.geom.TargetBotSpacerH
	}
	r.recordLocked(ActorPlatform, "spacer."+which+".layout", room, map[string]any{
		"origin_y": round2(originY),
		"h":        round2(h),
		"target_h": round2(target),
		"diff_px":  round2(h - target),
	})
}

// NoteRowLayout records GTK's actual laid-out row originY and height.
func (r *Recorder) NoteRowLayout(room, key string, idx int, originY, h, prevH float32) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.geom.RowBounds[key] = [2]float32{originY, h}
	if !r.geom.FirstPaintLogged && h > 0 {
		r.geom.FirstPaintLogged = true
		r.recordLocked(ActorUI, "startup.first_row_layout", room, map[string]any{
			"key":      key,
			"idx":      idx,
			"origin_y": round2(originY),
			"h":        round2(h),
		})
	}
	delta := h - prevH
	if math.Abs(float64(delta)) >= 0.5 || prevH == 0 {
		r.recordLocked(ActorPlatform, "row.layout", room, map[string]any{
			"key":      key,
			"idx":      idx,
			"origin_y": round2(originY),
			"h":        round2(h),
			"prev_h":   round2(prevH),
			"delta_h":  round2(delta),
		})
	}
}

// NotePlatformScroll records a native GTK scroll event and flags clamped
// ScrollTo or unexpected jumps.
func (r *Recorder) NotePlatformScroll(room string, offsetY, contentH, viewportH float32, isEcho, clampedZero, pinActive bool, expectedCount int, topEventID string, topOffset float32) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	prevY := r.geom.LastPlatformY
	hadPrev := r.geom.HasPlatformScroll
	deltaY := float32(0)
	if hadPrev {
		deltaY = offsetY - prevY
	}
	r.geom.LastPlatformY = offsetY
	r.geom.LastPlatformContH = contentH
	r.geom.LastPlatformVpH = viewportH
	r.geom.HasPlatformScroll = true
	if !isEcho {
		r.geom.LastMutationAt = time.Now()
	}
	if viewportH > 0 {
		r.geom.ViewportH = viewportH
	}

	actor := ActorUser
	name := "user.scroll"
	if isEcho {
		actor = ActorPlatform
		name = "scroll.echo"
	}

	r.recordLocked(actor, name, room, map[string]any{
		"offset_y":        round2(offsetY),
		"delta_y":         round2(deltaY),
		"content_h":       round2(contentH),
		"viewport_h":      round2(viewportH),
		"is_echo":         isEcho,
		"clamped_zero":    clampedZero,
		"pin_active":      pinActive,
		"expected_queued": expectedCount,
		"top_event_id":    topEventID,
		"top_offset":      round2(topOffset),
		"vlist_scroll_y":  round2(r.geom.LastScrollY),
	})

	if clampedZero {
		r.recordLocked(ActorAnomaly, "scroll_clamped", room, map[string]any{
			"reported_y":          round2(offsetY),
			"wanted_y":            round2(r.geom.LastScrollY),
			"content_h":           round2(contentH),
			"viewport_h":          round2(viewportH),
			"target_top_spacer":   round2(r.geom.TargetTopSpacerH),
			"laid_out_top_spacer": round2(r.geom.LaidOutTopSpacerH),
		})
	} else if !isEcho && pinActive && expectedCount > 0 && math.Abs(float64(offsetY-r.geom.LastScrollY)) > 8 {
		r.recordLocked(ActorAnomaly, "scroll_clamped", room, map[string]any{
			"reported_y":          round2(offsetY),
			"wanted_y":            round2(r.geom.LastScrollY),
			"content_h":           round2(contentH),
			"viewport_h":          round2(viewportH),
			"target_top_spacer":   round2(r.geom.TargetTopSpacerH),
			"laid_out_top_spacer": round2(r.geom.LaidOutTopSpacerH),
		})
	}
}

// blankViewportWatchdog periodically checks whether the chat viewport is
// settled on a blank spacer region while messages exist.
func (r *Recorder) blankViewportWatchdog() {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-r.stopWatchdog:
			return
		case <-ticker.C:
			r.checkBlankViewport()
		}
	}
}

func (r *Recorder) checkBlankViewport() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed || r.geom.MsgCount == 0 || r.geom.ViewportH <= 0 {
		return
	}
	if time.Since(r.geom.LastMutationAt) < 200*time.Millisecond {
		return
	}
	if !r.geom.LastBlankReportAt.IsZero() && time.Since(r.geom.LastBlankReportAt) < 1500*time.Millisecond {
		return
	}

	// Determine the actual scroll Y GTK is currently displaying.
	actualY := r.geom.LastPlatformY
	if !r.geom.HasPlatformScroll {
		// If GTK never reported a scroll event, it is still at 0!
		actualY = 0
	}
	vpTop := actualY
	vpBot := actualY + r.geom.ViewportH

	minRowY := float32(math.MaxFloat32)
	maxRowY := float32(0)
	visibleRows := 0
	for _, b := range r.geom.RowBounds {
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

	if visibleRows == 0 {
		r.geom.LastBlankReportAt = time.Now()
		if minRowY == float32(math.MaxFloat32) {
			minRowY = -1
		}
		r.recordLocked(ActorAnomaly, "blank_viewport", r.geom.RoomID, map[string]any{
			"msg_count":           r.geom.MsgCount,
			"actual_platform_y":   round2(actualY),
			"has_platform_scroll": r.geom.HasPlatformScroll,
			"vlist_scroll_y":      round2(r.geom.LastScrollY),
			"viewport_h":          round2(r.geom.ViewportH),
			"platform_content_h":  round2(r.geom.LastPlatformContH),
			"target_top_spacer":   round2(r.geom.TargetTopSpacerH),
			"laid_out_top_spacer": round2(r.geom.LaidOutTopSpacerH),
			"laid_out_rows":       len(r.geom.RowBounds),
			"min_row_y":           round2(minRowY),
			"max_row_y":           round2(maxRowY),
		})
	}
}

// Summary returns a copy of the event and anomaly counts recorded so far.
func (r *Recorder) Summary() (counts map[Actor]int, anomalies map[string]int) {
	if r == nil {
		return nil, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	counts = make(map[Actor]int, len(r.counts))
	for k, v := range r.counts {
		counts[k] = v
	}
	anomalies = make(map[string]int, len(r.anomalies))
	for k, v := range r.anomalies {
		anomalies[k] = v
	}
	return counts, anomalies
}

// Close flushes a final summary event, stops the watchdog, and closes the file.
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	close(r.stopWatchdog)
	r.recordLocked(ActorUI, "session.end", r.geom.RoomID, map[string]any{
		"counts":    r.counts,
		"anomalies": r.anomalies,
	})
	r.closed = true
	_ = r.bw.Flush()
	err := r.file.Close()
	r.mu.Unlock()
	return err
}

func round2(v float32) float64 {
	return math.Round(float64(v)*100) / 100
}
