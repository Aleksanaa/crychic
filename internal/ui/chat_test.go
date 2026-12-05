// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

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
