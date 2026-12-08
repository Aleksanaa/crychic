// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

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
			Conditions: []*pushrules.PushCondition{{Kind: pushrules.KindEventMatch, Key: "room_id", Pattern: string(roomID)}},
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
