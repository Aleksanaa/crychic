// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func unreadTestMessages(rid id.RoomID, prefix string, t0 time.Time, from, to int) []*state.Message {
	msgs := make([]*state.Message, 0, to-from)
	for i := from; i < to; i++ {
		msgs = append(msgs, &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$%s%d", prefix, i)),
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  t0.Add(time.Duration(i) * time.Minute),
			Body:       fmt.Sprintf("%s %d", prefix, i),
		})
	}
	return msgs
}

func TestUnreadDividerPlacement(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raw := unreadTestMessages(rid, "m", t0, 0, 6)
	for i := range raw {
		raw[i].Timestamp = t0.Add(time.Duration(i) * 10 * time.Second)
	}
	tests := []struct {
		name    string
		divider chatUnreadDivider
		more    bool
		want    int
	}{
		{"after event", chatUnreadDivider{AfterID: "$m2"}, true, 3},
		{"after time when event is missing", chatUnreadDivider{AfterID: "$gone", AfterTS: t0.Add(25 * time.Second)}, true, 3},
		{"above window with older history", chatUnreadDivider{AfterTS: t0.Add(-time.Minute)}, true, -1},
		{"above window at room start", chatUnreadDivider{AfterTS: t0.Add(-time.Minute)}, false, 0},
		{"nothing below", chatUnreadDivider{AfterID: "$m5"}, true, -1},
		{"none", chatUnreadDivider{}, true, -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, HasMoreOlder: tt.more, UnreadDivider: tt.divider})
			if m.UnreadDividerRow != tt.want {
				t.Fatalf("UnreadDividerRow = %d, want %d", m.UnreadDividerRow, tt.want)
			}
			if tt.want < 0 {
				return
			}
			if row := m.Rows[tt.want]; row.Kind != chatRowUnreadDivider || row.Key != chatUnreadDividerKey {
				t.Fatalf("row %d = %+v, want the unread divider", tt.want, row)
			}
			// The first unread message opens a new group under the divider.
			if below := m.Rows[tt.want+1]; below.Compact || below.GroupHead != tt.want+1 {
				t.Fatalf("message below divider compact=%v head=%d, want a group head", below.Compact, below.GroupHead)
			}
		})
	}
}

func TestUnreadDividerSplitsStatusRun(t *testing.T) {
	rid := id.RoomID("!r:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	raw := make([]*state.Message, 8)
	for i := range raw {
		raw[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$s%d", i)), RoomID: rid, Timestamp: t0.Add(time.Duration(i) * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw, UnreadDivider: chatUnreadDivider{AfterID: "$s3"}})
	kinds := make([]chatRowKind, len(m.Rows))
	for i, r := range m.Rows {
		kinds[i] = r.Kind
	}
	want := []chatRowKind{chatRowStatusGroup, chatRowUnreadDivider, chatRowStatusGroup}
	if fmt.Sprint(kinds) != fmt.Sprint(want) {
		t.Fatalf("row kinds = %v, want %v", kinds, want)
	}
	if got := m.IndexByEventID("$s4"); got != 2 {
		t.Fatalf("first unread status in row %d, want 2", got)
	}
}

func TestUnreadDividerStaysWhileReadingAndClearsOnReentry(t *testing.T) {
	rid := id.RoomID("!divider:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Divider", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = unreadTestMessages(rid, "m", t0, 0, 20)
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m9", Timestamp: t0.Add(9 * time.Minute)}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 300}})
	cv.SyncFromStore(nil)

	dividerAfter := func() id.EventID {
		cv.mu.Lock()
		defer cv.mu.Unlock()
		if i := cv.model.UnreadDividerRow; i > 0 {
			return cv.model.Rows[i-1].Msg.EventID
		}
		return ""
	}
	if got := dividerAfter(); got != "$m9" {
		t.Fatalf("divider after %q, want $m9", got)
	}
	cv.mu.Lock()
	pinKey := cv.pin.key
	cv.mu.Unlock()
	if pinKey != chatUnreadDividerKey {
		t.Fatalf("restore pinned %q, want the unread divider", pinKey)
	}

	st.WithLock(func(s *state.Store) {
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m19", Timestamp: t0.Add(19 * time.Minute)}
		s.TimelineRev[rid]++
	})
	cv.SyncFromStore(nil)
	if got := dividerAfter(); got != "$m9" {
		t.Fatalf("divider moved to after %q while reading, want $m9", got)
	}

	cv.ResetForRoom(rid)
	cv.SyncFromStore(nil)
	if got := dividerAfter(); got != "" {
		t.Fatalf("divider after %q on re-entry with nothing unread", got)
	}
}

// newMarkerOutsideWindowApp builds a room whose read position is older than
// the 30 loaded live messages, with 300 unread on the server.
func newMarkerOutsideWindowApp(t *testing.T) (*App, *state.Store, id.RoomID, time.Time) {
	t.Helper()
	rid := id.RoomID("!backlog:example.org")
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Backlog", UnreadMessages: 300, UnreadMainMessages: 300}
		s.Timelines[rid] = unreadTestMessages(rid, "l", t0.Add(10*time.Hour), 0, 30)
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$f9", Timestamp: t0.Add(9 * time.Minute)}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	return a, st, rid, t0
}

func waitRestored(t *testing.T, app *nsgotest.App, cv *chatView) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !cv.IsRestored() {
		t.Fatal("chat view never restored")
	}
	for range 4 {
		app.Advance(0)
	}
}

func TestUnreadMarkerOutsideWindowLoadsItsHistory(t *testing.T) {
	a, st, rid, t0 := newMarkerOutsideWindowApp(t)
	var requested id.EventID
	a.chatView.focusReadMarkerFn = func(_ context.Context, roomID id.RoomID, marker id.EventID) (id.EventID, bool) {
		requested = marker
		st.WithLock(func(s *state.Store) {
			s.SetFocusedTimelineLocked(roomID, &state.FocusedTimeline{
				TargetEventID: marker,
				Messages:      unreadTestMessages(roomID, "f", t0, 0, 40),
				HistoryStart:  state.HistoryReached,
				HistoryEnd:    state.HistoryMore,
			})
		})
		a.NotifyStateChanged()
		return marker, true
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if requested != "$f9" {
		t.Fatalf("loaded history around %q, want $f9", requested)
	}
	if !a.chatView.IsFocused() {
		t.Fatal("expected the history around the read marker on screen")
	}
	if len(app.Query("text:Unread messages")) != 1 {
		t.Fatal("unread divider not rendered")
	}
	if got := a.highlightedEvent.Get(); got != "" {
		t.Fatalf("restore highlighted %q like a jump", got)
	}

	// Reading down the loaded history moves the read position with it.
	_, contentH, vpH := a.chatView.Metrics()
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: contentH / 2},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	app.Advance(0)
	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) { pos = s.ReadPositions[rid] })
	if !pos.Timestamp.After(t0.Add(9*time.Minute)) || !pos.Timestamp.Before(t0.Add(40*time.Minute)) {
		t.Fatalf("read position %+v did not follow reading inside the loaded history", pos)
	}
}

func TestUnreadMarkerLoadFailureStaysNearUnread(t *testing.T) {
	a, _, _, _ := newMarkerOutsideWindowApp(t)
	a.chatView.focusReadMarkerFn = func(context.Context, id.RoomID, id.EventID) (id.EventID, bool) {
		return "", false
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	waitRestored(t, app, a.chatView)

	if a.chatView.IsFocused() {
		t.Fatal("failed load left a focused timeline")
	}
	if _, evID, _, ok := a.chatView.TopPosition(); !ok || evID != "$l0" {
		t.Fatalf("top message %q, want the oldest loaded message $l0", evID)
	}
	if len(app.Query("text:Couldn't load the first unread message")) != 1 {
		t.Fatal("load failure was not reported")
	}
}
