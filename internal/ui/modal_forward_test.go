// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestCanForwardMessage(t *testing.T) {
	ok := state.Message{EventID: "$e", RoomID: "!r:x.org", MsgType: string(event.MsgText), Body: "hi"}
	if !canForwardMessage(&ok) {
		t.Fatal("a sent text message must be forwardable")
	}
	for name, change := range map[string]func(m *state.Message){
		"local echo":    func(m *state.Message) { m.EventID = "~txn" },
		"pending":       func(m *state.Message) { m.IsPending = true },
		"no event ID":   func(m *state.Message) { m.EventID = "" },
		"failed send":   func(m *state.Message) { m.SendError = "network" },
		"redacted":      func(m *state.Message) { m.IsRedacted = true },
		"undecryptable": func(m *state.Message) { m.DecryptionError = "no session" },
		"state event":   func(m *state.Message) { m.IsStatus = true },
	} {
		m := ok
		change(&m)
		if canForwardMessage(&m) {
			t.Errorf("%s: must not be forwardable", name)
		}
	}
	if canForwardMessage(nil) {
		t.Error("nil must not be forwardable")
	}
}

func TestNewForwardRequest(t *testing.T) {
	rid := id.RoomID("!r:x.org")
	text := &state.Message{EventID: "$1", RoomID: rid, Sender: "@a:x.org", SenderName: "Alice", MsgType: "m.text", Body: "hello\nworld"}
	sticker := &state.Message{EventID: "$2", RoomID: rid, IsSticker: true, Body: "cat"}
	image := &state.Message{EventID: "$3", RoomID: rid, MsgType: "m.image", Body: "a.png"}

	req := newForwardRequest([]*state.Message{text})
	if req == nil || req.From != rid || !slices.Equal(req.Events, []id.EventID{"$1"}) || !slices.Equal(req.EvtTypes, []string{"m.room.message"}) {
		t.Fatalf("single request = %+v", req)
	}
	if req.Preview == nil || req.Preview.Sender != "@a:x.org" || req.Preview.Snippet != "hello world" {
		t.Fatalf("preview = %+v", req.Preview)
	}

	req = newForwardRequest([]*state.Message{text, sticker, image})
	if req == nil || !slices.Equal(req.Events, []id.EventID{"$1", "$2", "$3"}) {
		t.Fatalf("several request = %+v", req)
	}
	if !slices.Equal(req.EvtTypes, []string{"m.room.message", "m.sticker"}) {
		t.Fatalf("event types = %v", req.EvtTypes)
	}
	if req.Preview != nil {
		t.Fatal("several messages get no preview")
	}

	other := &state.Message{EventID: "$4", RoomID: "!other:x.org", MsgType: "m.text"}
	if newForwardRequest([]*state.Message{text, other}) != nil {
		t.Fatal("messages from two rooms are one request")
	}
	if newForwardRequest([]*state.Message{text, {EventID: "~x", RoomID: rid}}) != nil {
		t.Fatal("a request may not hold a message that cannot be forwarded")
	}
	if newForwardRequest(nil) != nil {
		t.Fatal("empty request")
	}
}

func TestForwardTargetRooms(t *testing.T) {
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	rooms := []state.Room{
		{ID: "!old:x.org", Name: "Old Chat", SortingTimestamp: t0},
		{ID: "!new:x.org", Name: "Newer", SortingTimestamp: t0.Add(2 * time.Hour)},
		{ID: "!space:x.org", Name: "Space", IsSpace: true, SortingTimestamp: t0.Add(3 * time.Hour)},
		{ID: "!ro:x.org", Name: "Read Only", SortingTimestamp: t0.Add(4 * time.Hour)},
		{ID: "!dm:x.org", Name: "Bob", DMUserID: "@bob:x.org", SortingTimestamp: t0.Add(time.Hour)},
		{ID: "!alias:x.org", Name: "Matrix HQ", CanonicalAlias: "#hq:x.org", SortingTimestamp: t0.Add(time.Hour)},
		{ID: "!chatter:x.org", Name: "Chatter", SortingTimestamp: t0.Add(-time.Hour)},
	}
	sendable := func(rid id.RoomID) bool { return rid != "!ro:x.org" }
	ids := func(rs []state.Room) []id.RoomID {
		var out []id.RoomID
		for _, r := range rs {
			out = append(out, r.ID)
		}
		return out
	}

	got := ids(forwardTargetRooms(rooms, "  ", sendable))
	want := []id.RoomID{"!new:x.org", "!dm:x.org", "!alias:x.org", "!old:x.org", "!chatter:x.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("no query = %v, want %v", got, want)
	}
	for q, want := range map[string][]id.RoomID{
		"bob":  {"!dm:x.org"},
		"@BOB": {"!dm:x.org"},
		"hq":   {"!alias:x.org"},
		"#hq":  {"!alias:x.org"},
		// A name that starts with the query comes before one that contains it.
		"chat": {"!chatter:x.org", "!old:x.org"},
		"old:": {"!old:x.org"},
		"read": nil,
	} {
		if got := ids(forwardTargetRooms(rooms, q, sendable)); !slices.Equal(got, want) {
			t.Errorf("query %q = %v, want %v", q, got, want)
		}
	}
}

func newForwardTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	t0 := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	rid := id.RoomID("!here:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Here", SortingTimestamp: t0}
		s.Rooms["!there:example.org"] = &state.Room{ID: "!there:example.org", Name: "There", CanonicalAlias: "#there:example.org", SortingTimestamp: t0.Add(time.Hour)}
		s.Rooms["!locked:example.org"] = &state.Room{ID: "!locked:example.org", Name: "Locked", SortingTimestamp: t0.Add(2 * time.Hour)}
		s.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", Name: "Some Space", IsSpace: true}
		for _, m := range []*state.Message{
			{EventID: "$text", MsgType: "m.text", Body: "Hello there"},
			{EventID: "$file", MsgType: "m.file", Body: "report.pdf", MediaFilename: "report.pdf", MediaMXC: "mxc://example.org/f"},
			{EventID: "$loc", MsgType: "m.location", Body: "Office", Location: &state.Location{Description: "Office", Latitude: 1, Longitude: 2}},
			{EventID: "$img", MsgType: "m.image", Body: "cat.png", MediaMXC: "mxc://example.org/i", MediaWidth: 100, MediaHeight: 100},
		} {
			m.RoomID, m.Sender, m.SenderName, m.Timestamp = rid, "@alice:example.org", "Alice", t0
			t0 = t0.Add(time.Minute)
			s.UpsertMessageLocked(rid, m)
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.forwardSendableFn = func(_ context.Context, roomID id.RoomID, _ []string) bool {
		return roomID != "!locked:example.org"
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720))
	app.Advance(0)
	return a, app
}

func TestForwardMenuInEveryMessageKind(t *testing.T) {
	_, app := newForwardTestApp(t)
	for _, target := range []string{"text:Hello there", "text:report.pdf", "text:Office", "label:View image"} {
		app.RightClick(target)
		app.Advance(0)
		app.Find("role:menu >> label:Forward")
		app.Key("escape")
		app.Advance(0)
	}
}

func TestForwardDialog(t *testing.T) {
	a, app := newForwardTestApp(t)
	type call struct {
		to, from id.RoomID
		events   []id.EventID
	}
	calls := make(chan call, 2)
	results := make(chan error, 2)
	a.forwardMessagesFn = func(_ context.Context, to, from id.RoomID, events []id.EventID) error {
		calls <- call{to, from, events}
		return <-results
	}

	app.RightClick("text:Hello there")
	app.Advance(0)
	app.Press("role:menu >> label:Forward")
	waitUntil(t, app, "room list", func() bool { return app.Exists("id:forward-room-list >> text:There") })

	requireTexts(t, app, "Forward Message", "Here", "#there:example.org")
	for _, hidden := range []string{"Locked", "Some Space"} {
		if app.Exists("id:forward-room-list >> text:" + hidden) {
			t.Fatalf("%q must not be listed", hidden)
		}
	}
	app.Find("id:forward-sender-pill")
	if !app.Find("label:Forward").Props.Disabled {
		t.Fatal("Forward must be disabled before a room is picked")
	}

	// Choosing a room only selects it.
	app.Press("id:forward-room-list >> label:There")
	app.Advance(0)
	select {
	case c := <-calls:
		t.Fatalf("selecting a room sent %+v", c)
	default:
	}

	// A refusal stays in the dialog, and showing it moves nothing.
	listBounds := app.Find("id:forward-room-list").Bounds()
	app.Press("label:Forward")
	c := <-calls
	if c.to != "!there:example.org" || c.from != "!here:example.org" || !slices.Equal(c.events, []id.EventID{"$text"}) {
		t.Fatalf("forward call = %+v", c)
	}
	results <- matrix.ErrForwardTooLarge
	waitUntil(t, app, "error line", func() bool {
		return app.Exists("text:This message is too large to forward")
	})
	if a.forwardTarget.Get() == nil {
		t.Fatal("the dialog must stay open after an error")
	}
	if b := app.Find("id:forward-room-list").Bounds(); b != listBounds {
		t.Fatalf("room list bounds = %v after the error, want %v", b, listBounds)
	}

	app.Press("label:Forward")
	<-calls
	results <- nil
	waitUntil(t, app, "toast", func() bool { return app.Exists("text:Forwarded to There") })
	if a.forwardTarget.Get() != nil {
		t.Fatal("the dialog must close after forwarding")
	}
	if a.selectedRoom.Get() != "!here:example.org" {
		t.Fatalf("selected room = %q, want to stay in the current room", a.selectedRoom.Get())
	}
}

func TestForwardDialogKeyboardAndSearch(t *testing.T) {
	a, app := newForwardTestApp(t)
	calls := make(chan id.RoomID, 1)
	a.forwardMessagesFn = func(_ context.Context, to, _ id.RoomID, _ []id.EventID) error {
		calls <- to
		return nil
	}
	var first *state.Message
	a.store.WithRLock(func(s *state.Store) { first = s.Timelines["!here:example.org"][0] })
	a.openForward(first)
	waitUntil(t, app, "room list", func() bool { return app.Exists("id:forward-room-list >> text:There") })

	app.Type("id:forward-search", "her")
	app.Advance(0)
	// "Here" starts with the query, "There" only contains it.
	app.Key("down")
	app.Advance(0)
	if !app.Find("id:forward-room-list >> label:Here").Props.Selected {
		t.Fatal("down must select the first match")
	}
	app.Key("enter")
	if to := <-calls; to != "!here:example.org" {
		t.Fatalf("forwarded to %q, want the first match", to)
	}
	waitUntil(t, app, "dialog closed", func() bool { return a.forwardTarget.Get() == nil })

	a.openForward(first)
	waitUntil(t, app, "room list", func() bool { return app.Exists("id:forward-room-list") })
	app.Key("escape")
	app.Advance(0)
	if a.forwardTarget.Get() != nil {
		t.Fatal("escape must close the dialog")
	}
}

func TestForwardSelectedMessages(t *testing.T) {
	a, app := newForwardTestApp(t)
	calls := make(chan []id.EventID, 1)
	a.forwardMessagesFn = func(_ context.Context, _, _ id.RoomID, events []id.EventID) error {
		calls <- events
		return nil
	}
	// Selected out of order, forwarded in the order they were sent.
	a.toggleMessageSelection("$loc")
	a.toggleMessageSelection("$text")
	app.Advance(0)
	app.Find("id:message-selection-bar >> label:Forward")

	app.RightClick("text:Hello there")
	app.Advance(0)
	app.Press("role:menu >> label:Forward")
	waitUntil(t, app, "room list", func() bool { return app.Exists("id:forward-room-list >> text:There") })
	if a.hasSelectedMessages() {
		t.Fatal("opening the dialog must leave selection")
	}
	requireTexts(t, app, "Forward 2 Messages")
	if app.Exists("id:forward-sender-pill") {
		t.Fatal("several messages get no preview")
	}
	app.Press("id:forward-room-list >> label:There")
	app.Advance(0)
	app.Press("label:Forward")
	if got := <-calls; !slices.Equal(got, []id.EventID{"$text", "$loc"}) {
		t.Fatalf("forwarded %v, want the messages in timeline order", got)
	}
	waitUntil(t, app, "toast", func() bool { return app.Exists("text:Forwarded to There") })

	// One message that cannot be forwarded hides both ways in.
	a.store.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked("!here:example.org", &state.Message{
			EventID: "$gone", RoomID: "!here:example.org", Sender: "@alice:example.org",
			Timestamp: time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC), IsRedacted: true,
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)
	a.toggleMessageSelection("$text")
	a.toggleMessageSelection("$gone")
	app.Advance(0)
	app.Find("id:message-selection-bar")
	if app.Exists("id:message-selection-bar >> label:Forward") {
		t.Fatal("Forward must be hidden when a selected message cannot be forwarded")
	}
	app.RightClick("text:Hello there")
	app.Advance(0)
	app.Find("role:menu >> label:Generate Image")
	if app.Exists("role:menu >> label:Forward") {
		t.Fatal("the selection menu must not offer Forward when a selected message cannot be forwarded")
	}
}
