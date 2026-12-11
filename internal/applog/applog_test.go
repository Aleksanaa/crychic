// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

var launch = time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)

func segmentNames(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, filePrefix+"*"+fileSuffix))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, len(matches))
	for i, m := range matches {
		names[i] = filepath.Base(m)
	}
	slices.Sort(names)
	return names
}

// sized creates a sparse file of size bytes, so budget tests write no data.
func sized(t *testing.T, path string, size int64) {
	t.Helper()
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

func TestFileWritesJSONLinesAfterOpen(t *testing.T) {
	dir := t.TempDir()
	var f File
	l := zerolog.New(&f)
	l.Info().Msg("before open")

	path, err := f.Open(dir, launch)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if want := filepath.Join(dir, "crychic-20261209T100000.000Z-000000.log"); path != want {
		t.Fatalf("path = %q, want %q", path, want)
	}
	l.Info().Str("room_id", "!a:example.org").Msg("after open")
	if err := f.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	l.Info().Msg("after close")

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 1 {
		t.Fatalf("got %d lines, want 1: %q", len(lines), raw)
	}
	var entry map[string]string
	if err := json.Unmarshal([]byte(lines[0]), &entry); err != nil {
		t.Fatalf("line is not JSON: %v", err)
	}
	if entry["message"] != "after open" || entry["room_id"] != "!a:example.org" {
		t.Fatalf("entry = %v", entry)
	}
}

func TestWriteRotatesAtSegmentSize(t *testing.T) {
	dir := t.TempDir()
	var f File
	if _, err := f.Open(dir, launch); err != nil {
		t.Fatal(err)
	}
	line := append(bytes.Repeat([]byte("x"), 1<<20-1), '\n')
	lines := segmentBytes/len(line) + 1
	for range lines {
		if n, err := f.Write(line); err != nil || n != len(line) {
			t.Fatalf("Write = %d, %v", n, err)
		}
	}
	f.Close()

	names := segmentNames(t, dir)
	want := []string{"crychic-20261209T100000.000Z-000000.log", "crychic-20261209T100000.000Z-000001.log"}
	if !slices.Equal(names, want) {
		t.Fatalf("segments = %v, want %v", names, want)
	}
	var total int64
	for _, n := range names {
		info, err := os.Stat(filepath.Join(dir, n))
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() > segmentBytes {
			t.Fatalf("%s has %d bytes, segment limit %d", n, info.Size(), segmentBytes)
		}
		total += info.Size()
	}
	if total != int64(lines*len(line)) {
		t.Fatalf("segments hold %d bytes, wrote %d", total, lines*len(line))
	}
}

func TestRotateRemovesOldSegmentsPastBudget(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "crychic-20261201T100000.000Z-000000.log")
	sized(t, old, budgetBytes-segmentBytes)
	var f File
	if _, err := f.Open(dir, launch); err != nil {
		t.Fatal(err)
	}
	line := append(bytes.Repeat([]byte("x"), 1<<20-1), '\n')
	for range segmentBytes/len(line) + 1 {
		if _, err := f.Write(line); err != nil {
			t.Fatalf("Write: %v", err)
		}
	}
	f.Close()

	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatalf("old segment kept past the budget: %v", err)
	}
}

func TestPruneKeepsNewestWithinBudget(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{
		"crychic-20261201T100000.000Z-000000.log",
		"crychic-20261201T100000.000Z-000001.log",
		"crychic-20261205T100000.000Z-000000.log",
		"crychic-20261209T100000.000Z-000000.log",
	} {
		sized(t, filepath.Join(dir, n), 10)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.log"), nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if err := prune(dir, 25, "crychic-20261209T100000.000Z-000000.log"); err != nil {
		t.Fatalf("prune: %v", err)
	}
	want := []string{
		"crychic-20261201T100000.000Z-000001.log",
		"crychic-20261205T100000.000Z-000000.log",
		"crychic-20261209T100000.000Z-000000.log",
	}
	if got := segmentNames(t, dir); !slices.Equal(got, want) {
		t.Fatalf("segments = %v, want %v", got, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "other.log")); err != nil {
		t.Fatalf("unrelated file removed: %v", err)
	}
}

func TestUnfinishedFindsLaunchWithoutClose(t *testing.T) {
	dir := t.TempDir()
	if got, err := Unfinished(dir); got != nil || err != nil {
		t.Fatalf("Unfinished before any launch = %v, %v", got, err)
	}

	var clean File
	if _, err := clean.Open(dir, launch.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := clean.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got, err := Unfinished(dir); got != nil || err != nil {
		t.Fatalf("Unfinished after a clean exit = %v, %v", got, err)
	}

	var crashed File
	if _, err := crashed.Open(dir, launch); err != nil {
		t.Fatal(err)
	}
	line := append(bytes.Repeat([]byte("x"), 1<<20-1), '\n')
	for range segmentBytes/len(line) + 1 {
		crashed.Write(line)
	}
	// The process dies here: no Close.
	got, err := Unfinished(dir)
	if err != nil {
		t.Fatalf("Unfinished: %v", err)
	}
	want := []string{
		filepath.Join(dir, "crychic-20261209T100000.000Z-000000.log"),
		filepath.Join(dir, "crychic-20261209T100000.000Z-000001.log"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Unfinished = %v, want %v", got, want)
	}
}

func TestUnfinishedRejectsForeignMarker(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, runningName), []byte("../*"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := Unfinished(dir); got != nil || err == nil {
		t.Fatalf("Unfinished = %v, %v, want an error", got, err)
	}
}

func TestExitReportWriteZip(t *testing.T) {
	dir := t.TempDir()
	seg := filepath.Join(dir, "crychic-20261209T100000.000Z-000000.log")
	if err := os.WriteFile(seg, []byte("{\"message\":\"last words\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	report := ExitReport{
		Crashes: []Crash{{Time: launch, Text: []byte("panic: boom")}},
		Logs:    []string{seg, filepath.Join(dir, "crychic-pruned-000000.log")},
	}
	var buf bytes.Buffer
	if err := report.WriteZip(&buf); err != nil {
		t.Fatalf("WriteZip: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	want := map[string]string{
		"crash-20261209T100000Z-0.txt":                 "panic: boom",
		"logs/crychic-20261209T100000.000Z-000000.log": "{\"message\":\"last words\"}\n",
	}
	if len(got) != len(want) {
		t.Fatalf("entries = %v, want %v", got, want)
	}
	for name, body := range want {
		if got[name] != body {
			t.Fatalf("%s = %q, want %q", name, got[name], body)
		}
	}
}

func TestSegmentsListsOldestFirst(t *testing.T) {
	if got, err := Segments(""); got != nil || err != nil {
		t.Fatalf("Segments empty = %v, %v", got, err)
	}
	if got, err := Segments(filepath.Join(t.TempDir(), "missing")); got != nil || err != nil {
		t.Fatalf("Segments missing = %v, %v", got, err)
	}

	dir := t.TempDir()
	for _, name := range []string{
		"crychic-20261209T100000.000Z-000001.log",
		"crychic-20261201T100000.000Z-000000.log",
		"crychic-20261209T100000.000Z-000000.log",
		"other.log",
		runningName,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(dir, "crychic-dir.log"), 0o700); err != nil {
		t.Fatal(err)
	}

	got, err := Segments(dir)
	if err != nil {
		t.Fatalf("Segments: %v", err)
	}
	want := []string{
		filepath.Join(dir, "crychic-20261201T100000.000Z-000000.log"),
		filepath.Join(dir, "crychic-20261209T100000.000Z-000000.log"),
		filepath.Join(dir, "crychic-20261209T100000.000Z-000001.log"),
	}
	if !slices.Equal(got, want) {
		t.Fatalf("Segments = %v, want %v", got, want)
	}
}

func TestDiagnosticsWriteZip(t *testing.T) {
	dir := t.TempDir()
	seg := filepath.Join(dir, "crychic-20261209T100000.000Z-000000.log")
	if err := os.WriteFile(seg, []byte("{\"message\":\"hello\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(dir, "heap.pprof")
	if err := os.WriteFile(profile, []byte("pprof"), 0o600); err != nil {
		t.Fatal(err)
	}
	trace := filepath.Join(dir, "trace-20261209T100000.jsonl")
	if err := os.WriteFile(trace, []byte("{\"event\":\"session.start\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	diag := Diagnostics{
		Info: DiagnosticsInfo{
			Version:    "0.1.0",
			Platform:   "linux/amd64",
			Language:   "zh-Hans",
			Locale:     "zh-Hans",
			ExportedAt: "2026-12-09T10:00:00Z",
		},
		Crashes:  []Crash{{Time: launch, Text: []byte("panic: boom")}},
		Logs:     []string{seg, filepath.Join(dir, "crychic-pruned-000000.log")},
		Profiles: []string{profile},
		Traces:   []string{trace, filepath.Join(dir, "trace-pruned.jsonl")},
	}
	var buf bytes.Buffer
	if err := diag.WriteZip(&buf); err != nil {
		t.Fatalf("WriteZip: %v", err)
	}

	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}
	if len(got) != 5 || got["profiles/heap.pprof"] != "pprof" || got["traces/trace-20261209T100000.jsonl"] != "{\"event\":\"session.start\"}\n" {
		t.Fatalf("got %d entries: %v", len(got), got)
	}
	var info DiagnosticsInfo
	if err := json.Unmarshal([]byte(got["info.json"]), &info); err != nil {
		t.Fatalf("unmarshal info.json: %v", err)
	}
	if !reflect.DeepEqual(info, diag.Info) {
		t.Fatalf("info = %+v, want %+v", info, diag.Info)
	}
	if got["crash-20261209T100000Z-0.txt"] != "panic: boom" {
		t.Fatalf("crash = %q", got["crash-20261209T100000Z-0.txt"])
	}
	if got["logs/crychic-20261209T100000.000Z-000000.log"] != "{\"message\":\"hello\"}\n" {
		t.Fatalf("log = %q", got["logs/crychic-20261209T100000.000Z-000000.log"])
	}
}

func TestRouteStdlib(t *testing.T) {
	prevOut, prevFlags := log.Writer(), log.Flags()
	t.Cleanup(func() { log.SetOutput(prevOut); log.SetFlags(prevFlags) })

	var buf bytes.Buffer
	RouteStdlib(zerolog.New(&buf))
	log.Printf("nsgo: the app failed: panic: boom\n\ngoroutine 1 [running]:")

	var entry map[string]string
	if err := json.Unmarshal(buf.Bytes(), &entry); err != nil {
		t.Fatalf("output is not one JSON line: %v: %q", err, buf.Bytes())
	}
	if entry["level"] != "warn" || entry["component"] != "stdlib" || !strings.HasPrefix(entry["message"], "nsgo: the app failed: panic: boom\n") {
		t.Fatalf("entry = %v", entry)
	}
}
