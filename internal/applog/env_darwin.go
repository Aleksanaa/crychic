// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build darwin && !ios

package applog

import (
	"strings"
	"syscall"
)

func collectPlatformSnapshot() platformSnapshot {
	ver, _ := syscall.Sysctl("kern.osproductversion")
	build, _ := syscall.Sysctl("kern.osversion")
	kernel, _ := syscall.Sysctl("kern.osrelease")
	model, _ := syscall.Sysctl("hw.model")

	osVer := strings.TrimSpace(strings.ReplaceAll(ver, "\x00", ""))
	if b := strings.TrimSpace(strings.ReplaceAll(build, "\x00", "")); b != "" {
		if osVer != "" {
			osVer += " (" + b + ")"
		} else {
			osVer = b
		}
	}
	return platformSnapshot{
		osVersion:   osVer,
		kernel:      strings.TrimSpace(strings.ReplaceAll(kernel, "\x00", "")),
		deviceModel: strings.TrimSpace(strings.ReplaceAll(model, "\x00", "")),
	}
}

func collectPlatformRuntimeLibs() []RuntimeLib {
	return nil
}
