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
)

func storeThreadEvent(t *testing.T, db *database.Database, evtID id.EventID, sender id.UserID, root id.EventID, ts int64, redacted bool) database.EventRowID {
	t.Helper()
	content, _ := json.Marshal(map[string]any{"msgtype": "m.text", "body": string(evtID)})
	evt := &database.Event{
		RoomID:    "!a:example.org",
		ID:        evtID,
		Sender:    sender,
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(ts)),
		Content:   content,
		Unsigned:  json.RawMessage("{}"),
	}
	if root != "" {
		evt.RelatesTo = root
		evt.RelationType = event.RelThread
	}
	if redacted {
		evt.RedactedBy = "$redaction"
	}
	rowID, err := db.Event.Upsert(context.Background(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestQueryThreadAggregates(t *testing.T) {
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)
	const (
		self    id.UserID = "@me:example.org"
		alice   id.UserID = "@alice:example.org"
		ignored id.UserID = "@spam:example.org"
	)
	storeThreadEvent(t, db, "$root1", alice, "", 1000, false)
	storeThreadEvent(t, db, "$root2", self, "", 1100, false)
	storeThreadEvent(t, db, "$root3", alice, "", 1200, false)
	storeThreadEvent(t, db, "$a", alice, "$root1", 2000, false)
	latest1 := storeThreadEvent(t, db, "$b", alice, "$root1", 3000, false)
	storeThreadEvent(t, db, "$gone", alice, "$root1", 4000, true)
	storeThreadEvent(t, db, "$spam", ignored, "$root1", 5000, false)
	latest2 := storeThreadEvent(t, db, "$c", alice, "$root2", 2500, false)
	storeThreadEvent(t, db, "$d", alice, "$root3", 2600, false)
	latest3 := storeThreadEvent(t, db, "$e", self, "$root3", 2700, false)

	got, err := queryThreadAggregates(ctx, sqlDB, "!a:example.org",
		[]id.EventID{"$root1", "$root2", "$root3", "$a"}, self, []id.UserID{ignored})
	if err != nil {
		t.Fatal(err)
	}
	want := map[id.EventID]threadAggregate{
		"$root1": {count: 2, latestRowID: latest1, latestAt: time.UnixMilli(3000)},
		// The user sent the root.
		"$root2": {count: 1, participated: true, latestRowID: latest2, latestAt: time.UnixMilli(2500)},
		// The user sent a reply.
		"$root3": {count: 2, participated: true, latestRowID: latest3, latestAt: time.UnixMilli(2700)},
	}
	if len(got) != len(want) {
		t.Fatalf("aggregates = %+v, want %+v", got, want)
	}
	for root, w := range want {
		g := got[root]
		if g.count != w.count || g.participated != w.participated || g.latestRowID != w.latestRowID || !g.latestAt.Equal(w.latestAt) {
			t.Errorf("%s = %+v, want %+v", root, g, w)
		}
	}
}
