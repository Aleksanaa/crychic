// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"crychic/internal/state"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestParseSlashCommand(t *testing.T) {
	if name, args, ok := ParseSlashCommand("/me waves hello"); !ok || name != "me" || args != "waves hello" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if name, args, ok := ParseSlashCommand("/LEAVE"); !ok || name != "leave" || args != "" {
		t.Fatalf("got (%q, %q, %v)", name, args, ok)
	}
	if _, _, ok := ParseSlashCommand("//escaped slash"); ok {
		t.Fatalf("expected double-slash to not be parsed as command")
	}
	if _, _, ok := ParseSlashCommand("hello /me"); ok {
		t.Fatalf("expected mid-message slash to not be parsed as command")
	}
}

func TestRelatesTo(t *testing.T) {
	s := &Service{store: state.NewStore()}
	rid := id.RoomID("!r:example.org")
	bob := &state.ReplyRef{EventID: "$orig", Sender: "@bob:example.org"}

	if rel, m := s.relatesTo(rid, Relation{}); rel != nil || m != nil {
		t.Fatalf("expected no relation without a target, got %+v %+v", rel, m)
	}
	rel, m := s.relatesTo(rid, ReplyRelation(bob))
	if rel == nil || rel.Type != "" || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$orig" {
		t.Fatalf("expected m.in_reply_to $orig, got %+v", rel)
	}
	if m == nil || len(m.UserIDs) != 1 || m.UserIDs[0] != "@bob:example.org" || m.Room {
		t.Fatalf("expected mention of replied-to sender only, got %+v", m)
	}
	if _, m := s.relatesTo(rid, ReplyRelation(&state.ReplyRef{EventID: "$orig"})); m != nil {
		t.Fatalf("expected no mentions without a known sender, got %+v", m)
	}

	// A plain thread message falls back to a reply to the thread's latest event.
	s.store.WithLock(func(st *state.Store) {
		st.OpenThreadLocked(rid, "$root")
		st.UpsertMessageLocked(rid, &state.Message{EventID: "$a", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(1, 0)})
		st.UpsertMessageLocked(rid, &state.Message{EventID: "~pending", RoomID: rid, ThreadRoot: "$root", Timestamp: time.Unix(2, 0), IsPending: true})
	})
	rel, m = s.relatesTo(rid, Relation{Thread: "$root"})
	if rel == nil || rel.Type != event.RelThread || rel.EventID != "$root" || !rel.IsFallingBack || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$a" || m != nil {
		t.Fatalf("thread fallback = %+v %+v, want m.thread $root falling back to $a", rel, m)
	}
	// A reply inside a thread is a real reply.
	rel, m = s.relatesTo(rid, Relation{Thread: "$root", ReplyTo: bob})
	if rel == nil || rel.Type != event.RelThread || rel.IsFallingBack || rel.InReplyTo == nil || rel.InReplyTo.EventID != "$orig" || m == nil {
		t.Fatalf("thread reply = %+v %+v, want m.thread $root replying to $orig", rel, m)
	}
}

func TestBuildHTMLContent(t *testing.T) {
	html := "<b>bold</b>\n<a href=\"https://matrix.to/#/@alice:example.org\">Alice</a> *not md*"
	c := BuildHTMLContent(html)
	if c.MsgType != event.MsgText || c.Format != event.FormatHTML {
		t.Fatalf("got msgtype %q format %q", c.MsgType, c.Format)
	}
	if c.FormattedBody != html {
		t.Fatalf("formatted body changed: %q", c.FormattedBody)
	}
	if c.Body == "" || c.Body == html {
		t.Fatalf("expected plain-text body derived from HTML, got %q", c.Body)
	}
	if c.Mentions == nil || len(c.Mentions.UserIDs) != 1 || c.Mentions.UserIDs[0] != id.UserID("@alice:example.org") {
		t.Fatalf("expected mention of @alice:example.org, got %+v", c.Mentions)
	}

	img := `<img data-mx-emoticon src="mxc://example.org/abc" alt="">`
	if got := BuildHTMLContent(img).Body; got != img {
		t.Fatalf("expected raw HTML body fallback when text is empty, got %q", got)
	}
}

func TestParseRawMessageContent(t *testing.T) {
	raw := "{\n  \"body\": \"测试\",\n  \"m.mentions\": {},\n  \"msgtype\": \"m.notice\"\n}"
	got, err := ParseRawMessageContent(raw)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(got) != raw {
		t.Fatalf("content changed: %s", got)
	}
	for _, bad := range []string{"", "   ", "null", "[1]", "\"text\"", "{\"body\":", "not json"} {
		if _, err := ParseRawMessageContent(bad); err == nil {
			t.Fatalf("expected error for %q", bad)
		}
	}
}

func TestFilterSlashCommands(t *testing.T) {
	all := FilterSlashCommands("")
	if len(all) != len(SlashCommands) {
		t.Fatalf("empty query returned %d, want %d", len(all), len(SlashCommands))
	}
	res := FilterSlashCommands("ki")
	if len(res) == 0 || res[0].Name != "kick" {
		t.Fatalf("expected kick first for query 'ki', got %+v", res)
	}
	res2 := FilterSlashCommands("ban")
	if len(res2) < 2 || res2[0].Name != "ban" {
		t.Fatalf("expected prefix 'ban' before substring 'unban', got %+v", res2)
	}
}
