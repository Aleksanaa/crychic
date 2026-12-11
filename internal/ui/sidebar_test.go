// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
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
	a.selectRoom("!lobby:example.org")
	app.Advance(0)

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

	// Unfolding reveals unjoined rows and is saved; folding hides them again.
	app.Press("text:Not Joined")
	app.Advance(0)
	app.Find("text:Off-Topic")
	if !a.prefsStore.Get().NotJoinedExpanded {
		t.Fatal("expected the unfolded Not Joined section saved")
	}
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

func TestSelectSpaceKeepsOpenRoom(t *testing.T) {
	const (
		space = id.RoomID("!space:example.org")
		lobby = id.RoomID("!lobby:example.org")
		other = id.RoomID("!other:example.org")
	)
	a, _, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
		s.SpaceEdges[space] = []id.RoomID{lobby}
	})
	a.selectRoom(other)
	app.Advance(0)

	a.selectSpace(space)
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != other {
		t.Fatalf("selectedRoom = %q after switching space, want %q", got, other)
	}
}

func TestStartupOpensNoRoom(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	a.NotifyStateChanged()
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != "" {
		t.Fatalf("selectedRoom = %q at startup, want none", got)
	}
}

func TestHomeListOptions(t *testing.T) {
	const space = id.RoomID("!space:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[space] = &state.Room{ID: space, Name: "Space", IsSpace: true}
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.Rooms["!loner:example.org"] = &state.Room{ID: "!loner:example.org", Name: "Loner"}
		s.SpaceEdges[space] = []id.RoomID{"!lobby:example.org"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)

	// Home is one list without a Rooms header and includes space rooms.
	if app.Exists("text:Rooms") {
		t.Fatal("Home should not show a Rooms header")
	}
	app.Find("text:Lobby")

	app.Press("id:sidebar-view")
	app.Advance(0)
	app.Press("text:Sort by name")
	app.Advance(0)
	if got := a.prefsStore.Get().RoomSort; got != config.RoomSortName {
		t.Fatalf("RoomSort = %q, want %q", got, config.RoomSortName)
	}

	app.Press("id:sidebar-view")
	app.Advance(0)
	app.Press("text:Show rooms from spaces")
	app.Advance(0)
	if !a.prefsStore.Get().HomeHideSpaceRooms {
		t.Fatal("expected HomeHideSpaceRooms set")
	}
	// The matrix service applies the preference to the store.
	st.SetHomeHidesSpaceRooms(true)
	a.NotifyStateChanged()
	app.Advance(0)
	if app.Exists("text:Lobby") {
		t.Fatal("space room should leave Home")
	}
	app.Find("text:Loner")

	// Other spaces keep the Rooms header and have no space rooms option.
	a.selectSpace(space)
	app.Advance(0)
	app.Find("text:Rooms")
	app.Press("id:sidebar-view")
	app.Advance(0)
	if app.Exists("text:Show rooms from spaces") {
		t.Fatal("space rooms option should only show in Home")
	}
	app.Press("text:Unread rooms only")
	app.Advance(0)
	if !a.roomFilter.Get().UnreadOnly {
		t.Fatal("expected the unread filter on")
	}
}

func TestHomeTimelineDividerAfterFavourites(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)
	if app.Exists("id:home-timeline-divider") {
		t.Fatal("divider needs a section above the timeline")
	}

	st.WithLock(func(s *state.Store) {
		s.Rooms["!fav:example.org"] = &state.Room{ID: "!fav:example.org", Name: "Fav", IsFavourite: true}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Find("id:home-timeline-divider")
	// Favourites are pinned rows without a header to collapse.
	if app.Exists("text:Favourites") {
		t.Fatal("favourites should have no section header")
	}
	app.Find("text:Fav")
}

func TestLeaveOpenRoom(t *testing.T) {
	const lobby = id.RoomID("!lobby:example.org")
	newApp := func(w core.Points) (*App, *nsgotest.App) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.LoggedIn = true
			s.Account.Verified = true
			s.Account.UserID = "@me:example.org"
			s.Rooms[lobby] = &state.Room{ID: lobby, Name: "Lobby"}
			s.RebuildSpacesLocked()
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(w, 720))
		app.Advance(0)
		return a, app
	}

	t.Run("blank sidebar space", func(t *testing.T) {
		a, app := newApp(1200)
		app.Press("text:Lobby")
		app.Advance(0)
		if a.selectedRoom.Get() != lobby {
			t.Fatalf("pressing the row should open it, got %q", a.selectedRoom.Get())
		}
		list := app.Find("id:room-sidebar-list")
		app.PressAt("id:room-sidebar-list", core.Point{X: list.Frame.Size.Width / 2, Y: list.Frame.Size.Height - 20})
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != "" {
			t.Fatalf("selectedRoom = %q after pressing blank space, want none", got)
		}
	})

	t.Run("escape", func(t *testing.T) {
		a, app := newApp(1200)
		a.selectRoom(lobby)
		app.Advance(0)
		app.Focus("text:Message Lobby")
		a.composer.text.Set("draft")
		a.composer.replyTo.Set(&state.ReplyRef{EventID: "$m"})
		app.Advance(0)

		// Escape cancels the reply first, then leaves the room.
		app.Key("escape")
		app.Advance(0)
		if a.composer.replyTo.Get() != nil || a.selectedRoom.Get() != lobby {
			t.Fatalf("first escape: reply=%v room=%q, want reply cancelled in the room", a.composer.replyTo.Get(), a.selectedRoom.Get())
		}
		app.Key("escape")
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != "" {
			t.Fatalf("selectedRoom = %q after escape, want none", got)
		}
		a.selectRoom(lobby)
		app.Advance(0)
		if got := a.composer.text.Get(); got != "draft" {
			t.Fatalf("draft = %q after reopening, want kept", got)
		}
	})

	t.Run("mobile back", func(t *testing.T) {
		a, app := newApp(480)
		a.selectRoom(lobby)
		app.Advance(0)
		app.Press("label:Back to rooms")
		app.Advance(0)
		if got := a.selectedRoom.Get(); got != "" {
			t.Fatalf("selectedRoom = %q after back, want none", got)
		}
	})
}

func TestViewChipsShowAndClearFilters(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms["!lobby:example.org"] = &state.Room{ID: "!lobby:example.org", Name: "Lobby"}
		s.RebuildSpacesLocked()
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 720))
	app.Advance(0)
	pick := func(label string) {
		t.Helper()
		app.Press("id:sidebar-view")
		app.Advance(0)
		app.Press("text:" + label)
		app.Advance(0)
	}
	if app.Exists("id:sidebar-chip-sort") {
		t.Fatal("the default order should show no chip")
	}

	pick("Sort by name")
	pick("Unread rooms only")
	pick("Direct chats only")
	for _, id := range []string{"sort", "unread", "direct"} {
		app.Find("id:sidebar-chip-" + id)
	}
	if got := a.prefsStore.Get().RoomFilter; !got.UnreadOnly || got.Kind != config.RoomKindDirect {
		t.Fatalf("saved RoomFilter = %+v", got)
	}

	app.Press("id:sidebar-chip-direct")
	app.Advance(0)
	if a.roomFilter.Get().Kind != config.RoomKindAll || app.Exists("id:sidebar-chip-direct") {
		t.Fatal("pressing a chip should clear its filter")
	}
	app.Press("id:sidebar-chip-sort")
	app.Advance(0)
	if a.roomSort.Get() != config.RoomSortActivity {
		t.Fatal("pressing the sort chip should restore activity order")
	}

	// Home-only filters leave the chips outside Home.
	pick("Group rooms only")
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if app.Exists("id:sidebar-chip-group") {
		t.Fatal("the room kind chip should only show in Home")
	}
	app.Find("id:sidebar-chip-unread")
}
