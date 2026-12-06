// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package uiprof

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestNilRecorderIsSafe(t *testing.T) {
	var r *Recorder
	r.Record(ActorUser, "user.scroll", "!room:example.org", nil)
	r.NoteSetMessages("!room:example.org", 10, 100, 0, 50)
	r.NoteScrollTo("SetMessages", "!room:example.org", 50, false, nil)
	r.NoteSpacerLayout("!room:example.org", "top", 0, 100)
	r.NoteRowLayout("!room:example.org", "$1", 0, 100, 50, 50)
	r.NotePlatformScroll("!room:example.org", 50, 500, 400, true, false, false, 0, "$1", 0)
	if err := r.Close(); err != nil {
		t.Fatalf("nil Close error: %v", err)
	}
}

func TestRecorderDetectsGlitches(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "trace.jsonl")
	r, err := Open(dir, out)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	room := "!room:example.org"
	r.NoteViewportLayout(room, 800, 600, true)
	r.NoteSetMessages(room, 50, 1800, 0, 2400)
	// topSpacer hasn't laid out yet (still 0 vs target 1800) -> should flag spacer_layout_lag.
	r.NoteScrollTo("SetMessages", room, 2400, false, nil)
	// GTK clamped ScrollTo to 0 -> should flag scroll_clamped.
	r.NotePlatformScroll(room, 0, 600, 600, true, true, true, 1, "$0", 0)
	// Rows laid out below topSpacer at Y=1800..2400, while GTK is stuck at Y=0 -> blank_viewport.
	r.NoteRowLayout(room, "$49", 49, 2340, 60, 60)

	// Force mutation timestamp into the past and run watchdog check deterministically.
	r.mu.Lock()
	r.geom.LastMutationAt = time.Now().Add(-500 * time.Millisecond)
	r.mu.Unlock()
	r.checkBlankViewport()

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

	// Verify every line in the output file is valid JSON.
	f, err := os.Open(out)
	if err != nil {
		t.Fatalf("open output: %v", err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	lines := 0
	for sc.Scan() {
		var ev Event
		if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
			t.Fatalf("invalid JSON line %d: %v", lines+1, err)
		}
		lines++
	}
	if lines < 5 {
		t.Fatalf("expected >= 5 JSONL lines, got %d", lines)
	}
}
