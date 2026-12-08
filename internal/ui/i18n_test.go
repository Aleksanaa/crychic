// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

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
	// Sidebar chrome starts in English.
	app.Find("text:Outer Space")
	app.Find("text:Join room")
	app.Find("text:Search messages")
	app.Find("text:Rooms")

	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:Color Scheme")
	app.Find("text:Language")
	app.Find("text:Follow system")
	app.Find("text:Profile")
	app.Find("text:Notifications")
	app.Find("text:Storage")
	app.Find("text:Devices")
	app.Find("text:Log Out")

	// Open the language picker and switch to Simplified Chinese.
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:简体中文")
	app.Advance(0)

	// Open settings dialog and underlying sidebar both update live without closing.
	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
	app.Find("text:个人资料")
	app.Find("text:通知")
	app.Find("text:存储")
	app.Find("text:设备")
	app.Find("text:退出登录")
	app.Find("text:主页")
	app.Find("text:加入房间")
	app.Find("text:搜索消息")
	if !slices.Contains(app.Texts(), "房间") {
		t.Fatalf("expected sidebar section header 房间 in %v", app.Texts())
	}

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
	app.Find("text:Outer Space")
	app.Find("text:Rooms")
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

func TestLoginAndVerificationLocalized(t *testing.T) {
	t.Run("login homeserver step in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.Initialized = true
		})
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:选择主服务器")
		app.Find("text:自定义主服务器")
		app.Find("text:主要公共 Matrix 主服务器")
	})

	t.Run("incoming verification in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account = state.AccountState{
				Initialized: true,
				LoggedIn:    true,
				Verified:    false,
				UserID:      "@alice:example.org",
			}
			s.Verification = state.Verification{
				Phase:      state.VerificationIncoming,
				DeviceName: "Laptop",
			}
		})
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:验证请求")
		app.Find("text:Laptop 请求验证当前设备")
		app.Find("text:拒绝")
		if !slices.Contains(app.Texts(), "接受") {
			t.Fatalf("expected accept button 接受 in %v", app.Texts())
		}
	})
}

func TestLocalizedSidebarTimestampAndPlurals(t *testing.T) {
	now := time.Date(2026, time.May, 15, 14, 30, 0, 0, time.Local)
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	if got := formatSidebarTimestampAt(en, now.AddDate(0, 0, -1), now); got != "Yesterday" {
		t.Fatalf("en yesterday = %q, want Yesterday", got)
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(0, 0, -1), now); got != "昨天" {
		t.Fatalf("zh yesterday = %q, want 昨天", got)
	}
	if got := formatSidebarTimestampAt(en, now, now); got == "" {
		t.Fatal("en today timestamp is empty")
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(0, -1, 0), now); got == "" {
		t.Fatal("zh same-year timestamp is empty")
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(-1, 0, 0), now); got == "" {
		t.Fatal("zh prior-year timestamp is empty")
	}

	if got := en.SettingsStorageCacheSummary(1, "0.50"); got != "1 item · 0.50 MiB" {
		t.Fatalf("en singular cache summary = %q", got)
	}
	if got := en.SettingsStorageCacheSummary(3, "1.25"); got != "3 items · 1.25 MiB" {
		t.Fatalf("en plural cache summary = %q", got)
	}
	if got := zh.SettingsStorageCacheSummary(3, "1.25"); got != "3 项 · 1.25 MiB" {
		t.Fatalf("zh cache summary = %q", got)
	}
}
