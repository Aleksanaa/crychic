// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestSwitchingSettingsTabsSkipsProfileRefetch(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	var fetches atomic.Int32
	a.getOwnTimeZoneFn = func(context.Context) (string, error) {
		fetches.Add(1)
		return "", nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	a.openSettingsTab("profile")
	app.Advance(0)
	for _, tab := range []string{"appearance", "privacy", "profile"} {
		a.openSettingsTab(tab)
		app.Advance(0)
	}
	time.Sleep(50 * time.Millisecond)
	app.Advance(0)

	if n := fetches.Load(); n != 1 {
		t.Fatalf("time zone fetched %d times, want once on open", n)
	}
}
