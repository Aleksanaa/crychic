// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"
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

func TestNotificationPrefsMirrorExternalStoreUpdates(t *testing.T) {
	st := state.NewStore()
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(800, 600))
	app.Advance(0)

	if !a.notifyPrefs.Get().Enabled {
		t.Fatal("expected notifications enabled initially")
	}
	a.prefsStore.SetNotificationsEnabled(false)
	waitUntil(t, app, "notifyPrefs updated from PrefsStore", func() bool {
		return !a.notifyPrefs.Get().Enabled
	})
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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

	// Pressing the notification stays in Home, which lists the invite, opens the invite preview, and closes the notification.
	app.PressNotification(roomNotificationID(dmInv))
	app.Advance(0)
	if a.selectedSpace.Get() != state.SpaceIDHome {
		t.Fatalf("selectedSpace = %q, want %q", a.selectedSpace.Get(), state.SpaceIDHome)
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

func TestRoomDetailsNotifyTogglesUpdateImmediately(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{ID: room, Name: "General", NotifyLevel: state.RoomNotifyDefault}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

	release := make(chan error)
	var calledLevel state.RoomNotifyLevel
	a.setRoomNotifyLevelFn = func(_ context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error {
		calledLevel = level
		err := <-release
		if err == nil {
			st.WithLock(func(s *state.Store) {
				s.Rooms[roomID].NotifyLevel = level
			})
			a.NotifyStateChanged()
		}
		return err
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	// Open room details dialog directly for the joined room.
	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{ID: room, Name: "General", Abbr: "G"})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	checkedOf := func(sel string) []bool {
		nodes := app.Query(sel)
		out := make([]bool, len(nodes))
		for i, n := range nodes {
			out[i] = n.Props.Checked
		}
		return out
	}
	allSel := "role:dialog Details >> label:All Devices >> role:radio"
	thisSel := "role:dialog Details >> label:This Device >> role:radio"
	all := checkedOf(allSel)
	this := checkedOf(thisSel)
	if len(all) != 4 || len(this) != 3 {
		t.Fatalf("expected 4 all-devices + 3 this-device radio options, got %d + %d", len(all), len(this))
	}
	if !all[0] || all[2] {
		t.Fatalf("initial All Devices checked = %v, want Default checked", all)
	}

	// Click "Mentions" in All Devices: UI must highlight it optimistically before the request finishes.
	app.Press("role:dialog Details >> label:All Devices >> text:Mentions")
	app.Settle()

	all = checkedOf(allSel)
	if !all[2] || all[0] {
		t.Fatalf("optimistic All Devices checked = %v, want Mentions checked", all)
	}

	// Complete the request successfully: Mentions stays checked.
	release <- nil
	waitUntil(t, app, "store updated to Mentions", func() bool {
		return calledLevel == state.RoomNotifyMentions && a.roomNotifyLevel(room) == state.RoomNotifyMentions
	})
	if all = checkedOf(allSel); !all[2] {
		t.Fatalf("after success All Devices checked = %v, want Mentions checked", all)
	}

	// Click "Mute" and fail the request: UI switches optimistically then rolls back to Mentions.
	app.Press("role:dialog Details >> label:All Devices >> text:Mute")
	app.Settle()
	if all = checkedOf(allSel); !all[3] {
		t.Fatalf("optimistic Mute checked = %v, want Mute checked", all)
	}
	release <- errors.New("boom")
	waitUntil(t, app, "rolled back to Mentions after error", func() bool {
		return a.roomNotifyLevel(room) == state.RoomNotifyMentions && len(a.roomNotifyPending) == 0
	})
	if all = checkedOf(allSel); !all[2] || all[3] {
		t.Fatalf("after failed Mute All Devices checked = %v, want Mentions checked", all)
	}

	// Click "Mentions" in This Device: updates immediately and persists to PrefsStore.
	if !this[0] || this[1] {
		t.Fatalf("initial This Device checked = %v, want Follow checked", this)
	}
	app.Press("role:dialog Details >> label:This Device >> text:Mentions")
	app.Settle()
	if this = checkedOf(thisSel); !this[1] || this[0] {
		t.Fatalf("after press This Device checked = %v, want Mentions checked", this)
	}
	if got := a.prefsStore.Get().Notifications.Rooms[string(room)]; got != config.RoomNotifyMentions {
		t.Fatalf("prefsStore override = %q, want %q", got, config.RoomNotifyMentions)
	}
}

func TestUnreadBadgeFollowsPushRuleCounts(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	tests := []struct {
		name     string
		level    state.RoomNotifyLevel
		override config.RoomNotifyOverride
		notifs   int
		hls      int
		want     unreadBadge
	}{
		{"default without notifying rules", state.RoomNotifyDefault, config.RoomNotifyFollow, 0, 0, unreadBadgeQuiet},
		{"default with notifying rules", state.RoomNotifyDefault, config.RoomNotifyFollow, 2, 0, unreadBadgeNotify},
		{"mention", state.RoomNotifyDefault, config.RoomNotifyFollow, 2, 1, unreadBadgeHighlight},
		{"mentions level keeps older counts quiet", state.RoomNotifyMentions, config.RoomNotifyFollow, 2, 0, unreadBadgeQuiet},
		{"device mentions", state.RoomNotifyDefault, config.RoomNotifyMentions, 2, 0, unreadBadgeQuiet},
		{"device mentions keeps mention", state.RoomNotifyDefault, config.RoomNotifyMentions, 2, 1, unreadBadgeHighlight},
		{"mute", state.RoomNotifyMute, config.RoomNotifyFollow, 2, 1, unreadBadgeQuiet},
		{"device off", state.RoomNotifyAll, config.RoomNotifyOff, 2, 1, unreadBadgeQuiet},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			prefs := config.DefaultPreferences()
			if tt.override != config.RoomNotifyFollow {
				prefs.Notifications.Rooms = map[string]config.RoomNotifyOverride{string(room): tt.override}
			}
			a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), state.NewStore())
			nsgotest.Start(t, a.Root, nsgotest.Size(800, 600)).Advance(0)
			r := state.Room{ID: room, NotifyLevel: tt.level, UnreadMessages: 3, UnreadNotifs: tt.notifs, UnreadHighlights: tt.hls}
			if got := a.unreadBadge(r); got != tt.want {
				t.Fatalf("unreadBadge = %d, want %d", got, tt.want)
			}
		})
	}
}
