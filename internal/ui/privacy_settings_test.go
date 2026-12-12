// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestFormatMatrixErrorInviteBlocked(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	rawHTTP := mautrix.HTTPError{
		Response:  &http.Response{StatusCode: http.StatusForbidden},
		RespError: &mautrix.RespError{ErrCode: "M_INVITE_BLOCKED", Err: "User blocks invites", StatusCode: http.StatusForbidden},
	}

	for _, err := range []error{matrix.ErrInviteBlocked, rawHTTP} {
		if got := formatMatrixError(en, err); got != "This user has blocked room invites" {
			t.Fatalf("en formatMatrixError(%T) = %q", err, got)
		}
		if got := formatMatrixError(zh, err); got != "该用户已屏蔽房间邀请" {
			t.Fatalf("zh formatMatrixError(%T) = %q", err, got)
		}
	}
}

func TestPrivacySettingsBlockInvitesToggleAndSync(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			SyncStatus:  "ok",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

	release := make(chan error)
	var called []bool
	a.setBlockInvitesFn = func(_ context.Context, block bool) error {
		called = append(called, block)
		err := <-release
		if err == nil {
			st.WithLock(func(s *state.Store) {
				s.Account.BlockInvites = block
			})
			a.NotifyStateChanged()
		}
		return err
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.openSettingsTab("privacy")
	app.Settle()

	texts := app.Texts()
	for _, want := range []string{"Privacy & Security", "Room Keys", "Invites", "Block all room invites"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("expected %q in Privacy settings texts %v", want, texts)
		}
	}

	switchSel := "label:Block all room invites"
	sw := app.Find(switchSel)
	if sw.Props.Checked {
		t.Fatal("expected Block all room invites switch initially unchecked")
	}

	// Toggle on: switch becomes optimistically checked and disabled while saving.
	app.Press(switchSel)
	app.Settle()
	sw = app.Find(switchSel)
	if !sw.Props.Checked {
		t.Fatal("expected switch optimistically checked while saving")
	}
	if !sw.Props.Disabled {
		t.Fatal("expected switch disabled while save is in flight")
	}

	// Complete save successfully: switch stays checked and re-enables.
	release <- nil
	waitUntil(t, app, "block invites saved", func() bool {
		n := app.Find(switchSel)
		return n.Props.Checked && !n.Props.Disabled
	})
	if len(called) != 1 || !called[0] {
		t.Fatalf("called = %v, want [true]", called)
	}

	// Toggle off with server error: reverts to checked and shows error toast.
	app.Press(switchSel)
	app.Settle()
	release <- errors.New("server failed")
	waitUntil(t, app, "block invites rolled back after failure", func() bool {
		n := app.Find(switchSel)
		return n.Props.Checked && !n.Props.Disabled && a.toastText.Get() != ""
	})
	if got := a.toastText.Get(); got != "Could not update invite setting: server failed" {
		t.Fatalf("toast = %q, want error toast", got)
	}

	// Live sync from another device clears BlockInvites and updates switch live.
	st.WithLock(func(s *state.Store) {
		s.Account.BlockInvites = false
	})
	a.NotifyStateChanged()
	waitUntil(t, app, "switch reflects live sync", func() bool {
		return !app.Find(switchSel).Props.Checked
	})

	// Verify the merged page updates when the locale changes.
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Advance(0)
	zhTexts := app.Texts()
	for _, want := range []string{"隐私与安全", "房间密钥", "邀请", "屏蔽所有房间邀请"} {
		if !slices.Contains(zhTexts, want) {
			t.Fatalf("expected %q in zh-Hans Privacy settings texts %v", want, zhTexts)
		}
	}
}

func TestLinkPreviewSettingsFollowServerAndMasterSwitch(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@me:example.org", SyncStatus: "ok"}
	})
	prefs := config.NewPrefsStore("", config.DefaultPreferences())
	a := NewApp(config.Dirs{}, prefs, st)
	caps := matrix.ServerCapabilities{Loaded: true, PreviewURLEnabled: true}
	a.serverCapsFn = func() matrix.ServerCapabilities { return caps }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("privacy")
	app.Settle()

	const main, enc = "label:Link Previews", "label:Previews in Encrypted Rooms"
	if sw := app.Find(main); !sw.Props.Checked || sw.Props.Disabled {
		t.Fatalf("link previews switch = checked %v disabled %v, want on and enabled", sw.Props.Checked, sw.Props.Disabled)
	}
	if sw := app.Find(enc); sw.Props.Checked || sw.Props.Disabled {
		t.Fatal("encrypted previews should default off and be enabled")
	}

	app.Press(main)
	app.Settle()
	if !prefs.Get().DisableURLPreviews {
		t.Fatal("turning link previews off did not save")
	}
	if !app.Find(enc).Props.Disabled {
		t.Fatal("encrypted previews switch stays enabled with link previews off")
	}

	caps.PreviewURLEnabled = false
	a.NotifyStateChanged()
	app.Settle()
	if sw := app.Find(main); sw.Props.Checked || !sw.Props.Disabled {
		t.Fatal("link previews switch should be off and disabled when the server has them off")
	}
	if !slices.Contains(app.Texts(), "Your server does not provide link previews") {
		t.Fatal("missing server-disabled explanation")
	}
}
