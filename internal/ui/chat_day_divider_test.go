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

func TestDayDividersOnlyBeforeDaysWithUserMessages(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }
	n := 0
	msg := func(ts time.Time, status bool) *state.Message {
		n++
		return &state.Message{EventID: id.EventID(fmt.Sprintf("$e%d", n)), Sender: "@a:example.org", Timestamp: ts, IsStatus: status}
	}
	raw := []*state.Message{
		msg(at(1, 10), false),                     // first day in the window: no divider
		msg(at(2, 9), true), msg(at(2, 10), true), // room updates only: no divider
		msg(at(3, 8), true), msg(at(3, 9), false), // divider above the day's first event
		msg(at(4, 9), false),
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: "!r:example.org", Raw: raw, Loc: time.UTC})

	var got []string
	for _, r := range m.Rows {
		if r.Kind == chatRowDayDivider {
			got = append(got, "day:"+time.Unix(dayDividerUnix(r), 0).UTC().Format("2006-01-02"))
		} else if r.Msg != nil {
			got = append(got, string(r.Msg.EventID))
		}
	}
	want := []string{"$e1", "$e2", "$e3", "day:2026-12-03", "$e4", "$e5", "day:2026-12-04", "$e6"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
}
