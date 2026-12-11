// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package profiling

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestParseKinds(t *testing.T) {
	for in, want := range map[string][]Kind{
		"":                nil,
		"0":               nil,
		"all":             AllKinds,
		"TRUE":            AllKinds,
		"cpu, heap,cpu":   {CPU, Heap},
		"heap,,goroutine": {Heap, Goroutine},
	} {
		got, err := ParseKinds(in)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("ParseKinds(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	if _, err := ParseKinds("cpu,trace"); err == nil {
		t.Error("ParseKinds accepted an unknown kind")
	}
}

func TestRecordAllKinds(t *testing.T) {
	dir := t.TempDir()
	prevMutex := runtime.SetMutexProfileFraction(-1)
	r, err := Start(dir, AllKinds)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Start(dir, AllKinds); err == nil {
		t.Fatal("second Start succeeded while recording")
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(); err != nil {
		t.Fatalf("second Stop: %v", err)
	}
	if got := runtime.SetMutexProfileFraction(-1); got != prevMutex {
		t.Fatalf("mutex fraction = %d, want restored %d", got, prevMutex)
	}
	files, err := LatestFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	slices.Sort(names)
	want := []string{"block.pprof", "cpu.pprof", "goroutine.pprof", "heap.pprof", "memory.json", "meta.json", "mutex.pprof"}
	if runtime.GOOS == "linux" {
		want = append(want, "proc-smaps_rollup.txt", "proc-status.txt")
	}
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Fatalf("files = %v, want %v", names, want)
	}
	if _, err := os.Stat(filepath.Join(dir, recordingDir)); !os.IsNotExist(err) {
		t.Fatalf("recording dir left behind: %v", err)
	}
}

func TestStopWritesMeta(t *testing.T) {
	dir := t.TempDir()
	r, err := Start(dir, []Kind{Goroutine})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(LatestDir(dir), "meta.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m Meta
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if !m.Started.Equal(r.Started()) || m.Stopped.Before(m.Started) || !slices.Equal(m.Kinds, []Kind{Goroutine}) {
		t.Fatalf("meta = %+v", m)
	}
}

func TestHeapWritesMemoryClasses(t *testing.T) {
	dir := t.TempDir()
	r, err := Start(dir, []Kind{Heap})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Stop(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(LatestDir(dir), "memory.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]uint64
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["/memory/classes/total:bytes"] == 0 || m["/gc/heap/goal:bytes"] == 0 {
		t.Fatalf("memory.json missing totals: %v", m)
	}
}

func TestStopReplacesLatest(t *testing.T) {
	dir := t.TempDir()
	for _, kinds := range [][]Kind{{Heap, Goroutine}, {Goroutine}} {
		r, err := Start(dir, kinds)
		if err != nil {
			t.Fatal(err)
		}
		if err := r.Stop(); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := LatestFiles(dir)
	if len(files) != 2 || filepath.Base(files[0]) != "goroutine.pprof" || filepath.Base(files[1]) != "meta.json" {
		t.Fatalf("latest = %v, want only goroutine.pprof and meta.json", files)
	}
}

func TestLatestFilesMissing(t *testing.T) {
	files, err := LatestFiles(t.TempDir())
	if err != nil || files != nil {
		t.Fatalf("LatestFiles = %v, %v", files, err)
	}
}
