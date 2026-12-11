// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
)

func TestLattePaletteMatchesOfficialSlots(t *testing.T) {
	latte := PaletteForScheme(config.SchemeCatppuccin, false, config.AccentDefault)
	if latte.Mode != config.ThemeLatte {
		t.Fatalf("Mode = %q, want %q", latte.Mode, config.ThemeLatte)
	}

	checks := []struct {
		name string
		got  core.Color
		want core.Color
	}{
		{"Crust", latte.Crust, core.RGB(0xdce0e8)},
		{"Mantle", latte.Mantle, core.RGB(0xe6e9ef)},
		{"Base", latte.Base, core.RGB(0xeff1f5)},
		{"Surface0", latte.Surface0, core.RGB(0xccd0da)},
		{"Surface1", latte.Surface1, core.RGB(0xbcc0cc)},
		{"Surface2", latte.Surface2, core.RGB(0xacb0be)},
		{"Overlay0", latte.Overlay0, core.RGB(0x9ca0b0)},
		{"Overlay1", latte.Overlay1, core.RGB(0x8c8fa1)},
		{"Subtext0", latte.Subtext0, core.RGB(0x6c6f85)},
		{"Subtext1", latte.Subtext1, core.RGB(0x5c5f77)},
		{"Text", latte.Text, core.RGB(0x4c4f69)},
		{"Blue", latte.Blue, core.RGB(0x1e66f5)},
		{"Sapphire", latte.Sapphire, core.RGB(0x209fb5)},
		{"Sky", latte.Sky, core.RGB(0x04a5e5)},
		{"Teal", latte.Teal, core.RGB(0x179299)},
		{"Green", latte.Green, core.RGB(0x40a02b)},
		{"Yellow", latte.Yellow, core.RGB(0xdf8e1d)},
		{"Peach", latte.Peach, core.RGB(0xfe640b)},
		{"Maroon", latte.Maroon, core.RGB(0xe64553)},
		{"Red", latte.Red, core.RGB(0xd20f39)},
		{"Pink", latte.Pink, core.RGB(0xea76cb)},
		{"Mauve", latte.Mauve, core.RGB(0x8839ef)},
		{"Lavender", latte.Lavender, core.RGB(0x7287fd)},
		{"HoverBG", latte.HoverBG, core.RGBA(0x4c4f69, 0.065)},
		{"ActiveBG", latte.ActiveBG, core.RGBA(0x4c4f69, 0.115)},
		{"Hairline", latte.Hairline, core.RGBA(0x4c4f69, 0.07)},
		{"CardBorder", latte.CardBorder, core.RGBA(0x4c4f69, 0.095)},
		{"FocusRing", latte.FocusRing, core.RGBA(0x1e66f5, 0.55)},
		{"SelectionBG", latte.SelectionBG, core.RGBA(0x1e66f5, 0.34)},
		{"ShadowColor", latte.ShadowColor, core.RGBA(0x000000, 0.14)},
	}
	for _, tc := range checks {
		if tc.got != tc.want {
			t.Errorf("%s = %#08x, want %#08x", tc.name, uint32(tc.got), uint32(tc.want))
		}
	}
	if latte.ViewBG.Dark() {
		t.Errorf("Latte ViewBG %#08x should not be dark", uint32(latte.ViewBG))
	}
	if latte.CardBG.Dark() || latte.PopoverBG.Dark() || latte.EntryBG.Dark() {
		t.Errorf("Latte derived surfaces should be light: Card=%#08x Popover=%#08x Entry=%#08x",
			uint32(latte.CardBG), uint32(latte.PopoverBG), uint32(latte.EntryBG))
	}
}

func TestGraphiteSchemeSlots(t *testing.T) {
	graphite := PaletteForScheme(config.SchemeGraphite, true, config.AccentDefault)
	if graphite.ViewBG != core.RGB(0x141414) || graphite.Blue != core.RGB(0x7cafc4) {
		t.Errorf("Graphite ViewBG=%#08x Blue=%#08x, want base00 and base0D",
			uint32(graphite.ViewBG), uint32(graphite.Blue))
	}
	if graphite.Text != core.RGB(0xf2f4f8) {
		t.Errorf("Graphite Text=%#08x, want base05", uint32(graphite.Text))
	}
	light := PaletteForScheme(config.SchemeGraphite, false, config.AccentDefault)
	if light.ViewBG != core.RGB(0xf8f8f8) || light.Text != core.RGB(0x383838) {
		t.Errorf("Graphite Light ViewBG=%#08x Text=%#08x, want base00 and base05",
			uint32(light.ViewBG), uint32(light.Text))
	}
}

func TestAllSchemesLightDarkAndContrast(t *testing.T) {
	for _, sc := range AvailableSchemes {
		light := PaletteForScheme(sc.ID, false, config.AccentDefault)
		dark := PaletteForScheme(sc.ID, true, config.AccentDefault)
		if light.ViewBG.Dark() {
			t.Errorf("%s light ViewBG %#08x is dark", sc.ID, uint32(light.ViewBG))
		}
		if !dark.ViewBG.Dark() {
			t.Errorf("%s dark ViewBG %#08x is not dark", sc.ID, uint32(dark.ViewBG))
		}
		if contrastRatio(light.ViewBG, light.Text) < 4.5 {
			t.Errorf("%s light text contrast %.2f < 4.5", sc.ID, contrastRatio(light.ViewBG, light.Text))
		}
		if contrastRatio(dark.ViewBG, dark.Text) < 4.5 {
			t.Errorf("%s dark text contrast %.2f < 4.5", sc.ID, contrastRatio(dark.ViewBG, dark.Text))
		}
		if light.ShadowColor != core.RGBA(0x000000, 0.14) {
			t.Errorf("%s light ShadowColor = %#08x", sc.ID, uint32(light.ShadowColor))
		}
		if dark.ShadowColor != core.RGBA(0x000000, 0.36) {
			t.Errorf("%s dark ShadowColor = %#08x", sc.ID, uint32(dark.ShadowColor))
		}
	}
}

func TestAccentChoicesPreserveAlphaAndContrast(t *testing.T) {
	for _, sc := range AvailableSchemes {
		for _, dark := range []bool{false, true} {
			base := PaletteForScheme(sc.ID, dark, config.AccentDefault)
			for _, ac := range AvailableAccents {
				got := PaletteForScheme(sc.ID, dark, ac.ID)
				if got.Red != base.Red || got.Green != base.Green {
					t.Errorf("%s dark=%v accent=%q changed semantic Red/Green", sc.ID, dark, ac.ID)
				}
				if got.FocusRing&0xff != base.FocusRing&0xff || got.SelectionBG&0xff != base.SelectionBG&0xff {
					t.Errorf("%s dark=%v accent=%q changed FocusRing/SelectionBG alpha", sc.ID, dark, ac.ID)
				}
				if ac.ID != config.AccentDefault && got.Blue == base.Blue && ac.ID != config.AccentBlue {
					t.Errorf("%s dark=%v accent=%q did not shift Blue", sc.ID, dark, ac.ID)
				}
				if c := contrastRatio(got.Blue, got.AccentFG); c < 3.0 {
					t.Errorf("%s dark=%v accent=%q AccentFG contrast %.2f < 3.0 (bg=%#08x fg=%#08x)",
						sc.ID, dark, ac.ID, c, uint32(got.Blue), uint32(got.AccentFG))
				}
			}
		}
	}
}

func TestMapPaletteAndBuildTheme(t *testing.T) {
	mocha := MochaPalette()
	shifted := MapPalette(mocha, core.OKLCHScheme{Hue: 120})
	if shifted.Blue == mocha.Blue {
		t.Errorf("OKLCH hue shift did not change Blue (%#08x)", uint32(shifted.Blue))
	}
	if shifted.ShadowColor != core.RGBA(0x000000, 0.36) {
		t.Errorf("ShadowColor = %#08x, want dark shadow", uint32(shifted.ShadowColor))
	}
	if shifted.HoverBG&0xff != mocha.HoverBG&0xff {
		t.Errorf("HoverBG alpha changed: %#08x vs %#08x", uint32(shifted.HoverBG), uint32(mocha.HoverBG))
	}

	theme := BuildThemeFor(config.SchemeNord, config.AccentMauve)
	nordDark := PaletteForScheme(config.SchemeNord, true, config.AccentMauve)
	nordLight := PaletteForScheme(config.SchemeNord, false, config.AccentMauve)
	if theme.Dark.Background != nordDark.ViewBG || theme.Dark.Accent != nordDark.Blue {
		t.Errorf("BuildThemeFor dark mismatch")
	}
	if theme.Light.Background != nordLight.ViewBG || theme.Light.Accent != nordLight.Blue {
		t.Errorf("BuildThemeFor light mismatch")
	}
}

func TestBackdropSVGsCache(t *testing.T) {
	m1 := backdropSVGs(MochaPalette())
	m2 := backdropSVGs(MochaPalette())
	l1 := backdropSVGs(PaletteForScheme(config.SchemeCatppuccin, false, config.AccentDefault))
	if len(m1) != len(commBackdropSlots) || len(l1) != len(commBackdropSlots) {
		t.Fatalf("unexpected backdrop count: mocha=%d latte=%d", len(m1), len(l1))
	}
	if m1[0] != m2[0] {
		t.Errorf("expected cached SVG pointer reuse for same palette")
	}
	if m1[0] == l1[0] {
		t.Errorf("expected distinct backdrop SVGs for Mocha vs Latte")
	}
}

func TestAppAppearanceSystemAndSchemeSwitching(t *testing.T) {
	prefs := config.DefaultPreferences()
	prefs.Appearance = config.AppearanceSystem
	prefs.ColorScheme = config.SchemeNord
	prefs.Accent = config.AccentGreen

	ps := config.NewPrefsStore("", prefs)
	a := NewApp(config.Dirs{}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 700), nsgotest.Environment(core.Environment{Dark: false}))
	app.Advance(0)

	if a.isDark() {
		t.Fatalf("expected light palette when AppearanceSystem and env.Dark=false")
	}
	if got, want := a.palette().ViewBG, PaletteForScheme(config.SchemeNord, false, config.AccentGreen).ViewBG; got != want {
		t.Fatalf("light ViewBG = %#08x, want %#08x", uint32(got), uint32(want))
	}

	app.SetEnvironment(core.Environment{Dark: true})
	app.Advance(0)
	if !a.isDark() {
		t.Fatalf("expected dark palette when AppearanceSystem and env.Dark=true")
	}
	if got, want := a.palette().ViewBG, PaletteForScheme(config.SchemeNord, true, config.AccentGreen).ViewBG; got != want {
		t.Fatalf("dark ViewBG = %#08x, want %#08x", uint32(got), uint32(want))
	}

	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()

	a.toggleTheme(rcx)
	app.Advance(0)
	if a.isDark() {
		t.Fatalf("expected toggleTheme from dark to switch to light")
	}
	if got := ps.Get(); got.Appearance != config.AppearanceLight || got.ColorScheme != config.SchemeNord || got.Accent != config.AccentGreen {
		t.Fatalf("toggleTheme did not preserve scheme/accent: %+v", got)
	}

	a.setColorScheme(rcx, config.SchemeRosePine)
	a.setAccentColor(rcx, config.AccentMauve)
	app.Advance(0)
	if got := rcx.Theme().Light.Background; got != PaletteForScheme(config.SchemeRosePine, false, config.AccentMauve).ViewBG {
		t.Fatalf("cx.Theme() Light.Background = %#08x, want Rosé Pine Dawn", uint32(got))
	}
	if got := rcx.Theme().Dark.Accent; got != PaletteForScheme(config.SchemeRosePine, true, config.AccentMauve).Blue {
		t.Fatalf("cx.Theme() Dark.Accent = %#08x, want Rosé Pine Mauve", uint32(got))
	}
}

func TestAppearanceSettingsControls(t *testing.T) {
	dir := t.TempDir()
	ps := config.NewPrefsStore(dir, config.DefaultPreferences())
	a := NewApp(config.Dirs{Config: dir}, ps, loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1180, 760), nsgotest.Environment(core.Environment{Dark: true}))
	app.Advance(0)

	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Press("text:Light")
	app.Advance(0)
	if a.isDark() || ps.Get().Appearance != config.AppearanceLight {
		t.Fatalf("after clicking Light: dark=%v prefs=%+v", a.isDark(), ps.Get())
	}

	app.Press("text:Gruvbox")
	app.Advance(0)
	if ps.Get().ColorScheme != config.SchemeGruvbox {
		t.Fatalf("after clicking Gruvbox: scheme=%q", ps.Get().ColorScheme)
	}

	app.Press("label:Mauve")
	app.Advance(0)
	if ps.Get().Accent != config.AccentMauve {
		t.Fatalf("after clicking Mauve: accent=%q", ps.Get().Accent)
	}

	app.Press("text:System")
	app.Advance(0)
	if !a.isDark() || ps.Get().Appearance != config.AppearanceSystem {
		t.Fatalf("after clicking System (env.Dark=true): dark=%v prefs=%+v", a.isDark(), ps.Get())
	}

	ps.Flush()
	loaded := config.LoadPreferences(dir)
	if loaded.Appearance != config.AppearanceSystem || loaded.ColorScheme != config.SchemeGruvbox || loaded.Accent != config.AccentMauve {
		t.Fatalf("reloaded prefs mismatch: %+v", loaded)
	}
}
