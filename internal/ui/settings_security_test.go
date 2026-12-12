// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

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

func TestPrivacySecurityKeepsCrossSigningSummary(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "")
	a.store.WithLock(func(st *state.Store) {
		st.Account.HomeserverURL = "https://matrix.example.org"
	})
	a.openSettingsTab("privacy")
	app.Settle()
	for _, label := range []string{"Homeserver Connection", "Connection Security", "This Device"} {
		if app.Exists("text:" + label) {
			t.Fatalf("%q still shown on Privacy & Security", label)
		}
	}

	app.Post(func() {
		a.store.WithLock(func(st *state.Store) {
			st.Account.HasCrossSigning = true
		})
		a.NotifyStateChanged()
	})
	app.Settle()
	app.Find("text:Cross-signing set up")
	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	app.Settle()
	app.Find("text:已设置交叉签名")
}

func TestMatrixEncryptionDetailsShowsTrustChain(t *testing.T) {
	const master id.Ed25519 = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	const selfSigning id.Ed25519 = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBA"
	const device id.Ed25519 = "CCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCCA"
	for _, test := range []struct {
		name  string
		width core.Points
	}{
		{"desktop", 1000}, {"compact", 390},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := loggedInStoreForI18nTest()
			store.WithLock(func(st *state.Store) {
				st.Account.TrustChain = state.MatrixTrustChain{
					Loaded: true, MasterKey: master, FirstMasterKey: master, SelfSigningKey: selfSigning, DeviceKey: device,
					SelfSigningSignature: state.SignatureValid, DeviceSignature: state.SignatureMissing,
				}
			})
			a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), store)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(test.width, 700))
			a.openSettingsTab("privacy")
			app.Settle()
			if test.name == "compact" {
				app.Press(`text:"Privacy & Security"`)
			}
			app.Press(`text:"Matrix Encryption"`)
			app.Settle()
			requireTexts(t, app, "Account Master Key", master.Fingerprint(), "Device Signing Key", "Signature verified", "Signature missing", "This Device’s Key")
			app.Press("label:Copy fingerprint: Account Master Key")
			if app.Clipboard != master.Fingerprint() {
				t.Fatalf("clipboard = %q, want master key fingerprint", app.Clipboard)
			}
			app.Post(func() {
				store.WithLock(func(st *state.Store) {
					st.Account.TrustChain.FirstMasterKey = device
				})
				a.NotifyStateChanged()
			})
			app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
			app.Settle()
			requireTexts(t, app, "Matrix 加密", "账户主密钥已更换", "最初的账户主密钥", "新密钥待此设备签署", "签名有效", "缺少签名")
			app.Press("label:返回")
			app.Settle()
			app.Find("text:本机登录信息")
		})
	}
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
