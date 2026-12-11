// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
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

func TestSyncRefreshesRepliesToUnloadedTarget(t *testing.T) {
	rid := id.RoomID("!reply-sync:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$b", RoomID: rid, Sender: "@b:example.org", Body: "re",
			ReplyTo: &state.ReplyRef{EventID: "$a", Sender: "@a:example.org", Snippet: "before", Resolved: true},
		})
	})
	svc := &Service{
		store:        st,
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event),
		eventCache:   newEventLRU(64),
		loadedRooms:  make(map[id.RoomID]bool),
		roomLRU:      newRoomLRU(16),
	}
	target := func() *database.Event {
		return &database.Event{
			RowID: 1, ID: "$a", RoomID: rid, Sender: "@a:example.org", Type: event.EventMessage.Type,
			Content: []byte(`{"msgtype":"m.text","body":"before"}`),
		}
	}
	snippet := func() *state.ReplyRef {
		var ref state.ReplyRef
		st.WithRLock(func(s *state.Store) { ref = *s.Timelines[rid][0].ReplyTo })
		return &ref
	}

	edited := target()
	edited.LastEditRowID = 2
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{rid: {Events: []*database.Event{
		{
			RowID: 2, ID: "$edit", RoomID: rid, Sender: "@a:example.org", Type: event.EventMessage.Type,
			RelatesTo: "$a", RelationType: event.RelReplace,
			Content: []byte(`{"msgtype":"m.text","body":"* after","m.new_content":{"msgtype":"m.text","body":"after"},"m.relates_to":{"rel_type":"m.replace","event_id":"$a"}}`),
		},
		edited,
	}}}})
	if got := snippet().Snippet; got != "after" {
		t.Fatalf("reply snippet after the target's edit = %q, want %q", got, "after")
	}

	redacted := target()
	redacted.RedactedBy = "$redaction"
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{rid: {Events: []*database.Event{redacted}}}})
	if got := snippet(); !got.IsRedacted || got.Snippet != "" {
		t.Fatalf("reply after the target's redaction = %+v, want redacted without snippet", got)
	}
}
