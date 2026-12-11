// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// diagnosticMarker in the data directory asks the next launch to start in
// diagnostic mode. A restart keeps the launch arguments and, on macOS, drops
// the environment, so the request travels through a file.
const diagnosticMarker = "diagnostic-next-launch"

// RequestDiagnosticLaunch makes the next launch start in diagnostic mode.
func RequestDiagnosticLaunch(dataDir string) error {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dataDir, diagnosticMarker), nil, 0o600)
}

// TakeDiagnosticLaunch reports whether this launch was asked to start in
// diagnostic mode and removes the request, so only one launch honours it.
func TakeDiagnosticLaunch(dataDir string) (bool, error) {
	err := os.Remove(filepath.Join(dataDir, diagnosticMarker))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
