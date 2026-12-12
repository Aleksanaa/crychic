// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type testCredentialStore map[string]string

func (store testCredentialStore) Get(account string) (string, bool, error) {
	value, found := store[account]
	return value, found, nil
}

func (store testCredentialStore) Set(account, value string) error {
	store[account] = value
	return nil
}

func (store testCredentialStore) Delete(account string) error {
	delete(store, account)
	return nil
}

func TestPrivacySecurityLocalCredentials(t *testing.T) {
	for _, tt := range []struct {
		name     string
		store    matrix.SecretStore
		status   string
		statusZH string
	}{
		{"system storage", make(testCredentialStore), "Protected by secure storage", "已启用安全存储"},
		{"no system storage", nil, "Secure storage off", "未启用安全存储"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a, app := newMutualRoomsUITestApp(t, "")
			a.openSettingsTab("privacy")
			app.Settle()
			app.Find("text:Saved Sign-In")

			service, err := matrix.NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), a.store, nil, a.NotifyStateChanged, tt.store)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(service.Stop)
			app.Post(func() {
				a.BindMatrix(service)
				a.NotifyStateChanged()
			})
			app.Settle()
			app.Find("text:" + tt.status)

			app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
			app.Settle()
			app.Find("text:" + tt.statusZH)
		})
	}
}

func TestPrivacySecurityMatrixSummary(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.store.WithLock(func(st *state.Store) {
		st.Account.HomeserverURL = "https://matrix.example.org"
	})
	a.openSettingsTab("privacy")
	app.Settle()
	app.Find("text:matrix.example.org · Certificate not yet verified")
	if views := app.Query("text:Verified"); len(views) > 0 {
		t.Fatal("workspace restore was shown as device verification")
	}

	app.Post(func() {
		a.store.WithLock(func(st *state.Store) {
			st.Account.HomeserverURL = "http://matrix.example.org:8008"
			st.Account.DeviceVerification = state.DeviceVerified
			st.Account.HasCrossSigning = true
		})
		a.NotifyStateChanged()
	})
	app.Settle()
	app.Find("text:matrix.example.org:8008 · Unencrypted (HTTP)")
	app.Find("text:Verified")
	app.Find("text:Set up")
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	app.Find("text:matrix.example.org:8008 · 未加密（HTTP）")
	app.Find("text:已验证")
	app.Find("text:已设置")
}

func TestPrivacySecurityCompactNavigationAndScrolling(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(390, 700))
	a.openSettingsTab("privacy")
	app.Settle()
	app.Press(`text:"Privacy & Security"`)
	app.Settle()
	app.Find("text:Export Room Keys")
	app.ScrollIntoView("text:Ignored Users")
	app.ScrollIntoView("text:Import Room Keys")
	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Path: "/tmp/element-keys.txt", Name: "element-keys.txt"}}
	}
	app.Press("text:Import Room Keys")
	app.Settle()
	app.Find("text:Enter the passphrase for element-keys.txt.")
}

func TestSecurityTabExportRejectsMismatchedPassphrase(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.openSettingsTab("privacy")
	app.Advance(0)

	app.SaveFile = func(nsgotest.FileSave) string {
		t.Fatal("key file saved despite mismatched passphrases")
		return ""
	}
	app.Press("text:Export Room Keys")
	app.Advance(0)
	app.Press(`text:"Export"`)
	app.Find("text:Enter a passphrase")

	app.Type("role:dialog Export Room Keys >> role:textbox >> nth=0", "one")
	app.Type("role:dialog Export Room Keys >> role:textbox >> nth=1", "two")
	app.Press(`text:"Export"`)
	app.Find("text:Passphrases do not match")
}

func TestSecurityTabImportNamesChosenFile(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.openSettingsTab("privacy")
	app.Advance(0)

	app.PickFiles = func(nsgotest.FilePick) []core.File {
		return []core.File{{Path: "/tmp/element-keys.txt", Name: "element-keys.txt"}}
	}
	app.Press("text:Import Room Keys")
	app.Advance(0)
	app.Find("text:Enter the passphrase for element-keys.txt.")
	if n := len(app.Query("role:dialog Import Room Keys >> role:textbox")); n != 1 {
		t.Fatalf("import passphrase fields = %d, want 1", n)
	}
}
