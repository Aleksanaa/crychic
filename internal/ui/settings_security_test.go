// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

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
