// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestAdvanceReadPositionAtBottomClearsHighlights(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	msg := &state.Message{EventID: "$e", RoomID: rid}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, UnreadMessages: 2, UnreadNotifs: 1, UnreadHighlights: 1}
		s.Timelines[rid] = []*state.Message{msg}
	})
	svc := &Service{store: st}
	svc.AdvanceReadPosition(context.Background(), rid, msg, true)
	var r state.Room
	st.WithRLock(func(s *state.Store) { r = *s.Rooms[rid] })
	if r.IsUnread() || r.UnreadHighlights != 0 {
		t.Fatalf("unread state left after reading to bottom: %+v", r)
	}
}

func TestSyncFullyReadMarkerAdvancesReadPosition(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid}
		for i, evID := range []id.EventID{"$a", "$b", "$c"} {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{EventID: evID, RoomID: rid, Timestamp: t0.Add(time.Duration(i) * time.Minute)})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$a", Timestamp: t0}
	})
	svc := &Service{store: st}
	syncMarker := func(evID id.EventID) state.ReadPosition {
		svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			rid: {AccountData: map[event.Type]*database.AccountData{
				event.AccountDataFullyRead: {Content: json.RawMessage(`{"event_id":"` + string(evID) + `"}`)},
			}},
		}})
		var pos state.ReadPosition
		st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
		return pos
	}
	if got := syncMarker("$c"); got.EventID != "$c" || !got.Timestamp.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("after newer marker: %+v, want $c at its timestamp", got)
	}
	if got := syncMarker("$b"); got.EventID != "$c" {
		t.Fatalf("older marker moved the read position back to %q", got.EventID)
	}
}
