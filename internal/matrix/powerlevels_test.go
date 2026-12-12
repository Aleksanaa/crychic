// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestRoomV12CreatorHasFullSettingsAndModerationCaps(t *testing.T) {
	rid := id.RoomID("!L42uoIR1BIvVmmpOrk2K-b0Dtta4pJY_z0Z3e61Wy_o")
	creator := id.UserID("@aleksana:example.org")
	other := id.UserID("@bob:example.org")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = creator
	})
	svc := &Service{
		store:        st,
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event),
	}

	// Room v12: creator is NOT in m.room.power_levels.users; only in m.room.create.
	svc.mu.Lock()
	svc.cacheStateEventLocked(rid, &database.Event{
		ID:       "$pl",
		RoomID:   rid,
		Sender:   creator,
		Type:     event.StatePowerLevels.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"state_default":50,"users":{},"users_default":0,"events":{"m.room.tombstone":100}}`),
	})
	svc.cacheStateEventLocked(rid, &database.Event{
		ID:       "$create",
		RoomID:   rid,
		Sender:   creator,
		Type:     event.StateCreate.Type,
		StateKey: ptr.Ptr(""),
		Content:  []byte(`{"room_version":"12"}`),
	})
	svc.mu.Unlock()

	caps := svc.GetRoomSettingsCaps(context.Background(), rid)
	if !caps.CanEditName || !caps.CanEditTopic || !caps.CanEditAvatar || !caps.CanEditJoinRule || !caps.CanEditAliases || !caps.CanUpgrade {
		t.Fatalf("expected room v12 creator to have all settings caps, got %+v", caps)
	}
	mod := svc.GetRoomModerationCaps(context.Background(), rid)
	if !mod.CanInvite || !mod.CanKick || !mod.CanBan || !mod.CanChangePowerLevels {
		t.Fatalf("expected room v12 creator to have all moderation caps, got %+v", mod)
	}

	// A regular user in the same room v12 room must NOT have edit caps.
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = other
	})
	otherCaps := svc.GetRoomSettingsCaps(context.Background(), rid)
	if otherCaps.CanEditAny() {
		t.Fatalf("expected regular member in room v12 not to have settings caps, got %+v", otherCaps)
	}
}

func TestSyncMemberJoinUpdatesMemberListCache(t *testing.T) {
	rid := id.RoomID("!join-sync:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test", MemberCount: 1}
		s.Members[rid] = []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice"}}
		s.MembersRev[rid] = 1
	})
	svc := &Service{
		store: st,
		memberNames: map[id.RoomID]map[id.UserID]memberMeta{
			rid: {"@alice:example.org": {DisplayName: "Alice", Membership: "join"}},
		},
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event),
		eventCache:   newEventLRU(64),
		loadedRooms:  make(map[id.RoomID]bool),
		roomLRU:      newRoomLRU(16),
	}

	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			rid: {
				State: map[event.Type]map[string]database.EventRowID{event.StateMember: {"@bob:example.org": 42}},
				Events: []*database.Event{
					{
						ID:       "$join-bob",
						RowID:    42,
						RoomID:   rid,
						Sender:   "@bob:example.org",
						Type:     event.StateMember.Type,
						StateKey: ptr.Ptr("@bob:example.org"),
						Content:  []byte(`{"membership":"join","displayname":"Bob"}`),
					},
				},
			},
		},
	})

	st.WithRLock(func(s *state.Store) {
		if len(s.Members[rid]) != 2 {
			t.Fatalf("expected 2 members after join sync event, got %d (%+v)", len(s.Members[rid]), s.Members[rid])
		}
		if s.MembersRev[rid] != 2 {
			t.Fatalf("expected MembersRev to increment to 2, got %d", s.MembersRev[rid])
		}
		if s.Rooms[rid].MemberCount != 2 {
			t.Fatalf("expected room MemberCount=2, got %d", s.Rooms[rid].MemberCount)
		}
	})
}
