// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"

	"crychic/internal/config"
)

func TestParseLocalNotificationSettings(t *testing.T) {
	tests := []struct {
		content      string
		silenced, ok bool
	}{
		{`{"is_silenced":true}`, true, true},
		{`{"is_silenced":false}`, false, true},
		{`{}`, false, true},
		{``, false, false},
		{`not json`, false, false},
	}
	for _, tt := range tests {
		silenced, ok := parseLocalNotificationSettings(&database.AccountData{Content: json.RawMessage(tt.content)})
		if silenced != tt.silenced || ok != tt.ok {
			t.Errorf("parse(%q) = %v, %v; want %v, %v", tt.content, silenced, ok, tt.silenced, tt.ok)
		}
	}
}

func TestLocalNotificationSettingsTypes(t *testing.T) {
	types := localNotificationSettingsTypes("ABCDEF")
	want := []string{"m.local_notification_settings.ABCDEF", "org.matrix.msc3890.local_notification_settings.ABCDEF"}
	for i, typ := range types {
		if typ.Type != want[i] {
			t.Errorf("type %d = %q, want %q", i, typ.Type, want[i])
		}
	}
}

func TestDispatchDeviceNotificationSettingsUpdatesPrefsStore(t *testing.T) {
	ps := config.NewPrefsStore("", config.DefaultPreferences())
	svc := &Service{
		prefs: ps,
		client: &hicli.HiClient{
			Account: &database.Account{UserID: "@alice:example.org", DeviceID: "DEV1"},
		},
	}
	evtType := event.Type{Type: localNotificationSettingsStable + "DEV1", Class: event.AccountDataEventType}
	svc.dispatchDeviceNotificationSettings(map[event.Type]*database.AccountData{
		evtType: {Content: json.RawMessage(`{"is_silenced":true}`)},
	})
	if ps.Get().Notifications.Enabled {
		t.Fatal("expected Notifications.Enabled = false after silenced account data")
	}
	svc.dispatchDeviceNotificationSettings(map[event.Type]*database.AccountData{
		evtType: {Content: json.RawMessage(`{"is_silenced":false}`)},
	})
	if !ps.Get().Notifications.Enabled {
		t.Fatal("expected Notifications.Enabled = true after unsilenced account data")
	}
}
