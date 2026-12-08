// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build unix

package instance

import (
	"errors"
	"os"
	"runtime"
	"syscall"
)

func acquireFileLock(f *os.File) error {
	defer runtime.KeepAlive(f)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if errors.Is(err, syscall.EWOULDBLOCK) || errors.Is(err, syscall.EAGAIN) {
			return ErrAlreadyRunning
		}
		return err
	}
}

func releaseFileLock(*os.File) error {
	return nil
}
