// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/state"
)

func TestRoomNotifyLevel(t *testing.T) {
	const room = id.RoomID("!a:example.org")
	const other = id.RoomID("!b:example.org")
	notify := pushrules.PushActionArray{{Action: pushrules.ActionNotify}}
	muteRule := func(ruleID string, roomID id.RoomID) *pushrules.PushRule {
		return &pushrules.PushRule{
			RuleID:     ruleID,
			Enabled:    true,
			Actions:    pushrules.PushActionArray{},
			Conditions: []*pushrules.PushCondition{{Kind: pushrules.KindEventMatch, Key: "room_id", Pattern: ptr.Ptr(string(roomID))}},
		}
	}
	roomRule := func(actions pushrules.PushActionArray, enabled bool) pushrules.PushRuleMap {
		return pushrules.PushRuleMap{Map: map[string]*pushrules.PushRule{
			string(room): {RuleID: string(room), Enabled: enabled, Actions: actions},
		}}
	}

	tests := []struct {
		name string
		rs   *pushrules.PushRuleset
		want state.RoomNotifyLevel
	}{
		{"no rules", nil, state.RoomNotifyDefault},
		{"empty ruleset", &pushrules.PushRuleset{}, state.RoomNotifyDefault},
		{"room rule with notify", &pushrules.PushRuleset{Room: roomRule(notify, true)}, state.RoomNotifyAll},
		{"room rule without notify is mentions", &pushrules.PushRuleset{Room: roomRule(pushrules.PushActionArray{}, true)}, state.RoomNotifyMentions},
		{"disabled room rule", &pushrules.PushRuleset{Room: roomRule(notify, false)}, state.RoomNotifyDefault},
		{"mute override", &pushrules.PushRuleset{Override: pushrules.PushRuleArray{muteRule(string(room), room)}}, state.RoomNotifyMute},
		{"mute override wins over room rule", &pushrules.PushRuleset{
			Override: pushrules.PushRuleArray{muteRule(string(room), room)},
			Room:     roomRule(notify, true),
		}, state.RoomNotifyMute},
		{"other room's mute", &pushrules.PushRuleset{Override: pushrules.PushRuleArray{muteRule(string(other), other)}}, state.RoomNotifyDefault},
		{"override named after room without room condition", &pushrules.PushRuleset{Override: pushrules.PushRuleArray{
			{RuleID: string(room), Enabled: true, Actions: pushrules.PushActionArray{}},
		}}, state.RoomNotifyDefault},
		{"override with notify", &pushrules.PushRuleset{Override: pushrules.PushRuleArray{
			func() *pushrules.PushRule { r := muteRule(string(room), room); r.Actions = notify; return r }(),
		}}, state.RoomNotifyDefault},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := roomNotifyLevel(tt.rs, room); got != tt.want {
				t.Fatalf("roomNotifyLevel = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestSetRoomNotifyLevelReloadsPushRulesSurvivesSync(t *testing.T) {
	const room = id.RoomID("!a:example.org")

	var mu sync.Mutex
	roomRules := map[string]pushrules.PushActionArray{}
	getCount := 0

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodPut && r.URL.Path == "/_matrix/client/v3/pushrules/global/room/"+string(room):
			var req struct {
				Actions pushrules.PushActionArray `json:"actions"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode put room rule: %v", err)
			}
			roomRules[string(room)] = req.Actions
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{}"))
		case r.Method == http.MethodDelete && r.URL.Path == "/_matrix/client/v3/pushrules/global/override/"+string(room):
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"not found"}`))
		case r.Method == http.MethodGet && (r.URL.Path == "/_matrix/client/v3/pushrules/global/" || r.URL.Path == "/_matrix/client/v3/pushrules/global"):
			getCount++
			var rules []map[string]any
			for rid, actions := range roomRules {
				if actions == nil {
					actions = pushrules.PushActionArray{}
				}
				rules = append(rules, map[string]any{
					"rule_id": rid,
					"enabled": true,
					"default": false,
					"actions": actions,
				})
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"override":  []any{},
				"content":   []any{},
				"room":      rules,
				"sender":    []any{},
				"underride": []any{},
			})
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	hi := &hicli.HiClient{Client: cli}
	hi.PushRules.Store(&pushrules.PushRuleset{})

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[room] = &state.Room{ID: room, Name: "General", NotifyLevel: state.RoomNotifyDefault}
	})
	notified := 0
	svc := &Service{
		store:  st,
		client: hi,
		onChange: func() {
			notified++
		},
	}

	if err := svc.SetRoomNotifyLevel(context.Background(), room, state.RoomNotifyMentions); err != nil {
		t.Fatalf("SetRoomNotifyLevel: %v", err)
	}
	if getCount != 1 {
		t.Fatalf("GET /pushrules count = %d, want 1", getCount)
	}
	if notified == 0 {
		t.Fatal("expected onChange notification after SetRoomNotifyLevel")
	}

	// A subsequent sync event touching this room (without m.push_rules) must not
	// overwrite NotifyLevel back to the old value.
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			room: {},
		},
	})
	var got state.RoomNotifyLevel
	st.WithRLock(func(s *state.Store) {
		got = s.Rooms[room].NotifyLevel
	})
	if got != state.RoomNotifyMentions {
		t.Fatalf("NotifyLevel after room sync = %d, want %d", got, state.RoomNotifyMentions)
	}
}
