// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package profiling records runtime profiles between Start and Stop.
//
// A recording is written to <dir>/recording and renamed to <dir>/latest on
// Stop, so a crash mid-recording never leaves truncated files in latest.
package profiling

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"runtime/pprof"
	"slices"
	"strings"
	"sync"
	"time"
)

// Kind selects one profile type.
type Kind string

const (
	CPU       Kind = "cpu"
	Heap      Kind = "heap"
	Goroutine Kind = "goroutine"
	Block     Kind = "block"
	Mutex     Kind = "mutex"
)

// AllKinds lists every supported kind.
var AllKinds = []Kind{CPU, Heap, Goroutine, Block, Mutex}

const (
	recordingDir = "recording"
	latestDir    = "latest"

	// blockProfileRate samples blocking events of about 10µs and longer.
	blockProfileRate = 10_000
	// mutexProfileFraction samples one in this many contention events.
	mutexProfileFraction = 5
)

// ParseKinds parses a comma-separated kind list. "all", "1", and "true"
// select AllKinds; "", "0", and "false" select nothing.
func ParseKinds(s string) ([]Kind, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "0", "false":
		return nil, nil
	case "all", "1", "true":
		return AllKinds, nil
	}
	var kinds []Kind
	for part := range strings.SplitSeq(s, ",") {
		k := Kind(strings.ToLower(strings.TrimSpace(part)))
		if k == "" {
			continue
		}
		if !slices.Contains(AllKinds, k) {
			return nil, fmt.Errorf("unknown profile kind %q", k)
		}
		if !slices.Contains(kinds, k) {
			kinds = append(kinds, k)
		}
	}
	return kinds, nil
}

var active sync.Mutex

// Recorder is one running recording. Only one can run per process, because
// the Go runtime allows a single CPU profile at a time.
type Recorder struct {
	mu        sync.Mutex
	dir       string
	kinds     []Kind
	started   time.Time
	cpu       *os.File
	prevMutex int
	stopped   bool
}

// Start begins recording kinds under dir, discarding any unfinished earlier
// recording. It fails if another Recorder is running.
func Start(dir string, kinds []Kind) (*Recorder, error) {
	if len(kinds) == 0 {
		return nil, errors.New("no profile kinds selected")
	}
	if !active.TryLock() {
		return nil, errors.New("a profile recording is already running")
	}
	r := &Recorder{dir: dir, kinds: slices.Clone(kinds), started: time.Now()}
	if err := r.begin(); err != nil {
		r.release()
		active.Unlock()
		return nil, err
	}
	return r, nil
}

func (r *Recorder) begin() error {
	rec := filepath.Join(r.dir, recordingDir)
	if err := os.RemoveAll(rec); err != nil {
		return err
	}
	if err := os.MkdirAll(rec, 0o700); err != nil {
		return err
	}
	if r.has(CPU) {
		f, err := os.Create(filepath.Join(rec, "cpu.pprof"))
		if err != nil {
			return err
		}
		r.cpu = f
		if err := pprof.StartCPUProfile(f); err != nil {
			return err
		}
	}
	if r.has(Block) {
		runtime.SetBlockProfileRate(blockProfileRate)
	}
	if r.has(Mutex) {
		r.prevMutex = runtime.SetMutexProfileFraction(mutexProfileFraction)
	}
	return nil
}

func (r *Recorder) has(k Kind) bool { return slices.Contains(r.kinds, k) }

// Started reports when the recording began.
func (r *Recorder) Started() time.Time { return r.started }

// Kinds reports the recorded kinds.
func (r *Recorder) Kinds() []Kind { return slices.Clone(r.kinds) }

// Stop ends the recording, writes the snapshot profiles, and publishes the
// result as LatestDir(dir), replacing the previous one. It is nil-safe and
// only the first call does work.
func (r *Recorder) Stop() error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.stopped {
		return nil
	}
	r.stopped = true
	defer active.Unlock()

	rec := filepath.Join(r.dir, recordingDir)
	errs := []error{r.release(), r.snapshot(rec), r.writeMeta(rec, time.Now())}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	latest := LatestDir(r.dir)
	if err := os.RemoveAll(latest); err != nil {
		return err
	}
	return os.Rename(rec, latest)
}

// release stops the continuous profiles and restores sampling rates.
func (r *Recorder) release() error {
	var errs []error
	if r.cpu != nil {
		pprof.StopCPUProfile()
		errs = append(errs, r.cpu.Close())
		r.cpu = nil
	}
	return errors.Join(errs...)
}

func (r *Recorder) snapshot(rec string) error {
	var errs []error
	if r.has(Heap) {
		runtime.GC()
		errs = append(errs, writeProfile(rec, "heap"))
	}
	if r.has(Goroutine) {
		errs = append(errs, writeProfile(rec, "goroutine"))
	}
	if r.has(Block) {
		errs = append(errs, writeProfile(rec, "block"))
		runtime.SetBlockProfileRate(0)
	}
	if r.has(Mutex) {
		errs = append(errs, writeProfile(rec, "mutex"))
		runtime.SetMutexProfileFraction(r.prevMutex)
	}
	return errors.Join(errs...)
}

// Meta describes a finished recording; Stop writes it as meta.json next to
// the profiles, so an exported recording tells when it ran.
type Meta struct {
	Started time.Time `json:"started"`
	Stopped time.Time `json:"stopped"`
	Kinds   []Kind    `json:"kinds"`
}

func (r *Recorder) writeMeta(rec string, stopped time.Time) error {
	raw, err := json.MarshalIndent(Meta{Started: r.started, Stopped: stopped, Kinds: r.kinds}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(rec, "meta.json"), append(raw, '\n'), 0o600)
}

func writeProfile(dir, name string) error {
	f, err := os.Create(filepath.Join(dir, name+".pprof"))
	if err != nil {
		return err
	}
	return errors.Join(pprof.Lookup(name).WriteTo(f, 0), f.Close())
}

// Dir is the profiles directory under the app cache directory.
func Dir(cacheDir string) string { return filepath.Join(cacheDir, "profiles") }

// LatestDir is where the last finished recording under dir is kept.
func LatestDir(dir string) string { return filepath.Join(dir, latestDir) }

// LatestFiles lists the files of the last finished recording under dir. A
// missing recording yields no files and no error.
func LatestFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(LatestDir(dir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			files = append(files, filepath.Join(LatestDir(dir), e.Name()))
		}
	}
	return files, nil
}
