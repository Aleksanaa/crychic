// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/state"
)

type memberListItem struct {
	isHeader bool
	accent   bool
	label    string
	member   state.Member
}

func (a *App) memberSidebar(cx *core.Scope) core.Node {
	itemsFn := func() []memberListItem {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		q := strings.ToLower(strings.TrimSpace(a.memberQuery.Get()))

		var raw []state.Member
		a.store.WithRLock(func(st *state.Store) {
			raw = append(raw, st.Members[rid]...)
		})

		var items []memberListItem
		lastRole := ""
		for _, m := range raw {
			if q != "" && !strings.Contains(strings.ToLower(m.DisplayName), q) && !strings.Contains(strings.ToLower(string(m.UserID)), q) {
				continue
			}
			if m.RoleLabel != lastRole {
				lastRole = m.RoleLabel
				items = append(items, memberListItem{
					isHeader: true,
					accent:   m.PowerLevel >= 50,
					label:    m.RoleLabel,
				})
			}
			items = append(items, memberListItem{member: m})
		}
		return items
	}

	memberCountLabel := func() string {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		var count int
		a.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[rid]; ok && r.MemberCount > 0 {
				count = r.MemberCount
			} else {
				count = len(st.Members[rid])
			}
		})
		return fmt.Sprintf("%d members", count)
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Direction:  core.Column,
				Background: p.SidebarBG,
			}
			if a.isCompact() {
				st.FlexGrow = 1
				st.Width = core.Pct(100)
			} else {
				st.Width = core.Pt(254)
				st.Borders = core.Edges{Left: 1}
				st.BorderColor = p.Hairline
			}
			return st
		},
		Children: []core.Node{
			// Top search bar (AdwSearchEntry) + Back button on compact
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:      core.Pt(48),
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Gap:         6,
						Padding:     edgesXY(10, 0),
						Borders:     core.Edges{Bottom: 1},
						BorderColor: p.Hairline,
					}
				},
				Children: []core.Node{
					core.Show{
						When: a.isCompact,
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButton(cx, lucide.ArrowLeft, "Back to chat", nil, func() {
								a.mobilePane.Set("chat")
							})
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								FlexGrow:     1,
								Height:       core.Pt(32),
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
									return core.Style{FontSize: 13.5, Color: a.palette().Overlay0}
								},
							},
							core.Input{
								Value:       a.memberQuery.Get,
								Placeholder: "Search members",
								OnChange:    func(s string) { a.memberQuery.Set(s) },
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow: 1,
										FontSize: 13,
										Color:    a.palette().Text,
									}
								},
							},
						},
					},
				},
			},

			// Virtualized member list
			core.List{
				Style:         core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Padding: edgesXY(10, 8)},
				EstimatedSize: 40,
				Count:         func() int { return len(itemsFn()) },
				Key: func(i int) any {
					list := itemsFn()
					if i < 0 || i >= len(list) {
						return i
					}
					it := list[i]
					if it.isHeader {
						return "hdr:" + it.label
					}
					return string(it.member.UserID)
				},
				Row: func(cx *core.Scope, row core.ListRow) core.Node {
					return core.Dynamic(func(cx *core.Scope) core.Node {
						list := itemsFn()
						idx := row.Index()
						if idx < 0 || idx >= len(list) {
							return core.View{}
						}
						it := list[idx]
						if it.isHeader {
							return core.View{
								Style: core.Style{Padding: core.Edges{Left: 8, Top: 10, Right: 8, Bottom: 4}},
								Children: []core.Node{
									core.Text{
										Content: it.label,
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Overlay1
											if it.accent {
												c = p.Blue
											}
											return core.Style{
												FontSize:   12,
												FontWeight: core.FontWeightBold,
												Color:      c,
											}
										},
									},
								},
							}
						}
						m := it.member
						return core.View{
							OnPress: func(core.PressEvent) {
								a.showToast(fmt.Sprintf("%s (%s)", m.DisplayName, m.UserID))
							},
							StyleFunc: func() core.Style {
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          10,
									Padding:      edgesXY(8, 5),
									CornerRadius: 8,
									Hover:        &core.Style{Background: a.palette().HoverBG},
								}
							},
							Children: []core.Node{
								core.View{
									StyleFunc: func() core.Style {
										return core.Style{
											Width:          core.Pt(30),
											Height:         core.Pt(30),
											CornerRadius:   999,
											Background:     a.palette().UserColor(m.ColorIndex),
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
										}
									},
									Children: []core.Node{
										core.Text{
											Content: m.Abbr,
											StyleFunc: func() core.Style {
												return core.Style{
													Color:      a.palette().Crust,
													FontSize:   12,
													FontWeight: core.FontWeightBold,
												}
											},
										},
									},
								},
								core.Text{
									Content:  m.DisplayName,
									MaxLines: 1,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if m.PowerLevel >= 50 {
											c = p.UserColor(m.ColorIndex)
										}
										return core.Style{
											FlexGrow:   1,
											FontSize:   13.5,
											FontWeight: core.FontWeightMedium,
											Color:      c,
										}
									},
								},
							},
						}
					})
				},
			},

			// Member count footer
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(38),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        edgesXY(14, 0),
						Borders:        core.Edges{Top: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: memberCountLabel,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 12, Color: a.palette().Overlay1}
						},
					},
				},
			},
		},
	}
}
