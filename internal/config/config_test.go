// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveDirsLogsBesideCrashReports(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("XDG layout")
	}
	root := t.TempDir()
	t.Setenv("CRYCHIC_ROOT", "")
	t.Setenv("HOME", root)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(root, "config"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(root, "cache"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))

	for _, tc := range []struct{ id, want string }{
		{"moe.aleksana.crychic", filepath.Join(root, "state", "moe.aleksana.crychic")},
		{"", filepath.Join(root, "state", "crychic")},
	} {
		dirs, err := ResolveDirs(tc.id)
		if err != nil {
			t.Fatalf("ResolveDirs(%q): %v", tc.id, err)
		}
		if dirs.Logs != tc.want {
			t.Fatalf("ResolveDirs(%q).Logs = %q, want %q", tc.id, dirs.Logs, tc.want)
		}
		if _, err := os.Stat(dirs.Logs); err != nil {
			t.Fatalf("logs dir not created: %v", err)
		}
	}
}

func TestPresencePreferencesLoad(t *testing.T) {
	dir := t.TempDir()
	if got := LoadPreferences(dir); got.PresenceMode != PresenceAutomatic || got.AutoAwayMinutes != 5 {
		t.Fatalf("defaults = %q, %d", got.PresenceMode, got.AutoAwayMinutes)
	}
	for _, tc := range []struct {
		raw     string
		mode    PresenceMode
		minutes int
	}{
		{`{"presence_mode":"away","auto_away_minutes":0}`, PresenceAway, 0},
		{`{"presence_mode":"busy","auto_away_minutes":7}`, PresenceAutomatic, 5},
	} {
		if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(tc.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got := LoadPreferences(dir)
		if got.PresenceMode != tc.mode || got.AutoAwayMinutes != tc.minutes {
			t.Errorf("%s: got %q, %d", tc.raw, got.PresenceMode, got.AutoAwayMinutes)
		}
	}
}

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

func TestPrivacyPreferencesDefaultsAndRoundTrip(t *testing.T) {
	defaults := DefaultPreferences()
	if defaults.PrivateReadReceipts || defaults.DisableTypingNotifications {
		t.Fatalf("unexpected privacy defaults: private=%v disableTyping=%v", defaults.PrivateReadReceipts, defaults.DisableTypingNotifications)
	}

	dir := t.TempDir()
	// Legacy preferences.json without privacy fields keeps backward-compatible defaults.
	if err := os.WriteFile(filepath.Join(dir, "preferences.json"), []byte(`{"theme":"mocha"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded := LoadPreferences(dir)
	if loaded.PrivateReadReceipts || loaded.DisableTypingNotifications {
		t.Fatalf("legacy load privacy = (%v, %v), want (false, false)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}

	prefs := DefaultPreferences()
	prefs.PrivateReadReceipts = true
	prefs.DisableTypingNotifications = true
	cloned := prefs.Clone()
	if !cloned.PrivateReadReceipts || !cloned.DisableTypingNotifications {
		t.Fatalf("Clone() dropped privacy fields: %+v", cloned)
	}

	if err := SavePreferences(dir, prefs); err != nil {
		t.Fatalf("SavePreferences: %v", err)
	}
	loaded = LoadPreferences(dir)
	if !loaded.PrivateReadReceipts || !loaded.DisableTypingNotifications {
		t.Fatalf("round-trip privacy = (%v, %v), want (true, true)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}

	prefs.PrivateReadReceipts = false
	prefs.DisableTypingNotifications = false
	if err := SavePreferences(dir, prefs); err != nil {
		t.Fatalf("SavePreferences reset: %v", err)
	}
	loaded = LoadPreferences(dir)
	if loaded.PrivateReadReceipts || loaded.DisableTypingNotifications {
		t.Fatalf("reset round-trip privacy = (%v, %v), want (false, false)", loaded.PrivateReadReceipts, loaded.DisableTypingNotifications)
	}
}
