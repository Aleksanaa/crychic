// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func setTestIgnored(a *App, users ...id.UserID) {
	a.store.WithLock(func(s *state.Store) { s.Account.IgnoredUsers = users })
	a.NotifyStateChanged()
}

func TestUserDetailsIgnoreConfirmsBeforeIgnoring(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	release := make(chan error)
	var calls []id.UserID
	a.ignoreUserFn = func(_ context.Context, uid id.UserID) error {
		calls = append(calls, uid)
		err := <-release
		if err == nil {
			setTestIgnored(a, uid)
		}
		return err
	}
	openTestUserDetails(a, app, &matrix.UserDetails{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A"})

	app.Press("text:Ignore")
	app.Settle()
	if len(calls) != 0 {
		t.Fatalf("ignored without confirmation: %v", calls)
	}
	app.Find("text:Ignore User?")

	app.Press("text:Ignore >> nth=1")
	app.Settle()
	app.Find("text:Ignoring...")

	release <- errors.New("server failed")
	waitUntil(t, app, "inline error shown", func() bool {
		return slices.Contains(app.Texts(), "server failed")
	})
	if a.ignoreTarget.Get() == "" {
		t.Fatal("dialog closed although ignoring failed")
	}

	app.Press("text:Ignore >> nth=1")
	app.Settle()
	release <- nil
	waitUntil(t, app, "dialog closed and row switched to Unignore", func() bool {
		return a.ignoreTarget.Get() == "" && slices.Contains(app.Texts(), "Unignore")
	})
	if got := a.toastText.Get(); got != "Ignored @alice:example.org" {
		t.Fatalf("toast = %q", got)
	}
	if !slices.Equal(calls, []id.UserID{"@alice:example.org", "@alice:example.org"}) {
		t.Fatalf("calls = %v", calls)
	}
}

func TestPrivacySettingsIgnoredUsersUnignore(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	release := make(chan error)
	var calls []id.UserID
	a.unignoreUserFn = func(_ context.Context, uid id.UserID) error {
		calls = append(calls, uid)
		err := <-release
		if err == nil {
			setTestIgnored(a)
		}
		return err
	}

	a.openSettingsTab("privacy")
	app.Settle()
	app.Find("text:Ignored Users")
	app.Find("text:No ignored users")

	setTestIgnored(a, "@spam:example.org")
	waitUntil(t, app, "ignored user listed", func() bool {
		return slices.Contains(app.Texts(), "@spam:example.org")
	})

	app.Press("text:Unignore")
	app.Settle()
	if a.unignoringUser.Get() != "@spam:example.org" {
		t.Fatalf("unignoringUser = %q while in flight", a.unignoringUser.Get())
	}
	app.Press("text:Unignore")
	app.Settle()

	release <- errors.New("server failed")
	waitUntil(t, app, "failure toast", func() bool { return a.toastText.Get() != "" })
	if got := a.toastText.Get(); got != "Could not unignore @spam:example.org: server failed" {
		t.Fatalf("toast = %q", got)
	}
	if !slices.Contains(app.Texts(), "@spam:example.org") {
		t.Fatal("row removed although unignore failed")
	}

	app.Press("text:Unignore")
	app.Settle()
	release <- nil
	waitUntil(t, app, "empty state after unignore", func() bool {
		return slices.Contains(app.Texts(), "No ignored users")
	})
	if !slices.Equal(calls, []id.UserID{"@spam:example.org", "@spam:example.org"}) {
		t.Fatalf("calls = %v, want one call per completed press", calls)
	}
}
