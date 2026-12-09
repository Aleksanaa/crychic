// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/state"
)

// AccountNotifySettings are the account's notification settings that every
// device shares, read from and written to the standard push rules the way
// Element's notification settings do, so both clients show the same values.
type AccountNotifySettings struct {
	Muted         bool
	GroupsAll     bool
	DMsAll        bool
	UserMentions  bool
	RoomMentions  bool
	Invites       bool
	SoundDMs      bool
	SoundMentions bool
	KeywordsOn    bool
	Keywords      []string
}

const (
	ruleMaster             = ".m.rule.master"
	ruleMessage            = ".m.rule.message"
	ruleEncrypted          = ".m.rule.encrypted"
	ruleDM                 = ".m.rule.room_one_to_one"
	ruleEncryptedDM        = ".m.rule.encrypted_room_one_to_one"
	ruleInvite             = ".m.rule.invite_for_me"
	ruleIsUserMention      = ".m.rule.is_user_mention"
	ruleContainsName       = ".m.rule.contains_display_name"
	ruleContainsUserName   = ".m.rule.contains_user_name"
	ruleIsRoomMention      = ".m.rule.is_room_mention"
	ruleRoomNotif          = ".m.rule.roomnotif"
	pushRuleSoundDefault   = "default"
	keywordRuleIDForbidden = "/\\"
)

var (
	userMentionRules = []string{ruleIsUserMention, ruleContainsUserName, ruleContainsName}
	roomMentionRules = []string{ruleIsRoomMention, ruleRoomNotif}
	dmRules          = []string{ruleDM, ruleEncryptedDM}
	groupRules       = []string{ruleMessage, ruleEncrypted}
)

// AccountNotifySettings reads the account's shared notification settings.
func (s *Service) AccountNotifySettings() AccountNotifySettings {
	if s.client == nil {
		return AccountNotifySettings{}
	}
	return accountNotifySettings(s.client.PushRules.Load())
}

func accountNotifySettings(rs *pushrules.PushRuleset) AccountNotifySettings {
	if rs == nil {
		return AccountNotifySettings{}
	}
	keywords := keywordRules(rs)
	out := AccountNotifySettings{
		GroupsAll:     rulesNotify(rs, groupRules),
		DMsAll:        rulesNotify(rs, dmRules),
		UserMentions:  rulesNotify(rs, userMentionRules),
		RoomMentions:  rulesNotify(rs, roomMentionRules),
		Invites:       rulesNotify(rs, []string{ruleInvite}),
		SoundDMs:      rulesSound(rs, dmRules),
		SoundMentions: rulesSound(rs, userMentionRules),
		KeywordsOn:    slices.ContainsFunc(keywords, func(r *pushrules.PushRule) bool { return r.Enabled && r.Actions.Should().Notify }),
	}
	if master := findPushRule(rs, ruleMaster); master != nil {
		out.Muted = master.Enabled
	}
	for _, r := range keywords {
		out.Keywords = append(out.Keywords, r.Pattern)
	}
	return out
}

func findPushRule(rs *pushrules.PushRuleset, ruleID string) *pushrules.PushRule {
	for _, list := range []pushrules.PushRuleArray{rs.Override, rs.Content, rs.Underride} {
		for _, r := range list {
			if r != nil && r.RuleID == ruleID {
				return r
			}
		}
	}
	return nil
}

// keywordRules are the user's own content rules, which name keywords.
func keywordRules(rs *pushrules.PushRuleset) []*pushrules.PushRule {
	var out []*pushrules.PushRule
	for _, r := range rs.Content {
		if r != nil && !strings.HasPrefix(r.RuleID, ".") {
			out = append(out, r)
		}
	}
	return out
}

func rulesNotify(rs *pushrules.PushRuleset, ids []string) bool {
	for _, id := range ids {
		if r := findPushRule(rs, id); r != nil && r.Enabled && r.Actions.Should().Notify {
			return true
		}
	}
	return false
}

func rulesSound(rs *pushrules.PushRuleset, ids []string) bool {
	for _, id := range ids {
		if r := findPushRule(rs, id); r != nil && r.Enabled {
			if should := r.Actions.Should(); should.Notify && should.PlaySound {
				return true
			}
		}
	}
	return false
}

func notifyActions(notify, sound, highlight bool) pushrules.PushActionArray {
	if !notify {
		return pushrules.PushActionArray{}
	}
	actions := pushrules.PushActionArray{{Action: pushrules.ActionNotify}}
	if sound {
		actions = append(actions, &pushrules.PushAction{Action: pushrules.ActionSetTweak, Tweak: pushrules.TweakSound, Value: pushRuleSoundDefault})
	}
	if highlight {
		actions = append(actions, &pushrules.PushAction{Action: pushrules.ActionSetTweak, Tweak: pushrules.TweakHighlight})
	}
	return actions
}

// pushRuleChange is one rule's wanted state; nil fields are left alone.
type pushRuleChange struct {
	rule    *pushrules.PushRule
	enabled *bool
	actions pushrules.PushActionArray
}

func (c pushRuleChange) needed() bool {
	if c.enabled != nil && *c.enabled != c.rule.Enabled {
		return true
	}
	if c.actions == nil {
		return false
	}
	have, want := c.rule.Actions.Should(), c.actions.Should()
	return have.Notify != want.Notify || have.Highlight != want.Highlight || have.PlaySound != want.PlaySound
}

// accountNotifyChanges lists the standard and keyword rules that differ from
// next. Rules the server lacks are skipped rather than created.
func accountNotifyChanges(rs *pushrules.PushRuleset, next AccountNotifySettings) []pushRuleChange {
	on := true
	var changes []pushRuleChange
	add := func(ids []string, enabled *bool, actions pushrules.PushActionArray) {
		for _, id := range ids {
			r := findPushRule(rs, id)
			if r == nil {
				continue
			}
			if c := (pushRuleChange{rule: r, enabled: enabled, actions: actions}); c.needed() {
				changes = append(changes, c)
			}
		}
	}
	muted := next.Muted
	add([]string{ruleMaster}, &muted, nil)
	add(groupRules, &on, notifyActions(next.GroupsAll, false, false))
	add(dmRules, &on, notifyActions(next.DMsAll, next.SoundDMs, false))
	invites := next.Invites
	add([]string{ruleInvite}, &invites, notifyActions(true, next.SoundDMs, false))
	add(userMentionRules, &on, notifyActions(next.UserMentions, next.SoundMentions, true))
	add(roomMentionRules, &on, notifyActions(next.RoomMentions, false, true))
	keywordsOn := next.KeywordsOn
	for _, r := range keywordRules(rs) {
		if c := (pushRuleChange{rule: r, enabled: &keywordsOn, actions: notifyActions(true, next.SoundMentions, true)}); c.needed() {
			changes = append(changes, c)
		}
	}
	return changes
}

// SetAccountNotifySettings writes next's switches to the push rules, one
// rule at a time so that other clients' unrelated changes stay. Keywords
// are changed with AddNotifyKeyword and RemoveNotifyKeyword.
func (s *Service) SetAccountNotifySettings(ctx context.Context, next AccountNotifySettings) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.pushRulesMu.Lock()
	defer s.pushRulesMu.Unlock()
	rs := s.client.PushRules.Load()
	if rs == nil {
		return ErrNotifyRulesNotLoaded
	}
	cli := s.client.Client
	for _, c := range accountNotifyChanges(rs, next) {
		if c.actions != nil {
			if err := cli.PutPushRuleActions(ctx, "global", c.rule.Type, c.rule.RuleID, c.actions); err != nil {
				return err
			}
		}
		if c.enabled != nil && *c.enabled != c.rule.Enabled {
			if err := cli.SetPushRuleEnabled(ctx, "global", c.rule.Type, c.rule.RuleID, *c.enabled); err != nil {
				return err
			}
		}
	}
	s.reloadPushRules(ctx)
	return nil
}

// ValidNotifyKeyword reports whether keyword can name a keyword rule: rule
// IDs are path segments, so slashes are refused.
func ValidNotifyKeyword(keyword string) bool {
	return keyword != "" && !strings.ContainsAny(keyword, keywordRuleIDForbidden)
}

// AddNotifyKeyword adds a keyword that notifies like a mention.
func (s *Service) AddNotifyKeyword(ctx context.Context, keyword string) error {
	keyword = strings.TrimSpace(keyword)
	if !ValidNotifyKeyword(keyword) {
		return ErrNotifyKeywordSlash
	}
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.pushRulesMu.Lock()
	defer s.pushRulesMu.Unlock()
	cur := accountNotifySettings(s.client.PushRules.Load())
	if slices.Contains(cur.Keywords, keyword) {
		return nil
	}
	cli := s.client.Client
	err := cli.PutPushRule(ctx, "global", pushrules.ContentRule, keyword, &mautrix.ReqPutPushRule{
		Actions: notifyActions(true, cur.SoundMentions, true),
		Pattern: keyword,
	})
	if err == nil && len(cur.Keywords) > 0 && !cur.KeywordsOn {
		err = cli.SetPushRuleEnabled(ctx, "global", pushrules.ContentRule, keyword, false)
	}
	if err != nil {
		return err
	}
	s.reloadPushRules(ctx)
	return nil
}

// RemoveNotifyKeyword removes a keyword rule.
func (s *Service) RemoveNotifyKeyword(ctx context.Context, keyword string) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.pushRulesMu.Lock()
	defer s.pushRulesMu.Unlock()
	rs := s.client.PushRules.Load()
	if rs == nil {
		return ErrNotifyRulesNotLoaded
	}
	for _, r := range keywordRules(rs) {
		if r.Pattern == keyword {
			if err := deletePushRuleIfPresent(ctx, s.client.Client, pushrules.ContentRule, r.RuleID); err != nil {
				return err
			}
		}
	}
	s.reloadPushRules(ctx)
	return nil
}

// reloadPushRules fetches the push rules after a write, so the settings show
// the result without waiting for the sync that echoes it.
func (s *Service) reloadPushRules(ctx context.Context) {
	if s.client == nil {
		return
	}
	before := s.client.PushRules.Load()
	s.client.LoadPushRules(ctx)
	if rs := s.client.PushRules.Load(); rs != nil && rs != before {
		s.store.WithLock(func(st *state.Store) {
			for roomID, r := range st.Rooms {
				r.NotifyLevel = roomNotifyLevel(rs, roomID)
			}
		})
	}
	s.notify()
}
