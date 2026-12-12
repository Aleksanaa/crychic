// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/config"
	"crychic/internal/state"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"slices"
	"testing"
)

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
