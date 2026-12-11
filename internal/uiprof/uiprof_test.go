// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package uiprof

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestNilRecorderIsSafe(t *testing.T) {
	var r *Recorder
	r.Record(ActorUser, "user.scroll", "!room:example.org", nil)
	r.RecordAnomaly("glitch", "!room:example.org", nil)
	r.OnClose(func() {})
	if err := r.Close(); err != nil {
		t.Fatalf("nil Close error: %v", err)
	}
}

func TestTraceFilesListsTimestampedTraces(t *testing.T) {
	dir := t.TempDir()
	if got, err := TraceFiles(dir); err != nil || got != nil {
		t.Fatalf("TraceFiles(missing) = %v, %v; want nil, nil", got, err)
	}
	tracesDir := Dir(dir)
	if err := os.MkdirAll(tracesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(tracesDir, "trace-20261209T100000.jsonl")
	newer := filepath.Join(tracesDir, "trace-20261210T100000.jsonl")
	for _, p := range []string{newer, older} {
		if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// latest.jsonl (symlink or regular file) and unrelated files are skipped.
	if err := os.WriteFile(filepath.Join(tracesDir, "latest.jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tracesDir, "notes.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := TraceFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != older || got[1] != newer {
		t.Fatalf("TraceFiles = %v, want [%s %s]", got, older, newer)
	}
}

func TestRecorderWritesJSONLAndRunsOnClose(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "trace.jsonl")
	r, err := Open(dir, out)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	closedHook := false
	r.OnClose(func() { closedHook = true })
	r.Record(ActorUser, "user.select_room", "!room:example.org", map[string]any{"to": "!room:example.org"})
	r.RecordAnomaly("blank_viewport", "!room:example.org", map[string]any{"rows": 0})

	counts, anomalies := r.Summary()
	if counts[ActorUser] != 1 || counts[ActorAnomaly] != 1 || anomalies["blank_viewport"] != 1 {
		t.Fatalf("unexpected summary counts=%v anomalies=%v", counts, anomalies)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !closedHook {
		t.Fatal("expected OnClose hook to run")
	}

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
	if lines != 4 {
		t.Fatalf("expected 4 JSONL lines, got %d", lines)
	}
}
