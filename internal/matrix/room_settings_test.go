// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestUpgradeRoomRequestAdditionalCreators(t *testing.T) {
	create := &event.CreateEventContent{AdditionalCreators: []id.UserID{"@bob:example.org"}}

	body, err := json.Marshal(upgradeRoomRequest("12", create))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"new_version":"12","additional_creators":["@bob:example.org"]}`; string(body) != want {
		t.Errorf("v12 request = %s, want %s", body, want)
	}

	body, err = json.Marshal(upgradeRoomRequest("11", create))
	if err != nil {
		t.Fatal(err)
	}
	if want := `{"new_version":"11"}`; string(body) != want {
		t.Errorf("v11 request = %s, want %s", body, want)
	}

	if req := upgradeRoomRequest("12", nil); req.AdditionalCreators != nil {
		t.Errorf("nil create content gave additional creators %v", req.AdditionalCreators)
	}
}

func TestGetRoomDetailsPendingJoinRuleAndAliasOverrides(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "General"}
	})
	svc := &Service{
		store:            st,
		joinRules:        map[id.RoomID]event.JoinRule{room: event.JoinRulePublic},
		canonicalAliases: map[id.RoomID]event.CanonicalAliasEventContent{},
	}
	svc.recordCanonicalAlias(room, event.CanonicalAliasEventContent{
		Alias:      "#primary:example.org",
		AltAliases: []id.RoomAlias{"#alt:example.org"},
	})

	if got := svc.GetRoomJoinRuleRaw(context.Background(), room); got != event.JoinRulePublic {
		t.Fatalf("GetRoomJoinRuleRaw = %q, want %q", got, event.JoinRulePublic)
	}
	d := svc.GetRoomDetails(context.Background(), room)
	if d.JoinRule != event.JoinRulePublic {
		t.Fatalf("details.JoinRule = %q, want %q", d.JoinRule, event.JoinRulePublic)
	}
	if d.CanonicalAlias != "#primary:example.org" || !slices.Equal(d.AltAliases, []id.RoomAlias{"#alt:example.org"}) {
		t.Fatalf("details aliases = (%q, %v), want (#primary:example.org, [#alt:example.org])", d.CanonicalAlias, d.AltAliases)
	}

	emptyStateKey := ""
	svc.mu.Lock()
	svc.cacheStateEventLocked(room, &database.Event{Type: event.StateJoinRules.Type, StateKey: &emptyStateKey})
	svc.cacheStateEventLocked(room, &database.Event{Type: event.StateCanonicalAlias.Type, StateKey: &emptyStateKey})
	svc.mu.Unlock()
	if _, ok := svc.joinRules[room]; ok {
		t.Fatal("expected joinRules override cleared on synced join_rules state event")
	}
	if _, ok := svc.canonicalAliases[room]; ok {
		t.Fatal("expected canonicalAliases override cleared on synced canonical_alias state event")
	}
}
