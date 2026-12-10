// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestFormatUserLocalTimeAndErrorI18n(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	// 2026-06-15 10:30 UTC -> same calendar day in Tokyo (19:30 UTC+9).
	sameDayNow := time.Date(2026, time.June, 15, 10, 30, 0, 0, time.UTC)
	clk, zone, ok := formatUserLocalTime(en, "Asia/Tokyo", sameDayNow)
	if !ok {
		t.Fatal("expected valid Asia/Tokyo")
	}
	if zone != "Asia/Tokyo (UTC+9)" {
		t.Fatalf("en zone = %q, want Asia/Tokyo (UTC+9)", zone)
	}
	if clk == "" {
		t.Fatal("expected non-empty clock text")
	}

	_, zhZone, ok := formatUserLocalTime(zh, "Asia/Tokyo", sameDayNow)
	if !ok || zhZone != "Asia/Tokyo（UTC+9）" {
		t.Fatalf("zh zone = %q, ok=%v; want Asia/Tokyo（UTC+9）", zhZone, ok)
	}

	// UTC avoids redundant "UTC (UTC)".
	_, utcZone, ok := formatUserLocalTime(en, "UTC", sameDayNow)
	if !ok || utcZone != "UTC" {
		t.Fatalf("UTC zone = %q, ok=%v; want UTC", utcZone, ok)
	}

	// 2026-06-15 22:30 UTC -> Tuesday 2026-06-16 07:30 in Tokyo (different calendar day).
	nextDayNow := time.Date(2026, time.June, 15, 22, 30, 0, 0, time.UTC)
	nextClk, _, ok := formatUserLocalTime(en, "Asia/Tokyo", nextDayNow)
	if !ok || !strings.Contains(nextClk, "Tue") {
		t.Fatalf("different-day clock = %q, want weekday prefix Tue", nextClk)
	}

	// Invalid and empty time zones are rejected.
	for _, bad := range []string{"", "Local", "Mars/Olympus", "../UTC"} {
		if _, _, ok := formatUserLocalTime(en, bad, sameDayNow); ok {
			t.Fatalf("formatUserLocalTime(%q) unexpectedly succeeded", bad)
		}
	}

	// Error localization.
	if got := formatMatrixError(en, matrix.ErrTimeZoneUnsupported); got != en.ErrTimeZoneUnsupported() {
		t.Fatalf("en unsupported err = %q, want %q", got, en.ErrTimeZoneUnsupported())
	}
	if got := formatMatrixError(zh, matrix.ErrTimeZoneUnsupported); got != zh.ErrTimeZoneUnsupported() {
		t.Fatalf("zh unsupported err = %q, want %q", got, zh.ErrTimeZoneUnsupported())
	}
	if got := formatMatrixError(en, matrix.ErrInvalidTimeZone); got != en.ErrInvalidTimeZone() {
		t.Fatalf("en invalid err = %q, want %q", got, en.ErrInvalidTimeZone())
	}
}

func TestUserDetailsDialogTimeZoneDisplay(t *testing.T) {
	fixedNow := time.Date(2026, time.June, 15, 10, 30, 0, 0, time.UTC)
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.nowFn = func() time.Time { return fixedNow }

	ready := make(chan struct{})
	a.getUserTimeZoneFn = func(_ context.Context, userID id.UserID) (string, error) {
		switch userID {
		case "@bob:example.org":
			defer close(ready)
			return "Asia/Tokyo", nil
		case "@invalid:example.org":
			return "Mars/Olympus", nil
		default:
			return "", nil
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	// Open user details for Bob; async fetch delivers Asia/Tokyo.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@bob:example.org",
		DisplayName: "Bob",
		Abbr:        "B",
	})
	a.userDetailsID.Set("@bob:example.org")
	app.Advance(0)
	select {
	case <-ready:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async GetUserTimeZone")
	}
	// Drain posted UI update.
	for range 10 {
		app.Advance(10 * time.Millisecond)
		if len(app.Query("id:user-details-local-time")) > 0 {
			break
		}
	}
	app.Find("text:Local Time")
	app.Find("text:Asia/Tokyo (UTC+9)")
	app.Find("id:user-details-local-time")

	// Invalid m.tz is ignored cleanly without rendering Local Time.
	a.userDetailsData.Set(&matrix.UserDetails{
		UserID:      "@invalid:example.org",
		DisplayName: "Invalid",
		Abbr:        "I",
		TimeZone:    "Mars/Olympus",
	})
	a.userDetailsID.Set("@invalid:example.org")
	for range 5 {
		app.Advance(10 * time.Millisecond)
	}
	if len(app.Query("id:user-details-local-time")) != 0 {
		t.Fatal("expected invalid time zone to be ignored")
	}
	if slices.Contains(app.Texts(), "Local Time") {
		t.Fatalf("unexpected Local Time label for invalid timezone in %v", app.Texts())
	}
}

func TestAccountSettingsTimeZoneCapabilitiesAndEditFlow(t *testing.T) {
	fixedNow := time.Date(2026, time.June, 15, 10, 30, 0, 0, time.UTC)

	// 1. Server does not support setting m.tz -> no input shown.
	t.Run("hidden when capability disabled", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		a.nowFn = func() time.Time { return fixedNow }
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetTimeZone: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-timezone-input")) != 0 {
			t.Fatal("expected timezone input hidden when CanSetTimeZone is false")
		}
	})

	// 1b. Read-only display when capability is disabled but account already has a valid m.tz.
	t.Run("read-only when capability disabled with existing timezone", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		st.WithLock(func(s *state.Store) { s.Account.TimeZone = "Asia/Tokyo" })
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		a.nowFn = func() time.Time { return fixedNow }
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetTimeZone: false}
		}
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)
		if len(app.Query("id:settings-timezone-input")) != 0 {
			t.Fatal("expected timezone input hidden when CanSetTimeZone is false")
		}
		app.Find("text:Local Time")
		app.Find("text:Asia/Tokyo (UTC+9)")
	})

	// 2. Server supports setting m.tz: validation, zero layout shift, save, system TZ, clear, unsupported error.
	t.Run("editable flow", func(t *testing.T) {
		st := loggedInStoreForI18nTest()
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		a.nowFn = func() time.Time { return fixedNow }
		a.detectSystemTimeZoneFn = func() string { return "Europe/Berlin" }
		a.serverCapsFn = func() matrix.ServerCapabilities {
			return matrix.ServerCapabilities{Loaded: true, CanSetDisplayName: true, CanSetAvatar: true, CanSetTimeZone: true}
		}

		var mu sync.Mutex
		var saved []string
		var nextErr error
		doneCh := make(chan string, 4)
		a.setOwnTimeZoneFn = func(_ context.Context, tz string) error {
			mu.Lock()
			err := nextErr
			if err == nil {
				saved = append(saved, tz)
			}
			mu.Unlock()
			if err == nil {
				st.WithLock(func(s *state.Store) { s.Account.TimeZone = tz })
				a.NotifyStateChanged()
			}
			doneCh <- tz
			return err
		}

		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
		a.openSettingsTab("profile")
		app.Advance(0)

		app.Find("id:settings-timezone-input")
		matrixIDBefore := app.Find("text:Matrix ID").WindowFrame()

		// Enter invalid time zone and submit -> inline error, no server call, zero layout shift.
		app.Type("id:settings-timezone-input", "Not/Valid")
		app.Key("enter")
		app.Advance(0)
		app.Find("id:settings-timezone-error")
		matrixIDAfterErr := app.Find("text:Matrix ID").WindowFrame()
		if matrixIDBefore.Origin.Y != matrixIDAfterErr.Origin.Y {
			t.Fatalf("layout shifted when inline timezone error appeared: before=%.1f after=%.1f", matrixIDBefore.Origin.Y, matrixIDAfterErr.Origin.Y)
		}
		assertTimeZoneStatusInline(t, app, "id:settings-timezone-error")
		select {
		case tz := <-doneCh:
			t.Fatalf("invalid timezone should not call server, got %q", tz)
		default:
		}

		// Click Use system time zone (Europe/Berlin) -> saves Europe/Berlin.
		app.Press("label:Use system time zone (Europe/Berlin)")
		select {
		case got := <-doneCh:
			if got != "Europe/Berlin" {
				t.Fatalf("system timezone save = %q, want Europe/Berlin", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for system timezone save")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
			if len(app.Query("id:settings-timezone-preview")) > 0 {
				break
			}
		}
		assertTimeZoneStatusInline(t, app, "id:settings-timezone-preview")
		if got := app.Find("id:settings-timezone-preview").Text; !strings.Contains(got, " · UTC+") {
			t.Fatalf("preview = %q, want time and UTC offset", got)
		}

		// Clear time zone -> calls server with empty string.
		app.Press("label:Clear time zone")
		select {
		case got := <-doneCh:
			if got != "" {
				t.Fatalf("clear timezone = %q, want empty", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for clear timezone")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
		}

		// Unsupported homeserver error surfaces gracefully inline.
		mu.Lock()
		nextErr = matrix.ErrTimeZoneUnsupported
		mu.Unlock()
		app.Press("label:Use system time zone (Europe/Berlin)")
		select {
		case <-doneCh:
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for unsupported error")
		}
		for range 10 {
			app.Advance(10 * time.Millisecond)
			if len(app.Query("id:settings-timezone-error")) > 0 {
				break
			}
		}
		app.Find("text:Your homeserver does not support profile time zones")
		assertTimeZoneStatusInline(t, app, "id:settings-timezone-error")
	})
}

// assertTimeZoneStatusInline checks that the status text sits on the input's
// line inside the fixed-width slot, so swapping preview and error keeps the input width.
func assertTimeZoneStatusInline(t *testing.T, app *nsgotest.App, selector string) {
	t.Helper()
	input := app.Find("id:settings-timezone-input").WindowFrame()
	slotView := app.Find("id:settings-timezone-status")
	if w := slotView.Frame.Size.Width; w != timeZoneStatusWidth {
		t.Fatalf("timezone status slot width = %.1f, want %d", w, timeZoneStatusWidth)
	}
	slot := slotView.WindowFrame()
	status := app.Find(selector).WindowFrame()
	if status.Origin.X < slot.Origin.X || status.Origin.X+status.Size.Width > slot.Origin.X+slot.Size.Width+0.5 {
		t.Fatalf("%s outside the status slot: status=%+v slot=%+v", selector, status, slot)
	}
	mid := status.Origin.Y + status.Size.Height/2
	if mid < input.Origin.Y || mid > input.Origin.Y+input.Size.Height {
		t.Fatalf("%s not on the input line: status=%+v input=%+v", selector, status, input)
	}
	if status.Origin.X < input.Origin.X+input.Size.Width {
		t.Fatalf("%s overlaps the input: status=%+v input=%+v", selector, status, input)
	}
}
