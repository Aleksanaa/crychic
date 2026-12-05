// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/state"
)

func (a *App) messageRow(cx *core.Scope, listFn func() []*state.Message, row core.ListRow) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		list := listFn()
		idx := row.Index()
		if idx < 0 || idx >= len(list) {
			return core.View{}
		}
		msg := list[idx]

		timeStr := msg.Timestamp.Local().Format("3:04 PM")

		var replyNode core.Node
		if msg.ReplyTo != nil {
			replyNode = core.View{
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
					core.Text{
						Content: msg.ReplyTo.SenderName,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   12.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().UserColor(msg.ReplyTo.ColorIndex),
							}
						},
					},
					core.Text{
						Content:  msg.ReplyTo.Snippet,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow: 1,
								FontSize: 12.5,
								Color:    a.palette().Subtext0,
							}
						},
					},
				},
			}
		}

		// Reaction pills
		var reactionNodes []core.Node
		for _, rx := range msg.Reactions {
			r := rx
			reactionNodes = append(reactionNodes, core.View{
				OnPress: func(core.PressEvent) {
					if a.matrix != nil {
						go func() {
							_ = a.matrix.ToggleReaction(context.Background(), msg.RoomID, msg.EventID, r.Key)
						}()
					}
				},
				StyleFunc: func() core.Style {
					p := a.palette()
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
						Content: fmt.Sprintf("%s %d", r.Key, r.Count),
						StyleFunc: func() core.Style {
							p := a.palette()
							c := p.Subtext1
							if r.Reacted {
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
			})
		}

		// Stacked read receipts
		var receiptNodes []core.Node
		maxReceipts := 3
		for i, rc := range msg.Receipts {
			if i >= maxReceipts {
				break
			}
			r := rc
			marginLeft := core.Points(0)
			if i > 0 {
				marginLeft = -4
			}
			receiptNodes = append(receiptNodes, core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:          core.Pt(17),
						Height:         core.Pt(17),
						CornerRadius:   999,
						Background:     p.UserColor(r.ColorIndex),
						BorderWidth:    1.5,
						BorderColor:    p.ViewBG,
						Margin:         core.Edges{Left: marginLeft},
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: r.Abbr,
						StyleFunc: func() core.Style {
							return core.Style{
								Color:      a.palette().Crust,
								FontSize:   8.5,
								FontWeight: core.FontWeightBold,
							}
						},
					},
				},
			})
		}
		if len(msg.Receipts) > maxReceipts {
			extra := len(msg.Receipts) - maxReceipts
			receiptNodes = append(receiptNodes, core.View{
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
						Content: fmt.Sprintf("+%d", extra),
						StyleFunc: func() core.Style {
							return core.Style{
								Color:      a.palette().Subtext0,
								FontSize:   10,
								FontWeight: core.FontWeightSemibold,
							}
						},
					},
				},
			})
		}

		bodyColor := func() core.Color {
			p := a.palette()
			if msg.IsRedacted || msg.DecryptionError != "" {
				return p.Overlay1
			}
			if msg.IsPending {
				return p.Subtext0
			}
			return p.Text
		}

		contentChildren := []core.Node{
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
						Content:  msg.SenderName,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   14,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().UserColor(msg.SenderColorIdx),
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
						Children: []core.Node{
							a.msgHoverAction(cx, lucide.ThumbsUp, "React", func() {
								if a.matrix != nil {
									go func() {
										_ = a.matrix.ToggleReaction(context.Background(), msg.RoomID, msg.EventID, "👍")
									}()
								}
							}),
							a.msgHoverAction(cx, lucide.Reply, "Reply", func() {
								snippet := msg.Body
								if len(snippet) > 80 {
									snippet = snippet[:80] + "…"
								}
								a.replyTo.Set(&state.ReplyRef{
									EventID:    msg.EventID,
									Sender:     msg.Sender,
									SenderName: msg.SenderName,
									Snippet:    snippet,
									ColorIndex: msg.SenderColorIdx,
								})
							}),
							core.Text{
								Content: timeStr,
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
						Content:    msg.Body,
						Selectable: core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								FontSize:   14,
								LineHeight: 21,
								Color:      bodyColor(),
							}
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter},
						Children: receiptNodes,
					},
				},
			},
		}

		if len(reactionNodes) > 0 {
			contentChildren = append(contentChildren, core.View{
				Style: core.Style{
					Direction: core.Row,
					Wrap:      core.Wrap,
					Gap:       6,
					Margin:    core.Edges{Top: 5},
				},
				Children: reactionNodes,
			})
		}

		var outerChildren []core.Node
		if replyNode != nil {
			outerChildren = append(outerChildren, replyNode)
		}
		outerChildren = append(outerChildren,
			core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignStart,
					Gap:        12,
				},
				Children: []core.Node{
					// Circular AdwAvatar
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(36),
								CornerRadius:   999,
								Margin:         core.Edges{Top: 2},
								Background:     a.palette().UserColor(msg.SenderColorIdx),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								Content: msg.SenderAbbr,
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Crust,
										FontSize:   14,
										FontWeight: core.FontWeightBold,
									}
								},
							},
						},
					},
					core.View{
						Style:    core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: contentChildren,
					},
				},
			},
		)

		return core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Position: core.Relative,
					Padding:  edgesXY(20, 6),
					Hover:    &core.Style{Background: p.HoverBG},
				}
			},
			Children: outerChildren,
		}
	})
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
