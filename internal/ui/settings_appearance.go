// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func accentLabel(cx *core.Scope, id config.AccentChoice) string {
	switch id {
	case config.AccentBlue:
		return locales.AccentBlue(cx)
	case config.AccentLavender:
		return locales.AccentLavender(cx)
	case config.AccentMauve:
		return locales.AccentMauve(cx)
	case config.AccentPink:
		return locales.AccentPink(cx)
	case config.AccentRed:
		return locales.AccentRed(cx)
	case config.AccentPeach:
		return locales.AccentPeach(cx)
	case config.AccentYellow:
		return locales.AccentYellow(cx)
	case config.AccentGreen:
		return locales.AccentGreen(cx)
	case config.AccentTeal:
		return locales.AccentTeal(cx)
	default:
		return locales.AppearanceAccentDefault(cx)
	}
}

func (s *settingsState) appearancePage(cx *core.Scope) core.Node {
	schemeDot := func(scID config.ColorSchemeID, pick func(Palette) core.Color) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				pal := PaletteForScheme(scID, s.app.isDark(), s.app.accentColor.Get())
				return core.Style{
					Width:        core.Pt(10),
					Height:       core.Pt(10),
					CornerRadius: 999,
					Background:   pick(pal),
				}
			},
		}
	}

	schemeRows := make([]core.Node, 0, len(AvailableSchemes))
	for _, sc := range AvailableSchemes {
		scheme := sc
		preview := core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Padding:      edgesXY(7, 5),
					CornerRadius: 999,
					Background:   s.app.palette().HoverBG,
				}
			},
			Children: []core.Node{
				schemeDot(scheme.ID, func(p Palette) core.Color { return p.ViewBG }),
				schemeDot(scheme.ID, func(p Palette) core.Color { return p.CardBG }),
				schemeDot(scheme.ID, func(p Palette) core.Color { return p.Blue }),
			},
		}
		checkSlot := core.View{
			Style: core.Style{
				Width:          core.Pt(16),
				Height:         core.Pt(16),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return s.app.colorScheme.Get() == scheme.ID },
					Then: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Check(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: s.app.palette().Blue}
							},
						}
					},
				},
			},
		}
		schemeRows = append(schemeRows, s.app.adwActionRowWithPrefix(
			cx,
			preview,
			scheme.Label,
			nil,
			checkSlot,
			func() { s.app.setColorScheme(cx, scheme.ID) },
		))
	}

	accentSwatches := make([]core.Node, 0, len(AvailableAccents))
	for _, ac := range AvailableAccents {
		choice := ac
		labelFn := func() string { return accentLabel(cx, choice.ID) }
		swatchColor := func() core.Color {
			return PaletteForScheme(s.app.colorScheme.Get(), s.app.isDark(), choice.ID).Blue
		}
		accentSwatches = append(accentSwatches, core.View{
			Role:      core.RoleRadio,
			Checked:   func() bool { return s.app.accentColor.Get() == choice.ID },
			LabelFunc: labelFn,
			Tooltip:   s.app.tooltipFunc(labelFn),
			OnPress:   func(core.PressEvent) { s.app.setAccentColor(cx, choice.ID) },
			StyleFunc: func() core.Style {
				p := s.app.palette()
				return core.Style{
					Width:          core.Pt(26),
					Height:         core.Pt(26),
					CornerRadius:   999,
					Background:     swatchColor(),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Opacity: core.Alpha(0.85)},
					BorderWidth:    1,
					BorderColor:    p.Hairline,
				}
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return s.app.accentColor.Get() == choice.ID },
					Then: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Check(),
							StyleFunc: func() core.Style {
								p := s.app.palette()
								fg := pickContrastFG(swatchColor(), p.Crust, p.Text)
								return core.Style{FontSize: 13, Color: fg}
							},
						}
					},
				},
			},
		})
	}

	langItem := func(lang string) core.Node {
		return s.app.adwContextMenuRadioItemFunc(
			nil,
			func() string { return s.app.languageDisplayName(cx, lang) },
			func() bool { return s.app.language.Get() == lang },
			func() { s.app.setLanguage(cx, lang) },
		)
	}
	langItems := []core.Node{langItem(""), s.app.adwContextMenuSeparator()}
	for _, lang := range locales.Catalog.Languages() {
		langItems = append(langItems, langItem(lang))
	}
	langTrigger := core.View{
		StyleFunc: func() core.Style {
			p := s.app.palette()
			return core.Style{
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Width:          core.Pct(100),
				MinHeight:      core.Pt(48),
				Padding:        edgesXY(14, 10),
				Gap:            12,
				Hover:          &core.Style{Background: p.HoverBG},
				Active:         &core.Style{Background: p.ActiveBG},
			}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return s.app.languageDisplayName(cx, s.app.language.Get()) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						FontSize:   14,
						FontWeight: core.FontWeightMedium,
						Color:      s.app.palette().Text,
					}
				},
			},
			core.Icon{
				SVG: lucide.ChevronDown(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: s.app.palette().Subtext1, FlexShrink: core.NoShrink}
				},
			},
		},
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceMode(cx) }, nil,
				core.View{
					Style: core.Style{Padding: edgesXY(14, 12)},
					Children: []core.Node{
						s.app.adwToggleGroup(cx,
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceSystem(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceSystem },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceSystem) },
							},
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceLight(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceLight },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceLight) },
							},
							adwToggleOption{
								LabelFunc: func() string { return locales.AppearanceDark(cx) },
								Active:    func() bool { return s.app.appearance.Get() == config.AppearanceDark },
								OnPress:   func() { s.app.setAppearance(cx, config.AppearanceDark) },
							},
						),
					},
				},
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceColorScheme(cx) }, nil,
				schemeRows...,
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceAccent(cx) }, nil,
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						Wrap:       core.Wrap,
						AlignItems: core.AlignCenter,
						Padding:    edgesXY(14, 12),
						Gap:        10,
					},
					Children: accentSwatches,
				},
			),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.Language(cx) }, nil,
				s.app.adwDropdownMenu(
					core.Style{Width: core.Pct(100)},
					core.AlignEnd,
					func() string { return locales.Language(cx) },
					"settings-language-select",
					langTrigger,
					langItems...,
				),
			),
		},
	}
}
