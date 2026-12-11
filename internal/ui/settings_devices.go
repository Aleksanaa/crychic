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
	a := s.app
	d := a.ownDevices
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 14},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				listPtr := d.list.Get()
				if d.loading.Get() && listPtr == nil {
					return core.View{
						Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
						Children: []core.Node{
							nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }},
						},
					}
				}
				if errStr := d.err.Get(); errStr != "" {
					return core.Text{
						Content: errStr,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Red}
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
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					}
				}
				groups := groupOwnDevices(list, a.now())
				var children []core.Node
				if groups.current != nil {
					children = append(children, a.adwPreferencesGroupFunc(cx,
						func() string { return locales.SettingsDevicesThisDevice(cx) }, nil,
						a.ownDeviceRow(cx, *groups.current)))
				}
				if len(groups.active) > 0 {
					rows := make([]core.Node, 0, len(groups.active))
					for _, dev := range groups.active {
						rows = append(rows, a.ownDeviceRow(cx, dev))
					}
					children = append(children, a.adwPreferencesGroupFunc(cx,
						func() string { return locales.SettingsDevicesOtherGroup(cx) }, nil, rows...))
				}
				if len(groups.inactive) > 0 {
					children = append(children, a.inactiveDevicesGroup(cx, groups.inactive))
				}
				if len(groups.active)+len(groups.inactive) > 0 {
					children = append(children, core.Show{
						When: func() bool { return d.signOutVia.Get().available() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{AlignItems: core.AlignStart},
								Children: []core.Node{
									a.adwCompactButton(cx, func() string { return locales.DeviceSignOutOthers(cx) }, adwButtonDestructive, func() {
										a.beginDeviceSignOut(cx, nil)
									}),
								},
							}
						},
					})
				}
				return core.View{Style: core.Style{Gap: 14}, Children: children}
			}),
		},
	}
}

func (a *App) inactiveDevicesGroup(cx *core.Scope, inactive []matrix.OwnDeviceInfo) core.Node {
	expanded := a.ownDevices.inactiveExpanded
	count := len(inactive)
	toggle := a.adwActionRowFunc(cx,
		func() string { return locales.SettingsDevicesInactiveCount(cx, count) },
		nil,
		adwRowTrailingIcon(core.Icon{
			SVGFunc: func() *core.SVG {
				if expanded.Get() {
					return lucide.ChevronUp()
				}
				return lucide.ChevronDown()
			},
			StyleFunc: func() core.Style { return core.Style{FontSize: 16, Color: a.palette().Subtext1} },
		}),
		func() { expanded.Set(!expanded.GetUntracked()) },
	)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		rows := []core.Node{toggle}
		if expanded.Get() {
			for _, dev := range inactive {
				rows = append(rows, a.ownDeviceRow(cx, dev))
			}
		}
		return a.adwPreferencesGroupFunc(cx,
			func() string { return locales.SettingsDevicesInactiveGroup(cx) },
			func() string { return locales.SettingsDevicesInactiveDesc(cx, int(deviceInactiveAfter.Hours()/24)) },
			rows...)
	})
}

func (a *App) ownDeviceRow(cx *core.Scope, d matrix.OwnDeviceInfo) core.Node {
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
	return core.View{
		LabelFunc: func() string { return d.DisplayName },
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        10,
				Padding:    edgesXY(14, 10),
				Hover:      &core.Style{Background: a.palette().HoverBG},
			}
		},
		OnPress: func(core.PressEvent) { a.ownDevices.detailsID.Set(d.DeviceID) },
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						Content:  d.DisplayName,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: subFn,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, Color: a.palette().Subtext0}
						},
					},
				},
			},
			deviceShieldIcon(a, d.Verified),
			adwRowTrailingIcon(core.Icon{
				SVG: lucide.ChevronRight(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 16, Color: a.palette().Subtext1}
				},
			}),
		},
	}
}
