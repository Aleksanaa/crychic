// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/state"
)

// Room notification levels use Element's push rule encoding so that every
// client shows the same level: an override rule named after the room with a
// single room_id condition and no notify action mutes it; a room rule with
// notify (and a sound, which Element needs to tell it from the default)
// notifies on all messages; a room rule without notify leaves only the
// mention and keyword rules, which are evaluated before room rules.

// roomNotifyLevel reads roomID's notification level from rs.
func roomNotifyLevel(rs *pushrules.PushRuleset, roomID id.RoomID) state.RoomNotifyLevel {
	if rs == nil || roomID == "" {
		return state.RoomNotifyDefault
	}
	for _, rule := range rs.Override {
		if isRoomMuteRule(rule, roomID) {
			return state.RoomNotifyMute
		}
	}
	rule := rs.Room.Map[string(roomID)]
	switch {
	case rule == nil || !rule.Enabled:
		return state.RoomNotifyDefault
	case rule.Actions.Should().Notify:
		return state.RoomNotifyAll
	default:
		return state.RoomNotifyMentions
	}
}

func isRoomMuteRule(rule *pushrules.PushRule, roomID id.RoomID) bool {
	if rule == nil || !rule.Enabled || rule.RuleID != string(roomID) || rule.Actions.Should().Notify {
		return false
	}
	if len(rule.Conditions) != 1 {
		return false
	}
	cond := rule.Conditions[0]
	return cond != nil && cond.Kind == pushrules.KindEventMatch && cond.Key == "room_id" && cond.Pattern != nil && *cond.Pattern == string(roomID)
}

// SetRoomNotifyLevel writes roomID's notification level to the account's push
// rules. The room rule is written before the mute rule is removed, so a
// failure in between leaves the room muted instead of notifying.
func (s *Service) SetRoomNotifyLevel(ctx context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return ErrClientUnavailable
	}
	s.pushRulesMu.Lock()
	defer s.pushRulesMu.Unlock()
	cli := s.client.Client
	rid := string(roomID)
	var err error
	if level == state.RoomNotifyMute {
		err = cli.PutPushRule(ctx, "global", pushrules.OverrideRule, rid, &mautrix.ReqPutPushRule{
			Actions:    []*pushrules.PushAction{},
			Conditions: []*pushrules.PushCondition{{Kind: pushrules.KindEventMatch, Key: "room_id", Pattern: &rid}},
		})
	} else {
		err = writeRoomRule(ctx, cli, rid, level)
		if err == nil {
			err = deletePushRuleIfPresent(ctx, cli, pushrules.OverrideRule, rid)
		}
	}
	if err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.NotifyLevel = level
		}
	})
	s.reloadPushRules(ctx)
	return nil
}

// writeRoomRule sets the room rule for an unmuted level.
func writeRoomRule(ctx context.Context, cli *mautrix.Client, rid string, level state.RoomNotifyLevel) error {
	switch level {
	case state.RoomNotifyDefault:
		return deletePushRuleIfPresent(ctx, cli, pushrules.RoomRule, rid)
	case state.RoomNotifyAll:
		return cli.PutPushRule(ctx, "global", pushrules.RoomRule, rid, &mautrix.ReqPutPushRule{
			Actions: []*pushrules.PushAction{
				{Action: pushrules.ActionNotify},
				{Action: pushrules.ActionSetTweak, Tweak: pushrules.TweakSound, Value: "default"},
			},
		})
	case state.RoomNotifyMentions:
		return cli.PutPushRule(ctx, "global", pushrules.RoomRule, rid, &mautrix.ReqPutPushRule{
			Actions: []*pushrules.PushAction{},
		})
	default:
		return fmt.Errorf("unknown notification level %d", level)
	}
}

func deletePushRuleIfPresent(ctx context.Context, cli *mautrix.Client, kind pushrules.PushRuleType, ruleID string) error {
	err := cli.DeletePushRule(ctx, "global", kind, ruleID)
	if errors.Is(err, mautrix.MNotFound) {
		return nil
	}
	return err
}
