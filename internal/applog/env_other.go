// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !(linux && !android) && !(darwin && !ios)

package applog

func collectPlatformSnapshot() platformSnapshot {
	return platformSnapshot{}
}

func collectPlatformRuntimeLibs() []RuntimeLib {
	return nil
}
