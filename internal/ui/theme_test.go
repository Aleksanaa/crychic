// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

func TestLattePaletteMatchesOfficialSlots(t *testing.T) {
	latte := LattePalette()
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
	t.Logf("derived Latte surfaces: CardBG=%#08x PopoverBG=%#08x EntryBG=%#08x AccentFG=%#08x",
		uint32(latte.CardBG), uint32(latte.PopoverBG), uint32(latte.EntryBG), uint32(latte.AccentFG))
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

	theme := BuildTheme()
	if theme.Dark.Background != mocha.ViewBG || theme.Light.Background != LattePalette().ViewBG {
		t.Errorf("BuildTheme backgrounds mismatch")
	}
	mapped := theme.Mapped(core.OKLCHScheme{Hue: 90})
	if mapped.Dark.Accent == theme.Dark.Accent || mapped.Light.Accent == theme.Light.Accent {
		t.Errorf("Theme.Mapped did not map accents")
	}
}

func TestBackdropSVGsCache(t *testing.T) {
	m1 := backdropSVGs(MochaPalette())
	m2 := backdropSVGs(MochaPalette())
	l1 := backdropSVGs(LattePalette())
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
