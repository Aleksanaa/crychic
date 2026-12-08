// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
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
	if createMsg == nil || !createMsg.IsStatus || createMsg.StatusKind != state.StatusRoomCreated || createMsg.SenderName != "Alice" {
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
	if invMsg == nil || !invMsg.IsStatus || invMsg.StatusKind != state.StatusMemberInvited || invMsg.StatusTarget != "@bob:example.org" || invMsg.StatusTargetName != "Bob" {
		t.Fatalf("unexpected invite status: %+v", invMsg)
	}
	// Sidebar preview carries the structured status event without a redundant sender prefix.
	preview := BuildMessagePreview(invMsg, "@alice:example.org", true)
	if preview.Kind != state.PreviewStatus || preview.SenderSelf || preview.SenderName != "" || preview.Status != invMsg {
		t.Fatalf("unexpected status preview: %+v", preview)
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
	if renameMsg == nil || !renameMsg.IsStatus || renameMsg.StatusKind != state.StatusDisplayNameChanged || renameMsg.StatusPrevValue != "Alice" || renameMsg.StatusValue != "Alicia" {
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
	if encMsg == nil || !encMsg.IsStatus || encMsg.StatusKind != state.StatusEncryptionEnabled {
		t.Fatalf("unexpected encryption status: %+v", encMsg)
	}
}
