// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/state"
)

func (a *App) joinRoomDialog(cx *core.Scope) core.Node {
	alias := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	submit := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		target := alias.Get()
		if target == "" {
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			rid, err := a.matrix.JoinRoom(context.Background(), target)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(err.Error())
					return
				}
				alias.Set("")
				a.joinOpen.Set(false)
				a.selectRoom(rid)
				a.showToast("Joined " + target)
			})
		}()
	}

	return nsui.Dialog{
		Open: a.joinOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.joinOpen.Set(open)
		},
		Title:       "Join Room",
		Description: "Enter a room address or ID.",
		Children: []core.Node{
			a.adwBoxedList(cx,
				a.adwEntryRow(cx, "Address", "#nixos:nixos.org", alias, false, submit),
			),
			core.Show{
				When: func() bool { return errText.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: errText.Get,
						StyleFunc:   func() core.Style { return core.Style{Color: a.palette().Red, FontSize: 12.5} },
					}
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonRegular, func() { a.joinOpen.Set(false) }),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return "Joining..."
				}
				return "Join"
			}, adwButtonSuggested, submit),
		},
	}
}

func (a *App) searchDialog(cx *core.Scope) core.Node {
	query := core.NewSignal(cx, "")
	hits := core.NewSignal[*[]state.SearchHit](cx, nil)
	getHits := func() []state.SearchHit {
		if ptr := hits.Get(); ptr != nil {
			return *ptr
		}
		return nil
	}

	runSearch := func() {
		q := query.Get()
		if a.matrix == nil || q == "" {
			hits.Set(nil)
			return
		}
		go func() {
			res, err := a.matrix.SearchLocal(context.Background(), q, "")
			if err != nil {
				return
			}
			cx.Post(func() { hits.Set(&res) })
		}()
	}

	return nsui.Dialog{
		Open: a.searchOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.searchOpen.Set(open)
		},
		Title: "Search Messages",
		Children: []core.Node{
			a.adwBoxedList(cx,
				a.adwEntryRow(cx, "Query", "Search synced messages...", query, false, runSearch),
			),
			core.Scroll{
				Style: core.Style{Height: core.Pt(260), Margin: core.Edges{Top: 10}},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 6},
						Children: []core.Node{
							core.Each(getHits, func(h state.SearchHit) string { return string(h.EventID) }, func(cx *core.Scope, item func() state.SearchHit, _ func() int) core.Node {
								return core.View{
									OnPress: func(core.PressEvent) {
										a.selectRoom(item().RoomID)
										a.searchOpen.Set(false)
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											Padding:      edgesXY(12, 9),
											CornerRadius: 10,
											Background:   p.CardBG,
											BorderWidth:  1,
											BorderColor:  p.Hairline,
											Gap:          3,
											Hover:        &core.Style{Background: p.HoverBG},
										}
									},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string {
												h := item()
												return fmt.Sprintf("%s · %s", h.RoomName, h.SenderName)
											},
											StyleFunc: func() core.Style {
												return core.Style{
													FontSize:   12,
													FontWeight: core.FontWeightBold,
													Color:      a.palette().Blue,
												}
											},
										},
										core.Text{
											ContentFunc: func() string { return item().Body },
											MaxLines:    2,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, Color: a.palette().Text}
											},
										},
									},
								}
							}),
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return "Close" }, adwButtonRegular, func() { a.searchOpen.Set(false) }),
			a.adwCompactButton(cx, func() string { return "Search" }, adwButtonSuggested, runSearch),
		},
	}
}

func (a *App) settingsDialog(cx *core.Scope) core.Node {
	cacheInfo := core.NewSignal(cx, "Calculating...")

	refreshStats := func() {
		if a.cache == nil {
			return
		}
		go func() {
			st, err := a.cache.Stats(context.Background())
			if err != nil {
				return
			}
			cx.Post(func() {
				cacheInfo.Set(fmt.Sprintf("%d items · %.2f MiB", st.MediaCount, float64(st.MediaBytes)/(1024*1024)))
			})
		}()
	}

	return nsui.Dialog{
		Open: a.settingsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.settingsOpen.Set(open)
			if open {
				refreshStats()
			}
		},
		Title: "Preferences",
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 18},
				Children: []core.Node{
					a.adwPreferencesGroup(cx, "Appearance", "",
						a.adwActionRow(
							cx,
							"Color Scheme",
							func() string {
								if a.themeMode.Get() == config.ThemeLatte {
									return "Catppuccin Latte"
								}
								return "Catppuccin Mocha"
							},
							a.adwCompactButton(cx, func() string { return "Toggle" }, adwButtonRegular, func() {
								a.toggleTheme(cx)
							}),
							nil,
						),
						a.adwActionRow(
							cx,
							"Interface Scale",
							func() string {
								s := a.uiScale.Get()
								pct := int(math.Round(float64(s) * 100))
								dpi := int(math.Round(float64(s) * 96))
								return fmt.Sprintf("%d%% (%d DPI)", pct, dpi)
							},
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        4,
								},
								Children: []core.Node{
									a.adwIconButton(cx, lucide.Minus, "Decrease scale", nil, func() {
										a.setUIScale(a.uiScale.Get() - 0.05)
									}),
									a.adwCompactButton(cx, func() string {
										return fmt.Sprintf("%d%%", int(math.Round(float64(a.uiScale.Get())*100)))
									}, adwButtonRegular, func() {
										a.setUIScale(1.0)
									}),
									a.adwIconButton(cx, lucide.Plus, "Increase scale", nil, func() {
										a.setUIScale(a.uiScale.Get() + 0.05)
									}),
								},
							},
							nil,
						),
					),
					a.adwPreferencesGroup(cx, "Storage", "",
						a.adwActionRow(
							cx,
							"Media Cache",
							cacheInfo.Get,
							a.adwCompactButton(cx, func() string { return "Clear" }, adwButtonDestructive, func() {
								if a.matrix != nil && a.matrix.Media() != nil {
									a.matrix.Media().Clear()
								}
								if a.cache != nil {
									go func() {
										_ = a.cache.ClearMedia(context.Background())
										refreshStats()
										a.showToast("Cache cleared")
									}()
								}
							}),
							nil,
						),
					),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return "Log Out" }, adwButtonDestructive, func() {
				a.settingsOpen.Set(false)
				if a.matrix != nil {
					go func() {
						_ = a.matrix.Logout(context.Background())
						a.showToast("Logged out")
					}()
				}
			}),
			a.adwCompactButton(cx, func() string { return "Close" }, adwButtonSuggested, func() { a.settingsOpen.Set(false) }),
		},
	}
}
