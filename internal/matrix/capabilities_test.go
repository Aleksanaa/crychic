// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func parseCapsJSON(t *testing.T, raw string) *mautrix.RespCapabilities {
	t.Helper()
	var caps mautrix.RespCapabilities
	if err := json.Unmarshal([]byte(raw), &caps); err != nil {
		t.Fatalf("unmarshal capabilities: %v", err)
	}
	return &caps
}

func TestParseServerCapabilitiesProfile(t *testing.T) {
	v115 := &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV115}}
	v116 := &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV116}}
	msc4133 := &mautrix.RespVersions{
		Versions:         []mautrix.SpecVersion{mautrix.SpecV115},
		UnstableFeatures: map[string]bool{"uk.tcpip.msc4133": true},
	}
	msc4133Stable := &mautrix.RespVersions{
		Versions:         []mautrix.SpecVersion{mautrix.SpecV115},
		UnstableFeatures: map[string]bool{"uk.tcpip.msc4133.stable": true},
	}
	tests := []struct {
		name       string
		raw        string
		versions   *mautrix.RespVersions
		wantName   bool
		wantAvatar bool
		wantTZ     bool
	}{
		{"absent without versions", `{"capabilities":{}}`, nil, true, true, false},
		{"absent with v1.15", `{"capabilities":{}}`, v115, true, true, false},
		{"absent with v1.16", `{"capabilities":{}}`, v116, true, true, true},
		{"absent with msc4133 unstable", `{"capabilities":{}}`, msc4133, true, true, true},
		{"absent with msc4133 stable", `{"capabilities":{}}`, msc4133Stable, true, true, true},
		{"legacy disabled", `{"capabilities":{"m.set_displayname":{"enabled":false},"m.set_avatar_url":{"enabled":true}}}`, nil, false, true, false},
		{"profile fields disabled overrides v1.16", `{"capabilities":{"m.profile_fields":{"enabled":false}}}`, v116, false, false, false},
		{"profile fields allowed excludes m.tz", `{"capabilities":{"m.profile_fields":{"enabled":true,"allowed":["avatar_url"],"disallowed":["avatar_url"]}}}`, v116, false, true, false},
		{"profile fields allowed includes m.tz", `{"capabilities":{"m.profile_fields":{"enabled":true,"allowed":["m.tz"]}}}`, nil, false, false, true},
		{"profile fields disallowed displayname allows m.tz", `{"capabilities":{"m.profile_fields":{"enabled":true,"disallowed":["displayname"]}}}`, nil, false, true, true},
		{"profile fields disallowed m.tz", `{"capabilities":{"m.profile_fields":{"enabled":true,"disallowed":["m.tz"]}}}`, v116, true, true, false},
		{"unstable profile fields capability key", `{"capabilities":{"uk.tcpip.msc4133.profile_fields":{"enabled":true}}}`, nil, true, true, true},
		{"profile fields wins over legacy", `{"capabilities":{"m.profile_fields":{"enabled":true},"m.set_displayname":{"enabled":false}}}`, nil, true, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseServerCapabilities(parseCapsJSON(t, tt.raw), nil, tt.versions)
			if !got.Loaded || got.CanSetDisplayName != tt.wantName || got.CanSetAvatar != tt.wantAvatar || got.CanSetTimeZone != tt.wantTZ {
				t.Fatalf("got %+v, want name=%v avatar=%v tz=%v", got, tt.wantName, tt.wantAvatar, tt.wantTZ)
			}
		})
	}
}

func TestParseServerCapabilitiesUploadLimit(t *testing.T) {
	caps := parseCapsJSON(t, `{"capabilities":{}}`)
	if got := parseServerCapabilities(caps, &mautrix.RespMediaConfig{UploadSize: 50_000_000}, nil); got.UploadSizeLimit != 50_000_000 {
		t.Fatalf("UploadSizeLimit = %d", got.UploadSizeLimit)
	}
	if got := parseServerCapabilities(caps, nil, nil); got.UploadSizeLimit != 0 {
		t.Fatalf("unknown limit = %d, want 0", got.UploadSizeLimit)
	}
}

func TestRoomUpgradeTarget(t *testing.T) {
	caps := parseServerCapabilities(parseCapsJSON(t, `{"capabilities":{"m.room_versions":{"default":"11","available":{"9":"stable","10":"stable","11":"stable","12":"stable","org.example.custom":"unstable","13":"future-stable"}}}}`), nil, nil)
	tests := []struct {
		current string
		want    id.RoomVersion
		ok      bool
	}{
		{"11", "", false},
		{"10", "11", true},
		{"12", "11", false},
		{"org.example.custom", "11", true},
		{"13", "11", true},
		{"", "11", true},
	}
	for _, tt := range tests {
		got, ok := caps.RoomUpgradeTarget(tt.current)
		if ok != tt.ok || (ok && got != tt.want) {
			t.Errorf("RoomUpgradeTarget(%q) = %q, %v; want %q, %v", tt.current, got, ok, tt.want, tt.ok)
		}
	}

	absent := parseServerCapabilities(parseCapsJSON(t, `{"capabilities":{}}`), nil, nil)
	if _, ok := absent.RoomUpgradeTarget("10"); ok {
		t.Error("absent m.room_versions should not offer upgrading to v1")
	}
	if _, ok := defaultServerCapabilities().RoomUpgradeTarget("1"); ok {
		t.Error("unknown capabilities should not offer an upgrade")
	}
}

func TestUploadLimit(t *testing.T) {
	m := &MediaManager{}
	m.setUploadSizeLimit(1024)
	if limit := m.uploadLimit(); limit != 1024 {
		t.Fatalf("uploadLimit = %d", limit)
	}
	m.setUploadSizeLimit(4 * maxUploadBytes)
	if limit := m.uploadLimit(); limit != maxUploadBytes {
		t.Fatalf("server limit above the local cap = %d, want %d", limit, maxUploadBytes)
	}
	m.setUploadSizeLimit(0)
	if limit := m.uploadLimit(); limit != maxUploadBytes {
		t.Fatalf("unknown server limit = %d, want %d", limit, maxUploadBytes)
	}
}
