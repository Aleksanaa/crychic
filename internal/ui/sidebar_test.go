// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestSidebarGroupsRoomsBySubSpace(t *testing.T) {
	const (
		parent = id.RoomID("!parent:example.org")
		guild  = id.RoomID("!guild:example.org")
		inner  = id.RoomID("!inner:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[parent] = &state.Room{ID: parent, Name: "Parent Space", IsSpace: true}
		s.Rooms[guild] = &state.Room{ID: guild, Name: "Guild Hall", IsSpace: true}
		s.Rooms[inner] = &state.Room{ID: inner, Name: "Inner Circle", IsSpace: true}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby Chat"}
		s.Rooms["!quest:example.org"] = &state.Room{ID: "!quest:example.org", Name: "Quest Board"}
		s.Rooms["!vault:example.org"] = &state.Room{ID: "!vault:example.org", Name: "Vault Chat"}
		s.SpaceEdges[parent] = []id.RoomID{"!lobby:example.org", guild}
		s.SpaceEdges[guild] = []id.RoomID{"!quest:example.org", inner}
		s.SpaceEdges[inner] = []id.RoomID{"!vault:example.org"}
	})
	a.selectSpace(parent)
	app.Advance(0)

	// Selecting the space opens Lobby Chat, so its name also shows in the chat header.
	for _, text := range []string{"Rooms", "Lobby Chat", "Guild Hall", "Quest Board", "Vault Chat"} {
		if len(app.Query("text:"+text)) == 0 {
			t.Fatalf("expected %q in the sidebar", text)
		}
	}
	if len(app.Query("text:Inner Circle")) != 0 {
		t.Fatal("a second-level sub-space should merge into its first-level group, not get a header")
	}

	app.Press("text:Guild Hall")
	app.Advance(0)
	if len(app.Query("text:Quest Board")) != 0 || len(app.Query("text:Vault Chat")) != 0 {
		t.Fatal("expected the sub-space group rows hidden when collapsed")
	}
	if got := a.prefsStore.Get().CollapsedSubSpaces; !slices.Equal(got, []string{string(guild)}) {
		t.Fatalf("CollapsedSubSpaces = %v, want [%s]", got, guild)
	}

	app.Press("text:Guild Hall")
	app.Advance(0)
	if got := a.prefsStore.Get().CollapsedSubSpaces; len(app.Query("text:Quest Board")) != 1 || len(got) != 0 {
		t.Fatalf("expected the group expanded again, prefs = %v", got)
	}
}

func TestSidebarUnjoinedSpaceRooms(t *testing.T) {
	const (
		spaceID    = id.RoomID("!community:example.org")
		joinedID   = id.RoomID("!general:example.org")
		unjoinedID = id.RoomID("!offtopic:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[spaceID] = &state.Room{ID: spaceID, Name: "Community", IsSpace: true}
		s.Rooms[joinedID] = &state.Room{ID: joinedID, Name: "General"}
		s.SpaceEdges[spaceID] = []id.RoomID{joinedID, unjoinedID}
		s.SpaceHierarchy[spaceID] = []state.SpaceChildRoom{
			{ID: joinedID, Name: "General", Abbr: "GE"},
			{
				ID:             unjoinedID,
				CanonicalAlias: "#offtopic:example.org",
				Name:           "Off-Topic",
				Abbr:           "OT",
				Topic:          "Random chat",
				Via:            []string{"example.org"},
			},
		}
	})
	a.selectSpace(spaceID)
	app.Advance(0)

	app.Find("text:Not Joined")
	if app.Exists("text:Off-Topic") {
		t.Fatal("expected Not Joined section collapsed by default")
	}

	// Unfolding reveals unjoined rows; folding hides them again.
	app.Press("text:Not Joined")
	app.Advance(0)
	app.Find("text:Off-Topic")
	app.Press("text:Not Joined")
	app.Advance(0)
	if app.Exists("text:Off-Topic") {
		t.Fatal("expected unjoined room hidden when Not Joined is collapsed")
	}
	app.Press("text:Not Joined")
	app.Advance(0)
	app.Find("text:Off-Topic")

	// Right-clicking exposes Join Room, Copy Address, and Copy Room ID.
	app.RightClick("text:Off-Topic")
	app.Advance(0)
	app.Find("label:Join Room")
	app.Find("label:Copy Address")
	app.Find("label:Copy Room ID")
	app.Key("escape")
	app.Advance(0)

	// Clicking opens the immersive Room Details card in unjoined mode with About & Join button.
	app.Press("text:Off-Topic")
	app.Advance(0)
	d := a.detailsData.Get()
	if d == nil || !d.Unjoined {
		t.Fatalf("expected clicking unjoined room to open unjoined details card, got %+v", d)
	}
	if d.JoinTarget != "#offtopic:example.org" {
		t.Fatalf("details.JoinTarget = %q, want #offtopic:example.org", d.JoinTarget)
	}
	if !slices.Equal(d.JoinVia, []string{"example.org"}) {
		t.Fatalf("details.JoinVia = %v, want [example.org]", d.JoinVia)
	}
	app.Find("role:dialog >> text:About")
	app.Find("role:dialog >> text:Random chat")
	if app.Exists("role:dialog >> text:Leave Room") {
		t.Fatal("unjoined details card should not show Leave Room")
	}
	app.Find("role:dialog >> text:Join")
}
