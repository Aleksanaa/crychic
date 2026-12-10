// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

// SchemeInfo describes a selectable color scheme with light and dark variants.
//
// Schemes sharing a Family are dark flavors of one theme with a common light
// variant (Catppuccin Frappé, Macchiato, and Mocha all pair with Latte). The
// settings page shows a family as a single row with an inline flavor selector.
type SchemeInfo struct {
	ID         config.ColorSchemeID
	Label      string
	Family     string
	Flavor     string
	LightLabel string
	light      func() core.ColorScheme
	dark       func() core.ColorScheme
}

// Title names the scheme as it renders for the given polarity: the family
// name in dark mode (the flavor is picked separately), the light variant's
// name in light mode.
func (s SchemeInfo) Title(dark bool) string {
	switch {
	case !dark && s.LightLabel != "":
		return s.LightLabel
	case dark && s.Family != "":
		return s.Family
	default:
		return s.Label
	}
}

// AccentInfo describes an accent override option and its preview swatch.
type AccentInfo struct {
	ID     config.AccentChoice
	Swatch core.Color
	hue    float64
}

type paletteKey struct {
	scheme config.ColorSchemeID
	dark   bool
	accent config.AccentChoice
}

var (
	paletteCacheMu sync.RWMutex
	paletteCache   = make(map[paletteKey]Palette)
)

// AvailableSchemes lists the built-in color schemes in display order.
var AvailableSchemes = []SchemeInfo{
	{
		ID:         config.SchemeCatppuccinFrappe,
		Label:      "Catppuccin Frappé",
		Family:     "Catppuccin",
		Flavor:     "Frappé",
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors),
		dark:       anchorSchemeFunc(frappeAnchors),
	},
	{
		ID:         config.SchemeCatppuccinMacchiato,
		Label:      "Catppuccin Macchiato",
		Family:     "Catppuccin",
		Flavor:     "Macchiato",
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors),
		dark:       anchorSchemeFunc(macchiatoAnchors),
	},
	{
		ID:         config.SchemeCatppuccin,
		Label:      "Catppuccin Mocha",
		Family:     "Catppuccin",
		Flavor:     "Mocha",
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors),
		dark:       identitySchemeFunc,
	},
	{
		ID:    config.SchemeRosePine,
		Label: "Rosé Pine",
		light: anchorSchemeFunc(rosePineDawnAnchors),
		dark:  anchorSchemeFunc(rosePineAnchors),
	},
	{
		ID:    config.SchemeNord,
		Label: "Nord",
		light: anchorSchemeFunc(nordLightAnchors),
		dark:  anchorSchemeFunc(nordDarkAnchors),
	},
	{
		ID:    config.SchemeGruvbox,
		Label: "Gruvbox",
		light: anchorSchemeFunc(gruvboxLightAnchors),
		dark:  anchorSchemeFunc(gruvboxDarkAnchors),
	},
}

// AvailableAccents lists the accent override options (AccentDefault first).
var AvailableAccents = []AccentInfo{
	{ID: config.AccentDefault},
	{ID: config.AccentBlue, Swatch: core.RGB(0x3584e4), hue: 260},
	{ID: config.AccentLavender, Swatch: core.RGB(0x7287fd), hue: 278},
	{ID: config.AccentMauve, Swatch: core.RGB(0x9b59b6), hue: 305},
	{ID: config.AccentPink, Swatch: core.RGB(0xe6619c), hue: 340},
	{ID: config.AccentRed, Swatch: core.RGB(0xe04f5f), hue: 18},
	{ID: config.AccentPeach, Swatch: core.RGB(0xe67e22), hue: 50},
	{ID: config.AccentYellow, Swatch: core.RGB(0xe5a50a), hue: 86},
	{ID: config.AccentGreen, Swatch: core.RGB(0x33b277), hue: 145},
	{ID: config.AccentTeal, Swatch: core.RGB(0x2190a4), hue: 192},
}

func identitySchemeFunc() core.ColorScheme { return core.OKLCHScheme{} }

func anchorSchemeFunc(to []core.Color) func() core.ColorScheme {
	return sync.OnceValue(func() core.ColorScheme {
		s, err := core.NewAnchorScheme(mochaAnchors, to)
		if err != nil {
			panic(err)
		}
		return s
	})
}

func schemeInfoFor(id config.ColorSchemeID) SchemeInfo {
	var fallback SchemeInfo
	for _, s := range AvailableSchemes {
		if s.ID == id {
			return s
		}
		if s.ID == config.SchemeCatppuccin {
			fallback = s
		}
	}
	return fallback
}

// schemeGroups splits AvailableSchemes into settings rows: consecutive
// schemes of the same Family share a row, every other scheme stands alone.
func schemeGroups() [][]SchemeInfo {
	var groups [][]SchemeInfo
	for _, s := range AvailableSchemes {
		if n := len(groups); n > 0 && s.Family != "" && groups[n-1][0].Family == s.Family {
			groups[n-1] = append(groups[n-1], s)
			continue
		}
		groups = append(groups, []SchemeInfo{s})
	}
	return groups
}

// PaletteForScheme returns the resolved, cached Palette for the requested
// scheme, appearance polarity, and optional accent override.
func PaletteForScheme(scheme config.ColorSchemeID, dark bool, accent config.AccentChoice) Palette {
	info := schemeInfoFor(scheme)
	key := paletteKey{scheme: info.ID, dark: dark, accent: accent}

	paletteCacheMu.RLock()
	if p, ok := paletteCache[key]; ok {
		paletteCacheMu.RUnlock()
		return p
	}
	paletteCacheMu.RUnlock()

	var cs core.ColorScheme
	if dark {
		cs = info.dark()
	} else {
		cs = info.light()
	}
	p := MapPalette(MochaPalette(), cs)
	if dark {
		p.Mode = config.ThemeMocha
	} else {
		p.Mode = config.ThemeLatte
	}
	p.AccentFG = pickContrastFG(p.Blue, p.Crust, p.Text)
	p = ApplyAccent(p, accent)

	paletteCacheMu.Lock()
	paletteCache[key] = p
	paletteCacheMu.Unlock()
	return p
}

// ApplyAccent rotates p's primary accent roles to the requested accent hue
// while preserving the scheme's lightness and chroma characteristics.
func ApplyAccent(p Palette, accent config.AccentChoice) Palette {
	if accent == config.AccentDefault {
		return p
	}
	var targetHue float64
	found := false
	for _, a := range AvailableAccents {
		if a.ID == accent {
			targetHue = a.hue
			found = true
			break
		}
	}
	if !found {
		return p
	}
	delta := float32(targetHue - oklchHue(p.Blue))
	rot := core.OKLCHScheme{Hue: delta}
	p.Blue = rot.Map(p.Blue)
	p.FocusRing = rot.Map(p.FocusRing)
	p.SelectionBG = rot.Map(p.SelectionBG)
	p.AccentFG = pickContrastFG(p.Blue, p.Crust, p.Text)
	return p
}

func pickContrastFG(bg, crust, text core.Color) core.Color {
	darkPref := crust
	if !darkPref.Dark() {
		darkPref = text
	}
	if !darkPref.Dark() {
		darkPref = core.RGB(0x11111b)
	}
	lightPref := text
	if lightPref.Dark() {
		lightPref = core.RGB(0xffffff)
	}
	best := lightPref
	if contrastRatio(bg, darkPref) > contrastRatio(bg, lightPref) {
		best = darkPref
	}
	if contrastRatio(bg, best) >= 4.5 {
		return best
	}
	black, white := core.RGB(0x11111b), core.RGB(0xffffff)
	if contrastRatio(bg, black) > contrastRatio(bg, white) {
		if contrastRatio(bg, black) > contrastRatio(bg, best) {
			return black
		}
	} else if contrastRatio(bg, white) > contrastRatio(bg, best) {
		return white
	}
	return best
}

func oklchHue(c core.Color) float64 {
	r, g, b, _ := c.Components()
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	lr, lg, lb := lin(r), lin(g), lin(b)
	l := math.Cbrt(0.4122214708*lr + 0.5363325363*lg + 0.0514459929*lb)
	m := math.Cbrt(0.2119034982*lr + 0.6806995451*lg + 0.1073969566*lb)
	s := math.Cbrt(0.0883024619*lr + 0.2817188376*lg + 0.6299787005*lb)
	a := 1.9779984951*l - 2.4285922050*m + 0.4505937099*s
	bb := 0.0259040371*l + 0.7827717662*m - 0.8086757660*s
	deg := math.Mod(math.Atan2(bb, a)*180/math.Pi, 360)
	if deg < 0 {
		deg += 360
	}
	return deg
}

func relativeLuminance(c core.Color) float64 {
	r, g, b, _ := c.Components()
	lin := func(v float64) float64 {
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(r) + 0.7152*lin(g) + 0.0722*lin(b)
}

func contrastRatio(a, b core.Color) float64 {
	la, lb := relativeLuminance(a), relativeLuminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

// Official 26-slot anchor tables ordered from rosewater to crust (matching mochaAnchors).
var (
	frappeAnchors = []core.Color{
		core.RGB(0xf2d5cf), core.RGB(0xeebebe), core.RGB(0xf4b8e4), core.RGB(0xca9ee6),
		core.RGB(0xe78284), core.RGB(0xea999c), core.RGB(0xef9f76), core.RGB(0xe5c890),
		core.RGB(0xa6d189), core.RGB(0x81c8be), core.RGB(0x99d1db), core.RGB(0x85c1dc),
		core.RGB(0x8caaee), core.RGB(0xbabbf1), core.RGB(0xc6d0f5), core.RGB(0xb5bfe2),
		core.RGB(0xa5adce), core.RGB(0x949cbb), core.RGB(0x838ba7), core.RGB(0x737994),
		core.RGB(0x626880), core.RGB(0x51576d), core.RGB(0x414559), core.RGB(0x303446),
		core.RGB(0x292c3c), core.RGB(0x232634),
	}

	macchiatoAnchors = []core.Color{
		core.RGB(0xf4dbd6), core.RGB(0xf0c6c6), core.RGB(0xf5bde6), core.RGB(0xc6a0f6),
		core.RGB(0xed8796), core.RGB(0xee99a0), core.RGB(0xf5a97f), core.RGB(0xeed49f),
		core.RGB(0xa6da95), core.RGB(0x8bd5ca), core.RGB(0x91d7e3), core.RGB(0x7dc4e4),
		core.RGB(0x8aadf4), core.RGB(0xb7bdf8), core.RGB(0xcad3f5), core.RGB(0xb8c0e0),
		core.RGB(0xa5adcb), core.RGB(0x939ab7), core.RGB(0x8087a2), core.RGB(0x6e738d),
		core.RGB(0x5b6078), core.RGB(0x494d64), core.RGB(0x363a4f), core.RGB(0x24273a),
		core.RGB(0x1e2030), core.RGB(0x181926),
	}

	rosePineDawnAnchors = []core.Color{
		core.RGB(0xd7827e), core.RGB(0xd7827e), core.RGB(0xb4637a), core.RGB(0x907aa9),
		core.RGB(0xb4637a), core.RGB(0xd7827e), core.RGB(0xea9d34), core.RGB(0xea9d34),
		core.RGB(0x56949f), core.RGB(0x56949f), core.RGB(0x56949f), core.RGB(0x286983),
		core.RGB(0x286983), core.RGB(0x907aa9), core.RGB(0x575279), core.RGB(0x686486),
		core.RGB(0x797593), core.RGB(0x88849c), core.RGB(0x9893a5), core.RGB(0xaca7b7),
		core.RGB(0xcecacd), core.RGB(0xdfdad9), core.RGB(0xebe4de), core.RGB(0xfaf4ed),
		core.RGB(0xf4ede8), core.RGB(0xf2e9e1),
	}

	rosePineAnchors = []core.Color{
		core.RGB(0xebbcba), core.RGB(0xebbcba), core.RGB(0xeb6f92), core.RGB(0xc4a7e7),
		core.RGB(0xeb6f92), core.RGB(0xebbcba), core.RGB(0xf6c177), core.RGB(0xf6c177),
		core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x31748f),
		core.RGB(0x9ccfd8), core.RGB(0xc4a7e7), core.RGB(0xe0def4), core.RGB(0xb8b5d0),
		core.RGB(0x908caa), core.RGB(0x7f7b98), core.RGB(0x6e6a86), core.RGB(0x5e5a75),
		core.RGB(0x524f67), core.RGB(0x403d52), core.RGB(0x26233a), core.RGB(0x191724),
		core.RGB(0x15131f), core.RGB(0x110f1a),
	}

	nordLightAnchors = []core.Color{
		core.RGB(0xd08770), core.RGB(0xbf616a), core.RGB(0xb48ead), core.RGB(0xb48ead),
		core.RGB(0xbf616a), core.RGB(0xbf616a), core.RGB(0xd08770), core.RGB(0xebcb8b),
		core.RGB(0xa3be8c), core.RGB(0x8fbcbb), core.RGB(0x88c0d0), core.RGB(0x81a1c1),
		core.RGB(0x5e81ac), core.RGB(0x81a1c1), core.RGB(0x2e3440), core.RGB(0x3b4252),
		core.RGB(0x4c566a), core.RGB(0x5c677d), core.RGB(0x6c788e), core.RGB(0x8f9bb0),
		core.RGB(0xb8c2d4), core.RGB(0xc9d1df), core.RGB(0xd8dee9), core.RGB(0xeceff4),
		core.RGB(0xe5e9f0), core.RGB(0xd8dee9),
	}

	nordDarkAnchors = []core.Color{
		core.RGB(0xd08770), core.RGB(0xbf616a), core.RGB(0xb48ead), core.RGB(0xb48ead),
		core.RGB(0xbf616a), core.RGB(0xbf616a), core.RGB(0xd08770), core.RGB(0xebcb8b),
		core.RGB(0xa3be8c), core.RGB(0x8fbcbb), core.RGB(0x88c0d0), core.RGB(0x81a1c1),
		core.RGB(0x88c0d0), core.RGB(0x81a1c1), core.RGB(0xeceff4), core.RGB(0xe5e9f0),
		core.RGB(0xd8dee9), core.RGB(0x94a1b8), core.RGB(0x7b88a1), core.RGB(0x616e88),
		core.RGB(0x4c566a), core.RGB(0x434c5e), core.RGB(0x3b4252), core.RGB(0x2e3440),
		core.RGB(0x292e39), core.RGB(0x242933),
	}

	gruvboxLightAnchors = []core.Color{
		core.RGB(0xd65d0e), core.RGB(0xcc241d), core.RGB(0x8f3f71), core.RGB(0xb16286),
		core.RGB(0x9d0006), core.RGB(0xcc241d), core.RGB(0xaf3a03), core.RGB(0xb57614),
		core.RGB(0x79740e), core.RGB(0x427b58), core.RGB(0x689d6a), core.RGB(0x458588),
		core.RGB(0x076678), core.RGB(0x458588), core.RGB(0x3c3836), core.RGB(0x504945),
		core.RGB(0x665c54), core.RGB(0x7c6f64), core.RGB(0x928374), core.RGB(0xa89984),
		core.RGB(0xbdae93), core.RGB(0xd5c4a1), core.RGB(0xebdbb2), core.RGB(0xfbf1c7),
		core.RGB(0xf2e5bc), core.RGB(0xe8d7ab),
	}

	gruvboxDarkAnchors = []core.Color{
		core.RGB(0xfe8019), core.RGB(0xfb4934), core.RGB(0xd3869b), core.RGB(0xd3869b),
		core.RGB(0xfb4934), core.RGB(0xcc241d), core.RGB(0xfe8019), core.RGB(0xfabd2f),
		core.RGB(0xb8bb26), core.RGB(0x8ec07c), core.RGB(0x8ec07c), core.RGB(0x83a598),
		core.RGB(0x83a598), core.RGB(0x83a598), core.RGB(0xebdbb2), core.RGB(0xd5c4a1),
		core.RGB(0xbdae93), core.RGB(0xa89984), core.RGB(0x928374), core.RGB(0x7c6f64),
		core.RGB(0x665c54), core.RGB(0x504945), core.RGB(0x3c3836), core.RGB(0x282828),
		core.RGB(0x242424), core.RGB(0x1d2021),
	}
)

// mixColor returns the opaque result of painting fg at alpha a over bg.
func mixColor(bg, fg core.Color, a float64) core.Color {
	br, bgc, bb, _ := bg.Components()
	fr, fgc, fb, _ := fg.Components()
	ch := func(x, y float64) uint32 { return uint32(math.Round((x*(1-a) + y*a) * 255)) }
	return core.RGB(ch(br, fr)<<16 | ch(bgc, fgc)<<8 | ch(bb, fb))
}

// toggleSelectedBG returns the raised fill of a toggle group's selected
// segment, which sits on the translucent ActiveBG track over a card. Light
// schemes get a near-white lift above the card; dark schemes stack a stronger
// Text tint over the track, eased off until Text keeps 4.5:1 on it.
func toggleSelectedBG(p Palette) core.Color {
	_, _, _, trackAlpha := p.ActiveBG.Components()
	track := mixColor(p.CardBG, p.Text, trackAlpha)
	if !p.ViewBG.Dark() {
		return mixColor(p.CardBG, core.RGB(0xffffff), 0.75)
	}
	for a := 0.2; a > 0.08; a -= 0.01 {
		if c := mixColor(track, p.Text, a); contrastRatio(c, p.Text) >= 4.5 {
			return c
		}
	}
	return mixColor(track, p.Text, 0.08)
}
