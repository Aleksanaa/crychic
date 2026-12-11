// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestReadReceiptsStackOpensList(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	msg := &state.Message{
		EventID: "$m", Sender: "@alice:example.org", SenderName: "Alice", Body: "hi", MsgType: "m.text", Timestamp: t0,
		Receipts: []state.Receipt{
			{UserID: "@alice:example.org", EventID: "$m", Display: "Alice", Abbr: "A", Timestamp: t0},
			{UserID: "@bob:example.org", EventID: "$m", Display: "Bob", Abbr: "B", Timestamp: t0},
		},
	}
	a, app := newUserPillTimelineApp(t, msg)

	app.Press("id:read-receipts")
	app.Advance(0)
	requireTexts(t, app, "Read by · 2", "Alice", "Bob")

	app.Press("id:read-receipt-@bob:example.org")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@bob:example.org" {
		t.Fatalf("receipt row opened details for %q", got)
	}
}

func TestReadReceiptsListClosesOnlyOnceStackScrollsAway(t *testing.T) {
	t0 := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	var msgs []*state.Message
	for i := range 60 {
		msgs = append(msgs, &state.Message{
			EventID: id.EventID(fmt.Sprintf("$m%d", i)), Sender: "@alice:example.org", SenderName: "Alice",
			Body: fmt.Sprintf("message %d", i), MsgType: "m.text", Timestamp: t0.Add(time.Duration(i) * time.Minute),
		})
	}
	last := msgs[len(msgs)-1]
	last.Receipts = []state.Receipt{{UserID: "@bob:example.org", EventID: last.EventID, Display: "Bob", Abbr: "B", Timestamp: t0}}
	_, app := newUserPillTimelineApp(t, msgs...)

	app.Press("id:read-receipts")
	app.Advance(0)
	requireTexts(t, app, "Read by · 1")

	app.Scroll("id:chat-timeline-scroll", -20)
	app.Advance(0)
	if !slices.Contains(app.Texts(), "Read by · 1") {
		t.Fatal("list closed on a small scroll that kept the stack in sight")
	}

	// Out of sight but still mounted: without closing, the list would pin
	// to the viewport edge until the row is recycled.
	app.Scroll("id:chat-timeline-scroll", -60)
	app.Advance(0)
	if len(app.Query("id:read-receipts")) != 1 {
		t.Fatal("receipt stack unmounted; the test no longer covers an out-of-sight anchor")
	}
	if slices.Contains(app.Texts(), "Read by · 1") {
		t.Fatal("list stayed open after the stack scrolled out of sight")
	}
}
