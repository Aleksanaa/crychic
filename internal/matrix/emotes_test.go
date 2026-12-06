// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseImagePack(t *testing.T) {
	raw := json.RawMessage(`{
		"pack": {
			"display_name": "Pony Emotes",
			"usage": ["emoticon", "sticker"]
		},
		"images": {
			"sticker_only": {
				"url": "mxc://example.org/sticker1",
				"usage": ["sticker"]
			},
			"blobcat": {
				"url": "mxc://example.org/blobcat",
				"body": "Blob Cat",
				"fi.mau.msc4389.order": 2
			},
			"party": {
				"url": "mxc://example.org/party",
				"fi.mau.msc4389.order": 1
			},
			"invalid_url": {
				"url": "https://example.org/not-mxc.png"
			}
		}
	}`)

	pack := ParseImagePack(raw, "room:test", "Fallback")
	if pack == nil {
		t.Fatal("expected parsed pack, got nil")
	}
	if pack.Name != "Pony Emotes" {
		t.Fatalf("expected name %q, got %q", "Pony Emotes", pack.Name)
	}
	if len(pack.Emojis) != 2 {
		t.Fatalf("expected 2 emoticons (excluding sticker-only and non-mxc), got %d: %+v", len(pack.Emojis), pack.Emojis)
	}
	if pack.Emojis[0].Shortcode != "party" || pack.Emojis[0].URL != "mxc://example.org/party" {
		t.Fatalf("expected ordered first emoji 'party', got %+v", pack.Emojis[0])
	}
	if pack.Emojis[1].Shortcode != "blobcat" || pack.Emojis[1].Body != "Blob Cat" {
		t.Fatalf("expected second emoji 'blobcat', got %+v", pack.Emojis[1])
	}
	if pack.AvatarMXC != "mxc://example.org/party" {
		t.Fatalf("expected fallback avatar to first emoji, got %q", pack.AvatarMXC)
	}
}

func TestParseImagePackFallbackNameAndEmpty(t *testing.T) {
	if p := ParseImagePack(json.RawMessage(`{"images":{}}`), "id", "Fallback"); p != nil {
		t.Fatalf("expected nil for empty pack, got %+v", p)
	}
	if p := ParseImagePack(json.RawMessage(`not json`), "id", "Fallback"); p != nil {
		t.Fatalf("expected nil for invalid JSON, got %+v", p)
	}
	raw := json.RawMessage(`{
		"images": {
			"smile": {"url": "mxc://example.org/smile"}
		}
	}`)
	pack := ParseImagePack(raw, "user", "Personal")
	if pack == nil || pack.Name != "Personal" || len(pack.Emojis) != 1 {
		t.Fatalf("unexpected pack: %+v", pack)
	}
}

func TestParseImagePackRooms(t *testing.T) {
	raw := json.RawMessage(`{
		"rooms": {
			"!roomA:example.org": {"": {}, "extra": {}},
			"!roomB:example.org": {"pack1": {}}
		}
	}`)
	rooms := ParseImagePackRooms(raw)
	if len(rooms) != 2 {
		t.Fatalf("expected 2 rooms, got %d", len(rooms))
	}
	gotA := rooms[id.RoomID("!roomA:example.org")]
	if len(gotA) != 2 || gotA[0] != "" || gotA[1] != "extra" {
		t.Fatalf("unexpected keys for roomA: %+v", gotA)
	}
}

func TestBuildTextContentWithEmotes(t *testing.T) {
	packs := []state.CustomEmojiPack{
		{
			ID:   "room:test",
			Name: "Cats",
			Emojis: []state.CustomEmoji{
				{Shortcode: "blobcat", Body: "Blob Cat", URL: "mxc://example.org/blobcat"},
				{Shortcode: "szm_loser", Body: "szm_loser", URL: "mxc://example.org/szm_loser"},
				{Shortcode: "szm_winner", Body: "szm_winner", URL: "mxc://example.org/szm_winner"},
			},
		},
	}

	// Plain text containing a custom emoji becomes org.matrix.custom.html with data-mx-emoticon.
	c := BuildTextContentWithEmotes("hello :blobcat:!", true, packs)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format, got %q", c.Format)
	}
	if c.Body != "hello :blobcat:!" {
		t.Fatalf("expected plain body preserved, got %q", c.Body)
	}
	if !strings.Contains(c.FormattedBody, `<img data-mx-emoticon height="32" src="mxc://example.org/blobcat" alt=":blobcat:" title="Blob Cat"/>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}

	// Multiple shortcodes containing underscores must NOT be mangled into <em> by Markdown.
	multi := BuildTextContentWithEmotes(":szm_loser: :szm_winner:", true, packs)
	if multi.Format != event.FormatHTML || strings.Contains(multi.FormattedBody, "<em>") {
		t.Fatalf("underscore shortcodes were mangled by Markdown: %q", multi.FormattedBody)
	}
	if strings.Count(multi.FormattedBody, "data-mx-emoticon") != 2 {
		t.Fatalf("expected 2 expanded underscore emoticons, got %q", multi.FormattedBody)
	}

	// Inline code must NOT expand shortcodes.
	code := BuildTextContentWithEmotes("use `:blobcat:` and :blobcat:", true, packs)
	if !strings.Contains(code.FormattedBody, "<code>:blobcat:</code>") {
		t.Fatalf("expected inline code untouched, got %q", code.FormattedBody)
	}
	if strings.Count(code.FormattedBody, "data-mx-emoticon") != 1 {
		t.Fatalf("expected exactly 1 expanded emoticon outside code, got %q", code.FormattedBody)
	}

	// Unformatted send (Ctrl+Enter) must NOT expand shortcodes.
	raw := BuildTextContentWithEmotes(":blobcat:", false, packs)
	if raw.Format != "" || raw.FormattedBody != "" || raw.Body != ":blobcat:" {
		t.Fatalf("expected unformatted send untouched, got %+v", raw)
	}
}
