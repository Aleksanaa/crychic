// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func (a *App) spaceRail(cx *core.Scope) core.Node {
	spacesFn := func() []state.Space {
		_ = a.rev.Get()
		var out []state.Space
		a.store.WithRLock(func(st *state.Store) {
			out = append(out, st.Spaces...)
		})
		return out
	}

	return core.Scroll{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:       core.Pt(60),
				Background:  p.RailBG,
				Borders:     core.Edges{Right: 1},
				BorderColor: p.Hairline,
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Padding:    edgesXY(0, 10),
					Gap:        8,
					AlignItems: core.AlignCenter,
				},
				Children: []core.Node{
					core.Each(spacesFn, func(sp state.Space) id.RoomID { return sp.ID }, func(cx *core.Scope, item func() state.Space, index func() int) core.Node {
						return core.View{
							Style: core.Style{
								AlignItems: core.AlignCenter,
								Gap:        8,
							},
							Children: []core.Node{
								// Subtle divider after Home + DMs
								core.Show{
									When: func() bool { return index() == 2 },
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											StyleFunc: func() core.Style {
												return core.Style{
													Width:      core.Pt(24),
													Height:     core.Pt(1),
													Background: a.palette().CardBorder,
													Margin:     edgesXY(0, 2),
												}
											},
										}
									},
								},
								a.spaceRailButton(cx, item),
							},
						}
					}),
					// Add / Join space button
					core.View{
						Label:   "Join room or space",
						Tooltip: core.Text{Content: "Join room or space"},
						OnPress: func(core.PressEvent) { a.joinOpen.Set(true) },
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Width:          core.Pt(40),
								Height:         core.Pt(40),
								CornerRadius:   12,
								Background:     p.SidebarBG,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: p.Surface0, CornerRadius: 10},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.Plus(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 18, Color: a.palette().Subtext0}
								},
							},
						},
					},
				},
			},
		},
	}
}

func (a *App) spaceRailButton(cx *core.Scope, item func() state.Space) core.Node {
	isSelected := func() bool { return a.selectedSpace.Get() == item().ID }

	return core.View{
		Style: core.Style{
			Width:          core.Pt(60),
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Position:       core.Relative,
		},
		Children: []core.Node{
			// Left edge active pill indicator
			core.Show{
				When: isSelected,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Position:     core.Absolute,
								Left:         core.Pt(0),
								Width:        core.Pt(3),
								Height:       core.Pt(22),
								CornerRadius: 3,
								Background:   a.palette().Blue,
							}
						},
					}
				},
			},
			core.View{
				LabelFunc: func() string { return item().Name },
				Tooltip:   core.Text{ContentFunc: func() string { return item().Name }},
				OnPress:   func(core.PressEvent) { a.selectSpace(item().ID) },
				StyleFunc: func() core.Style {
					p := a.palette()
					sp := item()
					active := isSelected()
					bg := p.SidebarBG
					if sp.Kind == state.SpaceMatrix {
						bg = p.UserColor(sp.ColorIndex)
					} else if active {
						bg = p.AccentSoft
					}
					st := core.Style{
						Width:          core.Pt(40),
						Height:         core.Pt(40),
						CornerRadius:   12,
						Background:     bg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Position:       core.Relative,
					}
					if active {
						st.CornerRadius = 10
						if sp.Kind != state.SpaceMatrix {
							st.BorderWidth = 1
							st.BorderColor = p.AccentBorder
						}
					} else {
						st.Hover = &core.Style{
							CornerRadius: 10,
							Opacity:      core.Alpha(0.9),
						}
					}
					return st
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						sp := item()
						switch sp.Kind {
						case state.SpaceHome:
							return core.Icon{
								SVG: lucide.House(),
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext0
									if isSelected() {
										c = p.Blue
									}
									return core.Style{FontSize: 19, Color: c}
								},
							}
						case state.SpaceDMs:
							return core.Icon{
								SVG: lucide.Users(),
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext0
									if isSelected() {
										c = p.Blue
									}
									return core.Style{FontSize: 18, Color: c}
								},
							}
						default:
							return core.Text{
								ContentFunc: func() string { return item().Abbr },
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Crust,
										FontSize:   14,
										FontWeight: core.FontWeightBold,
									}
								},
							}
						}
					}),
					// Unread dot
					core.Show{
						When: func() bool { return item().HasUnread && !isSelected() },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-2),
										Bottom:       core.Pt(-2),
										Width:        core.Pt(10),
										Height:       core.Pt(10),
										CornerRadius: 999,
										Background:   p.Blue,
										BorderWidth:  2,
										BorderColor:  p.RailBG,
									}
								},
							}
						},
					},
				},
			},
		},
	}
}
