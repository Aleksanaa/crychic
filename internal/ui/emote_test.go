// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestEmoteDocumentPrefixesSenderPill(t *testing.T) {
	m := &state.Message{
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		MsgType:    string(event.MsgEmote),
		Body:       "waves",
	}
	if !usesRichMessageBody(m) {
		t.Fatal("emote must use the rich body so the sender pill renders")
	}
	actor := textview.Custom{
		Name:       "mx_emote_actor",
		Text:       "Alice",
		Attributes: map[string]string{"user_id": "@alice:example.org"},
	}

	doc := emoteDocument("* "+pillTokenA+" "+emoteActionToken, messageEmoteActor(locales.In("en"), m), plainTextLinksDocument(m.Body))
	want := []textview.Block{textview.Paragraph{Content: []textview.Inline{
		textview.Text{Text: "* "}, actor, textview.Text{Text: " "}, textview.Text{Text: "waves"},
	}}}
	if !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatalf("blocks = %#v", doc.Blocks)
	}

	// Action before actor, and a body that does not start with a paragraph.
	src := textview.Document{Blocks: []textview.Block{textview.CodeBlock{Code: "x"}}}
	doc = emoteDocument(emoteActionToken+" ("+pillTokenA+")", messageEmoteActor(locales.In("en"), m), src)
	want = []textview.Block{
		textview.CodeBlock{Code: "x"},
		textview.Paragraph{Content: []textview.Inline{
			textview.Text{Text: " ("}, actor, textview.Text{Text: ")"},
		}},
	}
	if !reflect.DeepEqual(doc.Blocks, want) {
		t.Fatalf("blocks = %#v", doc.Blocks)
	}
	if len(src.Blocks) != 1 {
		t.Fatal("emoteDocument must not mutate its input")
	}
}

func TestNoticeFontStyle(t *testing.T) {
	if got := noticeFontStyle(&state.Message{MsgType: string(event.MsgNotice)}); got != core.FontStyleItalic {
		t.Fatalf("m.notice style = %v, want italic", got)
	}
	if got := noticeFontStyle(&state.Message{MsgType: string(event.MsgText)}); got != core.FontStyleNormal {
		t.Fatalf("m.text style = %v, want normal", got)
	}
}

func TestEmoteRowsStartTheirOwnGroup(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!emote:example.org")
	alice := id.UserID("@alice:example.org")
	msg := func(evID id.EventID, sec int, msgType event.MessageType) *state.Message {
		return &state.Message{EventID: evID, RoomID: rid, Sender: alice, Timestamp: t0.Add(time.Duration(sec) * time.Second), MsgType: string(msgType), Body: "x"}
	}
	raw := []*state.Message{
		msg("$a", 0, event.MsgText),
		msg("$b", 1, event.MsgEmote),   // follow-up: compact under $a
		msg("$c", 200, event.MsgEmote), // new head without a header
		msg("$d", 201, event.MsgText),  // must not group under the emote head
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	wantCompact := []bool{false, true, false, false}
	wantHead := []int{0, 0, 2, 3}
	for i, r := range m.Rows {
		if r.Compact != wantCompact[i] || r.GroupHead != wantHead[i] {
			t.Errorf("row %d: compact=%v head=%d, want %v %d", i, r.Compact, r.GroupHead, wantCompact[i], wantHead[i])
		}
	}
	if e, txt := estimateChatRowHeight(m.Rows[2], 600), estimateChatRowHeight(m.Rows[3], 600); e >= txt {
		t.Errorf("headerless emote estimate %v should be below the headed row's %v", e, txt)
	}
}
