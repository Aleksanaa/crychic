// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"path/filepath"
	"testing"
	"time"

	"crychic/internal/uiprof"
)

func TestNilChatTraceMonitorIsSafe(t *testing.T) {
	var m *chatTraceMonitor
	m.Record(uiprof.ActorUser, "user.scroll", "!room:example.org", nil)
	m.NoteSetMessages("!room:example.org", 10, 100, 0, 50)
	m.NoteScrollTo("SetMessages", "!room:example.org", 50, false, nil)
	m.NoteSpacerLayout("!room:example.org", "top", 0, 100)
	m.NoteRowLayout("!room:example.org", "$1", 0, 100, 50, 50)
	m.NotePlatformScroll("!room:example.org", 50, 500, 400, true, false, false, 0, "$1", 0)
	m.Close()
}

func TestChatTraceMonitorDetectsGlitches(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "trace.jsonl")
	r, err := uiprof.Open(dir, out)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	m := newChatTraceMonitor(r)
	r.OnClose(m.Close)

	room := "!room:example.org"
	m.NoteViewportLayout(room, 800, 600, true)
	m.NoteSetMessages(room, 50, 1800, 0, 2400)
	m.NoteScrollTo("SetMessages", room, 2400, false, nil)
	m.NotePlatformScroll(room, 0, 600, 600, true, true, true, 1, "$0", 0)
	m.NoteRowLayout(room, "$49", 49, 2340, 60, 60)

	m.mu.Lock()
	m.geom.LastMutationAt = time.Now().Add(-500 * time.Millisecond)
	m.mu.Unlock()
	m.checkBlankViewport()

	_, anomalies := r.Summary()
	if anomalies["spacer_layout_lag"] == 0 {
		t.Fatalf("expected spacer_layout_lag anomaly, got %v", anomalies)
	}
	if anomalies["scroll_clamped"] == 0 {
		t.Fatalf("expected scroll_clamped anomaly, got %v", anomalies)
	}
	if anomalies["blank_viewport"] == 0 {
		t.Fatalf("expected blank_viewport anomaly, got %v", anomalies)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}
