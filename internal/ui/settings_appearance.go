// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/locales"
)

func (s *settingsState) appearancePage(cx *core.Scope) core.Node {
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
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceColorScheme(cx) }, nil,
				core.View{
					Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
					Children: []core.Node{
						s.app.adwToggleGroup(cx,
							adwToggleOption{
								Label:  "Catppuccin Mocha",
								Active: func() bool { return s.app.themeMode.Get() == config.ThemeMocha },
								OnPress: func() {
									if s.app.themeMode.Get() != config.ThemeMocha {
										s.app.toggleTheme(cx)
									}
								},
							},
							adwToggleOption{
								Label:  "Catppuccin Latte",
								Active: func() bool { return s.app.themeMode.Get() == config.ThemeLatte },
								OnPress: func() {
									if s.app.themeMode.Get() != config.ThemeLatte {
										s.app.toggleTheme(cx)
									}
								},
							},
						),
					},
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
