// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestStartupProgressDelay(t *testing.T) {
	const (
		unlocking = "text:Unlocking local data…"
		login     = "text:Choose a Homeserver"
		failure   = "text:Could not unlock local data"
	)
	for _, tc := range []struct {
		name   string
		finish func(*App)
		want   string
	}{
		{"fast success", (*App).SetStartupReady, login},
		{"fast failure", (*App).SetStartupError, failure},
		{"slow success", nil, unlocking},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
			a.SetStartupPending()
			app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
			app.Advance(199 * time.Millisecond)
			if app.Exists(unlocking) || app.Exists(login) || app.Exists(failure) {
				t.Fatal("startup content shown before the delay")
			}
			if tc.finish != nil {
				app.Post(func() { tc.finish(a) })
				app.Settle()
				app.Find(tc.want)
			}
			app.Advance(2 * time.Millisecond)
			app.Find(tc.want)
			if tc.finish == nil {
				app.Post(a.SetStartupReady)
				app.Settle()
				app.Find(login)
			}
			if app.Exists(unlocking) {
				t.Fatal("progress shown after startup completed")
			}
		})
	}
}

func TestStartupRetryAndReady(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
	a.SetStartupLoading()
	attempts := 0
	a.SetStartupRetry(func() { attempts++; a.SetStartupLoading() })
	app := nsgotest.Start(t, a.Root, nsgotest.Size(360, 720))
	requireTexts(t, app, "Unlocking local data…")
	if slices.Contains(app.Texts(), "Choose a Homeserver") {
		t.Fatal("login shown during startup")
	}
	app.Post(a.SetStartupError)
	app.Settle()
	requireTexts(t, app, "Could not unlock local data", "Retry")
	app.Press("text:Retry")
	if attempts != 1 {
		t.Fatalf("attempts = %d", attempts)
	}
	requireTexts(t, app, "Unlocking local data…")
	app.Post(a.SetStartupReady)
	app.Settle()
	requireTexts(t, app, "Choose a Homeserver")
}
