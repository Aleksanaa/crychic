// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build windows

package instance

import (
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

const (
	lockfileFailImmediately = 0x00000001
	lockfileExclusiveLock   = 0x00000002
	errLockViolation        = syscall.Errno(33) // ERROR_LOCK_VIOLATION
)

var (
	modkernel32  = syscall.NewLazyDLL("kernel32.dll")
	lockFileEx   = modkernel32.NewProc("LockFileEx")
	unlockFileEx = modkernel32.NewProc("UnlockFileEx")
)

func acquireFileLock(f *os.File) error {
	defer runtime.KeepAlive(f)
	var ol syscall.Overlapped
	r1, _, err := lockFileEx.Call(
		f.Fd(),
		uintptr(lockfileExclusiveLock|lockfileFailImmediately),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	if r1 != 0 {
		return nil
	}
	if err == errLockViolation {
		return ErrAlreadyRunning
	}
	return err
}

func releaseFileLock(f *os.File) error {
	defer runtime.KeepAlive(f)
	var ol syscall.Overlapped
	_, _, _ = unlockFileEx.Call(
		f.Fd(),
		0,
		1,
		0,
		uintptr(unsafe.Pointer(&ol)),
	)
	return nil
}
