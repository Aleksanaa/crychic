// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/config"
	"crychic/internal/state"
)

type recordedNotifications struct {
	shown     chan Notification
	dismissed chan id.RoomID
}

func newRecordedNotifications() *recordedNotifications {
	return &recordedNotifications{shown: make(chan Notification, 8), dismissed: make(chan id.RoomID, 8)}
}

func (r *recordedNotifications) OnNotification(n Notification)          { r.shown <- n }
func (r *recordedNotifications) OnNotificationsDismissed(rid id.RoomID) { r.dismissed <- rid }

func (r *recordedNotifications) next(t *testing.T) Notification {
	t.Helper()
	select {
	case n := <-r.shown:
		return n
	case <-time.After(time.Second):
		t.Fatal("no notification shown")
		return Notification{}
	}
}

func (r *recordedNotifications) none(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case n := <-r.shown:
		t.Fatalf("unexpected notification %+v", n)
	case <-time.After(within):
	}
}

func testQueue(wait time.Duration) (*notificationQueue, *recordedNotifications) {
	rec := newRecordedNotifications()
	q := newNotificationQueue()
	q.wait = wait
	q.handler = rec
	return q, rec
}

const testRoom = id.RoomID("!a:example.org")

func TestNotificationQueueShowsHeldNotificationOnDecryption(t *testing.T) {
	q, rec := testQueue(time.Hour)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true, Sound: true})
	q.release(testRoom, 7, func(n *Notification) bool {
		n.Encrypted, n.Text = false, "hello"
		return true
	})
	if n := rec.next(t); n.Text != "hello" || n.Encrypted || !n.Sound {
		t.Fatalf("shown %+v, want decrypted text with sound kept", n)
	}
}

func TestNotificationQueueShowsHeldNotificationAfterWait(t *testing.T) {
	q, rec := testQueue(10 * time.Millisecond)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
	if n := rec.next(t); !n.Encrypted {
		t.Fatalf("shown %+v, want the encrypted placeholder", n)
	}
	q.release(testRoom, 7, func(*Notification) bool { return true })
	rec.none(t, 20*time.Millisecond)
}

func TestNotificationQueueDropsHeldNotificationForNewerOne(t *testing.T) {
	q, rec := testQueue(10 * time.Millisecond)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
	q.show(Notification{RoomID: testRoom, Text: "newer"})
	if n := rec.next(t); n.Text != "newer" {
		t.Fatalf("shown %+v, want the newer notification", n)
	}
	q.release(testRoom, 7, func(*Notification) bool { return true })
	rec.none(t, 30*time.Millisecond)
}

func TestNotificationQueueDismissDropsHeldNotification(t *testing.T) {
	q, rec := testQueue(10 * time.Millisecond)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
	q.dismiss(testRoom)
	if rid := <-rec.dismissed; rid != testRoom {
		t.Fatalf("dismissed %s, want %s", rid, testRoom)
	}
	rec.none(t, 30*time.Millisecond)
}

func TestNotificationQueueDropsHeldNotificationWithoutPreview(t *testing.T) {
	q, rec := testQueue(time.Hour)
	q.hold(7, Notification{RoomID: testRoom, Encrypted: true})
	q.release(testRoom, 7, func(*Notification) bool { return false })
	rec.none(t, 20*time.Millisecond)
}

func TestSyncDispatchesInviteNotifications(t *testing.T) {
	q, rec := testQueue(time.Hour)
	svc := &Service{
		store:         state.NewStore(),
		notifications: q,
		roomLRU:       newRoomLRU(4),
		eventCache:    newEventLRU(4),
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf })

	dmInvite := invitedRoom(t, "!dm:example.org", `[
		{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
	]`)
	groupInvite := invitedRoom(t, "!grp:example.org", `[
		{"type":"m.room.name","state_key":"","sender":"@alice:example.org","content":{"name":"Book Club"}},
		{"type":"m.room.member","state_key":"@alice:example.org","sender":"@alice:example.org","content":{"membership":"join","displayname":"Alice"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@alice:example.org","content":{"membership":"invite"}}
	]`)

	// Initial/clear/catchup syncs do not notify for existing invites.
	svc.handleEvent(&jsoncmd.SyncComplete{
		ClearState:   true,
		InvitedRooms: []*database.InvitedRoom{dmInvite},
	})
	rec.none(t, 20*time.Millisecond)

	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr(""),
		InvitedRooms: []*database.InvitedRoom{groupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	catchupInvite := invitedRoom(t, "!catchup:example.org", `[
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
	]`)
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s0"),
		Catchup:      true,
		InvitedRooms: []*database.InvitedRoom{catchupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	// Re-sending an already known invite in an incremental sync does not re-notify.
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s1"),
		InvitedRooms: []*database.InvitedRoom{groupInvite},
	})
	rec.none(t, 20*time.Millisecond)

	// A brand-new invite in an incremental sync dispatches a notification.
	newInvite := invitedRoom(t, "!new:example.org", `[
		{"type":"m.room.name","state_key":"","sender":"@carol:example.org","content":{"name":"Jazz"}},
		{"type":"m.room.member","state_key":"@carol:example.org","sender":"@carol:example.org","content":{"membership":"join","displayname":"Carol"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@carol:example.org","content":{"membership":"invite"}}
	]`)
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:        ptr.Ptr("s2"),
		InvitedRooms: []*database.InvitedRoom{newInvite},
	})
	got := rec.next(t)
	if !got.IsInvite || got.RoomID != "!new:example.org" || got.RoomName != "Jazz" || got.Sender != "Carol" || !got.Sound {
		t.Fatalf("unexpected invite notification: %+v", got)
	}

	// Joining or leaving dismisses the invite notification.
	svc.handleEvent(&jsoncmd.SyncComplete{
		Since:     ptr.Ptr("s3"),
		Rooms:     map[id.RoomID]*jsoncmd.SyncRoom{"!new:example.org": {}},
		LeftRooms: []id.RoomID{"!dm:example.org"},
	})
	dismissed := map[id.RoomID]bool{}
	for range 2 {
		select {
		case rid := <-rec.dismissed:
			dismissed[rid] = true
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for invite dismissals, got %v", dismissed)
		}
	}
	if !dismissed["!new:example.org"] || !dismissed["!dm:example.org"] {
		t.Fatalf("dismissed = %v, want !new and !dm", dismissed)
	}
}

func TestInviteNotifyActionPushRules(t *testing.T) {
	if notify, sound := inviteNotifyAction(nil); !notify || !sound {
		t.Fatalf("nil ruleset = (%v, %v), want (true, true)", notify, sound)
	}
	masterOff := &pushrules.PushRuleset{
		Override: pushrules.PushRuleArray{{RuleID: ".m.rule.master", Enabled: true}},
	}
	if notify, _ := inviteNotifyAction(masterOff); notify {
		t.Fatal("master rule should suppress invite notifications")
	}
	disabled := &pushrules.PushRuleset{
		Underride: pushrules.PushRuleArray{{RuleID: ".m.rule.invite_for_me", Enabled: false}},
	}
	if notify, _ := inviteNotifyAction(disabled); notify {
		t.Fatal("disabled invite rule should suppress invite notifications")
	}
	silent := &pushrules.PushRuleset{
		Underride: pushrules.PushRuleArray{{
			RuleID:  ".m.rule.invite_for_me",
			Enabled: true,
			Actions: pushrules.PushActionArray{{Action: pushrules.ActionNotify}},
		}},
	}
	if notify, sound := inviteNotifyAction(silent); !notify || sound {
		t.Fatalf("silent rule = (%v, %v), want (true, false)", notify, sound)
	}
}

func TestRejectInviteDismissesNotification(t *testing.T) {
	hs := &fakeHomeserver{}
	svc := newInviteService(t, hs)
	rec := newRecordedNotifications()
	svc.SetNotificationHandler(rec)

	if err := svc.RejectInvite(context.Background(), "!r:example.org"); err != nil {
		t.Fatalf("reject: %v", err)
	}
	select {
	case rid := <-rec.dismissed:
		if rid != "!r:example.org" {
			t.Fatalf("dismissed = %q, want !r:example.org", rid)
		}
	case <-time.After(time.Second):
		t.Fatal("expected RejectInvite to dismiss notification")
	}
}

func TestDispatchNotificationsRespectsPrefsStoreOverrides(t *testing.T) {
	q, rec := testQueue(time.Hour)
	prefs := config.DefaultPreferences()
	prefs.Notifications.Rooms = map[string]config.RoomNotifyOverride{
		"!muted:example.org":    config.RoomNotifyOff,
		"!mentions:example.org": config.RoomNotifyMentions,
	}
	ps := config.NewPrefsStore("", prefs)
	svc := &Service{
		prefs:         ps,
		store:         state.NewStore(),
		notifications: q,
		roomLRU:       newRoomLRU(4),
		eventCache:    newEventLRU(4),
	}
	msgEvt := &database.Event{
		ID:      "$e1",
		Type:    "m.room.message",
		Sender:  "@alice:example.org",
		Content: []byte(`{"msgtype":"m.text","body":"hi"}`),
	}
	svc.dispatchNotifications(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			"!muted:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: msgEvt, Highlight: true}},
			},
			"!mentions:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: msgEvt, Highlight: false}},
			},
		},
	}, nil, nil)
	rec.none(t, 20*time.Millisecond)

	svc.dispatchNotifications(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			"!mentions:example.org": {
				Notifications: []*jsoncmd.SyncNotification{{Event: msgEvt, Highlight: true, Sound: true}},
			},
		},
	}, nil, nil)
	got := rec.next(t)
	if got.RoomID != "!mentions:example.org" || !got.Sound {
		t.Fatalf("got notification %+v, want !mentions:example.org with sound", got)
	}
}
