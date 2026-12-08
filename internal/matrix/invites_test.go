// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const inviteSelf = id.UserID("@me:example.org")

func invitedRoom(t *testing.T, roomID id.RoomID, stateJSON string) *database.InvitedRoom {
	t.Helper()
	var evts []*event.Event
	if err := json.Unmarshal([]byte(stateJSON), &evts); err != nil {
		t.Fatalf("bad invite state: %v", err)
	}
	return &database.InvitedRoom{
		ID:          roomID,
		CreatedAt:   jsontime.UM(time.UnixMilli(1700000000000)),
		InviteState: evts,
	}
}

func TestConvertInviteReadsStrippedState(t *testing.T) {
	ir := invitedRoom(t, "!space:example.org", `[
		{"type":"m.room.create","state_key":"","sender":"@bob:example.org","content":{"type":"m.space"}},
		{"type":"m.room.name","state_key":"","sender":"@bob:example.org","content":{"name":"Book Club"}},
		{"type":"m.room.canonical_alias","state_key":"","sender":"@bob:example.org","content":{"alias":"#books:example.org"}},
		{"type":"m.room.topic","state_key":"","sender":"@bob:example.org","content":{"topic":"Weekly reads"}},
		{"type":"m.room.avatar","state_key":"","sender":"@bob:example.org","content":{"url":"mxc://example.org/room"}},
		{"type":"m.room.encryption","state_key":"","sender":"@bob:example.org","content":{"algorithm":"m.megolm.v1.aes-sha2"}},
		{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob","avatar_url":"mxc://example.org/bob"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","reason":"Join us"}}
	]`)

	got := convertInvite(ir, inviteSelf)
	want := state.Invite{
		RoomID:           "!space:example.org",
		Name:             "Book Club",
		Abbr:             "B",
		CanonicalAlias:   "#books:example.org",
		Topic:            "Weekly reads",
		AvatarMXC:        "mxc://example.org/room",
		ColorIndex:       state.ColorIndexFor("!space:example.org"),
		IsSpace:          true,
		IsEncrypted:      true,
		Inviter:          "@bob:example.org",
		InviterName:      "Bob",
		InviterAvatarMXC: "mxc://example.org/bob",
		Reason:           "Join us",
		ReceivedAt:       time.UnixMilli(1700000000000),
	}
	if !got.ReceivedAt.Equal(want.ReceivedAt) {
		t.Fatalf("ReceivedAt = %v, want %v", got.ReceivedAt, want.ReceivedAt)
	}
	got.ReceivedAt = want.ReceivedAt
	if got != want {
		t.Fatalf("convertInvite:\n got %+v\nwant %+v", got, want)
	}
}

func TestConvertInviteNameFallbacks(t *testing.T) {
	tests := []struct {
		name      string
		state     string
		wantName  string
		wantDM    bool
		wantInvBy string
	}{
		{
			name: "alias",
			state: `[
				{"type":"m.room.canonical_alias","state_key":"","sender":"@bob:example.org","content":{"alias":"#a:example.org"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
			]`,
			wantName:  "#a:example.org",
			wantInvBy: "@bob:example.org",
		},
		{
			name: "direct chat uses inviter display name",
			state: `[
				{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
			]`,
			wantName:  "Bob",
			wantDM:    true,
			wantInvBy: "Bob",
		},
		{
			name: "direct chat without inviter profile uses inviter ID",
			state: `[
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
			]`,
			wantName:  "@bob:example.org",
			wantDM:    true,
			wantInvBy: "@bob:example.org",
		},
		{
			name: "unnamed group falls back to room ID",
			state: `[
				{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
			]`,
			wantName:  "!r:example.org",
			wantInvBy: "Bob",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convertInvite(invitedRoom(t, "!r:example.org", tt.state), inviteSelf)
			if got.Name != tt.wantName || got.IsDirect != tt.wantDM || got.InviterName != tt.wantInvBy {
				t.Fatalf("got Name=%q IsDirect=%v InviterName=%q", got.Name, got.IsDirect, got.InviterName)
			}
		})
	}
}

func TestApplyInvitesLockedLifecycle(t *testing.T) {
	const member = `[{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}]`
	st := state.NewStore()
	st.Account.UserID = inviteSelf

	applyInvitesLocked(st, &jsoncmd.SyncComplete{InvitedRooms: []*database.InvitedRoom{
		invitedRoom(t, "!join:example.org", member),
		invitedRoom(t, "!reject:example.org", member),
		invitedRoom(t, "!keep:example.org", member),
	}})
	if len(st.Invites) != 3 || st.Invites["!keep:example.org"].Inviter != "@bob:example.org" {
		t.Fatalf("invites after add: %+v", st.Invites)
	}

	applyInvitesLocked(st, &jsoncmd.SyncComplete{
		Rooms:     map[id.RoomID]*jsoncmd.SyncRoom{"!join:example.org": {}},
		LeftRooms: []id.RoomID{"!reject:example.org"},
	})
	if _, ok := st.Invites["!join:example.org"]; ok {
		t.Fatal("joined room is still an invite")
	}
	if _, ok := st.Invites["!reject:example.org"]; ok {
		t.Fatal("left room is still an invite")
	}
	if _, ok := st.Invites["!keep:example.org"]; !ok {
		t.Fatal("untouched invite was dropped")
	}

	st.Clear()
	if len(st.Invites) != 0 {
		t.Fatalf("Clear kept invites: %+v", st.Invites)
	}
}

func TestApplySyncCompleteStoresInvites(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf })
	s.applySyncComplete(&jsoncmd.SyncComplete{InvitedRooms: []*database.InvitedRoom{
		invitedRoom(t, "!r:example.org", `[{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}]`),
	}})
	s.store.WithRLock(func(st *state.Store) {
		if _, ok := st.Invites["!r:example.org"]; !ok {
			t.Fatalf("invite not stored: %+v", st.Invites)
		}
	})
}
