// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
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
