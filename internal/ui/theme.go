// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

// Palette holds Catppuccin Mocha / Latte colors mapped to Libadwaita semantic roles.
type Palette struct {
	Mode config.ThemeMode

	// Catppuccin base ramp
	Crust    core.Color
	Mantle   core.Color
	Base     core.Color
	Surface0 core.Color
	Surface1 core.Color
	Surface2 core.Color
	Overlay0 core.Color
	Overlay1 core.Color
	Subtext0 core.Color
	Subtext1 core.Color
	Text     core.Color

	// Catppuccin accents
	Blue     core.Color
	Sapphire core.Color
	Sky      core.Color
	Teal     core.Color
	Green    core.Color
	Yellow   core.Color
	Peach    core.Color
	Maroon   core.Color
	Red      core.Color
	Pink     core.Color
	Mauve    core.Color
	Lavender core.Color

	// Libadwaita semantic surfaces
	RailBG       core.Color
	SidebarBG    core.Color
	ViewBG       core.Color
	CardBG       core.Color
	PopoverBG    core.Color
	EntryBG      core.Color
	HoverBG      core.Color
	ActiveBG     core.Color
	AccentSoft   core.Color
	AccentBorder core.Color
	AccentFG     core.Color
	Hairline     core.Color
	CardBorder   core.Color
	FocusRing    core.Color
	ShadowColor  core.Color

	// Deterministic 10-color user/room palette
	Users [10]core.Color
}

// MochaPalette returns the official Catppuccin Mocha palette mapped to Libadwaita.
func MochaPalette() Palette {
	crust := core.RGB(0x11111b)
	mantle := core.RGB(0x181825)
	base := core.RGB(0x1e1e2e)
	surface0 := core.RGB(0x313244)
	surface1 := core.RGB(0x45475a)
	surface2 := core.RGB(0x585b70)
	overlay0 := core.RGB(0x6c7086)
	overlay1 := core.RGB(0x7f849c)
	subtext0 := core.RGB(0xa6adc8)
	subtext1 := core.RGB(0xbac2de)
	text := core.RGB(0xcdd6f4)

	blue := core.RGB(0x89b4fa)
	sapphire := core.RGB(0x74c7ec)
	sky := core.RGB(0x89dceb)
	teal := core.RGB(0x94e2d5)
	green := core.RGB(0xa6e3a1)
	yellow := core.RGB(0xf9e2af)
	peach := core.RGB(0xfab387)
	maroon := core.RGB(0xeba0ac)
	red := core.RGB(0xf38ba8)
	pink := core.RGB(0xf5c2e7)
	mauve := core.RGB(0xcba6f7)
	lavender := core.RGB(0xb4befe)

	return Palette{
		Mode:         config.ThemeMocha,
		Crust:        crust,
		Mantle:       mantle,
		Base:         base,
		Surface0:     surface0,
		Surface1:     surface1,
		Surface2:     surface2,
		Overlay0:     overlay0,
		Overlay1:     overlay1,
		Subtext0:     subtext0,
		Subtext1:     subtext1,
		Text:         text,
		Blue:         blue,
		Sapphire:     sapphire,
		Sky:          sky,
		Teal:         teal,
		Green:        green,
		Yellow:       yellow,
		Peach:        peach,
		Maroon:       maroon,
		Red:          red,
		Pink:         pink,
		Mauve:        mauve,
		Lavender:     lavender,
		RailBG:       crust,
		SidebarBG:    mantle,
		ViewBG:       base,
		CardBG:       core.RGB(0x242536),
		PopoverBG:    core.RGB(0x27283b),
		EntryBG:      core.RGB(0x161622),
		HoverBG:      core.RGBA(0xcdd6f4, 0.065),
		ActiveBG:     core.RGBA(0xcdd6f4, 0.115),
		AccentSoft:   core.RGBA(0x89b4fa, 0.16),
		AccentBorder: core.RGBA(0x89b4fa, 0.36),
		AccentFG:     crust,
		Hairline:     core.RGBA(0xcdd6f4, 0.07),
		CardBorder:   core.RGBA(0xcdd6f4, 0.095),
		FocusRing:    core.RGBA(0x89b4fa, 0.55),
		ShadowColor:  core.RGBA(0x000000, 0.36),
		Users: [10]core.Color{
			blue, sapphire, teal, green, peach, maroon, pink, mauve, lavender, yellow,
		},
	}
}

// LattePalette returns the official Catppuccin Latte palette mapped to Libadwaita.
func LattePalette() Palette {
	crust := core.RGB(0xdce0e8)
	mantle := core.RGB(0xe6e9ef)
	base := core.RGB(0xeff1f5)
	surface0 := core.RGB(0xccd0da)
	surface1 := core.RGB(0xbcc0cc)
	surface2 := core.RGB(0xacb0be)
	overlay0 := core.RGB(0x9ca0b0)
	overlay1 := core.RGB(0x8c8fa1)
	subtext0 := core.RGB(0x6c6f85)
	subtext1 := core.RGB(0x5c5f77)
	text := core.RGB(0x4c4f69)

	blue := core.RGB(0x1e66f5)
	sapphire := core.RGB(0x209fb5)
	sky := core.RGB(0x04a5e5)
	teal := core.RGB(0x179299)
	green := core.RGB(0x40a02b)
	yellow := core.RGB(0xdf8e1d)
	peach := core.RGB(0xfe640b)
	maroon := core.RGB(0xe64553)
	red := core.RGB(0xd20f39)
	pink := core.RGB(0xea76cb)
	mauve := core.RGB(0x8839ef)
	lavender := core.RGB(0x7287fd)

	return Palette{
		Mode:         config.ThemeLatte,
		Crust:        crust,
		Mantle:       mantle,
		Base:         base,
		Surface0:     surface0,
		Surface1:     surface1,
		Surface2:     surface2,
		Overlay0:     overlay0,
		Overlay1:     overlay1,
		Subtext0:     subtext0,
		Subtext1:     subtext1,
		Text:         text,
		Blue:         blue,
		Sapphire:     sapphire,
		Sky:          sky,
		Teal:         teal,
		Green:        green,
		Yellow:       yellow,
		Peach:        peach,
		Maroon:       maroon,
		Red:          red,
		Pink:         pink,
		Mauve:        mauve,
		Lavender:     lavender,
		RailBG:       crust,
		SidebarBG:    mantle,
		ViewBG:       base,
		CardBG:       core.RGB(0xffffff),
		PopoverBG:    core.RGB(0xffffff),
		EntryBG:      core.RGB(0xe1e5ed),
		HoverBG:      core.RGBA(0x4c4f69, 0.06),
		ActiveBG:     core.RGBA(0x4c4f69, 0.11),
		AccentSoft:   core.RGBA(0x1e66f5, 0.12),
		AccentBorder: core.RGBA(0x1e66f5, 0.32),
		AccentFG:     core.RGB(0xffffff),
		Hairline:     core.RGBA(0x4c4f69, 0.11),
		CardBorder:   core.RGBA(0x4c4f69, 0.14),
		FocusRing:    core.RGBA(0x1e66f5, 0.45),
		ShadowColor:  core.RGBA(0x000000, 0.14),
		Users: [10]core.Color{
			blue, sapphire, teal, green, peach, maroon, pink, mauve, lavender, yellow,
		},
	}
}

// PaletteFor returns the palette for the requested Catppuccin flavor.
func PaletteFor(mode config.ThemeMode) Palette {
	if mode == config.ThemeLatte {
		return LattePalette()
	}
	return MochaPalette()
}

// UserColor returns a deterministic Catppuccin accent color for a user or room.
func (p Palette) UserColor(idx int) core.Color {
	if idx < 0 {
		idx = -idx
	}
	return p.Users[idx%len(p.Users)]
}

func edgesXY(x, y core.Points) core.Edges {
	return core.Edges{Left: x, Right: x, Top: y, Bottom: y}
}

// BuildTheme builds a *core.Theme configured with Catppuccin Mocha & Latte.
func BuildTheme() *core.Theme {
	mocha := MochaPalette()
	latte := LattePalette()

	t := core.DefaultTheme()
	t.Radius = 8

	t.Dark.Background = mocha.ViewBG
	t.Dark.Surface = mocha.CardBG
	t.Dark.Text = mocha.Text
	t.Dark.TextMuted = mocha.Subtext0
	t.Dark.Border = mocha.CardBorder
	t.Dark.Accent = mocha.Blue
	t.Dark.Danger = mocha.Red

	t.Light.Background = latte.ViewBG
	t.Light.Surface = latte.CardBG
	t.Light.Text = latte.Text
	t.Light.TextMuted = latte.Subtext0
	t.Light.Border = latte.CardBorder
	t.Light.Accent = latte.Blue
	t.Light.Danger = latte.Red

	return t
}
