// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"
)

type recordedNotifications struct {
	shown     chan Notification
	dismissed chan id.RoomID
}

func newRecordedNotifications() *recordedNotifications {
	return &recordedNotifications{shown: make(chan Notification, 8), dismissed: make(chan id.RoomID, 8)}
}

func (r *recordedNotifications) AcceptsNotification(id.RoomID, bool) bool { return true }
func (r *recordedNotifications) OnDeviceNotificationsSilenced(bool)       {}
func (r *recordedNotifications) OnNotification(n Notification)            { r.shown <- n }
func (r *recordedNotifications) OnNotificationsDismissed(rid id.RoomID)   { r.dismissed <- rid }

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
