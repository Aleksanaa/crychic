// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"
	"testing"
	"time"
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
	groupInvite := matrix.Notification{RoomID: "!ig:example.org", RoomName: "Book Club", IsInvite: true, Sender: "Alice"}
	dmInvite := matrix.Notification{RoomID: "!id:example.org", RoomName: "Bob", IsDM: true, IsInvite: true, Sender: "Bob"}
	spaceInvite := matrix.Notification{RoomID: "!is:example.org", RoomName: "Guild", IsSpace: true, IsInvite: true, Sender: "Carol"}
	anonInvite := matrix.Notification{RoomID: "!ia:example.org", RoomName: "Mystery", IsInvite: true}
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
		{"group invite", groupInvite, true, "Book Club", "Alice invited you"},
		{"dm invite", dmInvite, true, "Bob", "Invited you to chat"},
		{"space invite", spaceInvite, true, "Guild", "Carol invited you to this space"},
		{"invite without sender", anonInvite, true, "Mystery", "Room invitation"},
		{"invite hidden content", groupInvite, false, "Book Club", "New invitation"},
	}
	en := locales.In("en")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, body := notificationText(en, tt.n, tt.showContent)
			if title != tt.title || body != tt.body {
				t.Fatalf("notificationText = %q, %q; want %q, %q", title, body, tt.title, tt.body)
			}
		})
	}

	zh := locales.In("zh-Hans")
	t.Run("zh-Hans hidden content", func(t *testing.T) {
		title, body := notificationText(zh, group, false)
		if title != "Band" || body != "新消息" {
			t.Fatalf("notificationText = %q, %q; want %q, %q", title, body, "Band", "新消息")
		}
	})
	t.Run("zh-Hans encrypted", func(t *testing.T) {
		title, body := notificationText(zh, matrix.Notification{RoomName: "Band", Sender: "Saki", Encrypted: true}, true)
		if title != "Band" || body != "Saki：加密消息" {
			t.Fatalf("notificationText = %q, %q; want %q, %q", title, body, "Band", "Saki：加密消息")
		}
	})
	t.Run("structured photo preview en and zh-Hans", func(t *testing.T) {
		n := matrix.Notification{
			RoomName: "Band",
			Preview:  state.MessagePreview{Kind: state.PreviewImage, SenderName: "Saki"},
		}
		if _, body := notificationText(en, n, true); body != "Saki: Photo" {
			t.Fatalf("en photo notification = %q, want %q", body, "Saki: Photo")
		}
		if _, body := notificationText(zh, n, true); body != "Saki：图片" {
			t.Fatalf("zh photo notification = %q, want %q", body, "Saki：图片")
		}
	})
	t.Run("structured status preview zh-Hans", func(t *testing.T) {
		n := matrix.Notification{
			RoomName: "Band",
			Preview: state.MessagePreview{
				Kind: state.PreviewStatus,
				Status: &state.Message{
					Sender:           "@alice:example.org",
					SenderName:       "Alice",
					IsStatus:         true,
					StatusKind:       state.StatusMemberInvited,
					StatusTarget:     "@bob:example.org",
					StatusTargetName: "Bob",
				},
			},
		}
		if _, body := notificationText(zh, n, true); body != "Alice 邀请了 Bob" {
			t.Fatalf("zh status notification = %q, want %q", body, "Alice 邀请了 Bob")
		}
	})
	t.Run("zh-Hans space invite", func(t *testing.T) {
		title, body := notificationText(zh, spaceInvite, true)
		if title != "Guild" || body != "Carol 邀请你加入此空间" {
			t.Fatalf("notificationText = %q, %q; want %q, %q", title, body, "Guild", "Carol 邀请你加入此空间")
		}
	})
}

func TestInviteSystemNotifications(t *testing.T) {
	now := time.Now()
	const (
		joinedRoom = id.RoomID("!joined:example.org")
		dmInv      = id.RoomID("!dm:example.org")
		grpInv     = id.RoomID("!grp:example.org")
	)
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms[joinedRoom] = &state.Room{ID: joinedRoom, Name: "General", SortingTimestamp: now}
		s.SelectedRoom = joinedRoom
		s.Invites[dmInv] = state.Invite{
			RoomID:      dmInv,
			Name:        "Bob",
			Abbr:        "B",
			IsDirect:    true,
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
		s.Invites[grpInv] = state.Invite{
			RoomID:      grpInv,
			Name:        "Book Club",
			Abbr:        "B",
			Inviter:     "@alice:example.org",
			InviterName: "Alice",
			ReceivedAt:  now,
		}
	})
	app.NotificationPermission = core.NotificationsGranted

	// Incoming DM invite shows a system notification.
	a.OnNotification(matrix.Notification{
		RoomID:   dmInv,
		RoomName: "Bob",
		IsDM:     true,
		IsInvite: true,
		Sender:   "Bob",
		Sound:    true,
	})
	waitUntil(t, app, "DM invite notification shown", func() bool {
		return len(app.Notifications) == 1
	})
	got := app.Notifications[0]
	if got.ID != roomNotificationID(dmInv) || got.Title != "Bob" || got.Body != "Invited you to chat" || got.Silent {
		t.Fatalf("unexpected notification: %+v", got)
	}

	// Pressing the notification switches to Direct Messages, opens the invite preview, and closes the notification.
	app.PressNotification(roomNotificationID(dmInv))
	app.Advance(0)
	if a.selectedSpace.Get() != state.SpaceIDDMs {
		t.Fatalf("selectedSpace = %q, want %q", a.selectedSpace.Get(), state.SpaceIDDMs)
	}
	if a.selectedInvite.Get() != dmInv {
		t.Fatalf("selectedInvite = %q, want %q", a.selectedInvite.Get(), dmInv)
	}
	if len(app.Notifications) != 0 {
		t.Fatalf("expected notification closed after press, got %+v", app.Notifications)
	}

	// While viewing the DM invite, another notification for the same invite is suppressed,
	// whereas a message notification for the underlying joined room is still shown.
	a.OnNotification(matrix.Notification{
		RoomID:   dmInv,
		RoomName: "Bob",
		IsDM:     true,
		IsInvite: true,
		Sender:   "Bob",
		Sound:    true,
	})
	a.OnNotification(matrix.Notification{
		RoomID:   joinedRoom,
		RoomName: "General",
		Sender:   "Alice",
		Text:     "hello",
		Sound:    true,
	})
	waitUntil(t, app, "underlying room message notification shown", func() bool {
		return len(app.Notifications) == 1
	})
	if app.Notifications[0].ID != roomNotificationID(joinedRoom) {
		t.Fatalf("unexpected notification while invite focused: %+v", app.Notifications)
	}
	a.OnNotificationsDismissed(joinedRoom)
	waitUntil(t, app, "room notification dismissed", func() bool {
		return len(app.Notifications) == 0
	})

	// Group invite respects ShowContent=false and Sound=false, and dismissal removes it.
	prefs := a.prefsStore.Get().Notifications
	prefs.ShowContent = false
	prefs.Sound = false
	a.setNotificationPrefs(prefs)

	a.OnNotification(matrix.Notification{
		RoomID:   grpInv,
		RoomName: "Book Club",
		IsInvite: true,
		Sender:   "Alice",
		Sound:    true,
	})
	waitUntil(t, app, "group invite notification shown", func() bool {
		return len(app.Notifications) == 1
	})
	got = app.Notifications[0]
	if got.Title != "Book Club" || got.Body != "New invitation" || !got.Silent {
		t.Fatalf("unexpected hidden-content/silent notification: %+v", got)
	}

	// Pressing group invite notification switches back to Home and opens the preview.
	app.PressNotification(roomNotificationID(grpInv))
	app.Advance(0)
	if a.selectedSpace.Get() != state.SpaceIDHome || a.selectedInvite.Get() != grpInv {
		t.Fatalf("after press: space=%q invite=%q", a.selectedSpace.Get(), a.selectedInvite.Get())
	}

	// Disabling notifications suppresses invite notifications.
	prefs.Enabled = false
	a.setNotificationPrefs(prefs)
	a.OnNotification(matrix.Notification{
		RoomID:   dmInv,
		RoomName: "Bob",
		IsDM:     true,
		IsInvite: true,
		Sender:   "Bob",
		Sound:    true,
	})
	app.Advance(0)
	if len(app.Notifications) != 0 {
		t.Fatalf("disabled notifications still showed %+v", app.Notifications)
	}
}
