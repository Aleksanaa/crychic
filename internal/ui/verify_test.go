// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/state"
)

func startUnverified(t *testing.T, size nsgotest.Option, edit func(s *state.Store)) *nsgotest.App {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.UserID = "@me:example.org"
		s.Account.VerificationChecked = true
		s.Account.HasCrossSigning = true
		s.Account.HasSSSS = true
		if edit != nil {
			edit(s)
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	return nsgotest.Start(t, a.Root, size)
}

func TestVerifyDeviceChooser(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), nil)
	app.Find("text:Verify This Device")
	app.Find("text:Use Another Device")
	if app.Exists("text:Skip for Now") {
		t.Fatal("skip button must be gone: skipping leaves the device without rooms")
	}
	if app.Exists("label:Back") {
		t.Fatal("chooser has nothing to go back to")
	}

	app.Press("text:Use Recovery Key")
	app.Find("text:Enter Recovery Key")
	app.Press("label:Back")
	app.Find("text:Use Another Device")
}

func TestVerifyDeviceHidesRecoveryKeyWithoutSecretStorage(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasSSSS = false })
	app.Find("text:Use Another Device")
	if app.Exists("text:Use Recovery Key") {
		t.Fatal("recovery key option shown for an account without secret storage")
	}
}

func TestVerifyDeviceWithoutCrossSigning(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(900, 640), func(s *state.Store) { s.Account.HasCrossSigning = false })
	app.Find("text:Encryption Not Set Up")
	app.Find("text:Log Out")
}

func TestVerifyDeviceCompareEmojiFitsNarrowWindow(t *testing.T) {
	const width = 360
	app := startUnverified(t, nsgotest.Size(width, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationCompare,
			DeviceName: "Phone",
			Emojis: sasEmojis("🐶", "Dog", "🐱", "Cat", "🦁", "Lion", "🐎", "Horse",
				"🦄", "Unicorn", "🐷", "Pig", "🎧", "Headphones"),
		}
	})
	app.Find("text:Compare Emoji")
	app.Find("text:They Match")
	app.Find("text:They Don't Match")
	for _, name := range []string{"Dog", "Headphones"} {
		f := app.Find("text:" + name).Frame
		if f.Origin.X < 0 || f.Origin.X+f.Size.Width > width {
			t.Fatalf("%s overflows the %dpt window: %+v", name, width, f)
		}
	}
}

func sasEmojis(pairs ...string) []state.SASEmoji {
	out := make([]state.SASEmoji, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, state.SASEmoji{Emoji: pairs[i], Description: pairs[i+1]})
	}
	return out
}

func TestVerificationDialogInWorkspace(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.Initialized = true
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Verification = state.Verification{
			TxnID:      "txn",
			Phase:      state.VerificationIncoming,
			Incoming:   true,
			DeviceName: "New Laptop",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 640))
	app.Find("text:Verification Request")
	app.Find("text:New Laptop wants to verify with this device. Accept only if you started this.")
	app.Find("text:Decline")

	st.WithLock(func(s *state.Store) { s.Verification = state.Verification{} })
	a.NotifyStateChanged()
	app.Settle()
	app.WaitForGone("text:Verification Request", time.Second)
}

func TestVerifyDeviceShowsQRCode(t *testing.T) {
	app := startUnverified(t, nsgotest.Size(360, 720), func(s *state.Store) {
		s.Verification = state.Verification{
			TxnID:          "txn",
			Phase:          state.VerificationShowQR,
			DeviceName:     "Phone",
			QRCode:         []byte("MATRIX\x02\x02\x00\x03txn0123456789abcdef"),
			EmojiAvailable: true,
		}
	})
	app.Find("text:Scan this code with Phone.")
	code := app.Find("label:Verification code").Frame
	if code.Size.Width <= 0 || code.Origin.X < 0 || code.Origin.X+code.Size.Width > 360 {
		t.Fatalf("QR code does not fit the window: %+v", code)
	}
	app.Find("text:Compare Emoji Instead")
}
