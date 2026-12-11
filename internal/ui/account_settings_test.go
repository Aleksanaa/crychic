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
	"crychic/internal/matrix"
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

func TestDeveloperTabsFollowDeveloperMode(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	var fetches atomic.Int32
	a.fetchServerInfoFn = func(context.Context, string) (matrix.ServerInfo, error) {
		fetches.Add(1)
		return matrix.ServerInfo{ServerName: "example.org"}, nil
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("server")
	app.Settle()
	if app.Exists(`role:dialog >> text:"Server"`) || app.Exists(`role:dialog >> text:"Development"`) {
		t.Fatal("developer tabs listed with developer mode off")
	}
	if n := fetches.Load(); n != 0 {
		t.Fatalf("hidden Server tab fetched server info %d times", n)
	}

	a.openSettingsTab("about")
	app.Settle()
	app.Press("role:dialog >> role:switch")
	app.Settle()
	app.Find(`role:dialog >> text:"Server"`)
	app.Find(`role:dialog >> text:"Development"`)
	if !a.prefsStore.Get().DeveloperMode {
		t.Fatal("developer mode switch was not saved")
	}
}
