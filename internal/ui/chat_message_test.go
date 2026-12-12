// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestMessageContextMenuReactionGridAndPicker(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reactmenu:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReactMenu"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rm1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "React to me",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:React to me")
	app.Advance(0)

	// 7 quick reactions + "More reactions" button must appear at top of menu.
	for _, em := range []string{"👍", "👎", "😄", "🎉", "😕", "❤️", "🚀"} {
		if items := app.Query("label:React " + em); len(items) != 1 {
			t.Fatalf("expected quick reaction %s in context menu, got %d", em, len(items))
		}
	}
	if more := app.Query("label:More reactions"); len(more) != 1 {
		t.Fatalf("expected More reactions button in context menu, got %d", len(more))
	}
	if old := app.Query("text:React 👍"); len(old) != 0 {
		t.Fatalf("expected old text 'React 👍' menu item to be removed")
	}

	// Clicking More reactions swaps the context menu in place to the full Unicode EmojiPicker.
	app.Press("label:More reactions")
	app.Advance(0)
	if replies := app.Query("text:Reply"); len(replies) != 0 {
		t.Fatalf("expected context menu items to swap in place to emoji picker, still found %d Reply", len(replies))
	}
	if picker := app.Query("role:searchbox"); len(picker) == 0 {
		// Fall back to checking emoji picker's search input or category tabs.
		if cats := app.Query("label:Smileys & Emotion"); len(cats) == 0 {
			t.Fatalf("expected in-place EmojiPicker to mount inside context menu popover")
		}
	}
}

func TestCustomReactionsFreeformAndCustomPacks(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!customreact:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "CustomReact"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$cr1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Custom react target",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:   "room:test",
				Name: "Cat Pack",
				Emojis: []state.CustomEmoji{
					{Shortcode: "blobcat", Body: "Blob Cat", URL: "mxc://example.org/blobcat"},
					{Shortcode: "partycat", Body: "Party Cat", URL: "mxc://example.org/partycat"},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:Custom react target")
	app.Advance(0)
	app.Press("label:More reactions")
	app.Advance(0)

	// Inline custom packs tab should be present alongside Emoji tab.
	if tabs := app.Query("id:emoji-picker-tab-inline"); len(tabs) != 1 {
		t.Fatalf("expected Inline tab when custom packs exist, got %d", len(tabs))
	}

	// Typing a freeform query in the emoji search box surfaces "React with \"LGTM\"".
	app.Type("label:Search emoji", "LGTM")
	app.Advance(0)
	if btn := app.Query("id:freeform-react-button"); len(btn) != 1 {
		t.Fatalf("expected freeform-react-button when searching, got %d", len(btn))
	}
	if lbl := app.Query(`text:React with "LGTM"`); len(lbl) != 1 {
		t.Fatalf("expected 'React with \"LGTM\"' label, got %d", len(lbl))
	}

	// Switching to Inline tab shows the pack name and custom emoji tiles.
	app.Press("id:emoji-picker-tab-inline")
	app.Advance(0)
	if packTitle := app.Query("text:Cat Pack"); len(packTitle) != 1 {
		t.Fatalf("expected custom pack header 'Cat Pack', got %d", len(packTitle))
	}
	if tile := app.Query("label::blobcat:"); len(tile) != 1 {
		t.Fatalf("expected custom emoji tile ':blobcat:', got %d", len(tile))
	}
}

func TestComposerEmojiButtonInsertsEmoji(t *testing.T) {
	rid := id.RoomID("!composeremoji:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EmojiRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	uploadBtn := app.Find("label:Upload")
	emojiBtn := app.Find("id:composer-emoji-hover")
	if emojiBtn.Frame.Origin.X <= uploadBtn.Frame.Origin.X {
		t.Fatalf("expected emoji button (%v) to sit to the right of upload button (%v)", emojiBtn.Frame.Origin.X, uploadBtn.Frame.Origin.X)
	}
	if emojiBtn.Frame.Origin.Y != uploadBtn.Frame.Origin.Y {
		t.Fatalf("expected emoji button Y (%v) aligned with upload button Y (%v)", emojiBtn.Frame.Origin.Y, uploadBtn.Frame.Origin.Y)
	}

	// Clicking the button opens the emoji picker popover and selecting an emoji inserts it into the composer.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if search := app.Query("label:Search emoji"); len(search) == 0 {
		t.Fatalf("expected composer emoji picker popover to open")
	}
	app.Press("text:😀")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "😀" {
		t.Fatalf("expected composer text %q after selecting emoji, got %q", "😀", got)
	}
}

func TestComposerEmojiCardHoverVsPress(t *testing.T) {
	rid := id.RoomID("!composerhover:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "HoverRoom"}
	})
	// A remembered Sticker tab has a search field of its own.
	prefs := config.NewPrefsStore("", config.DefaultPreferences())
	prefs.Save(func(p *config.Preferences) { p.LastPickerTab = "sticker" })

	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Idiom(core.IdiomDesktop))
	app.Advance(0)
	pickerOpen := func() bool { return len(app.Query("id:emoji-picker-tab-sticker")) > 0 }

	// Opened by hovering: leaving the button closes it.
	app.Hover("id:composer-emoji-button")
	app.Advance(time.Second)
	if !pickerOpen() {
		t.Fatalf("expected hovering the emoji button to open the picker")
	}
	app.HoverOut()
	app.Advance(time.Second)
	if pickerOpen() {
		t.Fatalf("expected the hover-opened picker to close once the pointer left")
	}

	// Opened by a press: leaving keeps it open.
	app.Hover("id:composer-emoji-button")
	app.Press("id:composer-emoji-button")
	app.HoverOut()
	app.Advance(time.Second)
	if !pickerOpen() {
		t.Fatalf("expected the press-opened picker to stay open after the pointer left")
	}
}

func TestComposerEmojiButtonDocksOnWideWindow(t *testing.T) {
	rid := id.RoomID("!composerdock:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DockRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1400, 800))
	app.Advance(0)

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if got := a.rightPane.Get(); got != emojiRightPane {
		t.Fatalf("expected picker docked in right pane, got %q", got)
	}
	app.Press("text:😀")
	app.Advance(0)
	app.Press("text:😀 >> nth=1")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "😀😀" {
		t.Fatalf("expected docked picker to stay open across picks, got %q", got)
	}

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if got := a.rightPane.Get(); got != "" {
		t.Fatalf("expected second press to undock the picker, got %q", got)
	}

	// The picker reopens on the tab chosen last.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if got := a.prefsStore.Get().LastPickerTab; got != "sticker" {
		t.Fatalf("expected the sticker tab remembered, got %q", got)
	}
	if len(app.Query("label:Search emoji")) != 0 {
		t.Fatalf("expected the picker to reopen on the sticker tab, not emoji")
	}
}

func TestComposerCustomEmojiAndInlineEmoticonRender(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!inlineemote:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EmoteRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$ie1",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			Body:          "hello :blobcat:",
			FormattedBody: `hello <img data-mx-emoticon height="32" src="mxc://example.org/blobcat" alt=":blobcat:" title="Blob Cat"/>`,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:   "room:test",
				Name: "Cat Pack",
				Emojis: []state.CustomEmoji{
					{Shortcode: "partycat", Body: "Party Cat", URL: "mxc://example.org/partycat"},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Incoming inline custom emoji renders as an attachment (labelled ":blobcat:") rather than raw URI.
	if emotes := app.Query("label::blobcat:"); len(emotes) != 1 {
		t.Fatalf("expected rendered inline custom emoji ':blobcat:', got %d", len(emotes))
	}
	if raw := app.Query("text:mxc://example.org/blobcat"); len(raw) != 0 {
		t.Fatalf("expected no raw mxc:// URI rendered for inline custom emoji")
	}

	// Opening composer emoji picker shows Emoji | Sticker | Inline tabs and inserts :Cat_Pack_partycat: into composer.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if len(app.Query("id:emoji-picker-tab-emoji")) != 1 || len(app.Query("id:emoji-picker-tab-sticker")) != 1 || len(app.Query("id:emoji-picker-tab-inline")) != 1 {
		t.Fatalf("expected Emoji, Sticker, and Inline tabs in composer picker")
	}
	app.Press("id:emoji-picker-tab-inline")
	app.Advance(0)
	app.Press("label::Cat_Pack_partycat:")
	app.Advance(0)
	if got := a.composer.text.Get(); got != " :Cat_Pack_partycat: " {
		t.Fatalf("expected composer text %q after picking custom emoji, got %q", " :Cat_Pack_partycat: ", got)
	}
	if got := appendComposerCustomEmoji("hello", "foo"); got != "hello :foo: " {
		t.Fatalf("appendComposerCustomEmoji(\"hello\", \"foo\") = %q, want %q", got, "hello :foo: ")
	}
	if got := appendComposerCustomEmoji(" :foo: ", "bar"); got != " :foo: :bar: " {
		t.Fatalf("appendComposerCustomEmoji(\" :foo: \", \"bar\") = %q, want %q", got, " :foo: :bar: ")
	}
}

func TestDeleteAndEditMessageUI(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!editdel:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EditDelRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$own1",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "Original own message",
			IsEdited:   true,
			EditedAt:   t0.Add(10 * time.Second),
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$own2",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "Compact edited follow-up",
			IsEdited:   true,
			EditedAt:   t0.Add(25 * time.Second),
			Timestamp:  t0.Add(20 * time.Second),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:          "$del1",
			RoomID:           rid,
			Sender:           "@alice:example.org",
			SenderName:       "Alice",
			IsRedacted:       true,
			RedactedBySender: "@bob:example.org",
			RedactedByName:   "Bob",
			RedactedReason:   "off-topic",
			Body:             "Bob deleted Alice's message (off-topic)",
			Timestamp:        t0.Add(40 * time.Second),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$other1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Someone else message",
			Timestamp:  t0.Add(50 * time.Second),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Both header edited message and compact edited message show the Edited indicator.
	if badges := app.Query("label:Edited"); len(badges) != 2 {
		t.Fatalf("expected 2 Edited badges (normal + compact), got %d", len(badges))
	}
	// Verbose deleted message renders clearly.
	if del := app.Query("text:\uFFFC deleted \uFFFC's message (off-topic)"); len(del) != 1 {
		t.Fatalf("expected verbose deleted message text, got %d", len(del))
	}

	// Right-clicking own message shows Edit and Delete.
	app.RightClick("text:Original own message")
	app.Advance(0)
	if len(app.Query("label:Edit")) != 1 {
		t.Fatalf("expected Edit item on own message")
	}
	if len(app.Query("label:Delete")) != 1 {
		t.Fatalf("expected Delete item on own message")
	}

	// Clicking Edit enters composer edit mode.
	app.Press("label:Edit")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "Original own message" {
		t.Fatalf("expected composer populated with %q, got %q", "Original own message", got)
	}
	if len(app.Query("text:Editing message: Original own message")) != 1 {
		t.Fatalf("expected Editing banner above composer")
	}
	if len(app.Query("label:Save edit")) != 1 {
		t.Fatalf("expected Save edit pill button while editing")
	}
	app.Press("label:Cancel edit")
	app.Advance(0)
	if a.composer.editing.Get() != nil || a.composer.text.Get() != "" {
		t.Fatalf("expected Cancel edit to clear edit state and composer")
	}

	// Clicking Delete opens the Delete Message confirmation dialog.
	app.RightClick("text:Original own message")
	app.Advance(0)
	app.Press("label:Delete")
	app.Advance(0)
	if len(app.Query("text:Delete Message")) != 1 {
		t.Fatalf("expected Delete Message dialog to open")
	}
	app.Press("text:Cancel")
	app.Advance(0)

	// Right-clicking another user's message without mod permissions hides Edit and Delete.
	app.RightClick("text:Someone else message")
	app.Advance(0)
	if len(app.Query("label:Edit")) != 0 {
		t.Fatalf("expected no Edit item on another user's message")
	}
	if len(app.Query("label:Delete")) != 0 {
		t.Fatalf("expected no Delete item on another user's message without mod power level")
	}
}

func TestHeaderTimestampStaysBesideStatusBadges(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!headerbadges:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "HeaderBadges"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$edited",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "edited body",
			IsEdited:   true,
			EditedAt:   t0.Add(20 * time.Minute),
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-1",
			TransactionID: "hicli-1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Pending Sender",
			Body:          "pending body",
			IsPending:     true,
			Timestamp:     t0.Add(10 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	en := locales.In("en")
	cases := []struct{ sender, ts, badge, badgeText string }{
		{"Alice", en.TimeShort(t0.Local()), "label:Edited", "text:" + en.TimeShort(t0.Add(20*time.Minute).Local())},
		{"Pending Sender", en.TimeShort(t0.Add(10 * time.Minute).Local()), "label:Sending", "text:Sending"},
	}
	for _, c := range cases {
		name := app.Find("text:" + c.sender).WindowFrame()
		ts := app.Find("text:" + c.ts).WindowFrame()
		badge := app.Find(c.badge).WindowFrame()
		if gap := badge.Origin.X - (ts.Origin.X + ts.Size.Width); gap < 0 || gap > 8.5 {
			t.Fatalf("%s: badge should sit right after the timestamp, gap=%.1f ts=%+v badge=%+v", c.badge, gap, ts, badge)
		}
		badgeText := app.Find(c.badgeText).WindowFrame()
		if math.Abs(float64(badgeText.Origin.Y-ts.Origin.Y)) > 0.5 || badgeText.Size.Height != ts.Size.Height {
			t.Fatalf("%s: badge text should share the timestamp's line, ts=%+v badgeText=%+v", c.badge, ts, badgeText)
		}
		if ts.Origin.X-(name.Origin.X+name.Size.Width) < 200 {
			t.Fatalf("%s: timestamp should stay right-aligned, name=%+v ts=%+v", c.badge, name, ts)
		}
	}
}

func TestSendingAndFailedMessageStates(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!sendstate:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SendStateRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-1",
			TransactionID: "hicli-1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Me",
			Body:          "Currently sending...",
			IsPending:     true,
			Timestamp:     t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-2",
			TransactionID: "hicli-2",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Me",
			Body:          "Failed message body",
			IsPending:     true,
			SendError:     "network timeout",
			Timestamp:     t0.Add(3 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Sending message shows Sending badge; failed message shows Failed to send + Retry + Cancel.
	if sending := app.Query("label:Sending"); len(sending) != 1 {
		t.Fatalf("expected 1 Sending badge, got %d", len(sending))
	}
	if failed := app.Query("text:Failed to send"); len(failed) != 1 {
		t.Fatalf("expected 'Failed to send' status, got %d", len(failed))
	}
	if retry := app.Query("label:Retry"); len(retry) != 1 {
		t.Fatalf("expected inline Retry button, got %d", len(retry))
	}
	if cancel := app.Query("label:Cancel"); len(cancel) != 1 {
		t.Fatalf("expected inline Cancel button, got %d", len(cancel))
	}

	// Context menu on failed message exposes Retry Send and Cancel Send.
	app.RightClick("text:Failed message body")
	app.Advance(0)
	if len(app.Query("label:Retry Send")) != 1 || len(app.Query("label:Cancel Send")) != 1 {
		t.Fatalf("expected Retry Send and Cancel Send in failed message context menu")
	}

	// Clicking Cancel Send discards the failed message from the timeline.
	app.Press("label:Cancel Send")
	app.Advance(0)
	if rem := app.Query("text:Failed message body"); len(rem) != 0 {
		t.Fatalf("expected cancelled failed message to be removed from timeline")
	}
}

func TestCopyMessageLinkAndPropertiesDialog(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!props:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PropsRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$evt99",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       "Inspect this message",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:Inspect this message")
	app.Advance(0)
	if len(app.Query("label:Copy Message Link")) != 1 {
		t.Fatalf("expected Copy Message Link in context menu")
	}
	if len(app.Query("label:Properties")) != 0 {
		t.Fatalf("expected Properties hidden in context menu by default")
	}
	app.Key("escape")
	app.Advance(0)

	// Enable "Show message properties in right-click menu" via Development settings.
	a.openSettingsTab("development")
	app.Advance(0)
	app.Find("text:Show message properties in right-click menu")
	app.Press("role:switch")
	app.Advance(0)
	a.settingsOpen.Set(false)
	app.Advance(0)

	app.RightClick("text:Inspect this message")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 1 {
		t.Fatalf("expected Properties in context menu when enabled")
	}

	app.Press("label:Properties")
	app.Advance(0)
	if len(app.Query("text:Message Properties")) != 1 {
		t.Fatalf("expected Message Properties dialog to open")
	}
	if len(app.Query("text:$evt99")) == 0 {
		t.Fatalf("expected Event ID '$evt99' in Message Properties dialog")
	}
	if len(app.Query("text:Event Source")) != 1 {
		t.Fatalf("expected Event Source section in Message Properties dialog")
	}
	app.Press("text:Close")
	app.Advance(0)
	if a.msgPropsData.Get() != nil {
		t.Fatalf("expected Close to dismiss Message Properties dialog")
	}

	// Disabling developer mode also hides Properties even when the toggle is on.
	a.setDeveloperMode(false)
	app.Advance(0)
	app.RightClick("text:Inspect this message")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 0 {
		t.Fatalf("expected Properties hidden when developer mode is off")
	}
}

func TestSlashCommandAutocompleteTabAndEnter(t *testing.T) {
	rid := id.RoomID("!slash:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SlashRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Typing "/" opens the slash command autocomplete popup.
	app.Type("text:Message SlashRoom", "/")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup to open on '/'")
	}
	if len(app.Query("label:/me")) != 1 || len(app.Query("label:/notice")) != 1 {
		t.Fatalf("expected /me and /notice commands in autocomplete popup")
	}

	// Tab iterates highlight from /me (0) to /notice (1), Enter selects "/notice ".
	app.Key("tab")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected Tab to iterate without closing popup")
	}
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "/notice " {
		t.Fatalf("expected composer text %q after Tab+Enter, got %q", "/notice ", got)
	}
	if len(app.Query("id:composer-suggest-popup")) != 0 {
		t.Fatalf("expected popup to close after Enter selection")
	}
}

func TestMentionAutocompleteWithAvatars(t *testing.T) {
	rid := id.RoomID("!mention:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "MentionRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "BO", ColorIndex: 2},
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Type("text:Message MentionRoom", "hi @")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup on '@'")
	}
	if len(app.Query("label:Alice")) != 1 || len(app.Query("label:Bob")) != 1 {
		t.Fatalf("expected Alice and Bob in mention autocomplete popup")
	}

	// Tab to Bob, Enter inserts "@bob:example.org ".
	app.Key("tab")
	app.Advance(0)
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "hi @bob:example.org " {
		t.Fatalf("expected composer text %q after @ mention select, got %q", "hi @bob:example.org ", got)
	}
}

func TestUserMentionPillRendersAndInteractive(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!mentionpill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PillRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$mp1",
			RoomID:        rid,
			Sender:        "@bob:example.org",
			SenderName:    "Bob",
			Body:          "Hey Alice!",
			FormattedBody: `Hey <a href="https://matrix.to/#/@alice:example.org">Alice</a>!`,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Mention pill renders with avatar + name and is right-clickable like a user avatar.
	if pills := app.Query("label:Mention Alice"); len(pills) != 1 {
		t.Fatalf("expected 1 Mention Alice pill, got %d", len(pills))
	}
	app.RightClick("label:Mention Alice")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking mention pill")
	}

	// Left-clicking the mention pill opens User Details for @alice:example.org.
	app.Key("escape")
	app.Advance(0)
	app.Press("label:Mention Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking mention pill to open User Details for @alice:example.org, got %q", got)
	}
}

func TestReplyPreviewUnifiedUserPill(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!replypill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyPillRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$orig",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Original message body",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rep",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Reply text",
			Timestamp:  t0.Add(time.Minute),
			ReplyTo: &state.ReplyRef{
				EventID:    "$orig",
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "AL",
				Snippet:    "Original message body",
				ColorIndex: 1,
				Resolved:   true,
			},
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Replied user pill is separate from the jump-to-message snippet control.
	if len(app.Query("label:Replied user Alice")) != 1 {
		t.Fatalf("expected 1 Replied user Alice pill")
	}
	if len(app.Query("label:Jump to replied message")) != 1 {
		t.Fatalf("expected 1 Jump to replied message control")
	}

	// Clicking the replied snippet jumps to the original message without opening User Details.
	app.Press("label:Jump to replied message")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("clicking replied snippet should not open User Details, got %q", got)
	}
	if got := a.highlightedEvent.Get(); got != "$orig" {
		t.Fatalf("expected clicking replied snippet to highlight $orig, got %q", got)
	}

	// Right-clicking the replied user pill opens the user context menu.
	app.RightClick("label:Replied user Alice")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking replied user pill")
	}
	app.Key("escape")
	app.Advance(0)

	// Left-clicking the replied user pill opens User Details for @alice:example.org.
	app.Press("label:Replied user Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking replied user pill to open User Details for @alice:example.org, got %q", got)
	}
}

func TestDetailsCreatorUnifiedUserPill(t *testing.T) {
	rid := id.RoomID("!creatorpill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "CreatorRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@founder:example.org", DisplayName: "Justin Chen a.k.a. StarryReverie", Abbr: "JC", ColorIndex: 3},
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	a.detailsRoom.Set(rid)
	a.detailsData.Set(&matrix.RoomDetails{
		ID:          rid,
		Name:        "CreatorRoom",
		Abbr:        "CR",
		Creator:     "@founder:example.org",
		CreatorName: "Justin Chen a.k.a. StarryReverie",
	})
	app.Advance(0)

	pills := app.Query("id:details-creator-pill")
	if len(pills) != 1 {
		t.Fatalf("expected Creator user pill in Room Details")
	}
	if w := pills[0].Bounds().Size.Width; w > 160.5 {
		t.Fatalf("expected long user pill width to be capped at 160pt, got %.1f", w)
	}

	// Right-clicking the Creator pill opens the user context menu.
	app.RightClick("id:details-creator-pill")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking Creator pill")
	}
	app.Key("escape")
	app.Advance(0)

	// Left-clicking the Creator pill opens User Details for @founder:example.org.
	app.Press("id:details-creator-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@founder:example.org" {
		t.Fatalf("expected clicking Creator pill to open User Details for @founder:example.org, got %q", got)
	}
}

func TestReplySnippetContextMenuTargetsRepliedMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!replyctx:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyCtxRoom"}
		// Original message is sent by @me (so Edit and Delete are available on $orig,
		// whereas $rep is sent by @bob and is not editable by @me).
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$orig",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "My original message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rep",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Bob's reply",
			Timestamp:  t0.Add(time.Minute),
			ReplyTo: &state.ReplyRef{
				EventID:    "$orig",
				Sender:     "@me:example.org",
				SenderName: "Me",
				SenderAbbr: "ME",
				Snippet:    "My original message",
				ColorIndex: 1,
				Resolved:   true,
			},
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Right-clicking the replied snippet opens the context menu for $orig (not $rep).
	app.RightClick("label:Jump to replied message")
	app.Advance(0)
	if len(app.Query("label:Jump to Message")) != 1 {
		t.Fatalf("expected Jump to Message in replied snippet context menu")
	}
	if len(app.Query("label:Edit")) != 1 {
		t.Fatalf("expected Edit in replied snippet context menu (target is $orig sent by @me)")
	}

	// Clicking Reply in the replied snippet context menu replies to $orig, not $rep.
	app.Press("label:Reply")
	app.Advance(0)
	if r := a.composer.replyTo.Get(); r == nil || r.EventID != "$orig" {
		t.Fatalf("expected Reply from replied snippet menu to target $orig, got %+v", r)
	}

	// Clicking Properties in the replied snippet context menu opens properties for $orig when enabled.
	a.setDeveloperMode(true)
	a.setShowMessageProperties(true)
	app.Advance(0)
	app.RightClick("id:chat-timeline-scroll >> label:Jump to replied message")
	app.Advance(0)
	app.Press("label:Properties")
	app.Advance(0)
	if p := a.msgPropsData.Get(); p == nil || p.EventID != "$orig" {
		t.Fatalf("expected Properties from replied snippet menu to target $orig, got %+v", p)
	}
}

func TestRoomAndSpacePillsRenderAndInteractive(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!community:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{
			ID:             genRoom,
			CanonicalAlias: "#general:foo.bar",
			Name:           "General",
			Abbr:           "GE",
			ColorIndex:     2,
		}
		s.Rooms[spRoom] = &state.Room{
			ID:             spRoom,
			CanonicalAlias: "#community:foo.bar",
			Name:           "Community",
			Abbr:           "CO",
			IsSpace:        true,
			ColorIndex:     4,
		}
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$rm1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join #general:foo.bar, https://matrix.to/#/#community:foo.bar, or #unjoined:bar.org",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// 1. Bare #general:foo.bar renders as a joined Room pill; right-click shows Room Details.
	if len(app.Query("label:Room General")) != 1 {
		t.Fatalf("expected 1 Room General pill")
	}
	app.RightClick("label:Room General")
	app.Advance(0)
	if len(app.Query("label:Room Details")) != 1 || len(app.Query("label:Copy Address")) != 1 || len(app.Query("label:Copy Room ID")) != 1 {
		t.Fatalf("expected room context menu when right-clicking Room General pill")
	}
	app.Key("escape")
	app.Advance(0)

	// 2. matrix.to link to a joined Space renders as a Space pill; right-click shows Space Details,
	// and left-click switches the active space.
	if len(app.Query("label:Space Community")) != 1 {
		t.Fatalf("expected 1 Space Community pill")
	}
	app.RightClick("label:Space Community")
	app.Advance(0)
	if len(app.Query("label:Space Details")) != 1 || len(app.Query("label:Copy Space ID")) != 1 {
		t.Fatalf("expected space context menu when right-clicking Space Community pill")
	}
	app.Key("escape")
	app.Advance(0)

	app.Press("label:Space Community")
	app.Advance(0)
	if got := a.selectedSpace.Get(); got != spRoom {
		t.Fatalf("expected clicking Space Community pill to select space %q, got %q", spRoom, got)
	}

	// 3. Unjoined #unjoined:bar.org renders as a pill; clicking opens unjoined room details card.
	if len(app.Query("label:Room #unjoined:bar.org")) != 1 {
		t.Fatalf("expected 1 Room #unjoined:bar.org pill")
	}
	app.Press("label:Room #unjoined:bar.org")
	app.Advance(0)
	if d := a.detailsData.Get(); d == nil || !d.Unjoined || d.JoinTarget != "#unjoined:bar.org" {
		t.Fatalf("expected clicking unjoined room pill to open unjoined details for #unjoined:bar.org, got %+v", d)
	}
	a.detailsRoom.Set("")
	app.Advance(0)

	// 4. Left-clicking the joined Room General pill selects !general:foo.bar.
	app.Press("label:Room General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking Room General pill to select %q, got %q", genRoom, got)
	}
}

func TestRoomAutocompleteInComposer(t *testing.T) {
	rid := id.RoomID("!acroom:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!space:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General", Abbr: "GE"}
		s.Rooms[spRoom] = &state.Room{ID: spRoom, CanonicalAlias: "#space:foo.bar", Name: "SpaceOne", Abbr: "SP", IsSpace: true}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Type("text:Message Lobby", "see #gen")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup on '#'")
	}
	if len(app.Query("label:General")) != 1 {
		t.Fatalf("expected General in '#' room autocomplete popup")
	}
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "see #general:foo.bar " {
		t.Fatalf("expected composer text %q after '#' room select, got %q", "see #general:foo.bar ", got)
	}
}

func TestBareMatrixURIsRenderAsPills(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!community:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General"}
		s.Rooms[spRoom] = &state.Room{ID: spRoom, CanonicalAlias: "#community:foo.bar", Name: "Community", IsSpace: true}
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$uri1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join matrix:r/general:foo.bar or ask matrix:u/bob:foo.bar",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:       "$uri2",
			RoomID:        curRoom,
			Sender:        "@alice:foo.bar",
			SenderName:    "Alice",
			Body:          "Space matrix:roomid/community:foo.bar",
			FormattedBody: "<p>Space <em>matrix:roomid/community:foo.bar</em></p>",
			Timestamp:     t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	roomPill := app.Find("label:Room General")
	userPill := app.Find("label:Mention @bob:foo.bar")
	spacePill := app.Find("label:Space Community")
	if roomPill.Style.CornerRadius != entityPillCapsuleRadius {
		t.Fatalf("expected room pill CornerRadius=%v, got %v", entityPillCapsuleRadius, roomPill.Style.CornerRadius)
	}
	if userPill.Style.CornerRadius != entityPillCapsuleRadius {
		t.Fatalf("expected user pill CornerRadius=%v, got %v", entityPillCapsuleRadius, userPill.Style.CornerRadius)
	}
	if spacePill.Style.CornerRadius != entityPillSpaceRadius {
		t.Fatalf("expected space pill CornerRadius=%v, got %v", entityPillSpaceRadius, spacePill.Style.CornerRadius)
	}

	app.Press("label:Room General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking matrix:r/ pill to select %q, got %q", genRoom, got)
	}
}

func TestMatrixEventLinksRenderAsPills(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	v12Room := "!slYdfZRZ_R-1dzELMhnXmCnawnjMs0Me9WpYl7HK7Zs"

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General"}
		s.UpsertMessageLocked(genRoom, &state.Message{
			EventID:    "$target",
			RoomID:     genRoom,
			Sender:     "@bob:foo.bar",
			SenderName: "Bob",
			Body:       "the linked message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$link1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "See matrix:r/general:foo.bar/e/target and matrix:roomid/" + v12Room[1:] + "/e/f16K?via=unredacted.org&via=chat.lomia.uk",
			Timestamp:  t0.Add(time.Minute),
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$link2",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join https://link.sable.moe/#/%23features%3Asable.moe",
			Timestamp:  t0.Add(2 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	if len(app.Query("label:Room #features:sable.moe")) != 1 {
		t.Fatalf("expected link.sable.moe permalink to render as a room pill")
	}
	if len(app.Query("label:Message in "+v12Room)) != 1 {
		t.Fatalf("expected v12 room event link to render as a message pill")
	}
	app.Press("label:Message in " + v12Room)
	app.Advance(0)
	d := a.detailsData.Get()
	if d == nil || !d.Unjoined || d.JoinTarget != v12Room {
		t.Fatalf("expected unjoined message pill to open unjoined details for %q, got %+v", v12Room, d)
	}
	if got := d.JoinVia; len(got) != 2 || got[0] != "unredacted.org" || got[1] != "chat.lomia.uk" {
		t.Fatalf("expected unjoined details via servers from the link, got %q", got)
	}
	a.detailsRoom.Set("")
	app.Advance(0)

	if len(app.Query("label:Message in General")) != 1 {
		t.Fatalf("expected joined event link to render as Message in General pill")
	}
	app.Press("label:Message in General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking message pill to select %q, got %q", genRoom, got)
	}
	if got := a.highlightedEvent.Get(); got != "$target" {
		t.Fatalf("expected clicking message pill to highlight $target, got %q", got)
	}
}

func TestReactionPillRightClickMenuAndUserProfile(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reactmenu:example.org")
	packRoom := id.RoomID("!packroom:example.org")
	mxcKey := "mxc://example.org/blobcat"

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReactRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Hello reactions!",
			Timestamp:  t0,
			Reactions: []state.Reaction{
				{Key: mxcKey, Count: 2, Reacted: false},
			},
		})
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.reactionDetailsFn = func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails {
		return matrix.ReactionDetails{
			Key: key,
			Senders: []matrix.ReactionSender{
				{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
				{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "BO", ColorIndex: 2},
			},
			SourcePack: &matrix.ImageSourcePackRef{
				RoomID:    packRoom,
				Via:       []string{"example.org"},
				StateKey:  "cats",
				Shortcode: "blobcat",
			},
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Right-clicking the custom reaction pill shows who reacted + pack actions immediately.
	app.RightClick("label:Custom reaction 2")
	app.Advance(0)
	if len(app.Query("text:Reacted by · 2")) != 1 {
		t.Fatalf("expected 'Reacted by · 2' header in reaction context menu")
	}
	if len(app.Query("label:Alice")) != 1 || len(app.Query("label:Bob")) != 1 {
		t.Fatalf("expected Alice and Bob in reaction context menu")
	}
	if len(app.Query("label:Save to Personal Pack")) != 1 || len(app.Query("label:Add Pack")) != 1 || len(app.Query("label:Open Pack Room")) != 1 {
		t.Fatalf("expected Save to Personal Pack, Add Pack, and Open Pack Room actions")
	}

	// Clicking a user in the Reacted by list opens User Details for that user.
	app.Press("label:Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking Alice in reaction menu to open User Details, got %q", got)
	}
	a.userDetailsID.Set("")
	app.Advance(0)

	// Clicking Save to Personal Pack opens the save dialog pre-filled with the MSC4459 shortcode.
	app.RightClick("label:Custom reaction 2")
	app.Advance(0)
	app.Press("label:Save to Personal Pack")
	app.Advance(0)
	target := a.saveEmojiTarget.Get()
	if target == nil || target.MXC != id.ContentURIString(mxcKey) || target.SuggestedShortcode != "blobcat" {
		t.Fatalf("expected Save to Personal Pack target for blobcat, got %+v", target)
	}
}

func TestSidebarRoomRowShowsPreviewSenderAndText(t *testing.T) {
	rid1 := id.RoomID("!r1:example.org")
	rid2 := id.RoomID("!r2:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid1] = &state.Room{
			ID:               rid1,
			Name:             "General",
			Abbr:             "GE",
			Preview:          state.MessagePreview{Kind: state.PreviewText, SenderName: "Alice", Text: "See you at 5pm"},
			SortingTimestamp: time.Now(),
		}
		s.Rooms[rid2] = &state.Room{
			ID:               rid2,
			Name:             "Direct",
			Abbr:             "DI",
			DMUserID:         "@bob:example.org",
			Preview:          state.MessagePreview{Kind: state.PreviewText, Text: "Hey there"},
			UnreadNotifs:     3,
			SortingTimestamp: time.Now(),
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid1)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	if len(app.Query("text:Alice: See you at 5pm")) != 1 {
		t.Fatalf("expected sidebar to show 'Alice: See you at 5pm' preview")
	}
	// Switch to Direct Messages space to verify DM preview without redundant sender prefix.
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if len(app.Query("text:Hey there")) != 1 {
		t.Fatalf("expected DM sidebar to show preview 'Hey there'")
	}
}

func TestRoomContextMenuLeaveRoom(t *testing.T) {
	rid := id.RoomID("!favtest:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{
			ID:   rid,
			Name: "FavRoom",
			Abbr: "FR",
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Clicking Leave Room opens the confirmation dialog for rid.
	app.RightClick("text:FavRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Leave Room")
	app.Advance(0)
	if got := a.leaveRoomTarget.Get(); got != rid {
		t.Fatalf("expected leaveRoomTarget=%q, got %q", rid, got)
	}
}

func TestComposerPasteAndFileDropEnqueueUploads(t *testing.T) {
	rid := id.RoomID("!drop:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DropRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// 1. Dropped file:// URI enqueues an upload with inferred image MIME.
	tmpFile := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(tmpFile, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o600); err != nil {
		t.Fatal(err)
	}
	a.enqueueDroppedURIs(nil, composerTarget{Room: rid}, []string{"file://" + tmpFile})
	app.Advance(0)

	// 2. Pasted clipboard image bytes enqueue a temporary image upload.
	a.handleComposerPaste(nil, a.composer, core.PasteEvent{
		Files: []core.PastedFile{{
			MIME: "image/png",
			Data: []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		}},
	})
	app.Advance(0)

	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	if len(a.uploads) != 2 {
		t.Fatalf("expected 2 enqueued uploads (dropped + pasted), got %d", len(a.uploads))
	}
	if a.uploads[0].Filename != "photo.png" || !a.uploads[0].IsImage {
		t.Fatalf("unexpected dropped upload: %+v", a.uploads[0])
	}
	if a.uploads[1].Filename != "pasted-image.png" || !a.uploads[1].IsImage || !a.uploads[1].Temporary {
		t.Fatalf("unexpected pasted upload: %+v", a.uploads[1])
	}
	_ = os.Remove(a.uploads[1].Path)
}
