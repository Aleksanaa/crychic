// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestComposerLayout(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 30; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID("$ev" + string(rune('a'+i))),
				RoomID:     rid,
				Sender:     "@test:example.org",
				SenderName: "User",
				Body:       "Hello world message",
			})
		}
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 900
	prefs.WindowHeight = 600
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Type("text:Message Test Room", "line1\n")
	hAfterNewline := app.Find("text:line1\n").Frame.Size.Height
	app.Type("text:line1\n", "line2")
	hAfterSecondLine := app.Find("text:line1\nline2").Frame.Size.Height
	if hAfterNewline != hAfterSecondLine {
		t.Fatalf("trailing newline height %v != two-line height %v", hAfterNewline, hAfterSecondLine)
	}
	app.Type("text:line1\nline2", "\nline3")

	a.ulMu.Lock()
	a.ulNextID++
	a.uploads = append(a.uploads, &pendingUpload{
		ID:       a.ulNextID,
		RoomID:   rid,
		Filename: "photo.png",
		Size:     12345,
		Status:   uploadDone,
	})
	a.ulMu.Unlock()
	a.bumpUploadRev(nil)
	app.Advance(0)

	uploadBtn := app.Find("label:Upload")
	sendBtn := app.Find("label:Send message")
	chipText := app.Find("text:photo.png")

	if chipText.Frame.Size.Height <= 0 {
		t.Fatalf("upload chip collapsed: frame=%+v", chipText.Frame)
	}
	if uploadBtn.Frame.Origin.Y != sendBtn.Frame.Origin.Y {
		t.Fatalf("upload (%v) and send (%v) not aligned at bottom", uploadBtn.Frame.Origin.Y, sendBtn.Frame.Origin.Y)
	}
	// Both Upload and Send must sit at the bottom of the 72pt expanded input row
	// (offset 40 inside the row, height 32) and stay within the 600pt window.
	if sendBtn.Frame.Origin.Y < 30 {
		t.Fatalf("send button did not stay anchored at bottom of expanded input row: frame=%+v", sendBtn.Frame)
	}
	if sendBtn.Frame.Origin.Y+sendBtn.Frame.Size.Height > 600 {
		t.Fatalf("send button overflowed window bottom: frame=%+v", sendBtn.Frame)
	}
}

func TestLightboxPrevNextButtons(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	m1 := &state.Message{EventID: "$1", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/1", Body: "first.png", SenderName: "Alice"}
	m2 := &state.Message{EventID: "$2", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/2", Body: "second.png", SenderName: "Bob"}
	m3 := &state.Message{EventID: "$3", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/3", Body: "third.png", SenderName: "Carol"}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		s.Timelines[rid] = []*state.Message{m1, m2, m3}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	a.lightbox.Set(lightboxTargetFromMessage(m2))
	app.Advance(0)

	prevBtn := app.Find("label:Previous image")
	nextBtn := app.Find("label:Next image")
	if prevBtn.Frame.Size.Width != 36 || nextBtn.Frame.Size.Width != 36 {
		t.Fatalf("unexpected nav button sizes: prev=%+v next=%+v", prevBtn.Frame, nextBtn.Frame)
	}
	app.Press("label:Previous image")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$1" {
		t.Fatalf("after prev: got %+v, want $1", cur)
	}
	app.Press("label:Next image")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$2" {
		t.Fatalf("after next: got %+v, want $2", cur)
	}
}

func TestSidebarResizeHandles(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 1200
	prefs.WindowHeight = 700
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 700))
	lh := app.Find("label:Resize room sidebar")
	rh := app.Find("label:Resize right sidebar")
	// Left handle straddles x = 60 + 256 = 316
	if lh.Frame.Origin.X < 310 || lh.Frame.Origin.X > 320 || lh.Frame.Size.Width < 5 {
		t.Fatalf("left resize handle misplaced: %+v", lh.Frame)
	}
	// Right handle sits at left edge of the 318pt right sidebar
	if rh.Frame.Size.Width < 5 || rh.Frame.Size.Height < 600 {
		t.Fatalf("right resize handle invalid size: %+v", rh.Frame)
	}
}

func TestFormatRoomSubtitle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \n\t\r\n ", ""},
		{"single line", "General discussion", "General discussion"},
		{"single line trimmed", "  General discussion  ", "General discussion"},
		{"unix newlines", "Welcome\nRules: be nice\nhttps://example.org", "Welcome | Rules: be nice | https://example.org"},
		{"crlf newlines", "Line 1\r\nLine 2", "Line 1 | Line 2"},
		{"blank lines skipped", "\nLine 1\n\n  \nLine 2\n", "Line 1 | Line 2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatRoomSubtitle(tc.in); got != tc.want {
				t.Fatalf("formatRoomSubtitle(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestReplyClickableJumpsToMessage(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Minute)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 20; i++ {
			msg := &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$ev%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Message %d", i),
			}
			if i == 19 {
				msg.ReplyTo = &state.ReplyRef{
					EventID:    "$ev0",
					Sender:     "@alice:example.org",
					SenderName: "Alice",
					Snippet:    "Message 0",
					Resolved:   true,
				}
			}
			s.Timelines[rid] = append(s.Timelines[rid], msg)
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Press("label:Jump to replied message")
	app.Advance(0)

	if got := a.highlightedEvent.Get(); got != "$ev0" {
		t.Fatalf("highlightedEvent = %q, want $ev0", got)
	}
}

func TestLightboxMessageClickableJumpsToMessage(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	imgMsg := &state.Message{
		EventID:    "$img1",
		RoomID:     rid,
		MsgType:    "m.image",
		MediaMXC:   "mxc://ex/1",
		Body:       "Sunset photo",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		s.Timelines[rid] = []*state.Message{imgMsg}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Jump to message")
	app.Advance(0)

	if a.lightbox.Get() != nil {
		t.Fatalf("expected lightbox to close after clicking message")
	}
	if got := a.highlightedEvent.Get(); got != "$img1" {
		t.Fatalf("highlightedEvent = %q, want $img1", got)
	}
}
