// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package applog keeps Crychic's log as JSON lines in size-capped segment
// files, so the newest entries survive however long the app runs.
package applog

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	filePrefix   = "crychic-"
	fileSuffix   = ".log"
	launchLayout = "20060102T150405.000Z"
	// runningName is the marker holding the launch whose log is open; Close
	// removes it, so a marker left behind names a launch that crashed or
	// was killed.
	runningName  = "running"
	segmentBytes = 8 << 20
	// budgetBytes caps all segments together, the one being written included.
	budgetBytes = 64 << 20
)

// File is the log of this launch: segments named crychic-<launch>-<seq>.log,
// so name order is age order and one launch's segments share a prefix. It
// drops writes until Open, so the logger can exist before the instance lock
// decides whether this process keeps a log, and after Close.
type File struct {
	mu     sync.Mutex
	dir    string
	launch string
	seq    int
	f      *os.File
	size   int64
}

// Open starts the launch's first segment in dir, named by now, and returns
// its path.
func (w *File) Open(dir string, now time.Time) (string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		return "", errors.New("applog: log file already open")
	}
	w.dir, w.launch, w.seq = dir, now.UTC().Format(launchLayout), 0
	if err := w.openSegment(); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, runningName), []byte(w.launch), 0o600); err != nil {
		w.f.Close()
		w.f = nil
		return "", err
	}
	return w.f.Name(), nil
}

func (w *File) openSegment() error {
	path := filepath.Join(w.dir, fmt.Sprintf("%s%s-%06d%s", filePrefix, w.launch, w.seq, fileSuffix))
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	w.f, w.size = f, 0
	return nil
}

// Write appends p, first moving to a new segment when p would take the
// current one past segmentBytes. It drops p while no segment is open.
func (w *File) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return len(p), nil
	}
	var rotateErr error
	if w.size > 0 && w.size+int64(len(p)) > segmentBytes {
		if rotateErr = w.rotate(); w.f == nil {
			return len(p), rotateErr
		}
	}
	n, err := w.f.Write(p)
	w.size += int64(n)
	return n, errors.Join(err, rotateErr)
}

// rotate closes the current segment, opens the next and removes the oldest
// segments past the budget.
func (w *File) rotate() error {
	closeErr := w.f.Close()
	w.f = nil
	w.seq++
	if err := w.openSegment(); err != nil {
		return errors.Join(closeErr, err)
	}
	return errors.Join(closeErr, prune(w.dir, budgetBytes-segmentBytes, filepath.Base(w.f.Name())))
}

// Close closes the current segment and marks the launch as ended cleanly;
// later writes are dropped.
func (w *File) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return errors.Join(err, os.Remove(filepath.Join(w.dir, runningName)))
}

// Unfinished returns the segments of the last launch logged in dir when it
// ended without Close, oldest first, and nil when it ended cleanly or left
// none. Call it before Open, which marks the new launch.
func Unfinished(dir string) ([]string, error) {
	raw, err := os.ReadFile(filepath.Join(dir, runningName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	launch := string(raw)
	if _, err := time.Parse(launchLayout, launch); err != nil {
		return nil, fmt.Errorf("applog: unreadable running marker: %w", err)
	}
	segments, err := filepath.Glob(filepath.Join(dir, filePrefix+launch+"-*"+fileSuffix))
	slices.Sort(segments)
	return segments, err
}

// Prune removes the oldest segments in dir to leave room within the budget
// for the segment the next Open starts.
func Prune(dir string) error {
	return prune(dir, budgetBytes-segmentBytes, "")
}

// prune keeps the newest segments whose sizes add up to at most keep bytes
// and removes the rest, except the segment named current.
func prune(dir string, keep int64, current string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var segments []os.DirEntry
	for _, e := range entries {
		if n := e.Name(); n != current && e.Type().IsRegular() && strings.HasPrefix(n, filePrefix) && strings.HasSuffix(n, fileSuffix) {
			segments = append(segments, e)
		}
	}
	slices.SortFunc(segments, func(a, b os.DirEntry) int { return strings.Compare(b.Name(), a.Name()) })
	var kept int64
	var errs []error
	for _, e := range segments {
		info, err := e.Info()
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if kept += info.Size(); kept > keep {
			errs = append(errs, os.Remove(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// Segments returns the log segments in dir, oldest first, or nil when dir
// is empty or does not exist.
func Segments(dir string) ([]string, error) {
	if dir == "" {
		return nil, nil
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		if n := e.Name(); e.Type().IsRegular() && strings.HasPrefix(n, filePrefix) && strings.HasSuffix(n, fileSuffix) {
			paths = append(paths, filepath.Join(dir, n))
		}
	}
	slices.Sort(paths)
	return paths, nil
}

// Crash is a crash trace an earlier process left.
type Crash struct {
	Time time.Time
	Text []byte
}

// ExitReport is what a launch that crashed or was killed left behind.
type ExitReport struct {
	Crashes []Crash
	// Logs are the launch's log segments.
	Logs []string
}

// WriteZip writes the report as a zip archive: each crash trace as
// crash-<time>.txt, and the log segments under logs/, skipping those
// pruned since.
func (r ExitReport) WriteZip(w io.Writer) error {
	zw := zip.NewWriter(w)
	if err := writeReportEntries(zw, r.Crashes, r.Logs); err != nil {
		return err
	}
	return zw.Close()
}

// DiagnosticsInfo is the metadata written to info.json inside a diagnostics archive.
type DiagnosticsInfo struct {
	Version     string             `json:"version"`
	Platform    string             `json:"platform"`
	Language    string             `json:"language,omitempty"`
	Locale      string             `json:"locale,omitempty"`
	ExportedAt  string             `json:"exported_at"`
	Environment *EnvironmentReport `json:"environment,omitempty"`
}

// Diagnostics is a snapshot of app metadata, crash traces, log segments,
// profile files, and UI trace files exported by the user.
type Diagnostics struct {
	Info     DiagnosticsInfo
	Crashes  []Crash
	Logs     []string
	Profiles []string
	Traces   []string
}

// WriteZip writes the diagnostics snapshot as a zip archive: info.json,
// each crash trace as crash-<time>.txt, log segments under logs/,
// profile files under profiles/, and UI trace files under traces/.
func (d Diagnostics) WriteZip(w io.Writer) error {
	zw := zip.NewWriter(w)
	raw, err := json.MarshalIndent(d.Info, "", "  ")
	if err != nil {
		return err
	}
	f, err := zw.Create("info.json")
	if err != nil {
		return err
	}
	if _, err := f.Write(append(raw, '\n')); err != nil {
		return err
	}
	if err := writeReportEntries(zw, d.Crashes, d.Logs); err != nil {
		return err
	}
	for _, path := range d.Profiles {
		if err := addFile(zw, "profiles/"+filepath.Base(path), path); err != nil {
			return err
		}
	}
	for _, path := range d.Traces {
		if err := addFile(zw, "traces/"+filepath.Base(path), path); err != nil {
			return err
		}
	}
	return zw.Close()
}

func writeReportEntries(zw *zip.Writer, crashes []Crash, logs []string) error {
	for i, c := range crashes {
		f, err := zw.Create(fmt.Sprintf("crash-%s-%d.txt", c.Time.UTC().Format("20060102T150405Z"), i))
		if err != nil {
			return err
		}
		if _, err := f.Write(c.Text); err != nil {
			return err
		}
	}
	for _, path := range logs {
		if err := addFile(zw, "logs/"+filepath.Base(path), path); err != nil {
			return err
		}
	}
	return nil
}

func addFile(zw *zip.Writer, name, path string) error {
	src, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := zw.Create(name)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return err
}

// RouteStdlib sends the standard library logger to l. nsgo reports
// failures there, such as UI panics it recovers, so they log as warnings.
func RouteStdlib(l zerolog.Logger) {
	log.SetFlags(0)
	log.SetOutput(stdlibWriter{l.With().Str("component", "stdlib").Logger()})
}

type stdlibWriter struct{ l zerolog.Logger }

func (w stdlibWriter) Write(p []byte) (int, error) {
	w.l.Warn().Msg(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}
