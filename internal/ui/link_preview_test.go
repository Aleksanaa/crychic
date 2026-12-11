// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestLinkPreviewCardRendersAndReservesHeight(t *testing.T) {
	rid := id.RoomID("!links:example.org")
	preview := &state.LinkPreview{URL: "https://example.org/post", Title: "A post", Description: "About things"}
	msg := &state.Message{
		EventID:     "$link",
		RoomID:      rid,
		Sender:      "@alice:example.org",
		SenderName:  "Alice",
		Body:        "see https://example.org/post",
		Timestamp:   time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC),
		LinkPreview: preview,
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Links"}
		s.UpsertMessageLocked(rid, msg)
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	cards := app.Query("id:link-preview")
	if len(cards) != 1 {
		t.Fatalf("link preview cards = %d, want 1", len(cards))
	}
	for _, want := range []string{"text:A post", "text:About things", "text:example.org"} {
		if len(app.Query(want)) == 0 {
			t.Fatalf("missing %s", want)
		}
	}

	plain := *msg
	plain.LinkPreview = nil
	with := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: msg}, 600)
	without := estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: &plain}, 600)
	if with != without+linkPreviewRowHeight {
		t.Fatalf("estimate with preview = %v, want %v", with, without+linkPreviewRowHeight)
	}
	redacted := *msg
	redacted.IsRedacted = true
	if linkPreviewOf(&redacted) != nil {
		t.Fatal("redacted message keeps its preview")
	}
}
