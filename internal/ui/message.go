// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// messageRow builds a reusable virtualized list cell once and binds all fields
// reactively so scrolling and history pagination never tear down rows or jump.
func (a *App) messageRow(cx *core.Scope, listFn func() []*state.Message, row core.ListRow) core.Node {
	msgAt := func() *state.Message {
		list := listFn()
		idx := row.Index()
		if idx < 0 || idx >= len(list) {
			return nil
		}
		return list[idx]
	}

	const maxReceipts = 3

	visibleReceipts := func() []state.Receipt {
		m := msgAt()
		if m == nil || len(m.Receipts) == 0 {
			return nil
		}
		if len(m.Receipts) > maxReceipts {
			return m.Receipts[:maxReceipts]
		}
		return m.Receipts
	}

	reactionsFn := func() []state.Reaction {
		m := msgAt()
		if m == nil || len(m.Reactions) == 0 {
			return nil
		}
		return m.Reactions
	}

	replyNode := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.ReplyTo != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        7,
					Margin:     core.Edges{Left: 18, Bottom: 4},
				},
				Children: []core.Node{
					// Curved reply spine
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Width:       core.Pt(22),
								Height:      core.Pt(10),
								Borders:     core.Edges{Left: 2, Top: 2},
								BorderColor: p.Surface1,
								CornerRadii: core.Corners{TopLeft: 7},
								Margin:      core.Edges{Top: 5},
							}
						},
					},
					// Replied-to sender mini avatar
					core.Show{
						When: func() bool {
							m := msgAt()
							return m != nil && m.ReplyTo != nil && m.ReplyTo.Sender != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwAvatar(
								cx,
								func() id.ContentURIString {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.SenderAvatarMXC
									}
									return ""
								},
								func() string {
									if m := msgAt(); m != nil && m.ReplyTo != nil && m.ReplyTo.SenderAbbr != "" {
										return m.ReplyTo.SenderAbbr
									}
									return "?"
								},
								func() int {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.ColorIndex
									}
									return 0
								},
								16, 999, 9,
							)
						},
					},
					core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && m.ReplyTo != nil {
								return m.ReplyTo.SenderName
							}
							return ""
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							idx := 0
							if m := msgAt(); m != nil && m.ReplyTo != nil {
								idx = m.ReplyTo.ColorIndex
							}
							return core.Style{
								FontSize:   12.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().UserColor(idx),
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && m.ReplyTo != nil {
								return m.ReplyTo.Snippet
							}
							return ""
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								MinWidth: core.Pt(0),
								FontSize: 12.5,
								Color:    a.palette().Subtext0,
							}
						},
					},
				},
			}
		},
	}

	receiptsRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
		Children: []core.Node{
			core.Each(visibleReceipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, idxFn func() int) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.palette()
						marginLeft := core.Points(0)
						if idxFn() > 0 {
							marginLeft = -4
						}
						return core.Style{
							Width:        core.Pt(17),
							Height:       core.Pt(17),
							CornerRadius: 999,
							BorderWidth:  1.5,
							BorderColor:  p.ViewBG,
							Margin:       core.Edges{Left: marginLeft},
							Overflow:     core.Hidden,
						}
					},
					Children: []core.Node{
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return item().AvatarMXC },
							func() string { return item().Abbr },
							func() int { return item().ColorIndex },
							14, 999, 8.5,
						),
					},
				}
			}),
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && len(m.Receipts) > maxReceipts
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Height:         core.Pt(17),
								Padding:        edgesXY(5, 0),
								Margin:         core.Edges{Left: 3},
								CornerRadius:   999,
								Background:     p.CardBG,
								BorderWidth:    1,
								BorderColor:    p.CardBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil && len(m.Receipts) > maxReceipts {
										return fmt.Sprintf("+%d", len(m.Receipts)-maxReceipts)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Subtext0,
										FontSize:   10,
										FontWeight: core.FontWeightSemibold,
									}
								},
							},
						},
					}
				},
			},
		},
	}

	reactionsRow := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && len(m.Reactions) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction: core.Row,
					Wrap:      core.Wrap,
					Gap:       6,
					Margin:    core.Edges{Top: 5},
				},
				Children: []core.Node{
					core.Each(reactionsFn, func(r state.Reaction) string { return r.Key }, func(cx *core.Scope, item func() state.Reaction, _ func() int) core.Node {
						return core.View{
							OnPress: func(core.PressEvent) {
								m := msgAt()
								r := item()
								if m != nil && a.matrix != nil {
									roomID, evtID, key := m.RoomID, m.EventID, r.Key
									go func() {
										_ = a.matrix.ToggleReaction(context.Background(), roomID, evtID, key)
									}()
								}
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								r := item()
								bg := p.CardBG
								bc := p.CardBorder
								if r.Reacted {
									bg = p.AccentSoft
									bc = p.AccentBorder
								}
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          4,
									Padding:      edgesXY(8, 2),
									CornerRadius: 999,
									Background:   bg,
									BorderWidth:  1,
									BorderColor:  bc,
									Hover:        &core.Style{Opacity: core.Alpha(0.88)},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										r := item()
										return fmt.Sprintf("%s %d", r.Key, r.Count)
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if item().Reacted {
											c = p.Blue
										}
										return core.Style{
											FontSize:   12,
											FontWeight: core.FontWeightSemibold,
											Color:      c,
										}
									},
								},
							},
						}
					}),
				},
			}
		},
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Position: core.Relative,
				Padding:  edgesXY(20, 6),
				Hover:    &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			replyNode,
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignStart,
					Gap:        12,
				},
				Children: []core.Node{
					// Circular AdwAvatar (async MXC fetch + initials fallback)
					core.View{
						Style: core.Style{Margin: core.Edges{Top: 2}},
						Children: []core.Node{
							a.adwAvatar(
								cx,
								func() id.ContentURIString {
									if m := msgAt(); m != nil {
										return m.SenderAvatarMXC
									}
									return ""
								},
								func() string {
									if m := msgAt(); m != nil {
										return m.SenderAbbr
									}
									return "?"
								},
								func() int {
									if m := msgAt(); m != nil {
										return m.SenderColorIdx
									}
									return 0
								},
								36, 999, 14,
							),
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							// Header: Sender + Timestamp
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignBaseline,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            8,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if m := msgAt(); m != nil {
												return m.SenderName
											}
											return ""
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											idx := 0
											if m := msgAt(); m != nil {
												idx = m.SenderColorIdx
											}
											return core.Style{
												FontSize:   14,
												FontWeight: core.FontWeightBold,
												Color:      a.palette().UserColor(idx),
											}
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
										Children: []core.Node{
											a.msgHoverAction(cx, lucide.ThumbsUp, "React", func() {
												m := msgAt()
												if m != nil && a.matrix != nil {
													roomID, evtID := m.RoomID, m.EventID
													go func() {
														_ = a.matrix.ToggleReaction(context.Background(), roomID, evtID, "👍")
													}()
												}
											}),
											a.msgHoverAction(cx, lucide.Reply, "Reply", func() {
												m := msgAt()
												if m == nil {
													return
												}
												snippet := formatRoomSubtitle(m.Body)
												if runes := []rune(snippet); len(runes) > 80 {
													snippet = string(runes[:80]) + "…"
												}
												a.replyTo.Set(&state.ReplyRef{
													EventID:         m.EventID,
													Sender:          m.Sender,
													SenderName:      m.SenderName,
													SenderAbbr:      m.SenderAbbr,
													SenderAvatarMXC: m.SenderAvatarMXC,
													Snippet:         snippet,
													ColorIndex:      m.SenderColorIdx,
													Resolved:        true,
												})
											}),
											core.Text{
												ContentFunc: func() string {
													if m := msgAt(); m != nil {
														return m.Timestamp.Local().Format("3:04 PM")
													}
													return ""
												},
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 11.5,
														Color:    a.palette().Overlay1,
													}
												},
											},
										},
									},
								},
							},
							// Body + Read Receipts
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignEnd,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            12,
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if m := msgAt(); m != nil {
												return m.Body
											}
											return ""
										},
										Selectable: core.SelectableOn,
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Text
											if m := msgAt(); m != nil {
												if m.IsRedacted || m.DecryptionError != "" {
													c = p.Overlay1
												} else if m.IsPending {
													c = p.Subtext0
												}
											}
											return core.Style{
												FlexGrow:   1,
												FontSize:   14,
												LineHeight: 21,
												Color:      c,
											}
										},
									},
									receiptsRow,
								},
							},
							reactionsRow,
						},
					},
				},
			},
		},
	}
}

func (a *App) msgHoverAction(cx *core.Scope, svg func() *core.SVG, tip string, onPress func()) core.Node {
	return core.View{
		Label:   tip,
		Tooltip: core.Text{Content: tip},
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pt(26),
				Height:         core.Pt(26),
				CornerRadius:   6,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          &core.Style{Background: a.palette().HoverBG},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, Color: a.palette().Subtext1}
				},
			},
		},
	}
}
