// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newInviteTestApp(t *testing.T, w, h int, seed func(s *state.Store)) (*App, *state.Store, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		if seed != nil {
			seed(s)
		}
		s.RebuildSpacesLocked()
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = w
	prefs.WindowHeight = h
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
	st.WithRLock(func(s *state.Store) {
		for rid, r := range s.Rooms {
			if !r.IsSpace {
				a.SetInitialRoom(rid)
				break
			}
		}
	})
	app := nsgotest.Start(t, a.Root, nsgotest.Size(core.Points(w), core.Points(h)))
	return a, st, app
}

func waitUntil(t *testing.T, app *nsgotest.App, desc string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		app.Advance(0)
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", desc)
}

func TestInviteSidebarSectionsAndCollapse(t *testing.T) {
	now := time.Now()
	a, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Rooms["!sp:example.org"] = &state.Room{ID: "!sp:example.org", Name: "Work Space", IsSpace: true}
		s.Invites["!old:example.org"] = state.Invite{
			RoomID:      "!old:example.org",
			Name:        "Older Club",
			Abbr:        "O",
			Inviter:     "@alice:example.org",
			InviterName: "Alice",
			ReceivedAt:  now.Add(-time.Hour),
		}
		s.Invites["!new:example.org"] = state.Invite{
			RoomID:      "!new:example.org",
			Name:        "Book Club",
			Abbr:        "B",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
		s.Invites["!dm:example.org"] = state.Invite{
			RoomID:      "!dm:example.org",
			Name:        "Carol",
			Abbr:        "C",
			IsDirect:    true,
			Inviter:     "@carol:example.org",
			InviterName: "Carol",
			ReceivedAt:  now,
		}
		s.Invites["!spinv:example.org"] = state.Invite{
			RoomID:      "!spinv:example.org",
			Name:        "Secret Space",
			Abbr:        "S",
			IsSpace:     true,
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})

	// Home shows group invites newest-first, hides DM and space invites.
	if len(app.Query("text:Invites")) != 1 {
		t.Fatalf("expected Invites section header in Home")
	}
	newRow := app.Find("label:Invite to Book Club")
	oldRow := app.Find("label:Invite to Older Club")
	if newRow.Frame.Origin.Y >= oldRow.Frame.Origin.Y {
		t.Fatalf("expected newest invite first: new.Y=%v old.Y=%v", newRow.Frame.Origin.Y, oldRow.Frame.Origin.Y)
	}
	if len(app.Query("label:Invite to Carol")) != 0 {
		t.Fatalf("DM invite should not appear in Home")
	}
	if len(app.Query("label:Invite to Secret Space")) != 0 {
		t.Fatalf("space invite should not appear in room list")
	}

	// Collapsing and expanding toggles the invite rows.
	app.Press("text:Invites")
	app.Advance(0)
	if len(app.Query("label:Invite to Book Club")) != 0 {
		t.Fatalf("expected invite rows hidden when collapsed")
	}
	app.Press("text:Invites")
	app.Advance(0)
	if len(app.Query("label:Invite to Book Club")) != 1 {
		t.Fatalf("expected invite rows visible when expanded")
	}

	// Switching to DMs shows only the DM invite.
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if len(app.Query("label:Invite to Carol")) != 1 {
		t.Fatalf("expected DM invite in Direct Messages")
	}
	if len(app.Query("text:Invited you to chat")) != 1 {
		t.Fatalf("expected DM invite subtitle")
	}
	if len(app.Query("label:Invite to Book Club")) != 0 {
		t.Fatalf("group invite should not appear in Direct Messages")
	}

	// Switching to a Matrix space shows no invites section.
	a.selectSpace("!sp:example.org")
	app.Advance(0)
	if len(app.Query("text:Invites")) != 0 {
		t.Fatalf("Matrix space should not show Invites section")
	}
}

func TestInvitePreviewAndAcceptFlow(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!book:example.org")
	a, st, app := newInviteTestApp(t, 1200, 720, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Invites[invID] = state.Invite{
			RoomID:         invID,
			Name:           "Book Club",
			Abbr:           "B",
			CanonicalAlias: "#books:example.org",
			Topic:          "Weekly reading notes",
			IsEncrypted:    true,
			Inviter:        "@bob:example.org",
			InviterName:    "Bob",
			Reason:         "Come discuss chapter 3",
			ReceivedAt:     now,
		}
	})

	// Open the invite preview from the sidebar.
	app.Press("label:Invite to Book Club")
	app.Advance(0)

	if got := a.selectedInvite.Get(); got != invID {
		t.Fatalf("selectedInvite = %q, want %q", got, invID)
	}
	app.Find("text:#books:example.org")
	app.Find("text:Weekly reading notes")
	app.Find("text:@bob:example.org")
	app.Find("text:“Come discuss chapter 3”")
	app.Find("text:Accept")
	app.Find("text:Decline >> nth=0")
	app.Find("text:Decline and Ignore")

	// First accept fails: inline error is displayed and button returns to Accept.
	a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
		if rid != invID {
			t.Errorf("accept rid = %q, want %q", rid, invID)
		}
		return errors.New("M_LIMIT_EXCEEDED: slow down")
	}
	app.Press("text:Accept")
	waitUntil(t, app, "accept error", func() bool {
		return len(app.Query("text:M_LIMIT_EXCEEDED: slow down")) == 1
	})
	app.Find("text:Accept")

	// Second accept stays in Joining... until sync delivers the joined room.
	unblock := make(chan struct{})
	a.acceptInviteFn = func(_ context.Context, rid id.RoomID) error {
		<-unblock
		return nil
	}
	app.Press("text:Accept")
	app.Advance(0)
	app.Find("text:Joining...")
	close(unblock)
	// Even after JoinRoom returns, stays on invite page until sync replaces the invite.
	waitUntil(t, app, "joining still shown", func() bool {
		return len(app.Query("text:Joining...")) == 1
	})

	// Simulate sync: invite removed, joined room added.
	st.WithLock(func(s *state.Store) {
		delete(s.Invites, invID)
		s.Rooms[invID] = &state.Room{ID: invID, Name: "Book Club", SortingTimestamp: now}
		s.RebuildSpacesLocked()
	})
	a.NotifyStateChanged()
	waitUntil(t, app, "transition to joined room", func() bool {
		return a.selectedInvite.Get() == "" && a.selectedRoom.Get() == invID
	})
	app.Find("text:Message Book Club")
}

func TestInviteDeclineAndIgnoreConfirmationFlow(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!spam:example.org")
	a, st, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Rooms["!joined:example.org"] = &state.Room{ID: "!joined:example.org", Name: "General", SortingTimestamp: now}
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Promo Room",
			Abbr:        "P",
			Inviter:     "@spammer:example.org",
			InviterName: "Spammer",
			ReceivedAt:  now,
		}
	})

	app.Press("label:Invite to Promo Room")
	app.Advance(0)

	// Decline failure shows inline error without leaving the invite page.
	a.rejectInviteFn = func(_ context.Context, _ id.RoomID) error {
		return errors.New("network error")
	}
	app.Press("text:Decline >> nth=0")
	waitUntil(t, app, "decline error", func() bool {
		return len(app.Query("text:network error")) == 1
	})

	// Clicking Decline and Ignore opens the confirmation dialog first.
	blockCalls := 0
	a.rejectInviteAndBlockFn = func(_ context.Context, rid id.RoomID) error {
		blockCalls++
		if blockCalls == 1 {
			return errors.New("ignore failed")
		}
		st.WithLock(func(s *state.Store) {
			delete(s.Invites, rid)
			s.RebuildSpacesLocked()
		})
		a.NotifyStateChanged()
		return nil
	}

	app.Press("text:Decline and Ignore")
	app.Advance(0)
	app.Find("text:Decline and Ignore?")
	app.Find("text:You will no longer see messages or invites from \uFFFC (@spammer:example.org).")
	app.Find("id:block-inviter-pill")

	// Cancel closes the confirmation dialog without blocking.
	app.Press("text:Cancel")
	app.Advance(0)
	if len(app.Query("text:Decline and Ignore?")) != 0 {
		t.Fatalf("expected confirmation dialog closed after Cancel")
	}
	if blockCalls != 0 {
		t.Fatalf("block called %d times after Cancel, want 0", blockCalls)
	}

	// Reopen and confirm: first call fails and displays error in dialog.
	app.Press("text:Decline and Ignore")
	app.Advance(0)
	app.Press("text:Decline and Ignore >> nth=1")
	waitUntil(t, app, "block error in dialog", func() bool {
		return len(app.Query("text:ignore failed")) == 1
	})
	if a.selectedInvite.Get() != invID {
		t.Fatalf("invite should stay open on block failure")
	}

	// Retry confirm: succeeds, closes dialog and invite preview, returns to General.
	app.Press("text:Decline and Ignore >> nth=1")
	waitUntil(t, app, "invite closed after block", func() bool {
		return a.blockInviteRoom.Get() == "" && a.selectedInvite.Get() == ""
	})
	if got := a.selectedRoom.Get(); got != "!joined:example.org" {
		t.Fatalf("selectedRoom = %q, want !joined:example.org", got)
	}
	if blockCalls != 2 {
		t.Fatalf("blockCalls = %d, want 2", blockCalls)
	}
}

func TestInviteWithoutInviterHidesBlockButton(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!anon:example.org")
	_, _, app := newInviteTestApp(t, 1100, 700, func(s *state.Store) {
		s.Invites[invID] = state.Invite{
			RoomID:     invID,
			Name:       "Mystery Room",
			Abbr:       "M",
			ReceivedAt: now,
		}
	})

	app.Press("label:Invite to Mystery Room")
	app.Advance(0)
	app.Find("text:Accept")
	app.Find("text:Decline")
	if len(app.Query("text:Decline and Ignore")) != 0 {
		t.Fatalf("Decline and Ignore should be hidden when inviter is unknown")
	}
}

func TestInviteCompactNavigation(t *testing.T) {
	now := time.Now()
	const invID = id.RoomID("!mobile:example.org")
	a, _, app := newInviteTestApp(t, 480, 700, func(s *state.Store) {
		s.Invites[invID] = state.Invite{
			RoomID:      invID,
			Name:        "Mobile Invite",
			Abbr:        "M",
			Inviter:     "@bob:example.org",
			InviterName: "Bob",
			ReceivedAt:  now,
		}
	})

	app.Press("label:Invite to Mobile Invite")
	app.Advance(0)
	if got := a.mobilePane.Get(); got != "chat" {
		t.Fatalf("mobilePane = %q, want chat", got)
	}
	app.Press("label:Back to rooms")
	app.Advance(0)
	if got := a.mobilePane.Get(); got != "rooms" {
		t.Fatalf("mobilePane = %q, want rooms", got)
	}
}
