// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestReplyPreviewFollowsLoadedTarget(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	base := time.Unix(1_700_000_000, 0)
	target := &state.Message{EventID: "$a", RoomID: rid, Sender: "@a:example.org", Timestamp: base, Body: "before"}
	reply := &state.Message{
		EventID: "$b", RoomID: rid, Sender: "@b:example.org", Timestamp: base.Add(time.Second), Body: "re",
		ReplyTo: &state.ReplyRef{EventID: "$a", Sender: "@a:example.org", Snippet: "before", Resolved: true},
	}
	raw := []*state.Message{target, reply}
	replySnap := func() chatRowSnapshot {
		m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
		return snapshotChatRow(m.Rows[m.EventToRow["$b"]])
	}

	before := replySnap()
	target.Body = "after"
	target.IsEdited = true
	edited := replySnap()
	if got := edited.Msg.ReplyTo.Snippet; got != "after" {
		t.Fatalf("reply snippet after edit = %q, want %q", got, "after")
	}
	if chatRowSnapshotEqual(before, edited) {
		t.Fatal("editing the replied-to message does not change the reply row snapshot")
	}
	if reply.ReplyTo.Snippet != "before" {
		t.Fatal("building the model rewrote the stored reply")
	}

	target.IsRedacted = true
	target.Body = ""
	if got := replySnap().Msg.ReplyTo; !got.IsRedacted || got.Snippet != "" {
		t.Fatalf("reply after redaction = %+v, want redacted without snippet", got)
	}

	raw = []*state.Message{reply}
	if got := replySnap().Msg.ReplyTo.Snippet; got != "before" {
		t.Fatalf("reply snippet without loaded target = %q, want the stored %q", got, "before")
	}
}
