// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	baselocales "github.com/nsgo-dev/nsgo/base/locales"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// jumpDateWallTime is the test's local wall clock: mid-month, so tomorrow
// shows on the same calendar page.
var jumpDateWallTime = time.Date(2026, 3, 14, 12, 0, 0, 0, time.FixedZone("UTC+9", 9*3600))

func calendarDaySelector(t time.Time) string {
	y, m, d := t.Date()
	return "label:" + baselocales.In("en").CalendarDay(base.NewDate(y, m, d, base.TimeOfDay{}))
}

func TestJumpToDateLoadingErrorRetrySuccess(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")

	type call struct {
		room id.RoomID
		day  time.Time
	}
	calls := make(chan call, 4)
	results := make(chan error, 4)
	a.jumpToDateFn = func(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error) {
		calls <- call{roomID, day}
		if err := <-results; err != nil {
			return "", err
		}
		return "$landed", nil
	}

	app.Clock.SetWallTime(jumpDateWallTime)
	app.Press("id:chat-jump-date")
	app.Advance(0)
	app.Find("id:chat-jump-date-calendar")
	calSize := app.Find("id:chat-jump-date-calendar").Bounds().Size

	now := jumpDateWallTime
	app.Press(calendarDaySelector(now))
	c := <-calls
	y, m, d := now.Date()
	if want := time.Date(y, m, d, 0, 0, 0, 0, now.Location()); c.room != "!r1:example.org" || !c.day.Equal(want) {
		t.Fatalf("jump call = (%q, %v), want (!r1:example.org, %v)", c.room, c.day, want)
	}
	app.Advance(0)
	app.Find("id:chat-jump-date-calendar-busy")

	results <- matrix.ErrJumpDateUnsupported
	waitUntil(t, app, "error toast", func() bool {
		return app.Exists("text:Your homeserver does not support jumping to a date")
	})
	app.Find("id:chat-jump-date-calendar")
	if app.Exists("id:chat-jump-date-calendar-busy") {
		t.Fatal("spinner should clear after the error")
	}
	if s := app.Find("id:chat-jump-date-calendar").Bounds().Size; s != calSize {
		t.Fatalf("calendar size = %v after error, want %v", s, calSize)
	}

	app.Press(calendarDaySelector(now))
	<-calls
	app.Advance(0)
	app.Find("id:chat-jump-date-calendar-busy")
	results <- nil
	waitUntil(t, app, "popover closed", func() bool {
		return !app.Exists("id:chat-jump-date-calendar")
	})
}

func newJumpDateTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org"}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "Alpha"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!r1:example.org")
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1024, 720), nsgotest.Environment(core.Environment{Locale: "en-US", OS: core.OSLinux}))
	app.Advance(0)
	return a, app
}

func TestJumpToDateKeyboardFutureDaysAndEscapeCancels(t *testing.T) {
	a, app := newJumpDateTestApp(t)
	var calls atomic.Int32
	var canceled atomic.Bool
	a.jumpToDateFn = func(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error) {
		calls.Add(1)
		<-ctx.Done()
		canceled.Store(true)
		return "", ctx.Err()
	}

	app.Clock.SetWallTime(jumpDateWallTime)
	app.Focus("id:chat-jump-date")
	app.Key("enter")
	app.Advance(0)
	app.Find("id:chat-jump-date-calendar")
	now := jumpDateWallTime
	if !app.Find(calendarDaySelector(now.AddDate(0, 0, 1))).Props.Disabled || app.Find(calendarDaySelector(now)).Props.Disabled {
		t.Fatal("tomorrow must be disabled and today selectable")
	}
	if calls.Load() != 0 {
		t.Fatal("no jump before a day is picked")
	}

	app.Focus(calendarDaySelector(now))
	app.Key("enter")
	app.Advance(0)
	app.Find("id:chat-jump-date-calendar-busy")
	app.Key("escape")
	waitUntil(t, app, "closed and canceled", func() bool {
		return !app.Exists("id:chat-jump-date-calendar") && canceled.Load()
	})
}

func TestIsFutureDayUsesLocalDate(t *testing.T) {
	now := time.Date(2026, 12, 10, 23, 30, 0, 0, time.FixedZone("UTC-8", -8*3600))
	if isFutureDay(base.NewDate(2026, 12, 10, base.TimeOfDay{}), now) {
		t.Fatal("today must stay selectable")
	}
	if !isFutureDay(base.NewDate(2026, 12, 11, base.TimeOfDay{}), now) {
		t.Fatal("tomorrow in local time must be disabled even though it is already today in UTC")
	}
}
