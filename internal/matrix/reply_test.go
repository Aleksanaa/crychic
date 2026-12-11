// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestReplyToEditedTargetShowsNewContent(t *testing.T) {
	rid := id.RoomID("!reply:example.org")
	s := &Service{eventCache: newEventLRU(8)}
	s.eventCache.Put(1, &database.Event{
		RowID: 1, ID: "$a", RoomID: rid, Sender: "@a:example.org", Type: event.EventMessage.Type,
		Content:       []byte(`{"msgtype":"m.text","body":"before"}`),
		LastEditRowID: 2,
	})
	s.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$edit", RoomID: rid, Sender: "@a:example.org", Type: event.EventMessage.Type,
		RelatesTo: "$a", RelationType: event.RelReplace,
		Content: []byte(`{"msgtype":"m.text","body":"* after","m.new_content":{"msgtype":"m.text","body":"after"},"m.relates_to":{"rel_type":"m.replace","event_id":"$a"}}`),
	})

	msg := s.convertEvent(&database.Event{
		RowID: 3, ID: "$b", RoomID: rid, Sender: "@b:example.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"re","m.relates_to":{"m.in_reply_to":{"event_id":"$a"}}}`),
	})
	if msg == nil || msg.ReplyTo == nil {
		t.Fatalf("convertEvent = %+v, want a reply", msg)
	}
	if got := msg.ReplyTo.Snippet; got != "after" {
		t.Fatalf("reply snippet = %q, want the edited %q", got, "after")
	}
}
