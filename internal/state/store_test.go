// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state_test

import (
	"fmt"
	"slices"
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

	favs, rooms := st.RoomsForSpace(state.SpaceIDHome)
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

func TestMainTimelineSkipsThreadEvents(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$root", RoomID: rid})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$reply", RoomID: rid, ThreadRoot: "$root"})
		if tl := s.Timelines[rid]; len(tl) != 1 || tl[0].EventID != "$root" {
			t.Fatalf("main timeline = %v, want only the root", tl)
		}
	})
}

func TestThreadTimelineRouting(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$root", RoomID: rid, Body: "root", Timestamp: time.Unix(1, 0)})
		tt := s.OpenThreadLocked(rid, "$root")
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$b", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(3, 0)})
		s.UpsertThreadMessageLocked(rid, &state.Message{EventID: "$a", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(2, 0)})
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$other", RoomID: rid, ThreadRoot: "$elsewhere", Timestamp: time.Unix(4, 0)})

		var got []id.EventID
		for _, m := range tt.Messages {
			got = append(got, m.EventID)
		}
		if !slices.Equal(got, []id.EventID{"$root", "$a", "$b"}) {
			t.Fatalf("thread = %v, want root then replies in time order", got)
		}
		if len(s.Timelines[rid]) != 1 {
			t.Fatalf("main timeline = %v, want only the root", s.Timelines[rid])
		}

		// An edit of the root reaches both timelines.
		mainRev, threadRev := s.TimelineRev[rid], tt.Rev
		s.ForEachRoomTimelineLocked(rid, func(msgs []*state.Message) bool {
			for _, m := range msgs {
				if m.EventID == "$root" && m.Body != "edited" {
					m.Body = "edited"
					return true
				}
			}
			return false
		})
		if s.TimelineRev[rid] == mainRev || tt.Rev == threadRev || tt.Messages[0].Body != "edited" {
			t.Fatal("editing the root did not update both timelines")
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
		if cnt, evID := s.UnreadSummaryLocked(rid); cnt != 2 || evID != "$2" {
			t.Fatalf("UnreadSummaryLocked = (%d, %q), want (2, $2)", cnt, evID)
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
		if cnt, evID := s.UnreadSummaryLocked(rid); cnt != 3 || evID != "$1" {
			t.Fatalf("UnreadSummaryLocked timestamp fallback = (%d, %q), want (3, $1)", cnt, evID)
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

func TestApplyReceiptsSingleLatestPerUser(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!dm:example.org")
	t0 := time.Date(2026, 12, 6, 17, 28, 0, 0, time.UTC)

	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@aleksana:example.org"
		for i := 0; i < 4; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:   id.EventID("$m" + string(rune('0'+i))),
				RoomID:    rid,
				Sender:    "@susky:example.org",
				Timestamp: t0.Add(time.Duration(i) * time.Minute),
			})
		}

		// Sync 1: susky reads $m1
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@susky:example.org", EventID: "$m1", Timestamp: t0.Add(time.Minute)},
		})
		// Sync 2: susky reads $m2, then $m3 (and our own receipt arrives on $m3)
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@susky:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
		})
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@susky:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
			{UserID: "@aleksana:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
		})

		// Pagination brings an older receipt for susky on $m0: must NOT pull susky backward.
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@susky:example.org", EventID: "$m0", Timestamp: t0},
		})

		// Multi-member room: bob reads $m2, carol also reads $m2 in a separate batch,
		// then bob advances to $m3 (carol must stay on $m2, susky must stay on $m3).
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@bob:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
		})
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@carol:example.org", EventID: "$m2", Timestamp: t0.Add(2 * time.Minute)},
		})
		if got := len(s.Timelines[rid][2].Receipts); got != 2 {
			t.Fatalf("$m2 receipts = %d, want 2 (bob + carol)", got)
		}
		s.ApplyReceiptsLocked(rid, []state.Receipt{
			{UserID: "@bob:example.org", EventID: "$m3", Timestamp: t0.Add(3 * time.Minute)},
		})

		// Final check: each user appears at most once across the entire timeline.
		seen := make(map[id.UserID]id.EventID)
		for _, msg := range s.Timelines[rid] {
			for _, rc := range msg.Receipts {
				if prevEvt, dup := seen[rc.UserID]; dup {
					t.Fatalf("user %s appeared on multiple messages: %s and %s", rc.UserID, prevEvt, msg.EventID)
				}
				seen[rc.UserID] = msg.EventID
			}
		}
		if seen["@susky:example.org"] != "$m3" {
			t.Fatalf("susky receipt = %s, want $m3", seen["@susky:example.org"])
		}
		if seen["@bob:example.org"] != "$m3" {
			t.Fatalf("bob receipt = %s, want $m3", seen["@bob:example.org"])
		}
		if seen["@carol:example.org"] != "$m2" {
			t.Fatalf("carol receipt = %s, want $m2", seen["@carol:example.org"])
		}
		if _, hasSelf := seen["@aleksana:example.org"]; hasSelf {
			t.Fatalf("own user receipt should not be shown on timeline")
		}
	})
}

func TestInvitesForSpace(t *testing.T) {
	st := state.NewStore()
	now := time.Now()
	st.WithLock(func(s *state.Store) {
		s.Invites["!old:example.org"] = state.Invite{RoomID: "!old:example.org", ReceivedAt: now.Add(-time.Hour)}
		s.Invites["!new:example.org"] = state.Invite{RoomID: "!new:example.org", ReceivedAt: now}
		s.Invites["!dm:example.org"] = state.Invite{RoomID: "!dm:example.org", IsDirect: true, ReceivedAt: now}
		s.Invites["!space:example.org"] = state.Invite{RoomID: "!space:example.org", IsSpace: true, ReceivedAt: now}
	})
	ids := func(space id.RoomID) []id.RoomID {
		var out []id.RoomID
		for _, inv := range st.InvitesForSpace(space, state.RoomKindAll) {
			out = append(out, inv.RoomID)
		}
		return out
	}

	if got, want := ids(state.SpaceIDHome), []id.RoomID{"!dm:example.org", "!new:example.org", "!old:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("Home invites = %v, want %v", got, want)
	}
	if got, want := ids(state.SpaceIDDMs), []id.RoomID{"!dm:example.org"}; !slices.Equal(got, want) {
		t.Fatalf("DM invites = %v, want %v", got, want)
	}
	if got := ids("!space:example.org"); len(got) != 0 {
		t.Fatalf("Matrix space invites = %v, want none", got)
	}
}

func TestRebuildSpacesUnreadFromInvites(t *testing.T) {
	st := state.NewStore()
	spaceUnread := func(sid id.RoomID) bool {
		var unread bool
		st.WithRLock(func(s *state.Store) {
			for _, sp := range s.Spaces {
				if sp.ID == sid {
					unread = sp.HasUnread
				}
			}
		})
		return unread
	}

	st.WithLock(func(s *state.Store) {
		s.Invites["!grp:example.org"] = state.Invite{RoomID: "!grp:example.org"}
		s.Invites["!dm:example.org"] = state.Invite{RoomID: "!dm:example.org", IsDirect: true}
		s.Invites["!sp:example.org"] = state.Invite{RoomID: "!sp:example.org", IsSpace: true}
		s.RebuildSpacesLocked()
	})
	if !spaceUnread(state.SpaceIDHome) || !spaceUnread(state.SpaceIDDMs) {
		t.Fatalf("expected Home and DMs unread with pending invites, got home=%v dm=%v",
			spaceUnread(state.SpaceIDHome), spaceUnread(state.SpaceIDDMs))
	}

	st.WithLock(func(s *state.Store) {
		delete(s.Invites, "!grp:example.org")
		delete(s.Invites, "!dm:example.org")
		s.RebuildSpacesLocked()
	})
	if spaceUnread(state.SpaceIDHome) || spaceUnread(state.SpaceIDDMs) {
		t.Fatalf("space invite alone should not mark Home or DMs unread, got home=%v dm=%v",
			spaceUnread(state.SpaceIDHome), spaceUnread(state.SpaceIDDMs))
	}
}

func TestNestedSpaces(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		sub    = id.RoomID("!sub:example.org")
		subsub = id.RoomID("!subsub:example.org")
		direct = id.RoomID("!direct:example.org")
		deep   = id.RoomID("!deep:example.org")
		deeper = id.RoomID("!deeper:example.org")
		loner  = id.RoomID("!loner:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent", IsSpace: true}
		s.Rooms[sub] = &state.Room{ID: sub, Name: "Sub", IsSpace: true}
		s.Rooms[subsub] = &state.Room{ID: subsub, Name: "SubSub", IsSpace: true}
		s.Rooms[direct] = &state.Room{ID: direct, Name: "Direct"}
		s.Rooms[deep] = &state.Room{ID: deep, Name: "Deep"}
		s.Rooms[deeper] = &state.Room{ID: deeper, Name: "Deeper", UnreadMessages: 1}
		s.Rooms[loner] = &state.Room{ID: loner, Name: "Loner"}
		s.SpaceEdges[parent] = []id.RoomID{sub, direct}
		s.SpaceEdges[sub] = []id.RoomID{subsub, deep}
		s.SpaceEdges[subsub] = []id.RoomID{deeper}
		s.RebuildSpacesLocked()
	})

	railSpaces := func() (ids []id.RoomID, unread map[id.RoomID]bool) {
		unread = make(map[id.RoomID]bool)
		st.WithRLock(func(s *state.Store) {
			for _, sp := range s.Spaces {
				if sp.Kind == state.SpaceMatrix {
					ids = append(ids, sp.ID)
					unread[sp.ID] = sp.HasUnread
				}
			}
		})
		return ids, unread
	}
	roomIDs := func(space id.RoomID) []id.RoomID {
		favs, rooms := st.RoomsForSpace(space)
		var out []id.RoomID
		for _, r := range append(favs, rooms...) {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}

	ids, unread := railSpaces()
	if !slices.Equal(ids, []id.RoomID{parent}) {
		t.Fatalf("rail spaces = %v, want only the top-level space", ids)
	}
	if !unread[parent] {
		t.Fatal("parent space should be unread when a room in a nested sub-space is unread")
	}
	if got, want := roomIDs(parent), []id.RoomID{deep, deeper, direct}; !slices.Equal(got, want) {
		t.Fatalf("parent rooms = %v, want %v", got, want)
	}
	if got, want := roomIDs(sub), []id.RoomID{deep, deeper}; !slices.Equal(got, want) {
		t.Fatalf("sub-space rooms = %v, want %v", got, want)
	}
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{deep, deeper, direct, loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms = %v, want %v", got, want)
	}
	st.SetHomeHidesSpaceRooms(true)
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms hiding space rooms = %v, want %v", got, want)
	}

	// A sub-space whose parent was left, while stale edges remain, is top level again
	// and its parent's former rooms return to Home.
	st.WithLock(func(s *state.Store) {
		delete(s.Rooms, parent)
		s.RebuildSpacesLocked()
	})
	if ids, _ := railSpaces(); !slices.Equal(ids, []id.RoomID{sub}) {
		t.Fatalf("rail spaces after leaving parent = %v, want [%s]", ids, sub)
	}
	if got, want := roomIDs(state.SpaceIDHome), []id.RoomID{direct, loner}; !slices.Equal(got, want) {
		t.Fatalf("home rooms after leaving parent = %v, want %v", got, want)
	}
}

func TestSpaceCycleStaysReachable(t *testing.T) {
	const (
		a    = id.RoomID("!a:example.org")
		b    = id.RoomID("!b:example.org")
		room = id.RoomID("!room:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[a] = &state.Room{ID: a, Name: "A", IsSpace: true}
		s.Rooms[b] = &state.Room{ID: b, Name: "B", IsSpace: true}
		s.Rooms[room] = &state.Room{ID: room, Name: "Room"}
		s.SpaceEdges[a] = []id.RoomID{b}
		s.SpaceEdges[b] = []id.RoomID{a, room}
		s.RebuildSpacesLocked()
	})
	var ids []id.RoomID
	st.WithRLock(func(s *state.Store) {
		for _, sp := range s.Spaces {
			if sp.Kind == state.SpaceMatrix {
				ids = append(ids, sp.ID)
			}
		}
	})
	if !slices.Equal(ids, []id.RoomID{a}) {
		t.Fatalf("rail spaces = %v, want exactly one entry for the cycle", ids)
	}
	if _, rooms := st.RoomsForSpace(a); len(rooms) != 1 || rooms[0].ID != room {
		t.Fatalf("rooms in cyclic space = %v, want [%s]", rooms, room)
	}
}

func TestRoomGroupsForSpace(t *testing.T) {
	const (
		parent  = id.RoomID("!parent:example.org")
		alpha   = id.RoomID("!alpha:example.org")
		beta    = id.RoomID("!beta:example.org")
		nested  = id.RoomID("!nested:example.org")
		lobby   = id.RoomID("!lobby:example.org")
		shared  = id.RoomID("!shared:example.org")
		deep    = id.RoomID("!deep:example.org")
		saved   = id.RoomID("!saved:example.org")
		quiet   = id.RoomID("!quiet:example.org")
		emptySp = id.RoomID("!empty:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		for _, sp := range []struct {
			id   id.RoomID
			name string
		}{{parent, "Parent"}, {alpha, "Alpha"}, {beta, "Beta"}, {nested, "Nested"}, {emptySp, "Empty"}} {
			s.Rooms[sp.id] = &state.Room{ID: sp.id, Name: sp.name, IsSpace: true}
		}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.Rooms[shared] = &state.Room{ID: shared, Name: "Shared"}
		s.Rooms[deep] = &state.Room{ID: deep, Name: "Deep"}
		s.Rooms[saved] = &state.Room{ID: saved, Name: "Saved", IsFavourite: true}
		s.Rooms[quiet] = &state.Room{ID: quiet, Name: "Quiet", IsLowPriority: true}
		// Beta lists Parent back, so the cycle must not pull Lobby into Beta.
		s.SpaceEdges[parent] = []id.RoomID{beta, alpha, emptySp, lobby}
		s.SpaceEdges[alpha] = []id.RoomID{shared, nested, saved, quiet}
		s.SpaceEdges[nested] = []id.RoomID{deep}
		s.SpaceEdges[beta] = []id.RoomID{shared, parent}
	})

	ids := func(rooms []*state.Room) []id.RoomID {
		var out []id.RoomID
		for _, r := range rooms {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	g := st.RoomGroupsForSpace(parent, state.RoomFilter{}, state.RoomOrderActivity)
	if got := ids(g.Favourites); !slices.Equal(got, []id.RoomID{saved}) {
		t.Fatalf("favourites = %v", got)
	}
	if got := ids(g.LowPriority); !slices.Equal(got, []id.RoomID{quiet}) {
		t.Fatalf("low priority = %v", got)
	}
	if got := ids(g.Rooms); !slices.Equal(got, []id.RoomID{lobby}) {
		t.Fatalf("direct rooms = %v, want [%s]", got, lobby)
	}
	if len(g.SubSpaces) != 2 || g.SubSpaces[0].Space.ID != alpha || g.SubSpaces[1].Space.ID != beta {
		t.Fatalf("sub-space groups = %+v, want Alpha then Beta with the empty space left out", g.SubSpaces)
	}
	if got := ids(g.SubSpaces[0].Rooms); !slices.Equal(got, []id.RoomID{deep, shared}) {
		t.Fatalf("Alpha rooms = %v, want nested rooms flattened in", got)
	}
	if got := ids(g.SubSpaces[1].Rooms); !slices.Equal(got, []id.RoomID{shared}) {
		t.Fatalf("Beta rooms = %v, want [%s]", got, shared)
	}

	if g := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity); len(g.SubSpaces) != 0 {
		t.Fatalf("Home should have no sub-space groups, got %+v", g.SubSpaces)
	}
}

func TestServerNoticeRoomGrouping(t *testing.T) {
	const (
		notices = id.RoomID("!notices:example.org")
		dm      = id.RoomID("!dm:example.org")
		lobby   = id.RoomID("!lobby:example.org")
	)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		// Servers invite the user to the notices room, so it may be marked direct.
		s.Rooms[notices] = &state.Room{ID: notices, Name: "Server Notices", DMUserID: "@notices:example.org", IsServerNotice: true, IsFavourite: true, UnreadMessages: 1}
		s.Rooms[dm] = &state.Room{ID: dm, Name: "Bob", DMUserID: "@bob:example.org"}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.RebuildSpacesLocked()
	})

	home := st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, state.RoomOrderActivity)
	if len(home.ServerNotices) != 1 || home.ServerNotices[0].ID != notices {
		t.Fatalf("server notices = %+v", home.ServerNotices)
	}
	if len(home.Favourites) != 0 || len(home.Rooms) != 2 || !slices.ContainsFunc(home.Rooms, func(r *state.Room) bool { return r.ID == dm }) {
		t.Fatalf("favourites = %+v, rooms = %+v", home.Favourites, home.Rooms)
	}
	dms := st.RoomGroupsForSpace(state.SpaceIDDMs, state.RoomFilter{}, state.RoomOrderActivity)
	if len(dms.ServerNotices) != 0 || len(dms.Rooms) != 1 || dms.Rooms[0].ID != dm {
		t.Fatalf("DMs = %+v", dms)
	}
	st.WithRLock(func(s *state.Store) {
		for _, sp := range s.Spaces {
			if sp.ID == state.SpaceIDHome && !sp.HasUnread {
				t.Fatal("unread server notice did not mark Home unread")
			}
			if sp.ID == state.SpaceIDDMs && sp.HasUnread {
				t.Fatal("unread server notice marked DMs unread")
			}
		}
	})
}

func TestAdoptReadMarker(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	at := func(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }
	tests := []struct {
		name    string
		local   state.ReadPosition
		marker  id.EventID
		ts      time.Time
		want    state.ReadPosition
		changed bool
	}{
		{"no local position", state.ReadPosition{}, "$m2", at(2), state.ReadPosition{EventID: "$m2", Timestamp: at(2)}, true},
		{"newer in window drops anchor", state.ReadPosition{EventID: "$m1", Timestamp: at(1), ScrollAnchorID: "$m0"}, "$m3", at(3), state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, true},
		{"older in window", state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, "$m1", at(1), state.ReadPosition{EventID: "$m3", Timestamp: at(3)}, false},
		{"newer outside window", state.ReadPosition{EventID: "$m4", Timestamp: at(4)}, "$far", at(60), state.ReadPosition{EventID: "$far", Timestamp: at(60)}, true},
		{"older outside window", state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, "$old", at(-60), state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, false},
		{"unknown time outside window", state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, "$far", time.Time{}, state.ReadPosition{EventID: "$m1", Timestamp: at(1)}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				for i := range 5 {
					s.Timelines[rid] = append(s.Timelines[rid], &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid, Timestamp: at(i)})
				}
				if tt.local != (state.ReadPosition{}) {
					s.ReadPositions[rid] = tt.local
				}
				if changed := s.AdoptReadMarkerLocked(rid, tt.marker, tt.ts); changed != tt.changed {
					t.Fatalf("changed = %v, want %v", changed, tt.changed)
				}
				if got := s.ReadPositions[rid]; got != tt.want {
					t.Fatalf("position = %+v, want %+v", got, tt.want)
				}
			})
		})
	}
}

func TestUnreadCountUsesServerCountForUntimedPositionOutsideWindow(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, UnreadMessages: 30, UnreadMainMessages: 30}
		for i := range 10 {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid, Timestamp: time.Now()})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$synced-marker"}
		if count, idx := s.UnreadCountAfterReadLocked(rid); count != 30 || idx != -1 {
			t.Fatalf("UnreadCountAfterReadLocked = (%d, %d), want (30, -1)", count, idx)
		}
	})
}

func TestRoomGroupsOrder(t *testing.T) {
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms["!b:example.org"] = &state.Room{ID: "!b:example.org", Name: "beta", SortingTimestamp: now}
		s.Rooms["!a:example.org"] = &state.Room{ID: "!a:example.org", Name: "Alpha", SortingTimestamp: now.Add(-time.Hour), UnreadMessages: 1}
		s.Rooms["!c:example.org"] = &state.Room{ID: "!c:example.org", Name: "Gamma", SortingTimestamp: now.Add(-2 * time.Hour)}
		s.Rooms["!d:example.org"] = &state.Room{ID: "!d:example.org", Name: "delta", SortingTimestamp: now.Add(-3 * time.Hour), MarkedUnread: true}
	})
	for _, tc := range []struct {
		order state.RoomOrder
		want  []id.RoomID
	}{
		{state.RoomOrderActivity, []id.RoomID{"!b:example.org", "!a:example.org", "!c:example.org", "!d:example.org"}},
		{state.RoomOrderUnreadFirst, []id.RoomID{"!a:example.org", "!d:example.org", "!b:example.org", "!c:example.org"}},
		{state.RoomOrderName, []id.RoomID{"!a:example.org", "!b:example.org", "!d:example.org", "!c:example.org"}},
	} {
		var got []id.RoomID
		for _, r := range st.RoomGroupsForSpace(state.SpaceIDHome, state.RoomFilter{}, tc.order).Rooms {
			got = append(got, r.ID)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("order %d = %v, want %v", tc.order, got, tc.want)
		}
	}
}

func TestRoomGroupsFilter(t *testing.T) {
	const space = id.RoomID("!space:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms["!quiet:example.org"] = &state.Room{ID: "!quiet:example.org", Name: "Quiet"}
		s.Rooms["!unread:example.org"] = &state.Room{ID: "!unread:example.org", Name: "Unread", UnreadMessages: 2}
		s.Rooms["!ping:example.org"] = &state.Room{ID: "!ping:example.org", Name: "Ping", UnreadMessages: 1, UnreadHighlights: 1}
		s.Rooms["!muted:example.org"] = &state.Room{ID: "!muted:example.org", Name: "Muted", NotifyLevel: state.RoomNotifyMute}
		s.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", Name: "Bob", DMUserID: "@bob:example.org"}
		s.SpaceEdges[space] = []id.RoomID{"!quiet:example.org", "!dm:example.org"}
		s.RebuildSpacesLocked()
	})
	ids := func(space id.RoomID, f state.RoomFilter) []id.RoomID {
		var out []id.RoomID
		for _, r := range st.RoomGroupsForSpace(space, f, state.RoomOrderName).Rooms {
			out = append(out, r.ID)
		}
		return out
	}
	for _, tc := range []struct {
		name   string
		space  id.RoomID
		filter state.RoomFilter
		want   []id.RoomID
	}{
		{"unread", state.SpaceIDHome, state.RoomFilter{UnreadOnly: true}, []id.RoomID{"!ping:example.org", "!unread:example.org"}},
		{"mentions", state.SpaceIDHome, state.RoomFilter{MentionsOnly: true}, []id.RoomID{"!ping:example.org"}},
		{"hide muted", state.SpaceIDHome, state.RoomFilter{HideMuted: true}, []id.RoomID{"!dm:example.org", "!ping:example.org", "!quiet:example.org", "!unread:example.org"}},
		{"direct", state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindDirect}, []id.RoomID{"!dm:example.org"}},
		{"group", state.SpaceIDHome, state.RoomFilter{Kind: state.RoomKindGroup}, []id.RoomID{"!muted:example.org", "!ping:example.org", "!quiet:example.org", "!unread:example.org"}},
		{"kind ignored in spaces", space, state.RoomFilter{Kind: state.RoomKindGroup}, []id.RoomID{"!dm:example.org", "!quiet:example.org"}},
	} {
		if got := ids(tc.space, tc.filter); !slices.Equal(got, tc.want) {
			t.Errorf("%s = %v, want %v", tc.name, got, tc.want)
		}
	}
}
