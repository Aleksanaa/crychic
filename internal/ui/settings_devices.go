// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func (s *settingsState) devicesPage(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 14},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				listPtr := s.devices.Get()
				if s.devicesLoading.Get() && listPtr == nil {
					return core.View{
						Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return s.app.palette().Blue }},
						},
					}
				}
				if errStr := s.devicesErr.Get(); errStr != "" {
					return core.Text{
						Content: errStr,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: s.app.palette().Red}
						},
					}
				}
				var list []matrix.OwnDeviceInfo
				if listPtr != nil {
					list = *listPtr
				}
				if len(list) == 0 {
					return core.Text{
						ContentFunc: func() string { return locales.SettingsDevicesEmpty(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: s.app.palette().Subtext0}
						},
					}
				}
				rows := make([]core.Node, 0, len(list))
				for _, dev := range list {
					d := dev
					subFn := func() string {
						metaParts := []string{string(d.DeviceID)}
						if !d.LastSeen.IsZero() {
							metaParts = append(metaParts, locales.DateMonthDayTime(cx, d.LastSeen.Local()))
						}
						if d.LastSeenIP != "" {
							metaParts = append(metaParts, d.LastSeenIP)
						}
						return strings.Join(metaParts, " · ")
					}

					titleChildren := []core.Node{
						core.Text{
							Content:  d.DisplayName,
							MaxLines: 1,
							StyleFunc: func() core.Style {
								return core.Style{
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
									FontSize:   13.5,
									FontWeight: core.FontWeightSemibold,
									Color:      s.app.palette().Text,
								}
							},
						},
					}
					if d.IsCurrent {
						titleChildren = append(titleChildren, core.View{
							StyleFunc: func() core.Style {
								return core.Style{
									Padding:      edgesXY(6, 1),
									CornerRadius: 999,
									Background:   s.app.palette().ActiveBG,
									FlexShrink:   core.NoShrink,
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.SettingsDevicesThisDevice(cx) },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, Color: s.app.palette().Subtext1}
									},
								},
							},
						})
					}

					shieldSVG := lucide.ShieldAlert()
					if d.Verified {
						shieldSVG = lucide.ShieldCheck()
					}
					rows = append(rows, core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        10,
							Padding:    edgesXY(14, 10),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
								Children: []core.Node{
									core.View{
										Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
										Children: titleChildren,
									},
									core.Text{
										ContentFunc: subFn,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, Color: s.app.palette().Subtext0}
										},
									},
								},
							},
							adwRowTrailingIcon(core.Icon{
								SVG: shieldSVG,
								StyleFunc: func() core.Style {
									p := s.app.palette()
									c := p.Overlay1
									if d.Verified {
										c = p.Green
									}
									return core.Style{FontSize: 16, Color: c}
								},
							}),
						},
					})
				}
				return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevicesGroup(cx) }, nil, rows...)
			}),
		},
	}
}
