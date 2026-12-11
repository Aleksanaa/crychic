// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// SchemeInfo describes a selectable color scheme with light and dark variants.
//
// Schemes sharing a Family are variants of one theme, shown in settings as a
// single row with an inline variant selector. When every member of a family
// has the same LightLabel (Catppuccin Frappé, Macchiato, and Mocha all pair
// with Latte), variants only differ in dark mode and the selector hides in
// light mode; otherwise (contrast levels) it shows in both.
type SchemeInfo struct {
	ID         config.ColorSchemeID
	Label      string
	Family     string
	LightLabel string
	// Default marks the member a family row selects when picked as a whole.
	Default bool
	// flavor is the variant's proper name; flavorLabel a translated one.
	flavor      string
	flavorLabel func(*core.Scope) string
	light       func() core.ColorScheme
	dark        func() core.ColorScheme
}

// Title names the scheme as it renders for the given polarity: the light
// variant's name in light mode when it has its own, otherwise the family
// name (the variant is picked separately), otherwise the label.
func (s SchemeInfo) Title(dark bool) string {
	switch {
	case !dark && s.LightLabel != "":
		return s.LightLabel
	case s.Family != "":
		return s.Family
	default:
		return s.Label
	}
}

// FlavorLabel names the variant within its family.
func (s SchemeInfo) FlavorLabel(cx *core.Scope) string {
	if s.flavorLabel != nil {
		return s.flavorLabel(cx)
	}
	return s.flavor
}

func contrastHard(cx *core.Scope) string   { return locales.AppearanceContrastHard(cx) }
func contrastMedium(cx *core.Scope) string { return locales.AppearanceContrastMedium(cx) }
func contrastSoft(cx *core.Scope) string   { return locales.AppearanceContrastSoft(cx) }

// Shigatsu variants
func wakairo(cx *core.Scope) string { return locales.AppearanceFlavorWakairo(cx) }
func lean(cx *core.Scope) string    { return locales.AppearanceFlavorLean(cx) }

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
		ID: config.SchemeCatppuccinFrappe, Label: "Catppuccin Frappé", Family: "Catppuccin", flavor: "Frappé",
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors), dark: anchorSchemeFunc(frappeAnchors),
	},
	{
		ID: config.SchemeCatppuccinMacchiato, Label: "Catppuccin Macchiato", Family: "Catppuccin", flavor: "Macchiato",
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors), dark: anchorSchemeFunc(macchiatoAnchors),
	},
	{
		ID: config.SchemeCatppuccin, Label: "Catppuccin Mocha", Family: "Catppuccin", flavor: "Mocha", Default: true,
		LightLabel: "Catppuccin Latte",
		light:      anchorSchemeFunc(latteAnchors), dark: identitySchemeFunc,
	},
	{
		ID: config.SchemeRosePine, Label: "Rosé Pine", Family: "Rosé Pine", flavor: "Main", Default: true,
		LightLabel: "Rosé Pine Dawn",
		light:      anchorSchemeFunc(rosePineDawnAnchors), dark: anchorSchemeFunc(rosePineAnchors),
	},
	{
		ID: config.SchemeRosePineMoon, Label: "Rosé Pine Moon", Family: "Rosé Pine", flavor: "Moon",
		LightLabel: "Rosé Pine Dawn",
		light:      anchorSchemeFunc(rosePineDawnAnchors), dark: anchorSchemeFunc(rosePineMoonAnchors),
	},
	{
		ID: config.SchemeTokyoNight, Label: "Tokyo Night", Family: "Tokyo Night", flavor: "Night", Default: true,
		LightLabel: "Tokyo Night Day",
		light:      anchorSchemeFunc(tokyoNightDayAnchors), dark: anchorSchemeFunc(tokyoNightAnchors),
	},
	{
		ID: config.SchemeTokyoNightStorm, Label: "Tokyo Night Storm", Family: "Tokyo Night", flavor: "Storm",
		LightLabel: "Tokyo Night Day",
		light:      anchorSchemeFunc(tokyoNightDayAnchors), dark: anchorSchemeFunc(tokyoNightStormAnchors),
	},
	{
		ID: config.SchemeTokyoNightMoon, Label: "Tokyo Night Moon", Family: "Tokyo Night", flavor: "Moon",
		LightLabel: "Tokyo Night Day",
		light:      anchorSchemeFunc(tokyoNightDayAnchors), dark: anchorSchemeFunc(tokyoNightMoonAnchors),
	},
	{
		ID: config.SchemeDracula, Label: "Dracula", LightLabel: "Alucard",
		light: anchorSchemeFunc(alucardAnchors), dark: anchorSchemeFunc(draculaAnchors),
	},
	{
		ID: config.SchemeNord, Label: "Nord",
		light: anchorSchemeFunc(nordLightAnchors), dark: anchorSchemeFunc(nordDarkAnchors),
	},
	{
		ID: config.SchemeGruvboxHard, Label: "Gruvbox Hard", Family: "Gruvbox", flavorLabel: contrastHard,
		light: anchorSchemeFunc(gruvboxLightHardAnchors), dark: anchorSchemeFunc(gruvboxDarkHardAnchors),
	},
	{
		ID: config.SchemeGruvbox, Label: "Gruvbox", Family: "Gruvbox", flavorLabel: contrastMedium, Default: true,
		light: anchorSchemeFunc(gruvboxLightAnchors), dark: anchorSchemeFunc(gruvboxDarkAnchors),
	},
	{
		ID: config.SchemeGruvboxSoft, Label: "Gruvbox Soft", Family: "Gruvbox", flavorLabel: contrastSoft,
		light: anchorSchemeFunc(gruvboxLightSoftAnchors), dark: anchorSchemeFunc(gruvboxDarkSoftAnchors),
	},
	{
		ID: config.SchemeEverforestHard, Label: "Everforest Hard", Family: "Everforest", flavorLabel: contrastHard,
		light: anchorSchemeFunc(everforestLightHardAnchors), dark: anchorSchemeFunc(everforestDarkHardAnchors),
	},
	{
		ID: config.SchemeEverforest, Label: "Everforest", Family: "Everforest", flavorLabel: contrastMedium, Default: true,
		light: anchorSchemeFunc(everforestLightAnchors), dark: anchorSchemeFunc(everforestDarkAnchors),
	},
	{
		ID: config.SchemeEverforestSoft, Label: "Everforest Soft", Family: "Everforest", flavorLabel: contrastSoft,
		light: anchorSchemeFunc(everforestLightSoftAnchors), dark: anchorSchemeFunc(everforestDarkSoftAnchors),
	},
	{
		ID: config.SchemeShigatsuWakairo, Label: "Shigatsu Wakairo", Family: "Shigatsu", flavorLabel: wakairo, Default: true,
		light: anchorSchemeFunc(shigatsuWakairoLightAnchors), dark: anchorSchemeFunc(shigatsuWakairoDarkAnchors),
	},
	{
		ID: config.SchemeShigatsuLean, Label: "Shigatsu Lean", Family: "Shigatsu", flavorLabel: lean,
		light: anchorSchemeFunc(shigatsuLeanLightAnchors), dark: anchorSchemeFunc(shigatsuLeanDarkAnchors),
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
	if p, ok := paletteOverride(info.ID, dark, accent); ok {
		return p
	}
	return basePaletteFor(info, dark, accent)
}

// basePaletteFor maps the scheme's palette onto the Catppuccin ramp, cached per
// scheme, polarity and accent.
func basePaletteFor(info SchemeInfo, dark bool, accent config.AccentChoice) Palette {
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

	shigatsuWakairoLightAnchors = []core.Color{
		core.RGB(0x895a52), core.RGB(0x885848), core.RGB(0x855675), core.RGB(0x715781),
		core.RGB(0x904947), core.RGB(0x865047), core.RGB(0x825436), core.RGB(0x705b25),
		core.RGB(0x446333), core.RGB(0x326957), core.RGB(0x346871), core.RGB(0x3d6468),
		core.RGB(0x465c2b), core.RGB(0x68603c), core.RGB(0x201f19), core.RGB(0x3b3a34),
		core.RGB(0x4e5044), core.RGB(0x585b50), core.RGB(0x606356), core.RGB(0x77796d),
		core.RGB(0x9a9c90), core.RGB(0xcacbc0), core.RGB(0xdadbd0), core.RGB(0xfafaf5),
		core.RGB(0xf2f2ea), core.RGB(0xe9eadf),
	}

	shigatsuWakairoDarkAnchors = []core.Color{
		core.RGB(0xd9bcaa), core.RGB(0xdcbaa1), core.RGB(0xd6acc3), core.RGB(0xbda8cc),
		core.RGB(0xe6ada4), core.RGB(0xd8a69b), core.RGB(0xddb592), core.RGB(0xd5c07e),
		core.RGB(0xb4ce9e), core.RGB(0x9bcaba), core.RGB(0xa1c8c6), core.RGB(0xa0beb9),
		core.RGB(0xcadb93), core.RGB(0xc9c69f), core.RGB(0xe9e7dc), core.RGB(0xd0d1c4),
		core.RGB(0xbdc0b1), core.RGB(0xb2b5a7), core.RGB(0xa9ac9c), core.RGB(0x8a8f80),
		core.RGB(0x676c5f), core.RGB(0x474b40), core.RGB(0x393d32), core.RGB(0x181715),
		core.RGB(0x201f1d), core.RGB(0x282923),
	}

	shigatsuLeanLightAnchors = []core.Color{
		core.RGB(0x855e59), core.RGB(0x81594e), core.RGB(0x83566b), core.RGB(0x685971),
		core.RGB(0x96615c), core.RGB(0x83534f), core.RGB(0x765943), core.RGB(0x705d38),
		core.RGB(0x397a52), core.RGB(0x49645c), core.RGB(0x52626b), core.RGB(0x4a626b),
		core.RGB(0x51504f), core.RGB(0x666564), core.RGB(0x171615), core.RGB(0x4f4e4d),
		core.RGB(0x676665), core.RGB(0x6c6b6a), core.RGB(0x727170), core.RGB(0x848382),
		core.RGB(0xdad9d7), core.RGB(0xe6e5e3), core.RGB(0xf0efed), core.RGB(0xfffefd),
		core.RGB(0xf8f7f5), core.RGB(0xf0efee),
	}

	shigatsuLeanDarkAnchors = []core.Color{
		core.RGB(0xd6b9b6), core.RGB(0xd4b7aa), core.RGB(0xdbbac5), core.RGB(0xc7bbce),
		core.RGB(0xd9a7a1), core.RGB(0xd9aca7), core.RGB(0xd6bdab), core.RGB(0xd4c39e),
		core.RGB(0x89c99e), core.RGB(0xacc8bd), core.RGB(0xabbeca), core.RGB(0xabc3ca),
		core.RGB(0xcfcac0), core.RGB(0xcbc6bd), core.RGB(0xe4e1dc), core.RGB(0xc2beba),
		core.RGB(0xa9a6a1), core.RGB(0xa09d98), core.RGB(0x928f8a), core.RGB(0x898681),
		core.RGB(0x403e3b), core.RGB(0x312f2c), core.RGB(0x292725), core.RGB(0x181715),
		core.RGB(0x1e1d1b), core.RGB(0x22211f),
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

// withTail returns a copy of anchors with its last len(tail) slots (the
// backgrounds, ending in base, mantle, crust) replaced, for contrast variants
// that only differ in their background shades.
func withTail(anchors []core.Color, tail ...core.Color) []core.Color {
	out := append([]core.Color(nil), anchors...)
	copy(out[len(out)-len(tail):], tail)
	return out
}

// Official palettes mapped onto the 26 Catppuccin slots (rosewater, flamingo,
// pink, mauve, red, maroon, peach, yellow, green, teal, sky, sapphire, blue,
// lavender, text, subtext1, subtext0, overlay2, overlay1, overlay0, surface2,
// surface1, surface0, base, mantle, crust). The blue slot carries each
// theme's primary accent. Shades a theme does not define are interpolated
// between its nearest official ones.
var (
	// Rosé Pine Moon: rosepinetheme.com.
	rosePineMoonAnchors = []core.Color{
		core.RGB(0xea9a97), core.RGB(0xea9a97), core.RGB(0xeb6f92), core.RGB(0xc4a7e7),
		core.RGB(0xeb6f92), core.RGB(0xea9a97), core.RGB(0xf6c177), core.RGB(0xf6c177),
		core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x9ccfd8), core.RGB(0x3e8fb0),
		core.RGB(0x9ccfd8), core.RGB(0xc4a7e7), core.RGB(0xe0def4), core.RGB(0xb8b5d0),
		core.RGB(0x908caa), core.RGB(0x7f7b98), core.RGB(0x6e6a86), core.RGB(0x5f5b78),
		core.RGB(0x56526e), core.RGB(0x44415a), core.RGB(0x393552), core.RGB(0x232136),
		core.RGB(0x1f1d30), core.RGB(0x1a1828),
	}

	// Tokyo Night: folke/tokyonight.nvim (night, storm, moon, day).
	tokyoNightAnchors = []core.Color{
		core.RGB(0xf7768e), core.RGB(0xf7768e), core.RGB(0xbb9af7), core.RGB(0x9d7cd8),
		core.RGB(0xf7768e), core.RGB(0xdb4b4b), core.RGB(0xff9e64), core.RGB(0xe0af68),
		core.RGB(0x9ece6a), core.RGB(0x73daca), core.RGB(0x7dcfff), core.RGB(0x2ac3de),
		core.RGB(0x7aa2f7), core.RGB(0x89ddff), core.RGB(0xc0caf5), core.RGB(0xa9b1d6),
		core.RGB(0x9aa5ce), core.RGB(0x737aa2), core.RGB(0x565f89), core.RGB(0x545c7e),
		core.RGB(0x414868), core.RGB(0x3b4261), core.RGB(0x292e42), core.RGB(0x1a1b26),
		core.RGB(0x16161e), core.RGB(0x0f0f14),
	}
	tokyoNightStormAnchors = withTail(tokyoNightAnchors,
		core.RGB(0x2f3549), core.RGB(0x24283b), core.RGB(0x1f2335), core.RGB(0x1b1e2d))
	tokyoNightMoonAnchors = []core.Color{
		core.RGB(0xff757f), core.RGB(0xff757f), core.RGB(0xfca7ea), core.RGB(0xc099ff),
		core.RGB(0xff757f), core.RGB(0xc53b53), core.RGB(0xff966c), core.RGB(0xffc777),
		core.RGB(0xc3e88d), core.RGB(0x4fd6be), core.RGB(0x86e1fc), core.RGB(0x65bcff),
		core.RGB(0x82aaff), core.RGB(0x89ddff), core.RGB(0xc8d3f5), core.RGB(0xa9b8e8),
		core.RGB(0x828bb8), core.RGB(0x737aa2), core.RGB(0x636da6), core.RGB(0x545c7e),
		core.RGB(0x444a73), core.RGB(0x3b4261), core.RGB(0x2f334d), core.RGB(0x222436),
		core.RGB(0x1e2030), core.RGB(0x191a2a),
	}
	tokyoNightDayAnchors = []core.Color{
		core.RGB(0xf52a65), core.RGB(0xf52a65), core.RGB(0x9854f1), core.RGB(0x7847bd),
		core.RGB(0xf52a65), core.RGB(0xc64343), core.RGB(0xb15c00), core.RGB(0x8c6c3e),
		core.RGB(0x587539), core.RGB(0x118c74), core.RGB(0x007197), core.RGB(0x188092),
		core.RGB(0x2e7de9), core.RGB(0x006a83), core.RGB(0x3760bf), core.RGB(0x6172b0),
		core.RGB(0x68709a), core.RGB(0x8990b3), core.RGB(0x848cb5), core.RGB(0xa1a6c5),
		core.RGB(0xa8aecb), core.RGB(0xb7c1e3), core.RGB(0xc4c8da), core.RGB(0xe1e2e7),
		core.RGB(0xd0d5e3), core.RGB(0xc8ccdb),
	}

	// Dracula and its light theme Alucard: draculatheme.com/spec.
	draculaAnchors = []core.Color{
		core.RGB(0xff79c6), core.RGB(0xff79c6), core.RGB(0xff79c6), core.RGB(0xbd93f9),
		core.RGB(0xff5555), core.RGB(0xff6e6e), core.RGB(0xffb86c), core.RGB(0xf1fa8c),
		core.RGB(0x50fa7b), core.RGB(0x8be9fd), core.RGB(0xa4ffff), core.RGB(0x8be9fd),
		core.RGB(0xbd93f9), core.RGB(0xd6acff), core.RGB(0xf8f8f2), core.RGB(0xbcc2d3),
		core.RGB(0x9ea8c3), core.RGB(0x808db4), core.RGB(0x6272a4), core.RGB(0x535c7f),
		core.RGB(0x4b4f68), core.RGB(0x44475a), core.RGB(0x343746), core.RGB(0x282a36),
		core.RGB(0x21222c), core.RGB(0x191a21),
	}
	alucardAnchors = []core.Color{
		core.RGB(0xa34d14), core.RGB(0xcb3a2a), core.RGB(0xa3144d), core.RGB(0x644ac9),
		core.RGB(0xcb3a2a), core.RGB(0xa3144d), core.RGB(0xa34d14), core.RGB(0x846e15),
		core.RGB(0x14710a), core.RGB(0x036a96), core.RGB(0x036a96), core.RGB(0x036a96),
		core.RGB(0x644ac9), core.RGB(0x644ac9), core.RGB(0x1f1f1f), core.RGB(0x3a3845),
		core.RGB(0x55536a), core.RGB(0x635d97), core.RGB(0x8a85b0), core.RGB(0xa9a5c4),
		core.RGB(0xc4c1d6), core.RGB(0xcfcfde), core.RGB(0xe6e2d0), core.RGB(0xfffbeb),
		core.RGB(0xf5f0dc), core.RGB(0xece6cf),
	}

	// Gruvbox contrast variants: morhetz/gruvbox bg0_h and bg0_s.
	gruvboxDarkHardAnchors  = withTail(gruvboxDarkAnchors, core.RGB(0x1d2021), core.RGB(0x191b1c), core.RGB(0x141617))
	gruvboxDarkSoftAnchors  = withTail(gruvboxDarkAnchors, core.RGB(0x32302f), core.RGB(0x2a2827), core.RGB(0x252423))
	gruvboxLightHardAnchors = withTail(gruvboxLightAnchors, core.RGB(0xf9f5d7), core.RGB(0xf2e9c3), core.RGB(0xebdbb2))
	gruvboxLightSoftAnchors = withTail(gruvboxLightAnchors, core.RGB(0xf2e5bc), core.RGB(0xe9dcb1), core.RGB(0xe0d0a5))

	// Everforest: sainnhe/everforest palette (dark and light, hard/medium/soft).
	everforestDarkAnchors = []core.Color{
		core.RGB(0xe69875), core.RGB(0xe67e80), core.RGB(0xd699b6), core.RGB(0xd699b6),
		core.RGB(0xe67e80), core.RGB(0xe67e80), core.RGB(0xe69875), core.RGB(0xdbbc7f),
		core.RGB(0xa7c080), core.RGB(0x83c092), core.RGB(0x7fbbb3), core.RGB(0x7fbbb3),
		core.RGB(0x7fbbb3), core.RGB(0xd699b6), core.RGB(0xd3c6aa), core.RGB(0xb8b8a5),
		core.RGB(0x9da9a0), core.RGB(0x859289), core.RGB(0x7a8478), core.RGB(0x56635f),
		core.RGB(0x4f585e), core.RGB(0x475258), core.RGB(0x3d484d), core.RGB(0x2d353b),
		core.RGB(0x232a2e), core.RGB(0x1e2326),
	}
	everforestDarkHardAnchors = withTail(everforestDarkAnchors,
		core.RGB(0x4f5b58), core.RGB(0x495156), core.RGB(0x414b50), core.RGB(0x374145),
		core.RGB(0x272e33), core.RGB(0x1e2326), core.RGB(0x1a1e21))
	everforestDarkSoftAnchors = withTail(everforestDarkAnchors,
		core.RGB(0x5d6b66), core.RGB(0x555f66), core.RGB(0x4d5960), core.RGB(0x434f55),
		core.RGB(0x333c43), core.RGB(0x293136), core.RGB(0x252b30))
	everforestLightAnchors = []core.Color{
		core.RGB(0xf57d26), core.RGB(0xf85552), core.RGB(0xdf69ba), core.RGB(0xdf69ba),
		core.RGB(0xf85552), core.RGB(0xf85552), core.RGB(0xf57d26), core.RGB(0xdfa000),
		core.RGB(0x8da101), core.RGB(0x35a77c), core.RGB(0x3a94c5), core.RGB(0x3a94c5),
		core.RGB(0x3a94c5), core.RGB(0xdf69ba), core.RGB(0x5c6a72), core.RGB(0x6f7d7a),
		core.RGB(0x829181), core.RGB(0x939f91), core.RGB(0xa6b0a0), core.RGB(0xbdc3af),
		core.RGB(0xd3cfba), core.RGB(0xe0dcc7), core.RGB(0xe6e2cc), core.RGB(0xfdf6e3),
		core.RGB(0xf4f0d9), core.RGB(0xefebd4),
	}
	everforestLightHardAnchors = withTail(everforestLightAnchors,
		core.RGB(0xbec5b2), core.RGB(0xd9d6c4), core.RGB(0xe8e5d5), core.RGB(0xedeada),
		core.RGB(0xfffbef), core.RGB(0xf8f5e4), core.RGB(0xf2efdf))
	everforestLightSoftAnchors = withTail(everforestLightAnchors,
		core.RGB(0xb9c0ab), core.RGB(0xcbc6ae), core.RGB(0xd8d3ba), core.RGB(0xddd8be),
		core.RGB(0xf3ead3), core.RGB(0xeae4ca), core.RGB(0xe5dfc5))
)
