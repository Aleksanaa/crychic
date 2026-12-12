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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Composer is visible before selection mode.
	app.Find("id:chat-composer")

	// A synthetic mouse-leave alone (e.g. clicking an image that opens a modal)
	// must not activate multi-message selection unless the drag crosses into another row.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected mouse-leave alone not to activate selection")
	}
	a.handleMessageRowMouseEnter(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonNone})

	// Simulate left-drag starting on $m1, leaving $m1's row boundary, and entering $m2.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)

	if app.Exists("id:chat-composer") && app.Find("id:chat-composer").Frame.Size.Height != 0 {
		t.Fatal("expected chat composer hidden while selection toolbar is shown")
	}
	app.Find("id:message-selection-bar")
	app.Find("text:2 selected")
	app.Find("id:message-selection-bar >> text:Generate")
	app.Find("id:message-selection-bar >> text:Copy")
	if app.Exists("id:message-selection-bar >> label:Delete") {
		t.Fatal("expected Delete button hidden when non-deletable messages are selected")
	}

	// Drag-to-paint in selection mode: starting on unselected $m3 selects $m3 while keeping $m1/$m2.
	a.beginSelectionDrag(rid, "$m3")
	a.handleMessageRowMouseEnter(nil, rid, "$m3", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.endSelectionDrag()
	app.Advance(0)
	app.Find("text:3 selected")

	// Right-click on selected message shows Copy Conversation, Generate Image, and Cancel.
	app.RightClick("text:First message")
	app.Advance(0)
	app.Find("role:menu >> label:Copy Conversation")
	app.Find("role:menu >> label:Generate Image")
	app.Find("role:menu >> label:Cancel Selection")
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

func TestMessageDragSelectionRequiresClickDownOnMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)
	rid := id.RoomID("!seldrag:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DragSelectRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			MsgType: "m.text", Body: "First message", Timestamp: t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m2", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob",
			MsgType: "m.text", Body: "Second message", Timestamp: t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Crossing rows with left button held WITHOUT a click-down on a message
	// (e.g. drag starting from a scrollbar, context menu, sidebar, or empty space)
	// must never trigger message selection.
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected drag without message click-down not to trigger message selection")
	}

	// Non-left click-down on a message must not arm drag selection.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonRight})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if a.hasSelectedMessages() {
		t.Fatal("expected right click-down not to trigger message selection")
	}

	// Left click-down on $m1, leaving $m1, entering $m2 selects both; dragging
	// back to $m1 before releasing keeps $m1 selected.
	a.handleMessageRowMouseDown(rid, "$m1", core.MouseButtonEvent{Button: core.MouseButtonLeft})
	a.handleMessageRowMouseLeave(rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseEnter(nil, rid, "$m2", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 2 {
		t.Fatalf("expected 2 selected messages during drag, got %d", a.selectedMessageCount())
	}
	a.handleMessageRowMouseEnter(nil, rid, "$m1", core.MouseEvent{PressedButton: core.MouseButtonLeft})
	a.handleMessageRowMouseUp(core.MouseButtonEvent{Button: core.MouseButtonLeft})
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 1 || !a.isMessageSelected("$m1") {
		t.Fatalf("expected only $m1 selected after dragging back, got count=%d", a.selectedMessageCount())
	}

	// Context menu Select and Cancel Selection still work cleanly.
	a.clearMessageSelection()
	app.RightClick("text:First message")
	app.Advance(0)
	app.Press("label:Select")
	app.Advance(0)
	if !a.hasSelectedMessages() || a.selectedMessageCount() != 1 {
		t.Fatalf("expected 1 selected message after Select menu item, got %d", a.selectedMessageCount())
	}
	app.RightClick("text:First message")
	app.Advance(0)
	app.Press("role:menu >> label:Cancel Selection")
	app.Advance(0)
	if a.hasSelectedMessages() {
		t.Fatal("expected selection cleared")
	}
}

func TestBuildExportMessageGroups(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 14, 30, 0, 0, time.Local)
	rid := id.RoomID("!exp:example.org")
	tl := []*state.Message{
		{EventID: "$1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "one", Timestamp: t0},
		{EventID: "$2", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "two", Timestamp: t0.Add(20 * time.Second)},
		{EventID: "$3", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "three", Timestamp: t0.Add(40 * time.Second)},
		{EventID: "$4", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "next day", Timestamp: t0.Add(24 * time.Hour)},
	}

	// Selecting only the 2nd message in a burst must restore its avatar & header (Compact: false).
	groups := buildExportMessageGroups(tl, map[id.EventID]bool{"$2": true})
	if len(groups) != 1 || !groups[0].HasAvatar || len(groups[0].Rows) != 1 || groups[0].Rows[0].Compact {
		t.Fatalf("expected 2nd-in-burst to render with avatar and non-compact header, got %+v", groups)
	}

	// Selecting $1 and $3 (skipping $2) must break grouping even though both are Alice within 2 min.
	groups = buildExportMessageGroups(tl, map[id.EventID]bool{"$1": true, "$3": true})
	if len(groups) != 2 || groups[0].Rows[0].Compact || groups[1].Rows[0].Compact || !groups[1].HasAvatar {
		t.Fatalf("expected gap between $1 and $3 to split into 2 groups with avatars, got %+v", groups)
	}

	// Selecting consecutive $1, $2 plus next-day $4: $1+$2 group together, $4 starts a new day with DateLabel.
	groups = buildExportMessageGroups(tl, map[id.EventID]bool{"$1": true, "$2": true, "$4": true})
	if len(groups) != 2 {
		t.Fatalf("expected 2 groups, got %d", len(groups))
	}
	if len(groups[0].Rows) != 2 || groups[0].Rows[0].Compact || !groups[0].Rows[1].Compact {
		t.Fatalf("expected $1 and $2 compacted into one group, got %+v", groups[0].Rows)
	}
	if groups[1].DateLabel == "" || !groups[1].HasAvatar || groups[1].Rows[0].Compact {
		t.Fatalf("expected next-day $4 to have DateLabel and avatar, got %+v", groups[1])
	}

	// A reply from the same sender within 2 minutes must NOT compact under the previous message.
	tlReply := []*state.Message{
		{EventID: "$r1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "first", Timestamp: t0},
		{EventID: "$r2", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Body: "reply", Timestamp: t0.Add(30 * time.Second), ReplyTo: &state.ReplyRef{EventID: "$r1"}},
	}
	groups = buildExportMessageGroups(tlReply, map[id.EventID]bool{"$r1": true, "$r2": true})
	if len(groups) != 2 || !groups[1].HasAvatar || groups[1].Rows[0].Compact {
		t.Fatalf("expected reply message to start a new group with avatar, got %+v", groups)
	}
}
