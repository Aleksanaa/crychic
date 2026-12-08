// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build !unix && !windows

package instance

import "os"

func acquireFileLock(*os.File) error {
	return nil
}

func releaseFileLock(*os.File) error {
	return nil
}
