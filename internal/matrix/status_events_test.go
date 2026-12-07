// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestConvertStateEventAndPreview(t *testing.T) {
	rid := id.RoomID("!status:example.org")
	s := &Service{
		memberNames: map[id.RoomID]map[id.UserID]memberMeta{
			rid: {
				"@alice:example.org": {DisplayName: "Alice", Membership: "join"},
				"@bob:example.org":   {DisplayName: "Bob", Membership: "invite"},
			},
		},
	}

	// 1. m.room.create
	createMsg := s.convertEvent(&database.Event{
		ID:       "$create",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateCreate.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"room_version":"11"}`),
	})
	if createMsg == nil || !createMsg.IsStatus || createMsg.StatusAction != "created the room" || createMsg.Body != "Alice created the room" {
		t.Fatalf("unexpected create status: %+v", createMsg)
	}

	// 2. m.room.member invite (has actor + target)
	invMsg := s.convertEvent(&database.Event{
		ID:       "$inv",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@bob:example.org"),
		Content:  []byte(`{"membership":"invite","displayname":"Bob"}`),
	})
	if invMsg == nil || !invMsg.IsStatus || invMsg.StatusAction != "invited" || invMsg.StatusTarget != "@bob:example.org" || invMsg.Body != "Alice invited Bob" {
		t.Fatalf("unexpected invite status: %+v", invMsg)
	}
	// Sidebar preview shows status line without redundant sender prefix.
	sender, preview := formatRoomPreview(invMsg, "@alice:example.org", true)
	if sender != "" || preview != "Alice invited Bob" {
		t.Fatalf("unexpected status preview: sender=%q preview=%q", sender, preview)
	}

	// 3. m.room.member avatar-only change is skipped.
	avatarOnly := s.convertEvent(&database.Event{
		ID:       "$av",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@alice:example.org"),
		Content:  []byte(`{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/new"}`),
		Unsigned: []byte(`{"prev_content":{"membership":"join","displayname":"Alice","avatar_url":"mxc://example.org/old"}}`),
	})
	if avatarOnly != nil {
		t.Fatalf("expected member avatar-only update to be skipped, got %+v", avatarOnly)
	}

	// 4. m.room.member display name change is shown.
	renameMsg := s.convertEvent(&database.Event{
		ID:       "$ren",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateMember.Type,
		StateKey: ptr.Ptr("@alice:example.org"),
		Content:  []byte(`{"membership":"join","displayname":"Alicia"}`),
		Unsigned: []byte(`{"prev_content":{"membership":"join","displayname":"Alice"}}`),
	})
	if renameMsg == nil || !renameMsg.IsStatus || renameMsg.StatusAction != `changed their display name from "Alice" to "Alicia"` {
		t.Fatalf("unexpected rename status: %+v", renameMsg)
	}

	// 5. m.room.encryption
	encMsg := s.convertEvent(&database.Event{
		ID:       "$enc",
		RoomID:   rid,
		Sender:   "@alice:example.org",
		Type:     event.StateEncryption.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"algorithm":"m.megolm.v1.aes-sha2"}`),
	})
	if encMsg == nil || !encMsg.IsStatus || encMsg.StatusAction != "enabled end-to-end encryption" {
		t.Fatalf("unexpected encryption status: %+v", encMsg)
	}
}
