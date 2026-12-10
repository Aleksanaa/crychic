// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestChatDayPillShowsDayWhileScrollingAndFades(t *testing.T) {
	rid := id.RoomID("!days:example.org")
	t0 := time.Date(2026, 3, 8, 9, 0, 0, 0, jumpDateWallTime.Location())
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Days"}
		for i := range 48 {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$day%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Hour),
			})
		}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	app.Clock.SetWallTime(jumpDateWallTime)
	for range 4 {
		app.Advance(0)
	}
	shown := func() bool { return a.chatView.dayPill.shown.GetUntracked() }
	if shown() {
		t.Fatal("pill shown before any user scroll")
	}

	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	if !shown() {
		t.Fatal("pill hidden after user scroll")
	}
	app.Find("text:Mar 8")

	app.Advance(chatDayPillHold / 2)
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 1})
	app.Advance(chatDayPillHold * 3 / 4)
	if !shown() {
		t.Fatal("a later scroll should restart the hold")
	}
	app.Advance(chatDayPillHold / 2)
	if shown() {
		t.Fatal("pill still shown after the hold")
	}

	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	app.Hover("id:chat-day-pill")
	app.Advance(2 * chatDayPillHold)
	if !shown() {
		t.Fatal("hovered pill faded")
	}
	app.HoverOut()
	app.Advance(chatDayPillHold / 2)
	if !shown() {
		t.Fatal("pill should hold after the pointer leaves")
	}
	app.Advance(chatDayPillHold)
	if shown() {
		t.Fatal("pill still shown after the pointer left")
	}
}

func TestFormatDayPill(t *testing.T) {
	loc := jumpDateWallTime.Location()
	now := jumpDateWallTime
	day := func(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, loc) }
	en, zh := locales.In("en"), locales.In("zh-Hans")
	for _, c := range []struct {
		msgs locales.Messages
		day  time.Time
		want string
	}{
		{en, day(2026, 3, 14), "Today"},
		{en, day(2026, 3, 13), "Yesterday"},
		{en, day(2026, 3, 8), "Mar 8"},
		{en, day(2025, 12, 31), "Dec 31, 2025"},
		{zh, day(2026, 3, 14), "今天"},
		{zh, day(2026, 3, 13), "昨天"},
	} {
		if got := formatDayPill(c.msgs, c.day, now); got != c.want {
			t.Errorf("formatDayPill(%v) = %q, want %q", c.day, got, c.want)
		}
	}
	// The pill's zone decides the day, not the zone now was read in.
	if got := formatDayPill(en, day(2026, 3, 14), now.UTC().Add(-4*time.Hour)); got != "Today" {
		t.Errorf("formatDayPill across zones = %q, want Today", got)
	}
}
