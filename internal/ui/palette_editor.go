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
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
)

// The main window publishes the active theme; preview lookups never select an editing target.
var paletteEdits struct {
	mu       sync.Mutex
	drafts   map[paletteKey]Palette
	key      paletteKey
	mainRev  *core.Signal[uint64]
	pending  bool
	winKey   *core.Signal[paletteKey]
	winScope *core.Scope
	win      *desktop.Window
}

func (a *App) paletteEditorSetup(cx *core.Scope) {
	rev := core.NewSignal(cx, uint64(0))
	paletteEdits.mu.Lock()
	paletteEdits.mainRev = rev
	paletteEdits.drafts = make(map[paletteKey]Palette)
	paletteEdits.pending = false
	paletteEdits.mu.Unlock()
	cx.Cleanup(func() {
		paletteEdits.mu.Lock()
		defer paletteEdits.mu.Unlock()
		if paletteEdits.mainRev == rev {
			paletteEdits.mainRev = nil
			paletteEdits.drafts = nil
			paletteEdits.win = nil
			paletteEdits.winScope = nil
			paletteEdits.winKey = nil
		}
	})

	cx.OnKeyWith("ctrl+shift+y", core.KeyOptions{When: core.KeyAlways, OverModals: true}, func() {
		a.togglePaletteEditor(cx)
	})
	cx.Effect(func() {
		key := paletteKey{scheme: schemeInfoFor(a.colorScheme.Get()).ID, dark: a.isDark(), accent: a.accentColor.Get()}
		paletteEdits.mu.Lock()
		if paletteEdits.mainRev != rev || paletteEdits.key == key {
			paletteEdits.mu.Unlock()
			return
		}
		paletteEdits.key = key
		scope, signal := paletteEdits.winScope, paletteEdits.winKey
		paletteEdits.mu.Unlock()
		if scope != nil {
			scope.Post(func() { signal.Set(key) })
		}
	})
}

// togglePaletteEditor shows the editor in a window of its own, or closes that
// window when it is open. A window keeps the app usable and lets the editor
// move anywhere, the main window's own rectangle included.
func (a *App) togglePaletteEditor(cx *core.Scope) {
	paletteEdits.mu.Lock()
	win := paletteEdits.win
	paletteEdits.mu.Unlock()
	if win != nil && !win.Closed() {
		win.Close()
		paletteEdits.mu.Lock()
		paletteEdits.win = nil
		paletteEdits.mu.Unlock()
		return
	}

	w := desktop.OpenWindow(cx, desktop.WindowOptions{
		Title:  locales.AppearancePalette(cx),
		Width:  520,
		Height: 780,
		Key:    "palette-editor",
	}, func(wcx *core.Scope) core.Node {
		return a.paletteEditorPanel(wcx)
	})
	paletteEdits.mu.Lock()
	paletteEdits.win = w
	paletteEdits.mu.Unlock()
	if w == nil {
		a.showToast(locales.AppearancePaletteNoWindow(cx))
	}
}

// paletteOverride subscribes the caller to live edits without changing the editor's target.
func paletteOverride(scheme config.ColorSchemeID, dark bool, accent config.AccentChoice) (Palette, bool) {
	paletteEdits.mu.Lock()
	p, ok := paletteEdits.drafts[paletteKey{scheme: scheme, dark: dark, accent: accent}]
	rev := paletteEdits.mainRev
	paletteEdits.mu.Unlock()
	if rev != nil {
		_ = rev.Get()
	}
	return p, ok
}

func paletteLive(key paletteKey) Palette {
	paletteEdits.mu.Lock()
	p, ok := paletteEdits.drafts[key]
	paletteEdits.mu.Unlock()
	if ok {
		return p
	}
	return basePaletteFor(schemeInfoFor(key.scheme), key.dark, key.accent)
}

func (a *App) paletteSetRole(key paletteKey, name string, c core.Color, linked bool) bool {
	p := paletteLive(key)
	old, ok := paletteRoleColor(&p, name)
	if !ok || old == c {
		return false
	}
	paletteSetRoleColor(&p, name, c)
	if linked {
		paletteApplyLinks(&p, name, old)
	}
	paletteEdits.mu.Lock()
	if paletteEdits.drafts == nil {
		paletteEdits.mu.Unlock()
		return false
	}
	paletteEdits.drafts[key] = p
	paletteEdits.mu.Unlock()
	a.paletteRepaint()
	return true
}

func (a *App) paletteReset(key paletteKey) bool {
	paletteEdits.mu.Lock()
	_, changed := paletteEdits.drafts[key]
	delete(paletteEdits.drafts, key)
	paletteEdits.mu.Unlock()
	if changed {
		a.paletteRepaint()
	}
	return changed
}

// paletteRepaint coalesces picker updates and resolves the active theme when the app receives them.
func (a *App) paletteRepaint() {
	a.scopeMu.RLock()
	root := a.rootCx
	a.scopeMu.RUnlock()
	if root == nil {
		return
	}
	paletteEdits.mu.Lock()
	rev := paletteEdits.mainRev
	if rev == nil || paletteEdits.pending {
		paletteEdits.mu.Unlock()
		return
	}
	paletteEdits.pending = true
	paletteEdits.mu.Unlock()
	root.Post(func() {
		paletteEdits.mu.Lock()
		if paletteEdits.mainRev != rev {
			paletteEdits.mu.Unlock()
			return
		}
		paletteEdits.pending = false
		paletteEdits.mu.Unlock()
		rev.Set(rev.GetUntracked() + 1)
		root.SetTheme(BuildThemeFor(a.colorScheme.GetUntracked(), a.accentColor.GetUntracked()))
	})
}

// paletteToast shows a toast in the app's window, from any goroutine.
func (a *App) paletteToast(msg string) {
	a.scopeMu.RLock()
	root := a.rootCx
	a.scopeMu.RUnlock()
	if root == nil {
		return
	}
	root.Post(func() { a.showToast(msg) })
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

// paletteBaseRoles are the roles an anchor supplies directly. The rest of the
// palette is computed from them.
var paletteBaseRoles = map[string]bool{
	"Crust": true, "Mantle": true, "Base": true,
	"Surface0": true, "Surface1": true, "Surface2": true,
	"Overlay0": true, "Overlay1": true,
	"Subtext0": true, "Subtext1": true, "Text": true,
	"Blue": true, "Sapphire": true, "Sky": true, "Teal": true,
	"Green": true, "Yellow": true, "Peach": true, "Maroon": true,
	"Red": true, "Pink": true, "Mauve": true, "Lavender": true,
}

// paletteWithRGB returns keep's alpha on rgb's color.
func paletteWithRGB(keep, rgb core.Color) core.Color {
	_, _, _, alpha := keep.Components()
	return core.RGBA(uint32(rgb)>>8, float32(alpha))
}

// paletteShiftWith returns c moved by how much newBase moved from oldBase.
func paletteShiftWith(oldBase, newBase, c core.Color) core.Color {
	or, og, ob, _ := oldBase.Components()
	nr, ng, nb, _ := newBase.Components()
	cr, cg, cb, ca := c.Components()
	ch := func(v float64) uint32 { return uint32(math.Round(math.Min(math.Max(v, 0), 1) * 255)) }
	return core.RGBA(ch(cr+nr-or)<<16|ch(cg+ng-og)<<8|ch(cb+nb-ob), float32(ca))
}

// paletteApplyLinks updates only the dependents of the role that changed.
func paletteApplyLinks(p *Palette, name string, old core.Color) {
	switch name {
	case "Crust":
		p.RailBG = p.Crust
	case "Mantle":
		p.SidebarBG = p.Mantle
	case "Base":
		p.ViewBG = p.Base
		p.CardBG = paletteShiftWith(old, p.Base, p.CardBG)
		p.PopoverBG = paletteShiftWith(old, p.Base, p.PopoverBG)
		p.EntryBG = paletteShiftWith(old, p.Base, p.EntryBG)
	case "Text":
		p.HoverBG = paletteWithRGB(p.HoverBG, p.Text)
		p.ActiveBG = paletteWithRGB(p.ActiveBG, p.Text)
		p.Hairline = paletteWithRGB(p.Hairline, p.Text)
		p.CardBorder = paletteWithRGB(p.CardBorder, p.Text)
	case "Blue":
		p.FocusRing = paletteWithRGB(p.FocusRing, p.Blue)
		p.SelectionBG = paletteWithRGB(p.SelectionBG, p.Blue)
	}
	if name == "Blue" || name == "Text" || name == "Crust" {
		p.AccentFG = pickContrastFG(p.Blue, p.Crust, p.Text)
	}
	if name == "Base" || name == "ViewBG" {
		alpha := float32(0.14)
		if p.ViewBG.Dark() {
			alpha = 0.36
		}
		p.ShadowColor = core.RGBA(0x000000, alpha)
	}
	for i, source := range [...]string{"Blue", "Sapphire", "Teal", "Green", "Peach", "Maroon", "Pink", "Mauve", "Lavender", "Yellow"} {
		if source == name {
			p.Users[i], _ = paletteRoleColor(p, name)
			break
		}
	}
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

// paletteEditorPanel is the editor's window content. It styles itself from the
// palette it edits, never from the app's signals, which belong to another
// graph.
func (a *App) paletteEditorPanel(wcx *core.Scope) core.Node {
	winRev := core.NewSignal(wcx, uint64(0))
	winLink := core.NewSignal(wcx, true)
	paletteEdits.mu.Lock()
	winKey := core.NewSignal(wcx, paletteEdits.key)
	paletteEdits.winKey = winKey
	paletteEdits.winScope = wcx
	paletteEdits.mu.Unlock()
	wcx.Cleanup(func() {
		paletteEdits.mu.Lock()
		defer paletteEdits.mu.Unlock()
		if paletteEdits.winScope == wcx {
			paletteEdits.winKey = nil
			paletteEdits.winScope = nil
		}
	})

	key := winKey.Get
	live := core.NewMemo(wcx, func() Palette {
		_ = winRev.Get()
		return paletteLive(key())
	}).Get
	refresh := func() { winRev.Set(winRev.GetUntracked() + 1) }

	tooltip := func(text string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := live()
				return core.Style{
					Background:   p.PopoverBG,
					BorderWidth:  1,
					BorderColor:  p.CardBorder,
					CornerRadius: 6,
					Padding:      core.Symmetric(4, 8),
					MaxWidth:     core.Pt(280),
				}
			},
			Children: []core.Node{core.Text{
				Content:   text,
				StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: live().Text} },
			}},
		}
	}

	iconButton := func(svg func() *core.SVG, tip string, onPress func()) core.Node {
		return core.View{
			Label:   tip,
			Tooltip: tooltip(tip),
			OnPress: func(core.PressEvent) { onPress() },
			StyleFunc: func() core.Style {
				p := live()
				return core.Style{
					Width:          core.Pt(32),
					Height:         core.Pt(32),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{core.Icon{
				SVG:       svg(),
				StyleFunc: func() core.Style { return core.Style{FontSize: 16, Color: live().Subtext1} },
			}},
		}
	}

	header := core.View{
		StyleFunc: func() core.Style {
			p := live()
			return core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         8,
				Padding:     edgesXY(14, 10),
				BorderColor: p.Hairline,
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
						Color:      live().Subtext0,
					}
				},
			},
			iconButton(lucide.Copy, locales.AppearancePaletteCopy(wcx), func() {
				p := live()
				wcx.SetClipboard(paletteRolesText(&p))
				a.paletteToast(locales.AppearancePaletteCopied(wcx))
			}),
			iconButton(lucide.RotateCcw, locales.AppearancePaletteReset(wcx), func() {
				if a.paletteReset(key()) {
					refresh()
				}
			}),
		},
	}

	row := func(name string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := live()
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
								return core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, Color: live().Text}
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
								return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: live().Subtext0}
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
					// Roles such as HoverBG, ActiveBG, Hairline and FocusRing
					// are translucent, so the opacity slider and field stay
					// available.
					Picker: nsui.ColorPicker{Format: base.ColorFormatHex},
					OnChange: func(c core.Color) {
						if a.paletteSetRole(key(), name, c, winLink.Get()) {
							refresh()
						}
					},
					Label: name,
				},
			},
		}
	}

	linkRow := core.View{
		StyleFunc: func() core.Style {
			p := live()
			return core.Style{
				Direction:   core.Row,
				AlignItems:  core.AlignCenter,
				Gap:         10,
				Padding:     edgesXY(14, 8),
				BorderColor: p.Hairline,
				Borders:     core.Edges{Bottom: 1},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:   "Derive from base colors",
				StyleFunc: func() core.Style { return core.Style{FlexGrow: 1, FontSize: 12, Color: live().Text} },
			},
			core.View{
				Label:   "Derive from base colors",
				Role:    core.RoleSwitch,
				Checked: func() bool { return winLink.Get() },
				OnPress: func(core.PressEvent) { winLink.Set(!winLink.GetUntracked()) },
				StyleFunc: func() core.Style {
					p := live()
					bg := p.Surface2
					if winLink.Get() {
						bg = p.Blue
					}
					return core.Style{
						Width:          core.Pt(38),
						Height:         core.Pt(22),
						CornerRadius:   999,
						Background:     bg,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						Padding:        core.All(3),
						Cursor:         core.CursorPointer,
						FlexShrink:     core.NoShrink,
						JustifyContent: core.JustifyStart,
					}
				},
				Children: []core.Node{core.View{
					StyleFunc: func() core.Style {
						x := core.Points(0)
						if winLink.Get() {
							x = 16
						}
						return core.Style{
							Width:        core.Pt(16),
							Height:       core.Pt(16),
							CornerRadius: 999,
							Background:   live().Base,
							Transform:    core.Transform{TranslateX: x},
						}
					},
				}},
			},
		},
	}

	section := func(title string) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Padding:     edgesXY(14, 6),
					BorderColor: live().Hairline,
					Borders:     core.Edges{Bottom: 1},
				}
			},
			Children: []core.Node{core.Text{
				Content: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: live().Subtext0}
				},
			}},
		}
	}

	all := paletteRoleNames(MochaPalette())
	base := make([]string, 0, len(all))
	derived := make([]string, 0, len(all))
	for _, name := range all {
		if paletteBaseRoles[name] {
			base = append(base, name)
		} else {
			derived = append(derived, name)
		}
	}

	rows := make([]core.Node, 0, len(all)+4)
	rows = append(rows, section("Colors"))
	for _, name := range base {
		rows = append(rows, row(name))
	}
	rows = append(rows, section("Derived"))
	for _, name := range derived {
		rows = append(rows, row(name))
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := live()
			return core.Style{
				Direction:  core.Column,
				FlexGrow:   1,
				Background: p.SidebarBG,
				Color:      p.Text,
			}
		},
		Children: []core.Node{
			header,
			linkRow,
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Column}, Children: rows},
				},
			},
		},
	}
}
