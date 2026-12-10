// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestDeviceCodeStep(t *testing.T) {
	const width = 360
	code := matrix.DeviceCode{
		UserCode:        "WDJB-MJHT",
		VerificationURI: "https://account.example.org/link",
		ApprovalURL:     "https://account.example.org/link?user_code=WDJB-MJHT",
	}
	cancelled := false
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.themeMode = core.NewSignal(cx, a.prefsStore.Get().Theme)
		return a.deviceCodeStep(cx, code, func() { cancelled = true })
	}, nsgotest.Size(width, 720))

	for _, sel := range []string{
		"text:Log In with Another Device",
		"label:Login code",
		"text:" + code.UserCode,
		"text:" + code.VerificationURI,
		"text:Waiting for approval",
		"text:Open on This Device",
		"text:Cancel",
	} {
		f := app.Find(sel).Frame
		if f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
			t.Fatalf("%s overflows the %dpt window: %+v", sel, width, f)
		}
	}

	app.Press("label:Copy code")
	if app.Clipboard != code.UserCode {
		t.Fatalf("clipboard = %q, want %q", app.Clipboard, code.UserCode)
	}
	app.Press("text:" + code.VerificationURI)
	app.Press("text:Open on This Device")
	if want := []string{code.VerificationURI, code.ApprovalURL}; !slices.Equal(app.OpenedURLs, want) {
		t.Fatalf("opened %v, want %v", app.OpenedURLs, want)
	}
	app.Press("text:Cancel")
	if !cancelled {
		t.Fatal("Cancel did not stop the login")
	}
}
