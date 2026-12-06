// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix/id"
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
