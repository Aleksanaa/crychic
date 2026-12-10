// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestThreadSummaryRow(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	base := time.Unix(1_700_000_000, 0)
	raw := []*state.Message{
		{EventID: "$root", RoomID: rid, Sender: "@a:example.org", Timestamp: base, Body: "root"},
		{EventID: "$next", RoomID: rid, Sender: "@a:example.org", Timestamp: base.Add(time.Second), Body: "next"},
	}
	sum := state.ThreadSummary{Count: 2, Latest: state.ReplyRef{EventID: "$r2", SenderName: "Bob", Snippet: "hi"}}
	model := buildChatTimelineModel(chatTimelineSource{
		RoomID:  rid,
		Raw:     raw,
		Threads: map[id.EventID]state.ThreadSummary{"$root": sum},
	})
	root := model.Rows[model.EventToRow["$root"]]
	if root.Thread == nil || *root.Thread != sum {
		t.Fatalf("root thread = %+v, want %+v", root.Thread, sum)
	}
	if next := model.Rows[model.EventToRow["$next"]]; next.Compact || next.Thread != nil {
		t.Fatalf("message after a thread summary = compact %v, thread %+v; want a new group without thread", next.Compact, next.Thread)
	}
	if estimateChatRowHeight(root, 600) <= estimateChatRowHeight(chatRow{Kind: chatRowMessage, Msg: raw[0]}, 600) {
		t.Fatal("the height estimate leaves no room for the thread summary")
	}

	before := snapshotChatRow(root)
	sum.Count = 3
	after := model.Rows[model.EventToRow["$root"]]
	after.Thread = &sum
	if chatRowSnapshotEqual(before, snapshotChatRow(after)) {
		t.Fatal("a new reply count does not change the row snapshot")
	}
}
