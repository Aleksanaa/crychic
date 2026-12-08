// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/assets/icons"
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
						Tooltip: a.tooltip("Join room or space"),
						OnPress: func(core.PressEvent) { a.joinOpen.Set(true) },
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Width:          core.Pt(40),
								Height:         core.Pt(40),
								CornerRadius:   10,
								Background:     core.Transparent,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: p.HoverBG},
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

	// Read the stable space kind once when mounting this rail button so switching
	// spaces or receiving sync updates never tears down the button's icon/avatar.
	kind := core.Untracked(cx, func() state.SpaceKind { return item().Kind })
	var contentNode core.Node
	switch kind {
	case state.SpaceHome:
		contentNode = core.Icon{
			SVGFunc: func() *core.SVG {
				if isSelected() {
					return icons.HouseSolid()
				}
				return lucide.House()
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				c := p.Subtext0
				if isSelected() {
					c = p.Text
				}
				return core.Style{FontSize: 19, Color: c}
			},
		}
	case state.SpaceDMs:
		contentNode = core.Icon{
			SVGFunc: func() *core.SVG {
				if isSelected() {
					return icons.UsersSolid()
				}
				return lucide.Users()
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				c := p.Subtext0
				if isSelected() {
					c = p.Text
				}
				return core.Style{FontSize: 18, Color: c}
			},
		}
	default:
		contentNode = a.adwAvatar(
			cx,
			func() id.ContentURIString { return item().AvatarMXC },
			func() string { return item().Abbr },
			func() int { return item().ColorIndex },
			40, 10, 14,
		)
	}

	btn := core.View{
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
				Tooltip:   a.tooltipFunc(func() string { return item().Name }),
				OnPress:   func(core.PressEvent) { a.selectSpace(item().ID) },
				StyleFunc: func() core.Style {
					p := a.palette()
					sp := item()
					active := isSelected()
					bg := core.Transparent
					if sp.Kind == state.SpaceMatrix {
						bg = p.UserColor(sp.ColorIndex)
					} else if active {
						bg = p.ActiveBG
					}
					st := core.Style{
						Width:          core.Pt(40),
						Height:         core.Pt(40),
						CornerRadius:   10,
						Background:     bg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Position:       core.Relative,
					}
					if !active {
						if sp.Kind == state.SpaceMatrix {
							st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
						} else {
							st.Hover = &core.Style{Background: p.HoverBG}
						}
					}
					return st
				},
				Children: []core.Node{
					contentNode,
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
	if kind != state.SpaceMatrix {
		return btn
	}
	return a.adwContextMenu(
		core.Style{},
		nil,
		btn,
		a.adwContextMenuItem(lucide.Info, "Space Details", func() {
			if sid := item().ID; sid != "" {
				a.openDetails(cx, sid)
			}
		}),
		a.adwContextMenuItem(lucide.Copy, "Copy Space ID", func() {
			if sid := item().ID; sid != "" {
				cx.SetClipboard(string(sid))
				a.showToast("Copied space ID")
			}
		}),
	)
}
