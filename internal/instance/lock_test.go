// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package instance

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAcquireSameDirReturnsAlreadyRunning(t *testing.T) {
	dir := t.TempDir()

	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	defer func() { _ = first.Close() }()

	second, err := Acquire(dir)
	if !errors.Is(err, ErrAlreadyRunning) {
		if second != nil {
			_ = second.Close()
		}
		t.Fatalf("second Acquire = (%v, %v), want ErrAlreadyRunning", second, err)
	}
}

func TestAcquireDifferentDirsSucceed(t *testing.T) {
	dirA := t.TempDir()
	dirB := t.TempDir()

	lockA, err := Acquire(dirA)
	if err != nil {
		t.Fatalf("Acquire(dirA) failed: %v", err)
	}
	defer func() { _ = lockA.Close() }()

	lockB, err := Acquire(dirB)
	if err != nil {
		t.Fatalf("Acquire(dirB) failed: %v", err)
	}
	defer func() { _ = lockB.Close() }()
}

func TestAcquireAfterCloseSucceeds(t *testing.T) {
	dir := t.TempDir()

	first, err := Acquire(dir)
	if err != nil {
		t.Fatalf("first Acquire failed: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatalf("first Close failed: %v", err)
	}
	// Close is idempotent.
	if err := first.Close(); err != nil {
		t.Fatalf("second Close failed: %v", err)
	}

	second, err := Acquire(dir)
	if err != nil {
		t.Fatalf("Acquire after Close failed: %v", err)
	}
	_ = second.Close()
}

func TestCanonicalDirResolvesSymlinkAndSharesLock(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks may require elevated privileges on Windows")
	}

	root := t.TempDir()
	realDir := filepath.Join(root, "real")
	if err := os.MkdirAll(realDir, 0o700); err != nil {
		t.Fatal(err)
	}
	linkDir := filepath.Join(root, "link")
	if err := os.Symlink(realDir, linkDir); err != nil {
		t.Fatal(err)
	}

	if gotReal, gotLink := CanonicalDir(realDir), CanonicalDir(linkDir); gotReal != gotLink {
		t.Fatalf("CanonicalDir mismatch: real=%q link=%q", gotReal, gotLink)
	}

	lock, err := Acquire(realDir)
	if err != nil {
		t.Fatalf("Acquire(realDir) failed: %v", err)
	}
	defer func() { _ = lock.Close() }()

	other, err := Acquire(linkDir)
	if !errors.Is(err, ErrAlreadyRunning) {
		if other != nil {
			_ = other.Close()
		}
		t.Fatalf("Acquire(linkDir) = (%v, %v), want ErrAlreadyRunning", other, err)
	}
}

func TestAcquireCrossProcess(t *testing.T) {
	dir := t.TempDir()

	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldLock$")
	cmd.Env = append(os.Environ(), "CRYCHIC_TEST_LOCK_DIR="+dir)

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = os.Stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start helper process: %v", err)
	}
	t.Cleanup(func() {
		_ = stdin.Close()
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read helper readiness: %v", err)
	}
	if strings.TrimSpace(line) != "LOCKED" {
		t.Fatalf("unexpected helper output: %q", line)
	}

	// While child holds lock, parent must see ErrAlreadyRunning.
	if lock, err := Acquire(dir); !errors.Is(err, ErrAlreadyRunning) {
		if lock != nil {
			_ = lock.Close()
		}
		t.Fatalf("parent Acquire while child holds lock = (%v, %v), want ErrAlreadyRunning", lock, err)
	}

	// Kill child abruptly to verify OS automatically releases the lock on crash.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill helper: %v", err)
	}
	_ = cmd.Wait()

	lock, err := Acquire(dir)
	if err != nil {
		t.Fatalf("parent Acquire after child crash failed: %v", err)
	}
	_ = lock.Close()
}

func TestHelperHoldLock(t *testing.T) {
	dir := os.Getenv("CRYCHIC_TEST_LOCK_DIR")
	if dir == "" {
		return
	}
	lock, err := Acquire(dir)
	if err != nil {
		t.Fatalf("helper Acquire failed: %v", err)
	}
	defer func() { _ = lock.Close() }()
	fmt.Println("LOCKED")
	_, _ = io.Copy(io.Discard, os.Stdin)
}
