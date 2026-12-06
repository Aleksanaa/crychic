// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseMatrixUserLink(t *testing.T) {
	cases := []struct {
		url  string
		want id.UserID
		ok   bool
	}{
		{"https://matrix.to/#/@alice:example.org", "@alice:example.org", true},
		{"https://matrix.to/#/%40bob_1:example.org?via=example.org", "@bob_1:example.org", true},
		{"matrix:u/carol:example.org", "@carol:example.org", true},
		{"https://matrix.to/#/!room:example.org", "", false},
		{"https://example.org/@alice:example.org", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseMatrixUserLink(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseMatrixUserLink(%q) = (%q, %v), want (%q, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestBuildTextContentWithMentions(t *testing.T) {
	members := []state.Member{
		{UserID: "@alice_1:example.org", DisplayName: "Alice"},
	}
	c := BuildTextContentFull("hey @alice_1:example.org, check this!", true, nil, members)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format for mention, got %q", c.Format)
	}
	if !strings.Contains(c.FormattedBody, `<a href="https://matrix.to/#/@alice_1:example.org">Alice</a>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}
	if c.Mentions == nil || len(c.Mentions.UserIDs) != 1 || c.Mentions.UserIDs[0] != "@alice_1:example.org" {
		t.Fatalf("expected m.mentions.user_ids to contain @alice_1:example.org, got %+v", c.Mentions)
	}

	// Emails and inline code must NOT trigger mentions.
	plain := BuildTextContentFull("email test@example.org or `@alice_1:example.org`", true, nil, members)
	if plain.Mentions != nil && len(plain.Mentions.UserIDs) > 0 {
		t.Fatalf("expected no mentions for email/code, got %+v", plain.Mentions)
	}
}

func TestParseMatrixRoomLink(t *testing.T) {
	cases := []struct {
		url  string
		want string
		ok   bool
	}{
		{"https://matrix.to/#/#general:example.org", "#general:example.org", true},
		{"https://matrix.to/#/%23my_space%3Afoo.bar?via=foo.bar", "#my_space:foo.bar", true},
		{"https://matrix.to/#/!room123:example.org", "!room123:example.org", true},
		{"https://matrix.to/#/%21room123%3Aexample.org?via=example.org", "!room123:example.org", true},
		{"matrix:r/nixos:nixos.org", "#nixos:nixos.org", true},
		{"matrix:roomid/abc123:example.org", "!abc123:example.org", true},
		// Event/message links must NOT match as room pills.
		{"https://matrix.to/#/!room123:example.org/$event1", "", false},
		{"matrix:r/nixos:nixos.org/e/event1", "", false},
		// User links and external URLs must NOT match.
		{"https://matrix.to/#/@alice:example.org", "", false},
		{"https://example.org/#section:1", "", false},
	}
	for _, tc := range cases {
		got, ok := ParseMatrixRoomLink(tc.url)
		if ok != tc.ok || got != tc.want {
			t.Errorf("ParseMatrixRoomLink(%q) = (%q, %v), want (%q, %v)", tc.url, got, ok, tc.want, tc.ok)
		}
	}
}

func TestSplitBareRoomAliasesAndMarkdown(t *testing.T) {
	segs := SplitBareRoomAliases("Join #general_chat:foo.bar, or (#space:example.org)!")
	var aliases []string
	for _, s := range segs {
		if s.Alias != "" {
			aliases = append(aliases, s.Alias)
		}
	}
	if len(aliases) != 2 || aliases[0] != "#general_chat:foo.bar" || aliases[1] != "#space:example.org" {
		t.Fatalf("unexpected bare room aliases: %+v (segs=%+v)", aliases, segs)
	}

	c := BuildTextContentFull("See #general_chat:foo.bar and `#code:foo.bar`", true, nil, nil)
	if c.Format != event.FormatHTML {
		t.Fatalf("expected HTML format for room alias, got %q", c.Format)
	}
	if !strings.Contains(c.FormattedBody, `<a href="https://matrix.to/#/#general_chat:foo.bar">#general_chat:foo.bar</a>`) {
		t.Fatalf("unexpected formatted body: %q", c.FormattedBody)
	}
	if strings.Contains(c.FormattedBody, `https://matrix.to/#/#code:foo.bar`) {
		t.Fatalf("code span room alias must not be linkified: %q", c.FormattedBody)
	}
}
