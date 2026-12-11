// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestPublishWindowReusesRowSnapshotsUntilModelChanges(t *testing.T) {
	rid := id.RoomID("!snap:example.org")
	msgs := make([]*state.Message, 20)
	for i := range msgs {
		msgs[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$m%d", i)), RoomID: rid, Sender: "@alice:example.org", Body: "hi"}
	}
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	src := chatTimelineSource{RoomID: rid, Raw: msgs}
	v.installModel(buildChatTimelineModel(src), false)

	snap := func() *state.Message {
		v.mu.Lock()
		defer v.mu.Unlock()
		row := v.model.Rows[v.model.IndexByKey(chatMessageKey(msgs[19]))]
		return v.rowSnapshotLocked(v.model, row).Msg
	}
	first := snap()
	if first == msgs[19] {
		t.Fatal("snapshot aliases the store message")
	}
	if snap() != first {
		t.Fatal("same model re-cloned the row")
	}

	msgs[19].Body = "edited"
	v.installModel(buildChatTimelineModel(src), false)
	if got := snap(); got == first || got.Body != "edited" {
		t.Fatalf("new model kept the stale snapshot: %q", got.Body)
	}
}
