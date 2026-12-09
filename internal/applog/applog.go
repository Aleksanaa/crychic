// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package applog keeps Crychic's log as JSON lines in size-capped segment
// files, so the newest entries survive however long the app runs.
package applog

import (
	"errors"
	"fmt"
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
	w.dir, w.launch, w.seq = dir, now.UTC().Format("20060102T150405.000Z"), 0
	if err := w.openSegment(); err != nil {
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

// Close closes the current segment; later writes are dropped.
func (w *File) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		return nil
	}
	err := w.f.Close()
	w.f = nil
	return err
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
