// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"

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
