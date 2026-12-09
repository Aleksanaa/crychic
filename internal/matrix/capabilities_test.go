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
	tests := []struct {
		name       string
		raw        string
		wantName   bool
		wantAvatar bool
	}{
		{"absent", `{"capabilities":{}}`, true, true},
		{"legacy disabled", `{"capabilities":{"m.set_displayname":{"enabled":false},"m.set_avatar_url":{"enabled":true}}}`, false, true},
		{"profile fields disabled", `{"capabilities":{"m.profile_fields":{"enabled":false}}}`, false, false},
		{"profile fields allowed", `{"capabilities":{"m.profile_fields":{"enabled":true,"allowed":["avatar_url"],"disallowed":["avatar_url"]}}}`, false, true},
		{"profile fields disallowed", `{"capabilities":{"m.profile_fields":{"enabled":true,"disallowed":["displayname"]}}}`, false, true},
		{"profile fields wins over legacy", `{"capabilities":{"m.profile_fields":{"enabled":true},"m.set_displayname":{"enabled":false}}}`, true, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := parseServerCapabilities(parseCapsJSON(t, tt.raw), nil)
			if !got.Loaded || got.CanSetDisplayName != tt.wantName || got.CanSetAvatar != tt.wantAvatar {
				t.Fatalf("got %+v, want name=%v avatar=%v", got, tt.wantName, tt.wantAvatar)
			}
		})
	}
}

func TestParseServerCapabilitiesUploadLimit(t *testing.T) {
	caps := parseCapsJSON(t, `{"capabilities":{}}`)
	if got := parseServerCapabilities(caps, &mautrix.RespMediaConfig{UploadSize: 50_000_000}); got.UploadSizeLimit != 50_000_000 {
		t.Fatalf("UploadSizeLimit = %d", got.UploadSizeLimit)
	}
	if got := parseServerCapabilities(caps, nil); got.UploadSizeLimit != 0 {
		t.Fatalf("unknown limit = %d, want 0", got.UploadSizeLimit)
	}
}

func TestRoomUpgradeTarget(t *testing.T) {
	caps := parseServerCapabilities(parseCapsJSON(t, `{"capabilities":{"m.room_versions":{"default":"11","available":{"9":"stable","10":"stable","11":"stable","12":"stable","org.example.custom":"unstable","13":"future-stable"}}}}`), nil)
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

	absent := parseServerCapabilities(parseCapsJSON(t, `{"capabilities":{}}`), nil)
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
