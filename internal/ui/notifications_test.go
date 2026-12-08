// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestRoomOfNotification(t *testing.T) {
	if rid, ok := roomOfNotification(roomNotificationID("!a:example.org")); !ok || rid != "!a:example.org" {
		t.Fatalf("roomOfNotification = %q, %v", rid, ok)
	}
	for _, other := range []string{"", "room:", "other:!a:example.org"} {
		if _, ok := roomOfNotification(other); ok {
			t.Errorf("roomOfNotification(%q) accepted", other)
		}
	}
}

func TestAcceptsNotification(t *testing.T) {
	tests := []struct {
		override  config.RoomNotifyOverride
		highlight bool
		want      bool
	}{
		{config.RoomNotifyFollow, false, true},
		{config.RoomNotifyFollow, true, true},
		{config.RoomNotifyMentions, false, false},
		{config.RoomNotifyMentions, true, true},
		{config.RoomNotifyOff, false, false},
		{config.RoomNotifyOff, true, false},
	}
	for _, tt := range tests {
		if got := acceptsNotification(tt.override, tt.highlight); got != tt.want {
			t.Errorf("acceptsNotification(%q, %v) = %v, want %v", tt.override, tt.highlight, got, tt.want)
		}
	}
}

func TestNotificationsSettingsSurviveSync(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.NotificationPermission = core.NotificationsUnavailable

	app.Press("label:Account & Settings")
	app.Press("text:Notifications")
	app.Settle()

	if len(app.Query("text:Not available on this system")) != 1 {
		t.Fatalf("expected unavailable subtitle on open")
	}
	if sw := app.Find("role:switch Show Notifications"); !sw.Props.Disabled {
		t.Fatalf("expected Show Notifications switch to be disabled when unavailable")
	}

	app.Type("role:dialog Account & Settings >> role:textbox", "draft-kw")
	// A background sync increments rev; it must not tear down the settings page.
	a.NotifyStateChanged()
	app.Settle()

	if len(app.Query("text:Not available on this system")) != 1 {
		t.Fatalf("unavailable subtitle lost after sync")
	}
	if sw := app.Find("role:switch Show Notifications"); !sw.Props.Disabled {
		t.Fatalf("Show Notifications switch lost disabled state after sync")
	}
	if kw := app.Find("role:dialog Account & Settings >> role:textbox"); kw.Text != "draft-kw" {
		t.Fatalf("keyword draft = %q after sync, want %q", kw.Text, "draft-kw")
	}
}

func TestNotificationText(t *testing.T) {
	group := matrix.Notification{RoomID: "!g:example.org", RoomName: "Band", Sender: "Saki", Text: "hello"}
	dm := matrix.Notification{RoomID: "!d:example.org", RoomName: "Tomori", IsDM: true, Text: "hi"}
	tests := []struct {
		name        string
		n           matrix.Notification
		showContent bool
		title, body string
	}{
		{"group message", group, true, "Band", "Saki: hello"},
		{"dm message", dm, true, "Tomori", "hi"},
		{"hidden content", group, false, "Band", "New message"},
		{"encrypted", matrix.Notification{RoomName: "Band", Sender: "Saki", Encrypted: true}, true, "Band", "Saki: Encrypted message"},
		{"nothing to preview", matrix.Notification{RoomName: "Band"}, true, "Band", "New message"},
		{"unnamed room", matrix.Notification{RoomID: "!x:example.org", Text: "yo"}, true, "!x:example.org", "yo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, body := notificationText(tt.n, tt.showContent)
			if title != tt.title || body != tt.body {
				t.Fatalf("notificationText = %q, %q; want %q, %q", title, body, tt.title, tt.body)
			}
		})
	}
}
