// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func newUserPillTimelineApp(t *testing.T, msgs ...*state.Message) (*App, *nsgotest.App) {
	t.Helper()
	rid := id.RoomID("!pills:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Pills"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A"},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B"},
		}
		for _, m := range msgs {
			m.RoomID = rid
		}
		s.Timelines[rid] = msgs
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	app.Advance(0)
	return a, app
}

func TestTimelineNamesUsersWithPills(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	a, app := newUserPillTimelineApp(t,
		&state.Message{
			EventID: "$del", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0,
			IsRedacted: true, RedactedBySender: "@bob:example.org", RedactedByName: "Bob",
		},
		&state.Message{
			EventID: "$loc", Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Hour),
			MsgType: "m.location", Location: &state.Location{Latitude: 1, Longitude: 2, Self: true},
		},
	)

	texts := app.Texts()
	for _, want := range []string{"\uFFFC deleted \uFFFC's message", "\uFFFC's location"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("%q missing from %q", want, texts)
		}
	}
	app.Press("id:location-sender-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("location pill opened details for %q", got)
	}
}

func TestLightboxSenderPillOpensDetailsAboveViewer(t *testing.T) {
	img := &state.Message{EventID: "$img", Sender: "@bob:example.org", SenderName: "Bob", MsgType: "m.image", MediaMXC: "mxc://ex/1", Body: "a.png"}
	a, app := newUserPillTimelineApp(t, img)
	a.lightbox.Set(lightboxTargetFromMessage(img))
	app.Advance(0)

	app.Press("id:lightbox-sender-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@bob:example.org" {
		t.Fatalf("lightbox pill opened details for %q", got)
	}
	// Details open above the viewer; closing them returns to the viewer.
	app.Key("escape")
	app.Advance(0)
	if a.userDetailsID.Get() != "" || a.lightbox.Get() == nil {
		t.Fatalf("escape: details=%q viewer open=%v, want details closed and viewer open", a.userDetailsID.Get(), a.lightbox.Get() != nil)
	}
}
