// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// paletteEdit is a palette the editor wrote for one scheme, polarity and
// accent. It lasts for the session: nothing here reaches preferences.json.
type paletteEdit struct {
	key     paletteKey
	palette Palette
}

var paletteEdits struct {
	mu   sync.Mutex
	edit *paletteEdit
	rev  *core.Signal[uint64]
	open *core.Signal[bool]
}

// paletteEditorSetup creates the editor's signals and binds its shortcut. Root
// calls it once per mount, before anything reads a palette.
func (a *App) paletteEditorSetup(cx *core.Scope) {
	paletteEdits.mu.Lock()
	first := paletteEdits.rev == nil
	if first {
		paletteEdits.rev = core.NewSignal(cx, uint64(0))
		paletteEdits.open = core.NewSignal(cx, false)
	}
	open := paletteEdits.open
	paletteEdits.mu.Unlock()
	if !first {
		return
	}
	cx.OnKeyWith("ctrl+shift+y", core.KeyOptions{When: core.KeyAlways, OverModals: true}, func() {
		open.Set(!open.GetUntracked())
	})
}

func paletteEditorOpen() bool {
	paletteEdits.mu.Lock()
	open := paletteEdits.open
	paletteEdits.mu.Unlock()
	return open != nil && open.Get()
}

func paletteEditorSetOpen(open bool) {
	paletteEdits.mu.Lock()
	sig := paletteEdits.open
	paletteEdits.mu.Unlock()
	if sig != nil {
		sig.Set(open)
	}
}

// paletteOverride hands back the palette the editor wrote for the theme in
// use, if any. It also keeps every caller subscribed to the editor's revision,
// so an edit repaints whatever read a palette.
func paletteOverride(scheme config.ColorSchemeID, dark bool, accent config.AccentChoice) (Palette, bool) {
	_ = paletteRev()

	paletteEdits.mu.Lock()
	edit := paletteEdits.edit
	paletteEdits.mu.Unlock()
	if edit == nil || edit.key != (paletteKey{scheme: scheme, dark: dark, accent: accent}) {
		return Palette{}, false
	}
	return edit.palette, true
}

// paletteLive is the palette the app shows now: the edited one, or the
// scheme's own.
func paletteLive(key paletteKey) Palette {
	paletteEdits.mu.Lock()
	edit := paletteEdits.edit
	paletteEdits.mu.Unlock()
	if edit != nil && edit.key == key {
		return edit.palette
	}
	return basePaletteFor(schemeInfoFor(key.scheme), key.dark, key.accent)
}

func paletteSetRole(cx *core.Scope, key paletteKey, name string, c core.Color) {
	p := paletteLive(key)
	if !paletteSetRoleColor(&p, name, c) {
		return
	}
	paletteEdits.mu.Lock()
	paletteEdits.edit = &paletteEdit{key: key, palette: p}
	paletteEdits.mu.Unlock()

	paletteBump()
	// Widgets that read core.ColorsOf repaint with the theme, not the revision.
	cx.SetTheme(BuildThemeFor(key.scheme, key.accent))
}

func paletteReset(cx *core.Scope, key paletteKey) {
	paletteEdits.mu.Lock()
	paletteEdits.edit = nil
	paletteEdits.mu.Unlock()

	paletteBump()
	cx.SetTheme(BuildThemeFor(key.scheme, key.accent))
}

// paletteRev subscribes the running computation to the editor's revision.
func paletteRev() uint64 {
	paletteEdits.mu.Lock()
	rev := paletteEdits.rev
	paletteEdits.mu.Unlock()
	if rev == nil {
		return 0
	}
	return rev.Get()
}

func paletteBump() {
	paletteEdits.mu.Lock()
	rev := paletteEdits.rev
	paletteEdits.mu.Unlock()
	if rev != nil {
		rev.Set(rev.GetUntracked() + 1)
	}
}

var paletteColorType = reflect.TypeOf(core.Color(0))

// paletteRoleNames lists the palette's color roles in declaration order, with
// the user colors expanded to Users[i].
func paletteRoleNames(p Palette) []string {
	t := reflect.TypeOf(p)
	names := make([]string, 0, t.NumField())
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		switch {
		case f.Type == paletteColorType:
			names = append(names, f.Name)
		case f.Name == "Users":
			for j := 0; j < f.Type.Len(); j++ {
				names = append(names, "Users["+strconv.Itoa(j)+"]")
			}
		}
	}
	return names
}

func paletteUserIndex(name string) (int, bool) {
	rest, ok := strings.CutPrefix(name, "Users[")
	if !ok {
		return 0, false
	}
	rest, ok = strings.CutSuffix(rest, "]")
	if !ok {
		return 0, false
	}
	i, err := strconv.Atoi(rest)
	if err != nil || i < 0 || i >= len(Palette{}.Users) {
		return 0, false
	}
	return i, true
}

func paletteRoleColor(p *Palette, name string) (core.Color, bool) {
	if i, ok := paletteUserIndex(name); ok {
		return p.Users[i], true
	}
	f := reflect.ValueOf(p).Elem().FieldByName(name)
	if !f.IsValid() || f.Type() != paletteColorType {
		return 0, false
	}
	c, ok := f.Interface().(core.Color)
	return c, ok
}

func paletteSetRoleColor(p *Palette, name string, c core.Color) bool {
	if i, ok := paletteUserIndex(name); ok {
		p.Users[i] = c
		return true
	}
	f := reflect.ValueOf(p).Elem().FieldByName(name)
	if !f.IsValid() || f.Type() != paletteColorType || !f.CanSet() {
		return false
	}
	f.Set(reflect.ValueOf(c))
	return true
}

func paletteHex(c core.Color) string {
	r, g, b, a := c.Components()
	out := fmt.Sprintf("#%02x%02x%02x",
		uint8(math.Round(r*255)), uint8(math.Round(g*255)), uint8(math.Round(b*255)))
	if a < 1 {
		out += fmt.Sprintf(" alpha %.2f", a)
	}
	return out
}

// paletteRolesText renders every role as "Name #hex" lines, ready to paste
// into schemes.go.
func paletteRolesText(p *Palette) string {
	var b strings.Builder
	for _, name := range paletteRoleNames(*p) {
		if c, ok := paletteRoleColor(p, name); ok {
			fmt.Fprintf(&b, "%s %s\n", name, paletteHex(c))
		}
	}
	return b.String()
}

// paletteEditorKey is the theme the app shows now.
func (a *App) paletteEditorKey() paletteKey {
	scheme := config.SchemeCatppuccin
	if a.colorScheme != nil {
		scheme = a.colorScheme.Get()
	}
	accent := config.AccentDefault
	if a.accentColor != nil {
		accent = a.accentColor.Get()
	}
	return paletteKey{scheme: scheme, dark: a.isDark(), accent: accent}
}

func (a *App) paletteEditorDialog(cx *core.Scope) core.Node {
	key := a.paletteEditorKey
	live := func() Palette {
		_ = paletteRev()
		return paletteLive(key())
	}

	iconButton := func(svg func() *core.SVG, tip string, onPress func()) core.Node {
		return a.adwIconButtonFunc(cx, svg, func() string { return tip }, nil, onPress)
	}

	header := core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         8,
				Padding:     edgesXY(14, 10),
				BorderColor: a.palette().Hairline,
				Borders:     core.Edges{Bottom: 1},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string {
					k := key()
					mode := "light"
					if k.dark {
						mode = "dark"
					}
					label := string(k.scheme) + " · " + mode
					if k.accent != config.AccentDefault {
						label += " · " + string(k.accent)
					}
					return label
				},
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						MinWidth:   core.Pt(0),
						FontFamily: core.FontMonospace,
						FontSize:   12,
						Color:      a.palette().Subtext0,
					}
				},
			},
			iconButton(lucide.Copy, locales.AppearancePaletteCopy(cx), func() {
				p := live()
				cx.SetClipboard(paletteRolesText(&p))
				a.showToast(locales.AppearancePaletteCopied(cx))
			}),
			iconButton(lucide.RotateCcw, locales.AppearancePaletteReset(cx), func() {
				paletteReset(cx, key())
			}),
		},
	}

	row := func(name string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					MinHeight:      core.Pt(44),
					Padding:        edgesXY(14, 5),
					Gap:            12,
					Borders:        core.Edges{Bottom: 1},
					BorderColor:    p.Hairline,
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.Text{
							Content: name,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
							},
						},
						core.Text{
							ContentFunc: func() string {
								p := live()
								if c, ok := paletteRoleColor(&p, name); ok {
									return paletteHex(c)
								}
								return ""
							},
							MaxLines: 1,
							StyleFunc: func() core.Style {
								return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Subtext0}
							},
						},
					},
				},
				nsui.ColorWell{
					Value: func() core.Color {
						p := live()
						c, _ := paletteRoleColor(&p, name)
						return c
					},
					Picker: nsui.ColorPicker{Format: base.ColorFormatHex, NoAlpha: true},
					OnChange: func(c core.Color) {
						paletteSetRole(cx, key(), name, c)
					},
					Label: name,
				},
			},
		}
	}

	names := paletteRoleNames(MochaPalette())
	rows := make([]core.Node, 0, len(names))
	for _, name := range names {
		rows = append(rows, row(name))
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: paletteEditorOpen,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				paletteEditorSetOpen(false)
			}
		},
		TitleFunc: func() string { return locales.AppearancePalette(cx) },
		Width:     520,
		Height:    640,
		Body: []core.Node{
			header,
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Column}, Children: rows},
				},
			},
		},
	})
}
