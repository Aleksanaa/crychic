// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestQueryUnreadByThread(t *testing.T) {
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		room = id.RoomID("!a:example.org")
		self = id.UserID("@me:example.org")
	)
	add := func(evtID id.EventID, root id.EventID, ut database.UnreadType) {
		t.Helper()
		sender := id.UserID("@alice:example.org")
		if ut == database.UnreadTypeNone {
			sender = self
		}
		evt := &database.Event{
			RoomID: room, ID: evtID, Sender: sender, Type: "m.room.message",
			Timestamp: jsontime.UM(time.Now()), Content: json.RawMessage(`{"msgtype":"m.text","body":"x"}`),
			Unsigned: json.RawMessage("{}"), UnreadType: ut,
		}
		if root != "" {
			evt.RelatesTo, evt.RelationType = root, event.RelThread
		}
		rowID, err := db.Event.Upsert(ctx, evt)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := sqlDB.Exec(`INSERT INTO timeline (room_id, event_rowid) VALUES (?, ?)`, room, rowID); err != nil {
			t.Fatal(err)
		}
	}
	receipt := func(evtID id.EventID, thread string) {
		t.Helper()
		if _, err := sqlDB.Exec(`INSERT INTO receipt (room_id, user_id, receipt_type, thread_id, event_id, timestamp) VALUES (?, ?, 'm.read', ?, ?, 0)
			ON CONFLICT (room_id, user_id, receipt_type, thread_id) DO UPDATE SET event_id = excluded.event_id`, room, self, thread, evtID); err != nil {
			t.Fatal(err)
		}
	}
	count := func() map[string]state.UnreadCounts {
		t.Helper()
		got, err := queryUnreadByThread(ctx, sqlDB, room, self)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	add("$m1", "", database.UnreadTypeNormal)
	add("$root", "", database.UnreadTypeNormal)
	add("$t1", "$root", database.UnreadTypeNormal)
	add("$m2", "", database.UnreadTypeNormal|database.UnreadTypeNotify)
	add("$t2", "$root", database.UnreadTypeNormal|database.UnreadTypeHighlight)
	add("$m3", "", database.UnreadTypeNormal)

	if got := count(); len(got) != 0 {
		t.Fatalf("without receipts = %v, want nothing unread", got)
	}

	// The user's own message in the thread reads only the thread.
	receipt("$m1", "main")
	receipt("$t1", "")
	got := count()
	if want := (state.UnreadCounts{Messages: 3, Notifications: 1}); got["main"] != want {
		t.Errorf("main = %+v, want %+v", got["main"], want)
	}
	if want := (state.UnreadCounts{Messages: 1, Highlights: 1}); got["$root"] != want {
		t.Errorf("thread = %+v, want %+v", got["$root"], want)
	}

	// Reading the thread leaves the main timeline unread.
	receipt("$t2", "$root")
	if got := count(); got["$root"] != (state.UnreadCounts{}) || got["main"].Messages != 3 {
		t.Errorf("after reading the thread = %+v", got)
	}

	// An unthreaded receipt on a main event reads everything before it.
	receipt("$m3", "")
	if got := count(); len(got) != 0 {
		t.Errorf("after an unthreaded receipt = %+v, want nothing unread", got)
	}

	// The user's own message reads the main timeline even after hicli
	// overwrites its unthreaded receipt with a later own thread reply.
	add("$m4", "", database.UnreadTypeNormal)
	add("$mine", "", database.UnreadTypeNone)
	add("$t3", "$root", database.UnreadTypeNormal)
	add("$mine2", "$root", database.UnreadTypeNone)
	receipt("$mine2", "")
	if got := count(); len(got) != 0 {
		t.Errorf("after own messages = %+v, want nothing unread", got)
	}

	// A thread the user never touched counts from the main read position.
	add("$root2", "", database.UnreadTypeNormal)
	add("$u1", "$root2", database.UnreadTypeNormal)
	receipt("$root2", "main")
	if got := count(); got["main"] != (state.UnreadCounts{}) || got["$root2"].Messages != 1 {
		t.Errorf("new thread = %+v, want only its reply unread", got)
	}
}
