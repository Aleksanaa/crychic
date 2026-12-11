// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package uiprof provides a lightweight JSONL flight recorder sink for
// interleaving structured user, UI, platform, and anomaly events.
package uiprof

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Sink is the generic trace-recording contract consumed by UI monitors.
type Sink interface {
	Record(actor Actor, name, room string, data map[string]any)
	RecordAnomaly(name, room string, data map[string]any)
}

// Recorder writes structured trace events to a JSONL file.
// All methods are nil-safe so profiling has zero cost when disabled.
type Recorder struct {
	mu        sync.Mutex
	start     time.Time
	file      *os.File
	bw        *bufio.Writer
	path      string
	seq       uint64
	counts    map[Actor]int
	anomalies map[string]int
	lastRoom  string
	onClose   []func()
	closed    bool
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
		start:     start,
		file:      f,
		bw:        bufio.NewWriterSize(f, 32*1024),
		path:      path,
		counts:    make(map[Actor]int),
		anomalies: make(map[string]int),
	}

	r.Record(ActorUI, "session.start", "", map[string]any{
		"path": path,
		"pid":  os.Getpid(),
	})

	return r, nil
}

// Dir is the traces directory under traceDir.
func Dir(traceDir string) string { return filepath.Join(traceDir, "traces") }

// TraceFiles lists the timestamped trace files under Dir(traceDir), oldest
// first. It skips the latest.jsonl symlink and non-trace entries, because
// Diagnostics names zip entries by base name and the symlink would
// duplicate the current trace. A missing directory yields no files and no
// error.
func TraceFiles(traceDir string) ([]string, error) {
	entries, err := os.ReadDir(Dir(traceDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasPrefix(n, "trace-") && strings.HasSuffix(n, ".jsonl") {
			paths = append(paths, filepath.Join(Dir(traceDir), n))
		}
	}
	slices.Sort(paths)
	return paths, nil
}

// Path returns the trace file path, or "" if r is nil.
func (r *Recorder) Path() string {
	if r == nil {
		return ""
	}
	return r.path
}

// OnClose registers a cleanup hook executed before Close finishes.
func (r *Recorder) OnClose(fn func()) {
	if r == nil || fn == nil {
		return
	}
	r.mu.Lock()
	if !r.closed {
		r.onClose = append(r.onClose, fn)
	}
	r.mu.Unlock()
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
	if room != "" {
		r.lastRoom = room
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

// RecordAnomaly records a detected anomaly.
func (r *Recorder) RecordAnomaly(name, room string, data map[string]any) {
	r.Record(ActorAnomaly, name, room, data)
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

// Close runs registered cleanup hooks, writes the session summary, and closes the file.
func (r *Recorder) Close() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	hooks := r.onClose
	r.onClose = nil
	r.mu.Unlock()

	for _, fn := range hooks {
		fn()
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil
	}
	r.recordLocked(ActorUI, "session.end", r.lastRoom, map[string]any{
		"counts":    r.counts,
		"anomalies": r.anomalies,
	})
	r.closed = true
	_ = r.bw.Flush()
	err := r.file.Close()
	r.mu.Unlock()
	return err
}
