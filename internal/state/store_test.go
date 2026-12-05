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
