// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/config"
	"crychic/internal/state"
)

func (a *App) chatPane(cx *core.Scope) core.Node {
	currentRoom := func() state.Room {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var out state.Room
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[rid]; ok {
				out = *r
			}
		})
		return out
	}

	messagesFn := func() []*state.Message {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var out []*state.Message
		a.store.WithRLock(func(st *state.Store) {
			out = append(out, st.Timelines[rid]...)
		})
		return out
	}

	typingText := func() string {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var names []string
		a.store.WithRLock(func(st *state.Store) {
			names = append(names, st.Typing[rid]...)
		})
		switch len(names) {
		case 0:
			return ""
		case 1:
			return names[0] + " is typing..."
		case 2:
			return names[0] + " and " + names[1] + " are typing..."
		default:
			return "Several people are typing..."
		}
	}

	sendCurrent := func() {
		rid := a.selectedRoom.Get()
		text := strings.TrimSpace(a.composerText.Get())
		if rid == "" || text == "" || a.matrix == nil {
			return
		}
		reply := a.replyTo.Get()
		a.composerText.Set("")
		a.replyTo.Set(nil)
		go func() {
			if err := a.matrix.SendText(context.Background(), rid, text, reply); err != nil {
				a.showToast("Failed to send: " + err.Error())
			}
		}()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			// AdwHeaderBar for active room
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 12},
						Gap:            12,
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					// Left: Room avatar + title + lock + topic
					core.View{
						Style: core.Style{
							FlexGrow:   1,
							MinWidth:   core.Pt(0),
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        11,
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									r := currentRoom()
									return core.Style{
										Width:          core.Pt(32),
										Height:         core.Pt(32),
										CornerRadius:   999,
										Background:     a.palette().UserColor(r.ColorIndex),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if r := currentRoom(); r.Abbr != "" {
												return r.Abbr
											}
											return "#"
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Color:      a.palette().Crust,
												FontSize:   13,
												FontWeight: core.FontWeightBold,
											}
										},
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if r := currentRoom(); r.Name != "" {
														return r.Name
													}
													return "Select a room"
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   14.5,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Text,
													}
												},
											},
											core.Show{
												When: func() bool { return currentRoom().IsEncrypted },
												Then: func(cx *core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.Lock(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 12.5, Color: a.palette().Green}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool { return currentRoom().Topic != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return currentRoom().Topic },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12,
														Color:    a.palette().Subtext0,
													}
												},
											}
										},
									},
								},
							},
						},
					},

					// Right: Toolbar icons
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							a.adwIconButton(cx, lucide.Search, nil, func() { a.searchOpen.Set(true) }),
							a.adwIconButton(cx, lucide.Pin, nil, func() { a.showToast("Pinned messages") }),
							a.adwIconButton(cx, lucide.Image, nil, func() { a.showToast("Room media gallery") }),
							a.adwIconButton(cx, lucide.Users, a.showMembers.Get, func() {
								next := !a.showMembers.Get()
								a.showMembers.Set(next)
								a.prefs.ShowMembers = next
								go func(p config.Preferences) { _ = config.SavePreferences(a.dirs.Config, p) }(a.prefs)
							}),
							a.adwIconButton(cx, lucide.EllipsisVertical, nil, func() { a.settingsOpen.Set(true) }),
						},
					},
				},
			},

			// Virtualized Message Timeline (bottom-aligned like Telegram / Discord)
			core.List{
				Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(0, 10)},
				Alignment:     core.ListAlignEnd,
				EstimatedSize: 72,
				Count:         func() int { return len(messagesFn()) },
				Key: func(i int) any {
					list := messagesFn()
					if i < 0 || i >= len(list) {
						return i
					}
					if list[i].EventID != "" {
						return string(list[i].EventID)
					}
					return list[i].TransactionID
				},
				OnLoadMore: func() {
					rid := a.selectedRoom.Get()
					if rid != "" && a.matrix != nil {
						go a.matrix.PaginateOlder(context.Background(), rid)
					}
				},
				Empty: a.adwStatusPage(cx, lucide.MessageCircle, "No Messages", "Messages in this room will appear here."),
				Row: func(cx *core.Scope, row core.ListRow) core.Node {
					return a.messageRow(cx, messagesFn, row)
				},
			},

			// Typing indicator strip
			core.Show{
				When: func() bool { return typingText() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Edges{Left: 22, Top: 2, Right: 22, Bottom: 2}},
						Children: []core.Node{
							core.Text{
								ContentFunc: typingText,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: 12,
										Color:    a.palette().Subtext0,
									}
								},
							},
						},
					}
				},
			},

			// Composer (AdwCard style)
			core.View{
				Style: core.Style{
					Padding: core.Edges{Left: 18, Top: 6, Right: 18, Bottom: 16},
				},
				Children: []core.Node{
					// Reply banner
					core.Show{
						When: func() bool { return a.replyTo.Get() != nil },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(14, 7),
										Background:     p.SidebarBG,
										BorderWidth:    1,
										BorderColor:    p.CardBorder,
										CornerRadii:    core.Corners{TopLeft: 12, TopRight: 12},
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											r := a.replyTo.Get()
											if r == nil {
												return ""
											}
											return "Replying to " + r.SenderName + ": " + r.Snippet
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow: 1,
												FontSize: 12.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
									core.View{
										OnPress: func(core.PressEvent) { a.replyTo.Set(nil) },
										Style: core.Style{
											Width:          core.Pt(22),
											Height:         core.Pt(22),
											CornerRadius:   6,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										},
										Children: []core.Node{
											core.Icon{
												SVG: lucide.X(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Subtext0}
												},
											},
										},
									},
								},
							}
						},
					},

					// Main composer card
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							radii := core.Corners{TopLeft: 12, TopRight: 12, BottomLeft: 12, BottomRight: 12}
							if a.replyTo.Get() != nil {
								radii.TopLeft = 0
								radii.TopRight = 0
							}
							return core.Style{
								Background:  p.CardBG,
								BorderWidth: 1,
								BorderColor: p.CardBorder,
								CornerRadii: radii,
								Padding:     core.Edges{Left: 12, Top: 10, Right: 10, Bottom: 8},
								Gap:         6,
							}
						},
						Children: []core.Node{
							core.Input{
								Value: a.composerText.Get,
								PlaceholderFunc: func() string {
									if r := currentRoom(); r.Name != "" {
										return "Message " + r.Name + "..."
									}
									return "Write a message..."
								},
								OnChange: func(s string) {
									a.composerText.Set(s)
									if a.matrix != nil && a.selectedRoom.Get() != "" {
										a.matrix.SetTyping(context.Background(), a.selectedRoom.Get(), len(s) > 0)
									}
								},
								OnSubmit: func(string) { sendCurrent() },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										MinHeight: core.Pt(26),
										FontSize:  14,
										Color:     p.Text,
									}
								},
							},
							// Composer bottom toolbar
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
										Children: []core.Node{
											a.adwIconButton(cx, lucide.Plus, nil, func() {
												a.showToast("Attach file / media")
											}),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											a.adwIconButton(cx, lucide.Sparkles, nil, func() {
												a.composerText.Update(func(s string) string { return s + " ✨" })
											}),
											// Libadwaita .suggested-action pill Send button
											core.View{
												OnPress: func(core.PressEvent) { sendCurrent() },
												StyleFunc: func() core.Style {
													p := a.palette()
													ready := strings.TrimSpace(a.composerText.Get()) != ""
													bg := p.HoverBG
													if ready {
														bg = p.Blue
													}
													return core.Style{
														Height:         core.Pt(30),
														Padding:        edgesXY(13, 0),
														CornerRadius:   999,
														Background:     bg,
														Direction:      core.Row,
														AlignItems:     core.AlignCenter,
														JustifyContent: core.JustifyCenter,
														Gap:            5,
														Hover:          &core.Style{Opacity: core.Alpha(0.92)},
													}
												},
												Children: []core.Node{
													core.Icon{
														SVG: lucide.SendHorizontal(),
														StyleFunc: func() core.Style {
															p := a.palette()
															c := p.Overlay0
															if strings.TrimSpace(a.composerText.Get()) != "" {
																c = p.AccentFG
															}
															return core.Style{FontSize: 14, Color: c}
														},
													},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}
