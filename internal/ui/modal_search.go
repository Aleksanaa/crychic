// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/state"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

func (a *App) searchDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "search" && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "search" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc: func() string { return locales.ModalSearchTitle(cx) },
		Width:     460,
		Height:    460,
		Body:      a.searchPaneBody(cx, a.selectedRoom.Get),
	})
}

// searchPaneBody renders message search: of the room room returns in the
// right sidebar (wide windows) and the search popup (narrow windows), or of
// every room, with recent mentions, in the global search dialog when room is
// nil.
func (a *App) searchPaneBody(cx *core.Scope, room func() id.RoomID) []core.Node {
	mode := core.NewSignal(cx, "local") // "local", "server", "mentions"
	query := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	hits := core.NewSignal[*[]state.SearchHit](cx, nil)
	roomID := func() id.RoomID {
		if room == nil {
			return ""
		}
		return room()
	}
	// Results of one room do not stay when another is opened.
	if room != nil {
		cx.Effect(func() {
			_ = room()
			cx.Untrack(func() { hits.Set(nil) })
		})
	}
	getHits := func() []state.SearchHit {
		if ptr := hits.Get(); ptr != nil {
			return *ptr
		}
		return nil
	}

	loadMentions := func() {
		if a.matrix == nil {
			return
		}
		busy.Set(true)
		go func() {
			res, err := a.matrix.GetRecentMentions(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					a.showToast(locales.ModalMentionsLoadFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hits.Set(&res)
			})
		}()
	}

	runSearch := func() {
		if mode.Get() == "mentions" {
			loadMentions()
			return
		}
		q := strings.TrimSpace(query.Get())
		if a.matrix == nil || q == "" {
			hits.Set(nil)
			return
		}
		m := mode.Get()
		rid := roomID()
		busy.Set(true)
		go func() {
			var res []state.SearchHit
			var err error
			if m == "server" {
				res, err = a.matrix.SearchServer(context.Background(), q, rid)
			} else {
				res, err = a.matrix.SearchLocal(context.Background(), q, rid)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					a.showToast(locales.ModalSearchFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hits.Set(&res)
			})
		}()
	}

	modeTab := func(key string, label func() string) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) {
				if mode.Get() == key {
					return
				}
				mode.Set(key)
				hits.Set(nil)
				if key == "mentions" {
					loadMentions()
				} else if strings.TrimSpace(query.Get()) != "" {
					runSearch()
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				selected := mode.Get() == key
				var bg core.Color
				if selected {
					bg = p.ActiveBG
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(28),
					CornerRadius:   7,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						p := a.palette()
						selected := mode.Get() == key
						c := p.Subtext0
						w := core.FontWeightMedium
						if selected {
							c = p.Text
							w = core.FontWeightBold
						}
						return core.Style{FontSize: 12.5, FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	return []core.Node{
		// Mode switcher: Local | Server | Mentions
		core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:  core.NoShrink,
					Direction:   core.Row,
					Gap:         4,
					Padding:     core.Edges{Left: 12, Right: 12, Top: 10, Bottom: 8},
					Borders:     core.Edges{Bottom: 1},
					BorderColor: a.palette().Hairline,
				}
			},
			Children: []core.Node{
				modeTab("local", func() string { return locales.ModalSearchTabLocal(cx) }),
				modeTab("server", func() string { return locales.ModalSearchTabServer(cx) }),
				core.Show{
					When: func() bool { return room == nil },
					Then: func(cx *core.Scope) core.Node {
						return modeTab("mentions", func() string { return locales.ModalSearchTabMentions(cx) })
					},
				},
			},
		},
		core.Show{
			When: func() bool { return mode.Get() != "mentions" },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						FlexShrink: core.NoShrink,
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        8,
						Padding:    core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 8},
					},
					Children: []core.Node{
						core.Func(func(*core.Scope) core.Node {
							searchInputRef := new(core.Ref)
							return core.View{
								NoFocus: true,
								OnPress: func(core.PressEvent) { searchInputRef.Focus() },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										FlexGrow:     1,
										Height:       core.Pt(34),
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          7,
										Padding:      edgesXY(10, 0),
										CornerRadius: 8,
										Background:   p.EntryBG,
										BorderWidth:  1,
										BorderColor:  p.Hairline,
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Search(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 14, Color: a.palette().Overlay0}
										},
									},
									core.Input{
										Ref:             searchInputRef,
										Value:           query.Get,
										PlaceholderFunc: func() string { return locales.ModalSearchPlaceholder(cx) },
										OnChange:        func(s string) { query.Set(s) },
										OnSubmit:        func(string) { runSearch() },
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow: 1,
												FontSize: 13.5,
												Color:    a.palette().Text,
											}
										},
									},
								},
							}
						}),
						a.adwCompactButton(cx, func() string {
							if busy.Get() {
								return "..."
							}
							return locales.ModalSearchButton(cx)
						}, adwButtonSuggested, runSearch),
					},
				}
			},
			Else: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 14, Top: 10, Right: 12, Bottom: 6},
					},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return locales.ModalRecentMentions(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, FontWeight: core.FontWeightBold, Color: a.palette().Subtext0}
							},
						},
						a.adwCompactButton(cx, func() string {
							if busy.Get() {
								return locales.ModalLoading(cx)
							}
							return locales.ModalRefresh(cx)
						}, adwButtonFlat, loadMentions),
					},
				}
			},
		},
		core.Scroll{
			Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
			Children: []core.Node{
				core.View{
					Style: core.Style{Padding: core.Edges{Left: 12, Top: 4, Right: 12, Bottom: 12}, Gap: 6},
					Children: []core.Node{
						core.Show{
							When: func() bool {
								return !busy.Get() && len(getHits()) == 0 && (mode.Get() == "mentions" || strings.TrimSpace(query.Get()) != "")
							},
							Then: func(cx *core.Scope) core.Node {
								return core.View{
									Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
									Children: []core.Node{
										core.Text{
											ContentFunc: func() string {
												if mode.Get() == "mentions" {
													return locales.ModalNoMentions(cx)
												}
												return locales.ModalNoMatchingMessages(cx)
											},
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, Color: a.palette().Subtext0}
											},
										},
									},
								}
							},
						},
						core.Each(getHits, func(h state.SearchHit) string { return string(h.EventID) }, func(cx *core.Scope, item func() state.SearchHit, _ func() int) core.Node {
							return core.View{
								OnPress: func(core.PressEvent) {
									h := item()
									a.navigateRoom(h.RoomID)
									if h.EventID != "" {
										a.jumpToMessage(h.RoomID, h.EventID)
									}
									if a.rightPopup != nil && a.rightPopup.Get() != "" {
										a.rightPopup.Set("")
									}
									if a.globalSearchOpen != nil {
										a.globalSearchOpen.Set(false)
									}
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
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													h := item()
													return fmt.Sprintf("%s · %s", h.RoomName, h.SenderName)
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														MinWidth:   core.Pt(0),
														FontSize:   12,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Blue,
													}
												},
											},
											core.Text{
												ContentFunc: func() string {
													ts := item().Timestamp
													if ts.IsZero() {
														return ""
													}
													return locales.DateMonthDay(cx, ts.Local())
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														FontSize:   11,
														Color:      a.palette().Overlay1,
													}
												},
											},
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
	}
}
