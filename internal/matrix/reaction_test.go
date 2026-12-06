// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestApplyLocalReactionDeltaLocked(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!react:example.org")
	evtID := id.EventID("$msg1")

	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: evtID,
			RoomID:  rid,
			Body:    "hello",
			Reactions: []state.Reaction{
				{Key: "🔥", Count: 1, Reacted: false},
			},
		})

		// Add brand new own reaction 👍
		if !applyLocalReactionDeltaLocked(s, rid, evtID, "👍", "$r1", +1) {
			t.Fatal("expected delta +1 to apply")
		}
		// Add own reaction on existing 🔥 (from another user)
		if !applyLocalReactionDeltaLocked(s, rid, evtID, "🔥", "$r2", +1) {
			t.Fatal("expected delta +1 on existing reaction to apply")
		}

		msg := s.Timelines[rid][0]
		if len(msg.Reactions) != 2 {
			t.Fatalf("reactions len = %d, want 2", len(msg.Reactions))
		}
		// Remove own 🔥 -> count drops back to 1, Reacted=false
		if !applyLocalReactionDeltaLocked(s, rid, evtID, "🔥", "", -1) {
			t.Fatal("expected delta -1 on 🔥 to apply")
		}
		// Remove own 👍 -> count drops to 0 and pill is deleted
		if !applyLocalReactionDeltaLocked(s, rid, evtID, "👍", "", -1) {
			t.Fatal("expected delta -1 on 👍 to apply")
		}

		if len(msg.Reactions) != 1 || msg.Reactions[0].Key != "🔥" || msg.Reactions[0].Count != 1 || msg.Reactions[0].Reacted {
			t.Fatalf("unexpected remaining reactions: %+v", msg.Reactions)
		}
	})
}

func TestConvertEventReactions(t *testing.T) {
	ev := &database.Event{
		Reactions: map[string]int{
			"🚀": 2,
			"👍": 1,
		},
		OwnReactions: map[string][]id.EventID{
			"👍": {"$own1"},
		},
	}
	got := convertEventReactions(ev)
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].Key != "👍" || !got[0].Reacted || got[0].OwnEventID != "$own1" {
		t.Fatalf("unexpected first reaction: %+v", got[0])
	}
	if got[1].Key != "🚀" || got[1].Reacted || got[1].Count != 2 {
		t.Fatalf("unexpected second reaction: %+v", got[1])
	}
}
