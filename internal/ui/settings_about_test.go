// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic"
	"crychic/assets"
	"crychic/internal/config"
)

func TestParseAboutEntity(t *testing.T) {
	tests := []struct {
		url         string
		roundedRect bool
		wantLabel   string
		wantAvatar  string
		wantRounded bool
	}{
		{
			url:         "https://github.com/Moraxyc",
			roundedRect: false,
			wantLabel:   "Moraxyc",
			wantAvatar:  "https://github.com/Moraxyc.png?size=96",
			wantRounded: false,
		},
		{
			url:         "https://github.com/nsgo-dev/",
			roundedRect: true,
			wantLabel:   "nsgo-dev",
			wantAvatar:  "https://github.com/nsgo-dev.png?size=96",
			wantRounded: true,
		},
		{
			url:         "https://github.com/TelegramMessenger/",
			roundedRect: true,
			wantLabel:   "TelegramMessenger",
			wantAvatar:  "https://github.com/TelegramMessenger.png?size=96",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/sable/",
			roundedRect: true,
			wantLabel:   "Sable",
			wantAvatar:  "https://matrix.org/ecosystem/clients/sable.svg",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/fractal/",
			roundedRect: true,
			wantLabel:   "Fractal",
			wantAvatar:  "https://matrix.org/ecosystem/clients/fractal.svg",
			wantRounded: true,
		},
		{
			url:         "https://matrix.org/ecosystem/clients/element/",
			roundedRect: true,
			wantLabel:   "Element",
			wantAvatar:  "https://matrix.org/ecosystem/clients/element.svg",
			wantRounded: true,
		},
	}

	for _, tc := range tests {
		got := parseAboutEntity(tc.url, tc.roundedRect)
		if got.label != tc.wantLabel {
			t.Errorf("parseAboutEntity(%q).label = %q, want %q", tc.url, got.label, tc.wantLabel)
		}
		if got.avatarURL != tc.wantAvatar {
			t.Errorf("parseAboutEntity(%q).avatarURL = %q, want %q", tc.url, got.avatarURL, tc.wantAvatar)
		}
		if got.targetURL != tc.url {
			t.Errorf("parseAboutEntity(%q).targetURL = %q, want %q", tc.url, got.targetURL, tc.url)
		}
		if got.roundedRect != tc.wantRounded {
			t.Errorf("parseAboutEntity(%q).roundedRect = %v, want %v", tc.url, got.roundedRect, tc.wantRounded)
		}
	}
}

func TestAboutPageRendersLogoVersionAndAcknowledgmentPills(t *testing.T) {
	if svg := assets.AppLogo(); svg == nil {
		t.Fatal("assets.AppLogo() returned nil")
	}

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))

	a.openSettingsTab("about")
	app.Settle()

	app.Find("id:about-app-logo")
	app.Find("id:about-app-name")
	app.Find(`role:dialog >> text:"Version"`)
	app.Find(`role:dialog >> text:"License"`)
	app.Find(`role:dialog >> text:"AGPL-3.0-or-later"`)
	app.Find("id:about-acknowledgments")
	if !strings.Contains(crychic.License, "GNU AFFERO GENERAL PUBLIC LICENSE") {
		t.Fatal("embedded crychic.License missing AGPL header")
	}

	wantPills := []string{
		"about-pill-moraxyc",
		"about-pill-aleksanaa",
		"about-pill-nsgo-dev",
		"about-pill-oneo-me",
		"about-pill-houko",
		"about-pill-gomuks",
		"about-pill-mautrix",
		"about-pill-telegrammessenger",
		"about-pill-sable",
		"about-pill-fractal",
		"about-pill-element",
	}
	for _, id := range wantPills {
		pillBounds := app.Find("id:" + id).Bounds()
		if pillBounds.Size.Height > 20 {
			t.Fatalf("pill %s height = %v, want <= 20 (default pill height)", id, pillBounds.Size.Height)
		}
	}

	// Opening License shows the embedded AGPL text in a popup.
	app.Press(`role:dialog >> text:"License"`)
	app.Settle()
	app.Find("id:about-license-text")
	a.licenseOpen.Set(false)
	app.Settle()

	// Scroll to bottom and verify the last line is visible inside the scroll viewport.
	app.Scroll("id:about-acknowledgments", 2000)
	app.Settle()
	thanksBounds := app.Find("id:about-ack-thanks").Bounds()
	if thanksBounds.Origin.Y+thanksBounds.Size.Height > 900 {
		t.Fatalf("after scrolling to bottom, thanks text (%+v) extends past window", thanksBounds)
	}
}
