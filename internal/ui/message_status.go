// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

type statusGroupActor struct {
	UserID     id.UserID
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

func uniqueStatusGroupActors(items []*state.Message, limit int) []statusGroupActor {
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]statusGroupActor, 0, limit)
	for _, it := range items {
		if it == nil || it.Sender == "" {
			continue
		}
		if _, ok := seen[it.Sender]; ok {
			continue
		}
		seen[it.Sender] = struct{}{}
		abbr := it.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(it.SenderName)
		}
		out = append(out, statusGroupActor{
			UserID:     it.Sender,
			AvatarMXC:  it.SenderAvatarMXC,
			Abbr:       abbr,
			ColorIndex: it.SenderColorIdx,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func callStatusIcon(kind state.StatusKind) *core.SVG {
	switch kind {
	case state.StatusCallVoiceInvite, state.StatusCallAnswered:
		return lucide.Phone()
	case state.StatusCallVideoInvite:
		return lucide.Video()
	case state.StatusCallMissed:
		return lucide.PhoneMissed()
	default:
		return lucide.PhoneOff()
	}
}

func (a *App) statusLineNode(cx *core.Scope, m *state.Message, roomIDFn func() id.RoomID) core.Node {
	if m == nil {
		return core.View{}
	}
	var actorPill, targetPill core.Node
	if m.Sender != "" {
		senderID := m.Sender
		senderFallback := statusActorFallback(m)
		actorPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return senderID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return senderFallback },
		})
	}
	if m.StatusTarget != "" {
		targetID := m.StatusTarget
		targetFallback := statusTargetFallback(m)
		targetPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return targetID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return targetFallback },
		})
	}

	var tip core.Node
	if !m.Timestamp.IsZero() {
		ts := m.Timestamp.Local()
		tip = a.tooltipFunc(func() string { return locales.DateTimeFull(cx, ts) })
	}

	isCall := m.StatusKind.IsCall()
	textNode := core.Text{
		SpansFunc: func() []core.Span {
			return buildStatusSpans(locales.For(cx), m, actorPill, targetPill)
		},
		StyleFunc: func() core.Style {
			st := core.Style{
				MaxWidth:   core.Pct(100),
				FontSize:   12.5,
				LineHeight: 20,
				Color:      a.palette().Subtext0,
				TextAlign:  core.TextAlignCenter,
			}
			if isCall {
				st.FlexShrink = core.Shrink(1)
				st.MinWidth = core.Pt(0)
			}
			return st
		},
	}

	var rowChildren []core.Node
	if isCall {
		iconSVG := callStatusIcon(m.StatusKind)
		rowChildren = []core.Node{
			core.View{
				Style: core.Style{
					MaxWidth:       core.Pct(100),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Gap:            6,
				},
				Children: []core.Node{
					core.Icon{
						TestID: "status-call-icon",
						SVG:    iconSVG,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								Color:      a.palette().Subtext0,
								FlexShrink: core.NoShrink,
							}
						},
					},
					textNode,
				},
			},
		}
	} else {
		rowChildren = []core.Node{textNode}
	}

	rowNode := core.View{
		TestID:  "status-message-row",
		Tooltip: tip,
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 12, Right: 12, Top: 4, Bottom: 4},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: rowChildren,
	}

	if m.EventID == "" {
		return rowNode
	}

	msgCopy := *m
	return a.adwContextMenu(
		core.Style{Width: core.Pct(100)},
		nil,
		rowNode,
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(cx) }, func() {
			if txt := formatStatusPlainText(locales.For(cx), &msgCopy); txt != "" {
				cx.SetClipboard(txt)
				a.showToast(locales.MsgCopiedMessage(cx))
			}
		}),
		core.Show{
			When: func() bool {
				rid := msgCopy.RoomID
				if rid == "" {
					rid = roomIDFn()
				}
				return matrix.FormatMessageLink(rid, msgCopy.EventID) != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
					rid := msgCopy.RoomID
					if rid == "" {
						rid = roomIDFn()
					}
					if link := matrix.FormatMessageLink(rid, msgCopy.EventID); link != "" {
						menuCx.SetClipboard(link)
						a.showToast(locales.MsgCopiedMessageLink(menuCx))
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				return a.showMessageProperties != nil && a.showMessageProperties.Get() && msgCopy.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
					target := msgCopy
					if target.RoomID == "" {
						target.RoomID = roomIDFn()
					}
					a.openMessageProperties(&target)
				})
			},
		},
	)
}

func (a *App) statusGroupRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	expanded := core.NewSignal(cx, false)
	groupItemsFn := func() []*state.Message {
		return snapAt().StatusItems
	}
	roomIDFn := func() id.RoomID {
		if items := groupItemsFn(); len(items) > 0 && items[0] != nil && items[0].RoomID != "" {
			return items[0].RoomID
		}
		return a.selectedRoom.Get()
	}
	actorsFn := func() []statusGroupActor {
		return uniqueStatusGroupActors(groupItemsFn(), 3)
	}
	summaryTextFn := func() string {
		return locales.MsgRoomUpdates(cx, len(groupItemsFn()))
	}
	avatarStack := func(stackCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Each(actorsFn, func(ac statusGroupActor) id.UserID { return ac.UserID }, func(itemCx *core.Scope, item func() statusGroupActor, idxFn func() int) core.Node {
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
								BorderColor:  p.Surface0,
								Margin:       core.Edges{Left: marginLeft},
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{
							a.adwAvatar(
								itemCx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return item().Abbr },
								func() int { return item().ColorIndex },
								14, 999, 8.5,
							),
						},
					}
				}),
			},
		}
	}
	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Height:     core.Pt(1),
					FlexGrow:   1,
					MaxWidth:   core.Pt(72),
					Background: a.palette().Surface1,
					Opacity:    core.Alpha(0.7),
				}
			},
		}
	}

	return core.View{
		TestID: "status-group-row",
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 24, Right: 24, Top: 6, Bottom: 6},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !expanded.Get() },
				Then: func(cCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pct(100),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            10,
						},
						Children: []core.Node{
							hairline(),
							core.View{
								TestID:    "status-group-toggle",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgExpandRoomUpdates(cCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          6,
										Padding:      edgesXY(10, 4),
										CornerRadius: 999,
										Background:   p.Surface0,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Surface1},
									}
								},
								Children: []core.Node{
									avatarStack(cCx),
									core.Text{
										ContentFunc: summaryTextFn,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 12.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
									core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   12,
												Color:      a.palette().Subtext0,
												FlexShrink: core.NoShrink,
											}
										},
									},
								},
							},
							hairline(),
						},
					}
				},
				Else: func(eCx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pct(100),
								MaxWidth:     core.Pt(560),
								CornerRadius: 12,
								Background:   a.palette().Surface0,
								Padding:      core.Edges{Left: 8, Right: 8, Top: 6, Bottom: 8},
								Gap:          2,
							}
						},
						Children: []core.Node{
							core.View{
								TestID:    "status-group-collapse",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgCollapseRoomUpdates(eCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(false) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Width:          core.Pct(100),
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(8, 4),
										CornerRadius:   8,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											avatarStack(eCx),
											core.Text{
												ContentFunc: summaryTextFn,
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext0,
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.MsgHide(eCx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12,
														Color:    a.palette().Subtext0,
													}
												},
											},
											core.Icon{
												SVG: lucide.ChevronUp(),
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														Color:      a.palette().Subtext0,
														FlexShrink: core.NoShrink,
													}
												},
											},
										},
									},
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Height:     core.Pt(1),
										Background: a.palette().Surface1,
										Margin:     core.Edges{Top: 2, Bottom: 4},
										Opacity:    core.Alpha(0.7),
									}
								},
							},
							core.Each(groupItemsFn, func(it *state.Message) id.EventID { return it.EventID }, func(rowCx *core.Scope, itemFn func() *state.Message, _ func() int) core.Node {
								return a.statusLineNode(rowCx, itemFn(), roomIDFn)
							}),
						},
					}
				},
			},
		},
	}
}

// unreadDividerRow marks where the room's unread messages began.
func (a *App) unreadDividerRow(cx *core.Scope) core.Node {
	rule := func() core.Node {
		return core.View{StyleFunc: func() core.Style {
			return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.palette().Blue}
		}}
	}
	return core.View{
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pt(chatUnreadDividerHeight),
			Padding:    edgesXY(12, 0),
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        8,
		},
		Children: []core.Node{
			rule(),
			core.Text{
				ContentFunc: func() string { return locales.ChatUnreadDivider(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, FontWeight: core.FontWeightBold, Color: a.palette().Blue}
				},
			},
			rule(),
		},
	}
}

func (a *App) statusMessageRow(cx *core.Scope, snapAt func() chatRowSnapshot) core.Node {
	snap := snapAt()
	if snap.Kind == chatRowStatusGroup {
		return a.statusGroupRow(cx, snapAt)
	}
	m := snap.Msg
	if m == nil {
		return core.View{}
	}
	roomIDFn := func() id.RoomID {
		if cur := snapAt().Msg; cur != nil && cur.RoomID != "" {
			return cur.RoomID
		}
		return a.selectedRoom.Get()
	}
	return core.View{
		Style: core.Style{
			Width:   core.Pct(100),
			Padding: core.Edges{Left: 12, Right: 12, Top: 1, Bottom: 1},
		},
		Children: []core.Node{
			a.statusLineNode(cx, m, roomIDFn),
		},
	}
}

// dayDividerRow separates days in the timeline in the unread divider's style,
// in neutral colors: solid rules around the day named as the date pill names
// it (Today, Yesterday, or the date).
func (a *App) dayDividerRow(cx *core.Scope, dayUnix int64) core.Node {
	day := time.Unix(dayUnix, 0).In(cx.WallTime().Location())
	rule := func() core.Node {
		return core.View{StyleFunc: func() core.Style {
			return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.palette().Surface1}
		}}
	}
	return core.View{
		Style: core.Style{
			Width:      core.Pct(100),
			Height:     core.Pt(chatDayDividerHeight),
			Padding:    edgesXY(12, 0),
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        8,
		},
		Children: []core.Node{
			rule(),
			core.Text{
				ContentFunc: func() string { return formatDayPill(locales.For(cx), day, cx.WallTime()) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 12, FontWeight: core.FontWeightBold, Color: a.palette().Subtext0}
				},
			},
			rule(),
		},
	}
}
