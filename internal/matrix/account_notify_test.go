// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/pushrules"
)

func testRule(typ pushrules.PushRuleType, id string, enabled bool, actions pushrules.PushActionArray) *pushrules.PushRule {
	return &pushrules.PushRule{Type: typ, RuleID: id, Enabled: enabled, Actions: actions}
}

// defaultRuleset is the spec's default rules that the settings touch, with a
// keyword, as a fresh account has them.
func defaultRuleset() *pushrules.PushRuleset {
	o, c, u := pushrules.OverrideRule, pushrules.ContentRule, pushrules.UnderrideRule
	keyword := testRule(c, "crychic", true, notifyActions(true, true, true))
	keyword.Pattern = "crychic"
	return &pushrules.PushRuleset{
		Override: pushrules.PushRuleArray{
			testRule(o, ruleMaster, false, pushrules.PushActionArray{}),
			testRule(o, ruleInvite, true, notifyActions(true, true, false)),
			testRule(o, ruleIsUserMention, true, notifyActions(true, true, true)),
			testRule(o, ruleContainsName, true, notifyActions(true, true, true)),
			testRule(o, ruleIsRoomMention, true, notifyActions(true, false, true)),
			testRule(o, ruleRoomNotif, true, notifyActions(true, false, true)),
		},
		Content: pushrules.PushRuleArray{
			testRule(c, ruleContainsUserName, true, notifyActions(true, true, true)),
			keyword,
		},
		Underride: pushrules.PushRuleArray{
			testRule(u, ruleDM, true, notifyActions(true, true, false)),
			testRule(u, ruleEncryptedDM, true, notifyActions(true, true, false)),
			testRule(u, ruleMessage, true, notifyActions(true, false, false)),
			testRule(u, ruleEncrypted, true, notifyActions(true, false, false)),
		},
	}
}

func TestAccountNotifySettingsReadsDefaults(t *testing.T) {
	got := accountNotifySettings(defaultRuleset())
	want := AccountNotifySettings{
		GroupsAll: true, DMsAll: true, UserMentions: true, RoomMentions: true, Invites: true,
		SoundDMs: true, SoundMentions: true, KeywordsOn: true, Keywords: []string{"crychic"},
	}
	if got.Muted != want.Muted || got.GroupsAll != want.GroupsAll || got.DMsAll != want.DMsAll ||
		got.UserMentions != want.UserMentions || got.RoomMentions != want.RoomMentions || got.Invites != want.Invites ||
		got.SoundDMs != want.SoundDMs || got.SoundMentions != want.SoundMentions || got.KeywordsOn != want.KeywordsOn ||
		!slices.Equal(got.Keywords, want.Keywords) {
		t.Fatalf("settings = %+v, want %+v", got, want)
	}
}

func TestAccountNotifyChangesNothingWhenUnchanged(t *testing.T) {
	rs := defaultRuleset()
	if changes := accountNotifyChanges(rs, accountNotifySettings(rs)); len(changes) != 0 {
		for _, c := range changes {
			t.Errorf("unexpected change to %s", c.rule.RuleID)
		}
	}
}

func changedRules(changes []pushRuleChange) []string {
	var ids []string
	for _, c := range changes {
		ids = append(ids, c.rule.RuleID)
	}
	slices.Sort(ids)
	return ids
}

func TestAccountNotifyChanges(t *testing.T) {
	tests := []struct {
		name string
		edit func(*AccountNotifySettings)
		want []string
	}{
		{"mute account", func(s *AccountNotifySettings) { s.Muted = true }, []string{ruleMaster}},
		{"groups to mentions", func(s *AccountNotifySettings) { s.GroupsAll = false }, []string{ruleEncrypted, ruleMessage}},
		{"dms to mentions", func(s *AccountNotifySettings) { s.DMsAll = false }, []string{ruleEncryptedDM, ruleDM}},
		{"dm sound off", func(s *AccountNotifySettings) { s.SoundDMs = false }, []string{ruleInvite, ruleEncryptedDM, ruleDM}},
		{"mention sound off", func(s *AccountNotifySettings) { s.SoundMentions = false },
			[]string{"crychic", ruleContainsName, ruleContainsUserName, ruleIsUserMention}},
		{"room mentions off", func(s *AccountNotifySettings) { s.RoomMentions = false }, []string{ruleIsRoomMention, ruleRoomNotif}},
		{"keywords off", func(s *AccountNotifySettings) { s.KeywordsOn = false }, []string{"crychic"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rs := defaultRuleset()
			next := accountNotifySettings(rs)
			tt.edit(&next)
			want := slices.Clone(tt.want)
			slices.Sort(want)
			if got := changedRules(accountNotifyChanges(rs, next)); !slices.Equal(got, want) {
				t.Fatalf("changed %v, want %v", got, want)
			}
		})
	}
}

func TestAccountNotifyChangesRoundTrip(t *testing.T) {
	rs := defaultRuleset()
	next := accountNotifySettings(rs)
	next.GroupsAll, next.SoundDMs, next.UserMentions = false, false, false
	for _, c := range accountNotifyChanges(rs, next) {
		if c.actions != nil {
			c.rule.Actions = c.actions
		}
		if c.enabled != nil {
			c.rule.Enabled = *c.enabled
		}
	}
	got := accountNotifySettings(rs)
	if got.GroupsAll || got.SoundDMs || got.UserMentions || !got.DMsAll {
		t.Fatalf("read back %+v after writing %+v", got, next)
	}
}

func TestValidNotifyKeyword(t *testing.T) {
	for kw, want := range map[string]bool{"crychic": true, "": false, "a/b": false, "a\\b": false} {
		if got := ValidNotifyKeyword(kw); got != want {
			t.Errorf("ValidNotifyKeyword(%q) = %v, want %v", kw, got, want)
		}
	}
}
