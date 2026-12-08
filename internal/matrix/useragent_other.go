// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !darwin && !linux

package matrix

import "runtime"

func currentPlatform() platformInfo {
	osName := runtime.GOOS
	if osName == "windows" {
		osName = "Windows"
	}
	return platformInfo{os: osName}
}
