// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func (a *App) roomSidebar(cx *core.Scope) core.Node {
	spaceName := func() string {
		_ = a.rev.Get()
		sid := a.selectedSpace.Get()
		name := "Outer Space"
		a.store.WithRLock(func(st *state.Store) {
			for _, sp := range st.Spaces {
				if sp.ID == sid {
					name = sp.Name
					break
				}
			}
		})
		return name
	}

	sortRoomList := func(out []state.Room) []state.Room {
		if a.sortAlpha.Get() {
			slices.SortFunc(out, func(x, y state.Room) int {
				return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			})
		}
		return out
	}

	favsFn := func() []state.Room {
		_ = a.rev.Get()
		_ = a.selectedSpace.Get()
		favs, _ := a.store.RoomsForSelectedSpace(a.onlyUnread.Get())
		out := make([]state.Room, len(favs))
		for i, r := range favs {
			out[i] = *r
		}
		return sortRoomList(out)
	}

	roomsFn := func() []state.Room {
		_ = a.rev.Get()
		_ = a.selectedSpace.Get()
		_, rooms := a.store.RoomsForSelectedSpace(a.onlyUnread.Get())
		out := make([]state.Room, 0, len(rooms))
		for _, r := range rooms {
			if !r.IsLowPriority {
				out = append(out, *r)
			}
		}
		return sortRoomList(out)
	}

	lowPrioFn := func() []state.Room {
		_ = a.rev.Get()
		_ = a.selectedSpace.Get()
		_, rooms := a.store.RoomsForSelectedSpace(a.onlyUnread.Get())
		out := make([]state.Room, 0)
		for _, r := range rooms {
			if r.IsLowPriority {
				out = append(out, *r)
			}
		}
		return sortRoomList(out)
	}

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
							a.adwIconButton(cx, lucide.ArrowUpDown, "Sort rooms (Activity / A-Z)", a.sortAlpha.Get, func() {
								next := !a.sortAlpha.Get()
								a.sortAlpha.Set(next)
								if next {
									a.showToast("Sorted alphabetically")
								} else {
									a.showToast("Sorted by recent activity")
								}
							}),
							core.Show{
								When: func() bool {
									sid := a.selectedSpace.Get()
									return sid != "" && sid != state.SpaceIDHome && sid != state.SpaceIDDMs
								},
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButton(cx, lucide.EllipsisVertical, "Space details", nil, func() {
										a.openDetails(cx, a.selectedSpace.Get())
									})
								},
							},
						},
					},
				},
			},

			// Scrollable quick actions + room sections
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Edges{Left: 10, Top: 6, Right: 10, Bottom: 12}, Gap: 2},
						Children: []core.Node{
							a.quickNavRow(cx, lucide.Plus, "Join room", func() { a.joinOpen.Set(true) }),
							a.quickNavRow(cx, lucide.Search, "Search messages", func() { a.openRightPane("search") }),

							a.inviteSidebarSection(cx),

							// Favourites section
							core.Show{
								When: func() bool { return len(favsFn()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											a.sectionHeader(cx, "Favourites", a.favCollapsed),
											core.Show{
												When: func() bool { return !a.favCollapsed.Get() },
												Then: func(cx *core.Scope) core.Node {
													return core.Each(favsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
														return a.roomRow(cx, item)
													})
												},
											},
										},
									}
								},
							},

							// Rooms section
							a.sectionHeader(cx, "Rooms", a.roomCollapsed),
							core.Show{
								When: func() bool { return !a.roomCollapsed.Get() },
								Then: func(cx *core.Scope) core.Node {
									return core.Each(roomsFn, func(r state.Room) id.RoomID { return r.ID }, func(cx *core.Scope, item func() state.Room, _ func() int) core.Node {
										return a.roomRow(cx, item)
									})
								},
							},

							// Low Priority section
							core.Show{
								When: func() bool { return len(lowPrioFn()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											a.sectionHeader(cx, "Low Priority", a.lowPrioCollapsed),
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
	}
}

func (a *App) quickNavRow(cx *core.Scope, svg func() *core.SVG, label string, onPress func()) core.Node {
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
				Content: label,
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

func (a *App) sectionHeader(cx *core.Scope, title string, collapsed *core.Signal[bool]) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) {
			collapsed.Set(!collapsed.Get())
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Left: 10, Top: 12, Right: 8, Bottom: 5},
		},
		Children: []core.Node{
			core.Text{
				Content: title,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   12,
						FontWeight: core.FontWeightBold,
						Color:      a.palette().Overlay1,
					}
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				ic := lucide.ChevronDown()
				if collapsed.Get() {
					ic = lucide.ChevronRight()
				}
				return core.Icon{
					SVG: ic,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, Color: a.palette().Overlay1}
					},
				}
			}),
		},
	}
}

func formatSidebarTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	now := time.Now()
	y1, m1, d1 := local.Date()
	y2, m2, d2 := now.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return local.Format("3:04 PM")
	}
	yesterday := now.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if y1 == yy && m1 == ym && d1 == yd {
		return "Yesterday"
	}
	if now.Sub(local) > 0 && now.Sub(local) < 6*24*time.Hour {
		return local.Format("Mon")
	}
	if y1 == y2 {
		return local.Format("Jan 2")
	}
	return local.Format("Jan 2, 2006")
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
									if isSelected() || r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.MarkedUnread {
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
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string { return formatSidebarTimestamp(item().SortingTimestamp) },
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
									hasUnread := r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.MarkedUnread
									bodyColor := p.Subtext0
									if hasUnread {
										bodyColor = p.Subtext1
									}
									if r.PreviewText == "" {
										return []core.Span{{
											Content: "No messages yet",
											Style: core.Style{
												FontSize: 12.5,
												Color:    p.Overlay1,
											},
										}}
									}
									if r.PreviewSender != "" {
										return []core.Span{
											{
												Content: r.PreviewSender + ": ",
												Style: core.Style{
													FontSize:   12.5,
													FontWeight: core.FontWeightMedium,
													Color:      p.Subtext1,
												},
											},
											{
												Content: r.PreviewText,
												Style: core.Style{
													FontSize: 12.5,
													Color:    bodyColor,
												},
											},
										}
									}
									return []core.Span{{
										Content: r.PreviewText,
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
											bg := p.Blue
											level := a.displayNotifyLevel(r.ID, r.NotifyLevel)
											if r.UnreadHighlights > 0 && level != state.RoomNotifyMute {
												bg = p.Red
											} else if level.Quiet() {
												bg = p.Surface1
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
													r := item()
													fg := p.AccentFG
													level := a.displayNotifyLevel(r.ID, r.NotifyLevel)
													if level.Quiet() && (r.UnreadHighlights == 0 || level == state.RoomNotifyMute) {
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
													p := a.palette()
													bg := p.Blue
													if it := item(); a.displayNotifyLevel(it.ID, it.NotifyLevel).Quiet() {
														bg = p.Overlay1
													}
													return core.Style{
														Width:        core.Pt(8),
														Height:       core.Pt(8),
														CornerRadius: 999,
														Background:   bg,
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
		a.adwRoomUnreadMenuItem(cx, roomIDFn),
		a.adwRoomFavoriteMenuItem(cx, roomIDFn),
		a.adwRoomLowPriorityMenuItem(cx, roomIDFn),
		a.adwContextMenuSeparator(),
		a.adwRoomNotifyMenuItems(cx, roomIDFn),
		a.adwContextMenuSeparator(),
		a.adwContextMenuItem(lucide.Info, "Room Details", func() {
			if rid := item().ID; rid != "" {
				a.openDetails(cx, rid)
			}
		}),
		core.Show{
			When: func() bool { return item().DMUserID != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwContextMenuItem(lucide.User, "User Details", func() {
					it := item()
					if it.DMUserID != "" {
						a.openUserDetails(cx, it.DMUserID, it.ID)
					}
				})
			},
		},
		a.adwContextMenuItem(lucide.Copy, "Copy Room ID", func() {
			if rid := item().ID; rid != "" {
				cx.SetClipboard(string(rid))
				a.showToast("Copied room ID")
			}
		}),
		a.adwContextMenuSeparator(),
		a.adwContextMenuDestructiveItem(lucide.LogOut, "Leave Room", func() {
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
			return "User"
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
		Tooltip: a.tooltip("Edit profile & account"),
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
				a.adwContextMenuItem(lucide.User, "Edit Profile", func() {
					a.openSettingsTab("profile")
				}),
				a.adwContextMenuItem(lucide.Shield, "Devices & Security", func() {
					a.openSettingsTab("devices")
				}),
				a.adwContextMenuItem(lucide.Settings, "Preferences", func() {
					a.openSettingsTab("general")
				}),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItem(lucide.SunMoon, "Switch Color Scheme", func() {
					a.toggleTheme(cx)
				}),
				a.adwContextMenuItem(lucide.Copy, "Copy Matrix ID", func() {
					if uid := userID(); uid != "" {
						cx.SetClipboard(uid)
						a.showToast("Copied Matrix ID")
					}
				}),
				a.adwContextMenuSeparator(),
				a.adwContextMenuDestructiveItem(lucide.LogOut, "Log Out", func() {
					if a.matrix != nil {
						go func() {
							_ = a.matrix.Logout(context.Background())
							a.showToast("Logged out")
						}()
					}
				}),
			),
			// Action buttons: Unread filter, Downloads manager, Settings
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwIconButton(cx, lucide.ListFilter, "Unread rooms only", a.onlyUnread.Get, func() {
						next := !a.onlyUnread.Get()
						a.onlyUnread.Set(next)
						if next {
							a.showToast("Showing unread rooms")
						} else {
							a.showToast("Showing all rooms")
						}
					}),
					// Downloads manager button (shows live ProgressRing while downloading)
					core.View{
						Label:   "Downloads",
						Tooltip: a.tooltip("Downloads"),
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
					a.adwIconButton(cx, lucide.Settings, "Account & Settings", a.settingsOpen.Get, func() {
						a.openSettingsTab("general")
					}),
				},
			},
		},
	}
}

func (a *App) adwIconButton(cx *core.Scope, svg func() *core.SVG, tip string, active func() bool, onPress func()) core.Node {
	return core.View{
		Label:   tip,
		Tooltip: a.tooltip(tip),
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if active != nil && active() {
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
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					p := a.palette()
					c := p.Subtext1
					if active != nil && active() {
						c = p.Text
					}
					return core.Style{FontSize: 16, Color: c}
				},
			},
		},
	}
}
