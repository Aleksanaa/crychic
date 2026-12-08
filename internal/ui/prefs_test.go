// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"crychic/internal/config"
)

func TestWritePrefsKeepsNewestSnapshot(t *testing.T) {
	a := &App{dirs: config.Dirs{Config: t.TempDir()}}
	newer, older := config.DefaultPreferences(), config.DefaultPreferences()
	newer.WindowWidth, older.WindowWidth = 1500, 900

	a.writePrefs(2, newer)
	a.writePrefs(1, older)

	if got := config.LoadPreferences(a.dirs.Config).WindowWidth; got != 1500 {
		t.Fatalf("WindowWidth = %d, want 1500 from the newer snapshot", got)
	}
}
