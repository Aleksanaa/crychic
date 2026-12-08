// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "syscall"

func currentPlatform() platformInfo {
	model, _ := syscall.Sysctl("hw.model")
	version, _ := syscall.Sysctl("kern.osproductversion")
	return platformInfo{model: model, os: "macOS", osVersion: version}
}
