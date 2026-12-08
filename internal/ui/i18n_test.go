// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func loggedInStoreForI18nTest() *state.Store {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
		}
	})
	return st
}

func TestLanguageSettingLiveSwitchAndPersist(t *testing.T) {
	cfgDir := t.TempDir()
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{Config: cfgDir}, config.DefaultPreferences(), st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:Color Scheme")
	app.Find("text:Language")
	app.Find("text:Follow system")

	// Open the language picker and switch to Simplified Chinese.
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:简体中文")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
	a.FlushPreferences()
	if got := config.LoadPreferences(cfgDir).Language; got != "zh-Hans" {
		t.Fatalf("persisted Language = %q, want zh-Hans", got)
	}

	// Switch back to following the OS language (en-US).
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:跟随系统")
	app.Advance(0)

	app.Find("text:Color Scheme")
	app.Find("text:Follow system")
	a.FlushPreferences()
	if got := config.LoadPreferences(cfgDir).Language; got != "" {
		t.Fatalf("persisted Language after reset = %q, want empty", got)
	}
}

func TestLanguageFollowsSystemEnvironment(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-CN"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:跟随系统")
}

func TestLanguageRestoredFromPreferences(t *testing.T) {
	st := loggedInStoreForI18nTest()
	prefs := config.DefaultPreferences()
	prefs.Language = "zh-Hans"
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
}

func TestPseudoLocaleSmoke(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: i18n.PseudoAccents}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	want := locales.In(i18n.PseudoAccents).LanguageSystem()
	app.Find("text:" + want)
}
