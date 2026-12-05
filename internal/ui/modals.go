// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"image"
	"math"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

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

	cachePresets := []int{256, 512, 1024, 2048, 4096}
	formatCacheLimit := func(mb int) string {
		if mb >= 1024 && mb%1024 == 0 {
			return fmt.Sprintf("%d GB", mb/1024)
		}
		return fmt.Sprintf("%d MB", mb)
	}
	stepCacheLimit := func(delta int) {
		cur := a.mediaCacheMB.Get()
		idx := 2 // default 1024 MB
		for i, v := range cachePresets {
			if v == cur {
				idx = i
				break
			}
			if v > cur {
				idx = i
				break
			}
		}
		nextIdx := idx + delta
		if nextIdx < 0 {
			nextIdx = 0
		}
		if nextIdx >= len(cachePresets) {
			nextIdx = len(cachePresets) - 1
		}
		a.setMediaCacheMB(cachePresets[nextIdx])
		refreshStats()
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
							"Media Cache Limit",
							func() string {
								return fmt.Sprintf("Keep up to %s of images and avatars", formatCacheLimit(a.mediaCacheMB.Get()))
							},
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        4,
								},
								Children: []core.Node{
									a.adwIconButton(cx, lucide.Minus, "Decrease cache limit", nil, func() {
										stepCacheLimit(-1)
									}),
									a.adwCompactButton(cx, func() string {
										return formatCacheLimit(a.mediaCacheMB.Get())
									}, adwButtonRegular, func() {
										a.setMediaCacheMB(1024)
										refreshStats()
									}),
									a.adwIconButton(cx, lucide.Plus, "Increase cache limit", nil, func() {
										stepCacheLimit(1)
									}),
								},
							},
							nil,
						),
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

func (a *App) imageLightboxDialog(cx *core.Scope) core.Node {
	const lightboxMaxEdge = 1600
	res := core.NewResource(
		cx,
		func() (id.ContentURIString, bool) {
			t := a.lightbox.Get()
			if t == nil || t.MXC == "" || a.matrix == nil {
				return "", false
			}
			if a.matrix.Media().PeekImage(t.MXC, lightboxMaxEdge) != nil {
				return "", false
			}
			return t.MXC, true
		},
		func(ctx context.Context, uri id.ContentURIString, _ core.ResourceInfo) (*image.RGBA, error) {
			t := a.lightbox.Get()
			if t == nil || t.MXC != uri {
				return nil, nil
			}
			return a.matrix.Media().FetchImage(ctx, uri, t.EncFile, lightboxMaxEdge)
		},
	)

	currentPixels := func() *image.RGBA {
		t := a.lightbox.Get()
		if t == nil || t.MXC == "" || a.matrix == nil {
			return nil
		}
		if rgba := a.matrix.Media().PeekImage(t.MXC, lightboxMaxEdge); rgba != nil {
			return rgba
		}
		if rgba, ok := res.Get(); ok && rgba != nil {
			return rgba
		}
		// Fallback to already-decoded inline preview while full-res loads.
		return a.matrix.Media().PeekImage(t.MXC, 720)
	}

	return nsui.Dialog{
		Open: func() bool { return a.lightbox.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.lightbox.Set(nil)
			}
		},
		Label: "Image Preview",
		Bare:  true,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:       core.Pt(780),
				Height:      core.Pt(580),
				Direction:   core.Column,
				Background:  p.RailBG,
				BorderColor: p.CardBorder,
			}
		},
		Children: []core.Node{
			// Top bar with caption + Close button
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(44),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 8},
						Gap:            8,
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							if t := a.lightbox.Get(); t != nil && t.Caption != "" {
								return formatRoomSubtitle(t.Caption)
							}
							return "Image"
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   13.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Text,
							}
						},
					},
					a.adwIconButton(cx, lucide.X, "Close", nil, func() {
						a.lightbox.Set(nil)
					}),
				},
			},
			// Full-size image stage
			core.View{
				Style: core.Style{
					FlexGrow:       1,
					MinHeight:      core.Pt(0),
					Padding:        core.All(12),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return currentPixels() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.Image{
								SourceFunc: func() core.ImageSource {
									rgba := currentPixels()
									if rgba == nil {
										return core.ImageSource{}
									}
									return core.ImageSource{Pixels: rgba, Version: 1}
								},
								ResizeMode: core.Contain,
								Style: core.Style{
									Width:  core.Pct(100),
									Height: core.Pct(100),
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return nsui.Spinner{
								Size:      28,
								LineWidth: 2.5,
								Tint:      func() core.Color { return a.palette().Blue },
							}
						},
					},
				},
			},
		},
	}
}
