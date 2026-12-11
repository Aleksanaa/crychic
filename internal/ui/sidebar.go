// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func (a *App) roomSidebar(cx *core.Scope) core.Node {
	spaceName := func() string {
		_ = a.rev.Get()
		sid := a.selectedSpace.Get()
		var found state.Space
		var ok bool
		a.store.WithRLock(func(st *state.Store) {
			for _, sp := range st.Spaces {
				if sp.ID == sid {
					found = sp
					ok = true
					break
				}
			}
			// The selected space can become a sub-space and leave the rail while selected.
			if r, joined := st.Rooms[sid]; !ok && joined && r.IsSpace {
				found = state.Space{ID: sid, Kind: state.SpaceMatrix, Name: r.Name}
				ok = true
			}
		})
		if ok {
			return a.spaceDisplayName(cx, found)
		}
		return locales.SpaceHome(cx)
	}

	isMatrixSpace := func() bool {
		sid := a.selectedSpace.Get()
		return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
	}

	cx.Effect(func() {
		sid := a.selectedSpace.Get()
		if a.matrix != nil && !a.unjoinedCollapsed.Get() && sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs {
			a.matrix.EnsureSpaceHierarchy(sid)
		}
	})

	groups := core.NewMemoFunc(cx, func() sidebarGroups {
		_ = a.rev.Get()
		_ = a.selectedSpace.Get()
		g := a.store.RoomGroupsForSpace(a.selectedSpace.Get(), stateRoomFilter(a.roomFilter.Get()), roomOrder(a.roomSort.Get()))
		out := sidebarGroups{
			serverNotices:   sidebarRoomList(g.ServerNotices),
			favourites:      sidebarRoomList(g.Favourites),
			rooms:           sidebarRoomList(g.Rooms),
			unjoined:        g.UnjoinedRooms,
			hierarchyLoaded: g.HierarchyLoaded,
			lowPriority:     sidebarRoomList(g.LowPriority),
		}
		for _, sg := range g.SubSpaces {
			out.subSpaces = append(out.subSpaces, sidebarSubSpace{space: sg.Space, rooms: sidebarRoomList(sg.Rooms)})
		}
		return out
	}, nil)
	noticesFn := func() []state.Room { return groups.Get().serverNotices }
	favsFn := func() []state.Room { return groups.Get().favourites }
	roomsFn := func() []state.Room { return groups.Get().rooms }
	subSpacesFn := func() []sidebarSubSpace { return groups.Get().subSpaces }
	unjoinedFn := func() []state.SpaceChildRoom { return groups.Get().unjoined }
	hierarchyLoadedFn := func() bool { return groups.Get().hierarchyLoaded }
	lowPrioFn := func() []state.Room { return groups.Get().lowPriority }

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.palette().SidebarBG,
			}
		},
		Children: []core.Node{
			// AdwHeaderBar for Space
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 14, Right: 8},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: spaceName,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 2},
						Children: []core.Node{
							a.sidebarViewMenu(cx),
							core.Show{
								When: func() bool {
									sid := a.selectedSpace.Get()
									return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
								},
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButtonFunc(cx, lucide.EllipsisVertical, func() string { return locales.SpaceDetailsTooltip(cx) }, nil, func() {
										a.openDetails(cx, a.selectedSpace.Get())
									})
								},
							},
						},
					},
				},
			},

			a.sidebarViewChipRow(cx),

			// Scrollable quick actions + room sections. A press on the blank space
			// below them leaves the open room.
			core.View{
				TestID:  "room-sidebar-list",
				Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				OnPress: func(core.PressEvent) { a.deselectRoom() },
				Children: []core.Node{
					core.Scroll{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.Edges{Left: 10, Top: 6, Right: 10, Bottom: 12}, Gap: 2},
								Children: []core.Node{
									a.quickNavRow(cx, lucide.Plus, func() string { return locales.SidebarJoinRoom(cx) }, func() { a.joinOpen.Set(true) }),
									a.quickNavRow(cx, lucide.Compass, func() string { return locales.SidebarFindRooms(cx) }, a.openGlobalSearch),
									a.quickNavRow(cx, lucide.Search, func() string { return locales.SidebarSearchMessages(cx) }, func() { a.openRightPane("search") }),

									a.inviteSidebarSection(cx),

									// Pinned rows: server notices, then favourites. They stay visible, so they have no header to collapse.
									core.Each(noticesFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
										return a.roomRow(cx, item)
									}),
									core.Each(favsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
										return a.roomRow(cx, item)
									}),

									// Rooms section, left out when every room of the space sits in a sub-space group.
									// Home lists them as one timeline without a header.
									core.Show{
										When: func() bool { return len(roomsFn()) > 0 || len(subSpacesFn()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											isHome := func() bool { return a.selectedSpace.Get() == state.SpaceIDHome }
											return core.View{
												Style: core.Style{Gap: 2},
												Children: []core.Node{
													core.Show{
														When: func() bool { return !isHome() },
														Then: func(cx *core.Scope) core.Node {
															return a.sectionHeader(cx, func() string { return locales.SidebarRooms(cx) }, a.roomCollapsed.Get, a.setRoomsCollapsed)
														},
													},
													// Without a header, a divider ends the sections above.
													core.Show{
														When: func() bool {
															if !isHome() || len(roomsFn()) == 0 {
																return false
															}
															_ = a.rev.Get()
															return len(favsFn()) > 0 || len(noticesFn()) > 0 || len(a.store.InvitesForSpace(state.SpaceIDHome, stateRoomFilter(a.roomFilter.Get()).Kind)) > 0
														},
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																TestID: "home-timeline-divider",
																StyleFunc: func() core.Style {
																	return core.Style{
																		Height:     core.Pt(1),
																		Background: a.palette().Hairline,
																		Margin:     edgesXY(6, 6),
																	}
																},
															}
														},
													},
													core.Show{
														When: func() bool { return isHome() || !a.roomCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Each(roomsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
																return a.roomRow(cx, item)
															})
														},
													},
												},
											}
										},
									},

									// One section per first-level sub-space
									core.Each(subSpacesFn, func(g sidebarSubSpace) id.RoomID { return g.space.ID }, func(cx *core.Scope, item func() sidebarSubSpace, _ func() int) core.Node {
										collapsed := func() bool { return slices.Contains(a.collapsedSubSpaces.Get(), string(item().space.ID)) }
										return core.View{
											Style: core.Style{Gap: 2},
											Children: []core.Node{
												a.sectionHeader(cx, func() string { return item().space.Name }, collapsed, func(c bool) { a.setSubSpaceCollapsed(item().space.ID, c) }),
												core.Show{
													When: func() bool { return !collapsed() },
													Then: func(cx *core.Scope) core.Node {
														return core.Each(func() []state.Room { return item().rooms }, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
															return a.roomRow(cx, item)
														})
													},
												},
											},
										}
									}),

									// Not Joined section (always visible in Matrix spaces; hierarchy loads lazily on expand)
									core.Show{
										When: func() bool { f := a.roomFilter.Get(); return isMatrixSpace() && !f.UnreadOnly && !f.MentionsOnly },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 2},
												Children: []core.Node{
													a.sectionHeader(cx, func() string { return locales.SidebarNotJoined(cx) }, a.unjoinedCollapsed.Get, a.setNotJoinedCollapsed),
													core.Show{
														When: func() bool { return !a.unjoinedCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Show{
																When: func() bool { return len(unjoinedFn()) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.Each(unjoinedFn, func(r state.SpaceChildRoom) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.SpaceChildRoom, _ func() int) core.Node {
																		return a.unjoinedRoomRow(cx, item)
																	})
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Show{
																		When: func() bool { return !hierarchyLoadedFn() && a.matrix != nil },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{
																					Direction:  core.Row,
																					AlignItems: core.AlignCenter,
																					Gap:        8,
																					Padding:    edgesXY(10, 6),
																				},
																				Children: []core.Node{
																					nsui.Spinner{Size: 13, LineWidth: 1.8, Tint: func() core.Color { return a.palette().Subtext0 }},
																					core.Text{
																						ContentFunc: func() string { return locales.ModalLoading(cx) },
																						StyleFunc: func() core.Style {
																							return core.Style{FontSize: 12.5, Color: a.palette().Overlay1}
																						},
																					},
																				},
																			}
																		},
																		Else: func(cx *core.Scope) core.Node {
																			return core.Text{
																				ContentFunc: func() string { return locales.SidebarNotJoinedEmpty(cx) },
																				StyleFunc: func() core.Style {
																					return core.Style{
																						Padding:  edgesXY(10, 6),
																						FontSize: 12.5,
																						Color:    a.palette().Overlay1,
																					}
																				},
																			}
																		},
																	}
																},
															}
														},
													},
												},
											}
										},
									},

									// Low Priority section
									core.Show{
										When: func() bool { return len(lowPrioFn()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 2},
												Children: []core.Node{
													a.sectionHeader(cx, func() string { return locales.SidebarLowPriority(cx) }, a.lowPrioCollapsed.Get, a.setLowPriorityCollapsed),
													core.Show{
														When: func() bool { return !a.lowPrioCollapsed.Get() },
														Then: func(cx *core.Scope) core.Node {
															return core.Each(lowPrioFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
																return a.roomRow(cx, item)
															})
														},
													},
												},
											}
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

func (a *App) quickNavRow(cx *core.Scope, svg func() *core.SVG, label func() string, onPress func()) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      edgesXY(10, 7),
				CornerRadius: 8,
				Hover:        &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 15, Color: a.palette().Subtext0}
				},
			},
			core.Text{
				ContentFunc: label,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   13.5,
						FontWeight: core.FontWeightMedium,
						Color:      a.palette().Subtext0,
					}
				},
			},
		},
	}
}

// sidebarViewMenu holds the room order and the filters under section headings.
func (a *App) sidebarViewMenu(cx *core.Scope) core.Node {
	label := func() string { return locales.SidebarViewOptions(cx) }
	inHome := func() bool { return a.selectedSpace.Get() == state.SpaceIDHome }
	check := func(label func() string, get func(config.RoomFilter) bool, set func(*config.RoomFilter, bool)) core.Node {
		return a.adwContextMenuCheckItemFunc(label, func() bool { return get(a.roomFilter.Get()) }, func() {
			f := a.roomFilter.Get()
			set(&f, !get(f))
			a.setRoomFilter(f)
		})
	}
	kind := func(k config.RoomKind, label func() string) core.Node {
		return a.adwContextMenuRadioItemFunc(nil, label, func() bool { return a.roomFilter.Get().Kind == k }, func() {
			f := a.roomFilter.Get()
			f.Kind = k
			a.setRoomFilter(f)
		})
	}
	return a.adwDropdownMenu(core.Style{}, core.AlignEnd, label, "sidebar-view", a.sidebarMenuTrigger(lucide.SlidersHorizontal, label),
		a.adwContextMenuHeading(func() string { return locales.SidebarSort(cx) }),
		a.roomSortItem(cx, config.RoomSortActivity, func() string { return locales.SidebarSortActivity(cx) }),
		a.roomSortItem(cx, config.RoomSortUnreadFirst, func() string { return locales.SidebarSortUnreadFirst(cx) }),
		a.roomSortItem(cx, config.RoomSortName, func() string { return locales.SidebarSortName(cx) }),
		a.adwContextMenuSeparator(),
		a.adwContextMenuHeading(func() string { return locales.SidebarShow(cx) }),
		check(func() string { return locales.SidebarUnreadOnly(cx) },
			func(f config.RoomFilter) bool { return f.UnreadOnly }, func(f *config.RoomFilter, v bool) { f.UnreadOnly = v }),
		check(func() string { return locales.SidebarMentionsOnly(cx) },
			func(f config.RoomFilter) bool { return f.MentionsOnly }, func(f *config.RoomFilter, v bool) { f.MentionsOnly = v }),
		check(func() string { return locales.SidebarHideMuted(cx) },
			func(f config.RoomFilter) bool { return f.HideMuted }, func(f *config.RoomFilter, v bool) { f.HideMuted = v }),
		core.Show{
			When: inHome,
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Children: []core.Node{
						a.adwContextMenuSeparator(),
						a.adwContextMenuHeading(func() string { return locales.SidebarConversations(cx) }),
						kind(config.RoomKindAll, func() string { return locales.SidebarKindAll(cx) }),
						kind(config.RoomKindDirect, func() string { return locales.SidebarKindDirect(cx) }),
						kind(config.RoomKindGroup, func() string { return locales.SidebarKindGroup(cx) }),
						a.adwContextMenuCheckItemFunc(func() string { return locales.SidebarShowSpaceRooms(cx) }, func() bool { return !a.homeHidesSpaceRooms(cx) }, a.toggleHomeSpaceRooms),
					},
				}
			},
		},
	)
}

func (a *App) homeHidesSpaceRooms(*core.Scope) bool {
	_ = a.rev.Get()
	return a.prefsStore.Get().HomeHideSpaceRooms
}

func (a *App) toggleHomeSpaceRooms() {
	a.prefsStore.Save(func(p *config.Preferences) { p.HomeHideSpaceRooms = !p.HomeHideSpaceRooms })
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
}

// sidebarViewChip is an active sort or filter shown under the sidebar header.
type sidebarViewChip struct {
	key   string
	label func(*core.Scope) string
	clear func(*App)
}

// sidebarViewChips lists what currently changes the room list, so it shows
// without opening the menu. The default order adds no chip.
func (a *App) sidebarViewChips(cx *core.Scope) []sidebarViewChip {
	var out []sidebarViewChip
	resetSort := func(a *App) { a.setRoomSort(config.RoomSortActivity) }
	switch a.roomSort.Get() {
	case config.RoomSortUnreadFirst:
		out = append(out, sidebarViewChip{"sort", locales.SidebarSortUnreadFirst, resetSort})
	case config.RoomSortName:
		out = append(out, sidebarViewChip{"sort", locales.SidebarChipSortName, resetSort})
	}
	f := a.roomFilter.Get()
	filter := func(key string, on bool, label func(*core.Scope) string, clear func(*config.RoomFilter)) {
		if on {
			out = append(out, sidebarViewChip{key, label, func(a *App) {
				f := a.roomFilter.Get()
				clear(&f)
				a.setRoomFilter(f)
			}})
		}
	}
	filter("unread", f.UnreadOnly, locales.SidebarChipUnread, func(f *config.RoomFilter) { f.UnreadOnly = false })
	filter("mentions", f.MentionsOnly, locales.SidebarChipMentions, func(f *config.RoomFilter) { f.MentionsOnly = false })
	filter("muted", f.HideMuted, locales.SidebarChipHideMuted, func(f *config.RoomFilter) { f.HideMuted = false })
	if a.selectedSpace.Get() == state.SpaceIDHome {
		clearKind := func(f *config.RoomFilter) { f.Kind = config.RoomKindAll }
		filter("direct", f.Kind == config.RoomKindDirect, locales.SidebarKindDirect, clearKind)
		filter("group", f.Kind == config.RoomKindGroup, locales.SidebarKindGroup, clearKind)
		if a.homeHidesSpaceRooms(cx) {
			out = append(out, sidebarViewChip{"space-rooms", locales.SidebarChipNoSpaceRooms, func(a *App) { a.toggleHomeSpaceRooms() }})
		}
	}
	return out
}

// sidebarViewChipRow shows the active sort and filters as chips that clear
// them on press.
func (a *App) sidebarViewChipRow(cx *core.Scope) core.Node {
	chips := func() []sidebarViewChip { return a.sidebarViewChips(cx) }
	return core.Show{
		When: func() bool { return len(chips()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6, Padding: core.Edges{Left: 14, Top: 8, Right: 14}},
				Children: []core.Node{
					core.Each(chips, func(c sidebarViewChip) string { return c.key }, func(cx *core.Scope, item func() sidebarViewChip, _ func() int) core.Node {
						text := func() string { return item().label(cx) }
						return core.View{
							TestID:    "sidebar-chip-" + item().key,
							LabelFunc: func() string { return locales.SidebarClearChip(cx, text()) },
							Tooltip:   a.tooltipFunc(func() string { return locales.SidebarClearChip(cx, text()) }),
							OnPress:   func(core.PressEvent) { item().clear(a) },
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          4,
									Padding:      core.Edges{Left: 10, Top: 3, Right: 6, Bottom: 3},
									CornerRadius: 999,
									Background:   p.Surface0,
									Hover:        &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: text,
									MaxLines:    1,
									StyleFunc:   func() core.Style { return core.Style{FontSize: 12.5, Color: a.palette().Text} },
								},
								core.Icon{
									SVG:       lucide.X(),
									StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: a.palette().Subtext1} },
								},
							},
						}
					}),
				},
			}
		},
	}
}

// sidebarMenuTrigger is the icon button that opens a sidebar header menu.
func (a *App) sidebarMenuTrigger(svg func() *core.SVG, label func() string) core.Node {
	return core.View{
		Tooltip: a.tooltipFunc(label),
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:          core.Pt(32),
				Height:         core.Pt(32),
				CornerRadius:   7,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 16, Color: a.palette().Subtext1}
				},
			},
		},
	}
}

// sidebarGroups holds the room sidebar sections of the selected rail entry.
type sidebarGroups struct {
	serverNotices   []state.Room
	favourites      []state.Room
	rooms           []state.Room
	subSpaces       []sidebarSubSpace
	unjoined        []state.SpaceChildRoom
	hierarchyLoaded bool
	lowPriority     []state.Room
}

type sidebarSubSpace struct {
	space state.Room
	rooms []state.Room
}

func (a *App) roomSortItem(cx *core.Scope, sort config.RoomSort, label func() string) core.Node {
	return a.adwContextMenuRadioItemFunc(nil, label, func() bool { return a.roomSort.Get() == sort }, func() { a.setRoomSort(sort) })
}

func (a *App) setRoomSort(sort config.RoomSort) {
	a.roomSort.Set(sort)
	a.prefsStore.Save(func(p *config.Preferences) { p.RoomSort = sort })
}

func (a *App) setRoomFilter(f config.RoomFilter) {
	a.roomFilter.Set(f)
	a.prefsStore.Save(func(p *config.Preferences) { p.RoomFilter = f })
}

func stateRoomFilter(f config.RoomFilter) state.RoomFilter {
	out := state.RoomFilter{UnreadOnly: f.UnreadOnly, MentionsOnly: f.MentionsOnly, HideMuted: f.HideMuted}
	switch f.Kind {
	case config.RoomKindDirect:
		out.Kind = state.RoomKindDirect
	case config.RoomKindGroup:
		out.Kind = state.RoomKindGroup
	}
	return out
}

func roomOrder(sort config.RoomSort) state.RoomOrder {
	switch sort {
	case config.RoomSortUnreadFirst:
		return state.RoomOrderUnreadFirst
	case config.RoomSortName:
		return state.RoomOrderName
	}
	return state.RoomOrderActivity
}

// sidebarRoomList copies rooms in the store's order.
func sidebarRoomList(rooms []*state.Room) []state.Room {
	out := make([]state.Room, len(rooms))
	for i, r := range rooms {
		out[i] = *r
	}
	return out
}

func (a *App) unjoinedRoomRow(cx *core.Scope, item func() state.SpaceChildRoom) core.Node {
	openJoin := func() {
		a.openUnjoinedRoomDetails(cx, item())
	}

	row := core.View{
		LabelFunc: func() string { return item().Name },
		Tooltip: a.tooltipFunc(func() string {
			r := item()
			if r.Topic != "" {
				return r.Name + "\n" + r.Topic
			}
			if r.CanonicalAlias != "" && string(r.CanonicalAlias) != r.Name {
				return r.Name + "\n" + string(r.CanonicalAlias)
			}
			return ""
		}),
		OnPress: func(core.PressEvent) { openJoin() },
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          9,
				Padding:      edgesXY(10, 5),
				CornerRadius: 8,
				Hover:        &core.Style{Background: a.palette().HoverBG},
			}
		},
		Children: []core.Node{
			a.adwAvatar(
				cx,
				func() id.ContentURIString { return item().AvatarMXC },
				func() string { return item().Abbr },
				func() int { return item().ColorIndex },
				22, 999, 10,
			),
			core.Text{
				ContentFunc: func() string { return item().Name },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow:   1,
						FlexShrink: core.Shrink(1),
						MinWidth:   core.Pt(0),
						FontSize:   13,
						FontWeight: core.FontWeightMedium,
						Color:      a.palette().Subtext1,
					}
				},
			},
		},
	}

	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.RoomJoin(cx) }, openJoin),
		a.adwContextMenuSeparator(),
		core.Show{
			When: func() bool { return item().CanonicalAlias != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyAddress(menuCx) }, func() {
					if alias := item().CanonicalAlias; alias != "" {
						menuCx.SetClipboard(string(alias))
						a.showToast(locales.RoomCopiedAddress(menuCx))
					}
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyID(cx) }, func() {
			if rid := item().ID; rid != "" {
				cx.SetClipboard(string(rid))
				a.showToast(locales.RoomCopiedID(cx))
			}
		}),
	)
}

func (a *App) roomRow(cx *core.Scope, item func() state.Room) core.Node {
	isSelected := func() bool { return a.selectedRoom.Get() == item().ID }

	row := core.View{
		OnPress: func(core.PressEvent) { a.selectRoom(item().ID) },
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if isSelected() {
				bg = p.ActiveBG
			}
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          11,
				Padding:      edgesXY(10, 8),
				CornerRadius: 9,
				Background:   bg,
				Hover:        &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			// Larger circular AdwAvatar (40pt, async MXC fetch + initials fallback)
			core.View{
				Style: core.Style{
					Width:      core.Pt(40),
					Height:     core.Pt(40),
					FlexShrink: core.NoShrink,
					Position:   core.Relative,
				},
				Children: []core.Node{
					a.adwAvatarWithPresence(
						cx,
						func() id.UserID {
							it := item()
							if it.IsBridged {
								return ""
							}
							return it.DMUserID
						},
						func() id.ContentURIString { return item().AvatarMXC },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						40, 15,
						func() core.Color { return a.palette().SidebarBG },
					),
					core.Show{
						When: func() bool { return item().IsBridged },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Position:     core.Absolute,
										Right:        core.Pt(-1),
										Bottom:       core.Pt(-1),
										Width:        core.Pt(12),
										Height:       core.Pt(12),
										CornerRadius: 999,
										Background:   p.Sapphire,
										BorderWidth:  2,
										BorderColor:  p.SidebarBG,
									}
								},
							}
						},
					},
				},
			},
			// Two-line room info: Title + timestamp on top, "Sender: preview" + badge below
			core.View{
				Style: core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					MinWidth:   core.Pt(0),
					Gap:        2,
				},
				Children: []core.Node{
					// Top row: Room title + timestamp
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return item().Name },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									p := a.palette()
									r := item()
									c := p.Text
									w := core.FontWeightSemibold
									if isSelected() || r.IsUnread() {
										w = core.FontWeightBold
									}
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   14.5,
										Color:      c,
										FontWeight: w,
									}
								},
							},
							core.Show{
								When: func() bool { return !item().SortingTimestamp.IsZero() },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().SortingTimestamp) },
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexShrink: core.NoShrink,
												FontSize:   11,
												Color:      a.palette().Overlay1,
											}
										},
									}
								},
							},
						},
					},
					// Bottom row: "Sender: preview text" + unread pill / muted icon
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
							MinHeight:  core.Pt(18),
						},
						Children: []core.Node{
							core.Text{
								MaxLines: 1,
								SpansFunc: func() []core.Span {
									p := a.palette()
									r := item()
									hasUnread := r.IsUnread()
									bodyColor := p.Subtext0
									if hasUnread {
										bodyColor = p.Subtext1
									}
									msgs := locales.For(cx)
									previewSender, previewText := formatMessagePreview(msgs, r.Preview)
									if previewText == "" {
										return []core.Span{{
											Content: msgs.SidebarNoMessagesYet(),
											Style: core.Style{
												FontSize: 12.5,
												Color:    p.Overlay1,
											},
										}}
									}
									if previewSender != "" {
										return []core.Span{
											{
												Content: msgs.PreviewSenderColon(previewSender),
												Style: core.Style{
													FontSize:   12.5,
													FontWeight: core.FontWeightMedium,
													Color:      p.Subtext1,
												},
											},
											{
												Content: previewText,
												Style: core.Style{
													FontSize: 12.5,
													Color:    bodyColor,
												},
											},
										}
									}
									return []core.Span{{
										Content: previewText,
										Style: core.Style{
											FontSize: 12.5,
											Color:    bodyColor,
										},
									}}
								},
								Style: core.Style{
									FlexGrow:   1,
									FlexShrink: core.Shrink(1),
									MinWidth:   core.Pt(0),
								},
							},
							core.Show{
								When: func() bool {
									r := item()
									return r.UnreadNotifs > 0 || r.UnreadMessages > 0
								},
								Then: func(*core.Scope) core.Node {
									return core.View{
										StyleFunc: func() core.Style {
											p := a.palette()
											r := item()
											bg := p.Surface1
											switch a.unreadBadge(r) {
											case unreadBadgeHighlight:
												bg = p.Red
											case unreadBadgeNotify:
												bg = p.Blue
											}
											return core.Style{
												MinWidth:       core.Pt(19),
												Height:         core.Pt(18),
												Padding:        edgesXY(6, 0),
												CornerRadius:   999,
												Background:     bg,
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
												FlexShrink:     core.NoShrink,
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													r := item()
													unread := r.UnreadNotifs
													if unread == 0 {
														unread = r.UnreadMessages
													}
													return fmt.Sprintf("%d", unread)
												},
												StyleFunc: func() core.Style {
													p := a.palette()
													fg := p.AccentFG
													if a.unreadBadge(item()) == unreadBadgeQuiet {
														fg = p.Subtext1
													}
													return core.Style{
														Color:      fg,
														FontSize:   11,
														FontWeight: core.FontWeightBold,
													}
												},
											},
										},
									}
								},
								Else: func(*core.Scope) core.Node {
									return core.Show{
										When: func() bool { return item().MarkedUnread },
										Then: func(*core.Scope) core.Node {
											return core.View{
												StyleFunc: func() core.Style {
													return core.Style{
														Width:        core.Pt(8),
														Height:       core.Pt(8),
														CornerRadius: 999,
														Background:   a.palette().Blue,
														FlexShrink:   core.NoShrink,
													}
												},
											}
										},
										Else: func(*core.Scope) core.Node {
											return core.Show{
												When: func() bool { it := item(); return a.displayNotifyLevel(it.ID, it.NotifyLevel) == state.RoomNotifyMute },
												Then: func(*core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.BellOff(),
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   12.5,
																Color:      a.palette().Overlay1,
																Opacity:    core.Alpha(0.6),
																FlexShrink: core.NoShrink,
															}
														},
													}
												},
											}
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}

	roomIDFn := func() id.RoomID { return item().ID }
	return a.adwContextMenu(
		core.Style{},
		nil,
		row,
		a.adwRoomToggleMenuItem(cx, roomIDFn, roomUnreadToggle),
		a.adwRoomToggleMenuItem(cx, roomIDFn, roomFavouriteToggle),
		a.adwRoomToggleMenuItem(cx, roomIDFn, roomLowPriorityToggle),
		a.adwContextMenuSeparator(),
		a.adwRoomNotifyMenuItems(cx, roomIDFn),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.RoomDetails(cx) }, func() {
			if rid := item().ID; rid != "" {
				a.openDetails(cx, rid)
			}
		}),
		core.Show{
			When: func() bool { return item().DMUserID != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.User, func() string { return locales.UserDetails(cx) }, func() {
					it := item()
					if it.DMUserID != "" {
						a.openUserDetails(cx, it.DMUserID, it.ID)
					}
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.RoomCopyID(cx) }, func() {
			if rid := item().ID; rid != "" {
				cx.SetClipboard(string(rid))
				a.showToast(locales.RoomCopiedID(cx))
			}
		}),
		a.adwContextMenuItemFunc(lucide.Flag, func() string { return locales.ReportRoom(cx) }, func() {
			a.openReportRoom(item().ID, false)
		}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.RoomLeave(cx) }, func() {
			if rid := item().ID; rid != "" {
				a.leaveRoomTarget.Set(rid)
			}
		}),
	)
}

func (a *App) userBar(cx *core.Scope) core.Node {
	displayName := func() string {
		_ = a.rev.Get()
		var s string
		a.store.WithRLock(func(st *state.Store) { s = st.Account.DisplayName })
		if s == "" {
			return locales.CommonUser(cx)
		}
		return s
	}
	avatarMXC := func() id.ContentURIString {
		_ = a.rev.Get()
		var u id.ContentURIString
		a.store.WithRLock(func(st *state.Store) { u = st.Account.AvatarMXC })
		return u
	}
	userID := func() string {
		_ = a.rev.Get()
		var s string
		a.store.WithRLock(func(st *state.Store) { s = string(st.Account.UserID) })
		return s
	}
	syncColor := func() core.Color {
		_ = a.rev.Get()
		p := a.palette()
		var status string
		a.store.WithRLock(func(st *state.Store) { status = st.Account.SyncStatus })
		switch status {
		case "erroring", "permanently-failed":
			return p.Red
		case "waiting":
			return p.Yellow
		default:
			return p.Green
		}
	}

	profileChip := core.View{
		Tooltip: a.tooltipFunc(func() string { return locales.SidebarEditProfileTooltip(cx) }),
		OnPress: func(core.PressEvent) { a.openSettingsTab("profile") },
		StyleFunc: func() core.Style {
			return core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          10,
				Padding:      core.Edges{Left: 4, Top: 4, Right: 8, Bottom: 4},
				CornerRadius: 8,
				FlexGrow:     1,
				MinWidth:     core.Pt(0),
				Hover:        &core.Style{Background: a.palette().HoverBG},
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Width:    core.Pt(34),
					Height:   core.Pt(34),
					Position: core.Relative,
				},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						avatarMXC,
						func() string { return state.AbbrFor(displayName()) },
						func() int { return state.ColorIndexFor(userID()) },
						34, 999, 13.5,
					),
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Position:     core.Absolute,
								Right:        core.Pt(-1),
								Bottom:       core.Pt(-1),
								Width:        core.Pt(10),
								Height:       core.Pt(10),
								CornerRadius: 999,
								Background:   syncColor(),
								BorderWidth:  2,
								BorderColor:  p.RailBG,
							}
						},
					},
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Text{
						ContentFunc: displayName,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					core.Text{
						ContentFunc: userID,
						MaxLines:    1,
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
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Height:         core.Pt(60),
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifySpaceBetween,
				Gap:            4,
				Padding:        edgesXY(10, 0),
				Background:     p.RailBG,
				Borders:        core.Edges{Top: 1},
				BorderColor:    p.Hairline,
			}
		},
		Children: []core.Node{
			// Profile chip with quick account context menu
			a.adwContextMenu(
				core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
				nil,
				profileChip,
				a.adwContextMenuItemFunc(lucide.User, func() string { return locales.SidebarEditProfile(cx) }, func() {
					a.openSettingsTab("profile")
				}),
				a.adwContextMenuItemFunc(lucide.Shield, func() string { return locales.SidebarDevicesSecurity(cx) }, func() {
					a.openSettingsTab("devices")
				}),
				a.adwContextMenuItemFunc(lucide.Settings, func() string { return locales.SidebarPreferences(cx) }, func() {
					a.openSettingsTab("general")
				}),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItemFunc(lucide.SunMoon, func() string { return locales.ThemeSwitchMenu(cx) }, func() {
					a.toggleTheme(cx)
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.SidebarCopyMatrixID(cx) }, func() {
					if uid := userID(); uid != "" {
						cx.SetClipboard(uid)
						a.showToast(locales.SidebarCopiedMatrixID(cx))
					}
				}),
				a.adwContextMenuSeparator(),
				a.adwContextMenuDestructiveItemFunc(lucide.LogOut, func() string { return locales.CommonLogOut(cx) }, func() {
					if a.matrix != nil {
						go func() {
							_ = a.matrix.Logout(context.Background())
							cx.Post(func() { a.showToast(locales.CommonLoggedOut(cx)) })
						}()
					}
				}),
			),
			// Action buttons: Downloads manager, Settings
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
				Children: []core.Node{
					// Downloads manager button (shows live ProgressRing while downloading)
					core.View{
						LabelFunc: func() string { return locales.SidebarDownloads(cx) },
						Tooltip:   a.tooltipFunc(func() string { return locales.SidebarDownloads(cx) }),
						OnPress: func(core.PressEvent) {
							a.downloadsOpen.Set(!a.downloadsOpen.Get())
						},
						StyleFunc: func() core.Style {
							p := a.palette()
							bg := core.Transparent
							if a.downloadsOpen.Get() {
								bg = p.ActiveBG
							}
							return core.Style{
								Width:          core.Pt(32),
								Height:         core.Pt(32),
								CornerRadius:   7,
								Background:     bg,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Hover:          &core.Style{Background: p.HoverBG},
							}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									active, _, _ := a.activeDownloadSummary()
									return active > 0
								},
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											_, pct, _ := a.activeDownloadSummary()
											return pct
										},
										Indeterminate: func() bool {
											_, _, ind := a.activeDownloadSummary()
											return ind
										},
										Size:      17,
										LineWidth: 2.2,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Icon{
										SVG: lucide.Download(),
										StyleFunc: func() core.Style {
											p := a.palette()
											c := p.Subtext1
											if a.downloadsOpen.Get() {
												c = p.Text
											}
											return core.Style{FontSize: 16, Color: c}
										},
									}
								},
							},
						},
					},
					a.adwIconButtonFunc(cx, lucide.Settings, func() string { return locales.SidebarAccountSettings(cx) }, a.settingsOpen.Get, func() {
						a.openSettingsTab("general")
					}),
				},
			},
		},
	}
}
