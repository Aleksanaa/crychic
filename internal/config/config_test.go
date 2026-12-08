// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLanguagePreferenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	prefs := DefaultPreferences()
	if prefs.Language != "" {
		t.Fatalf("default Language = %q, want empty", prefs.Language)
	}

	prefs.Language = "zh-Hans"
	if err := SavePreferences(dir, prefs); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	loaded := LoadPreferences(dir)
	if loaded.Language != "zh-Hans" {
		t.Fatalf("loaded Language = %q, want zh-Hans", loaded.Language)
	}

	// Whitespace around a manually edited tag is trimmed on load.
	raw := []byte(`{"theme":"mocha","language":"  en  "}`)
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), raw, 0o600); err != nil {
		t.Fatalf("write raw prefs: %v", err)
	}
	loaded = LoadPreferences(dir)
	if loaded.Language != "en" {
		t.Fatalf("trimmed Language = %q, want en", loaded.Language)
	}
}
