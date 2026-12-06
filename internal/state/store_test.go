// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestRoomsAndTimelineOrdering(t *testing.T) {
	st := state.NewStore()
	now := time.Now()

	favID := id.RoomID("!fav:matrix.org")
	rid := id.RoomID("!test:matrix.org")

	st.WithLock(func(s *state.Store) {
		s.Rooms[favID] = &state.Room{ID: favID, Name: "Saved", IsFavourite: true, SortingTimestamp: now}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", SortingTimestamp: now}
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$2", Timestamp: now.Add(2 * time.Second), Body: "second"})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$1", Timestamp: now, Body: "first"})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$2", Timestamp: now.Add(2 * time.Second), Body: "second-edited"})
	})

	favs, rooms := st.RoomsForSelectedSpace(false)
	if len(favs) != 1 || len(rooms) != 1 {
		t.Fatalf("expected 1 favourite and 1 room, got favs=%d rooms=%d", len(favs), len(rooms))
	}

	st.WithRLock(func(s *state.Store) {
		tl := s.Timelines[rid]
		if len(tl) != 2 {
			t.Fatalf("len(timeline) = %d, want 2", len(tl))
		}
		if tl[0].EventID != "$1" || tl[1].Body != "second-edited" {
			t.Fatalf("unexpected timeline order/content: %+v, %+v", tl[0], tl[1])
		}
	})
}

func TestReadPositionTracking(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!room:example.org")
	base := time.Now().Truncate(time.Second)

	m1 := &state.Message{EventID: "$1", Timestamp: base, Body: "one"}
	m2 := &state.Message{EventID: "$2", Timestamp: base.Add(1 * time.Second), Body: "two"}
	m3 := &state.Message{EventID: "$3", Timestamp: base.Add(2 * time.Second), Body: "three"}
	m4 := &state.Message{EventID: "$4", Timestamp: base.Add(3 * time.Second), Body: "four"}

	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General"}
		s.UpsertMessageLocked(rid, m1)
		s.UpsertMessageLocked(rid, m2)
		s.UpsertMessageLocked(rid, m3)
		s.UpsertMessageLocked(rid, m4)

		if !s.AdvanceReadPositionLocked(rid, m2) {
			t.Fatal("expected initial AdvanceReadPositionLocked to succeed")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 2 || idx != 1 {
			t.Fatalf("UnreadCountAfterReadLocked = (%d, %d), want (2, 1)", cnt, idx)
		}

		// Scrolling up to an older message must NOT move the read marker backward.
		if s.AdvanceReadPositionLocked(rid, m1) {
			t.Fatal("expected AdvanceReadPositionLocked not to move backward")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 2 || idx != 1 {
			t.Fatalf("after backward attempt: got (%d, %d), want (2, 1)", cnt, idx)
		}

		// Advancing to latest clears unread count.
		if !s.AdvanceReadPositionLocked(rid, m4) {
			t.Fatal("expected AdvanceReadPositionLocked to advance to m4")
		}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 0 || idx != 3 {
			t.Fatalf("at latest: got (%d, %d), want (0, 3)", cnt, idx)
		}

		// Timestamp fallback when saved event is older than loaded timeline.
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$older", Timestamp: base.Add(500 * time.Millisecond)}
		if cnt, idx := s.UnreadCountAfterReadLocked(rid); cnt != 3 || idx != 0 {
			t.Fatalf("timestamp fallback: got (%d, %d), want (3, 0)", cnt, idx)
		}

		// Own messages and pending local echoes must never count as unread.
		s.Account.UserID = "@me:example.org"
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$4", Timestamp: m4.Timestamp}
		pendingOwn := &state.Message{
			EventID:   "~txn1",
			Sender:    "@me:example.org",
			Timestamp: base.Add(4 * time.Second),
			Body:      "my reply",
			IsPending: true,
		}
		s.UpsertMessageLocked(rid, pendingOwn)
		if s.AdvanceReadPositionLocked(rid, pendingOwn) {
			t.Fatal("expected pending message not to be stored as read position")
		}
		if cnt, _ := s.UnreadCountAfterReadLocked(rid); cnt != 0 {
			t.Fatalf("pending own reply counted as unread: got %d, want 0", cnt)
		}
		confirmedOwn := &state.Message{
			EventID:   "$5",
			Sender:    "@me:example.org",
			Timestamp: base.Add(5 * time.Second),
			Body:      "my reply",
		}
		s.UpsertMessageLocked(rid, confirmedOwn)
		if cnt, _ := s.UnreadCountAfterReadLocked(rid); cnt != 0 {
			t.Fatalf("confirmed own reply counted as unread: got %d, want 0", cnt)
		}
	})
}
