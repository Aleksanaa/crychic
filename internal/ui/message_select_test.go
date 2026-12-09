// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestMultiMessageSelectionToolbarAndCopy(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!sel:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SelectRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       "First message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			MsgType:    "m.text",
			Body:       "Second message",
			Timestamp:  t0.Add(time.Minute),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m3",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			MsgType:    "m.text",
			Body:       "Third message",
			Timestamp:  t0.Add(2 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Composer is visible before selection mode.
	app.Find("id:chat-composer")

	// Simulate left-drag leaving $m1's row boundary (even without text selection) and entering $m2.
	a.handleMessageRowMouseLeave(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)

	if app.Exists("id:chat-composer") && app.Find("id:chat-composer").Frame.Size.Height != 0 {
		t.Fatal("expected chat composer hidden while selection toolbar is shown")
	}
	app.Find("id:message-selection-bar")
	app.Find("text:2 selected")
	app.Find("id:message-selection-bar >> text:Copy")
	if app.Exists("id:message-selection-bar >> label:Delete") {
		t.Fatal("expected Delete button hidden when non-deletable messages are selected")
	}

	// Drag-to-paint in selection mode: starting on unselected $m3 selects $m3 while keeping $m1/$m2.
	a.beginSelectionDrag(rid, "$m3")
	a.handleMessageRowMouseEnter(rid, "$m3", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)
	app.Find("text:3 selected")

	// Right-click on selected message shows Copy Conversation.
	app.RightClick("text:First message")
	app.Advance(0)
	app.Find("role:menu >> label:Copy Conversation")
	app.Press("role:menu >> label:Copy Conversation")
	app.Advance(0)

	conv := app.Clipboard
	if !strings.Contains(conv, "Alice [") || !strings.Contains(conv, "]: First message\nBob [") || !strings.Contains(conv, "]: Third message") {
		t.Fatalf("unexpected conversation clipboard = %q", conv)
	}
	if a.hasSelectedMessages() {
		t.Fatal("expected selection cleared after copying conversation")
	}
	app.Find("id:chat-composer")

	// Selecting only own message ($m3) shows the Delete button in the toolbar.
	app.RightClick("text:Third message")
	app.Advance(0)
	app.Press("label:Select")
	app.Advance(0)
	app.Find("text:1 selected")
	app.Find("id:message-selection-bar >> label:Delete")

	// Close button (X) exits selection mode.
	app.Press("id:message-selection-bar >> label:Close")
	app.Advance(0)
	if a.hasSelectedMessages() {
		t.Fatal("expected Close button to exit selection mode")
	}
	app.Find("id:chat-composer")
}
