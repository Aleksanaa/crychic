// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

type memberListItem struct {
	isHeader bool
	accent   bool
	roleTier int
	member   state.Member
}

// membersDialog presents the room member list in a popup dialog when the
// window is too narrow to show the right sidebar inline.
func (a *App) membersDialog(cx *core.Scope) core.Node {
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.rightPopup.Get() == "members" && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open && a.rightPopup.Get() == "members" {
				a.rightPopup.Set("")
			}
		},
		TitleFunc: func() string { return locales.MembersTitle(cx) },
		Width:     340,
		Height:    520,
		Body:      a.memberListChildren(cx, true),
	})
}

func (a *App) memberListChildren(cx *core.Scope, inPopup bool) []core.Node {
	type memberSnapshot struct {
		roomID id.RoomID
		rev    uint64
		query  string
		items  []memberListItem
	}

	itemsMemo := core.NewMemoFunc(cx, func() memberSnapshot {
		_ = a.rev.Get()
		rid := a.selectedRoom.Get()
		q := strings.ToLower(strings.TrimSpace(a.memberQuery.Get()))

		snap := memberSnapshot{roomID: rid, query: q}
		var raw []state.Member
		a.store.WithRLock(func(st *state.Store) {
			snap.rev = st.MembersRev[rid]
			raw = append(raw, st.Members[rid]...)
		})

		lastTier := -1
		for _, m := range raw {
			if q != "" && !strings.Contains(strings.ToLower(m.DisplayName), q) && !strings.Contains(strings.ToLower(string(m.UserID)), q) {
				continue
			}
			tier := memberRoleTier(m.PowerLevel)
			if tier != lastTier {
				lastTier = tier
				snap.items = append(snap.items, memberListItem{
					isHeader: true,
					accent:   m.PowerLevel >= 50,
					roleTier: tier,
				})
			}
			snap.items = append(snap.items, memberListItem{member: m})
		}
		return snap
	}, func(x, y memberSnapshot) bool {
		return x.roomID == y.roomID && x.rev == y.rev && x.query == y.query
	})

	itemsFn := func() []memberListItem {
		return itemsMemo.Get().items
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
		return locales.MembersCount(cx, count)
	}

	memberSearchRef := new(core.Ref)
	searchBox := core.View{
		NoFocus: true,
		OnPress: func(core.PressEvent) { memberSearchRef.Focus() },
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
				Ref:             memberSearchRef,
				Value:           a.memberQuery.Get,
				PlaceholderFunc: func() string { return locales.MembersSearchPlaceholder(cx) },
				OnChange:        func(s string) { a.memberQuery.Set(s) },
				StyleFunc: func() core.Style {
					return core.Style{
						FlexGrow: 1,
						FontSize: 13,
						Color:    a.palette().Text,
					}
				},
			},
		},
	}

	inviteBtn := core.Show{
		When: func() bool {
			rid := a.selectedRoom.Get()
			return rid != "" && a.roomModerationCaps(rid).CanInvite
		},
		Then: func(cx *core.Scope) core.Node {
			return a.adwIconButtonFunc(cx, lucide.UserPlus, func() string { return locales.MembersInviteUser(cx) }, nil, func() {
				a.openInviteDialog(a.selectedRoom.Get())
			})
		},
	}

	var topNodes []core.Node
	if inPopup {
		topNodes = append(topNodes,
			// Search strip inside popup
			core.View{
				Style: core.Style{
					FlexShrink: core.NoShrink,
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        6,
					Padding:    core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 4},
				},
				Children: []core.Node{searchBox, inviteBtn},
			},
		)
	} else {
		topNodes = append(topNodes,
			// Top search bar (AdwSearchEntry) aligned with header bar height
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
				Children: []core.Node{searchBox, inviteBtn},
			},
		)
	}

	listNode := core.List{
		TestID:        "member-list",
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
				return memberRoleKey(it.roleTier)
			}
			return string(it.member.UserID)
		},
		RowType: func(i int) any {
			list := itemsFn()
			return i >= 0 && i < len(list) && list[i].isHeader
		},
		Row: func(cx *core.Scope, row core.ListRow) core.Node {
			itemAt := func() (memberListItem, bool) {
				list := itemsFn()
				idx := row.Index()
				if idx < 0 || idx >= len(list) {
					return memberListItem{}, false
				}
				return list[idx], true
			}
			memberStatus := func() string {
				it, ok := itemAt()
				if !ok || it.isHeader {
					return ""
				}
				return a.userStatusMessage(it.member.UserID)
			}
			return core.Show{
				When: func() bool {
					it, ok := itemAt()
					return ok && it.isHeader
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Edges{Left: 8, Top: 10, Right: 8, Bottom: 4}},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									it, _ := itemAt()
									return formatMemberRoleHeader(locales.For(cx), it.roleTier)
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Overlay1
									if it, ok := itemAt(); ok && it.accent {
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
				},
				Else: func(cx *core.Scope) core.Node {
					return a.adwUserContextMenu(
						cx,
						core.Style{},
						func() id.UserID {
							if it, ok := itemAt(); ok && !it.isHeader {
								return it.member.UserID
							}
							return ""
						},
						a.selectedRoom.Get,
						core.View{
							OnPress: func(core.PressEvent) {
								if it, ok := itemAt(); ok && !it.isHeader {
									a.openUserDetails(cx, it.member.UserID, a.selectedRoom.Get())
								}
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
								a.adwAvatarWithPresence(
									cx,
									func() id.UserID {
										it, _ := itemAt()
										return it.member.UserID
									},
									func() id.ContentURIString {
										it, _ := itemAt()
										return it.member.AvatarMXC
									},
									func() string {
										it, _ := itemAt()
										return it.member.Abbr
									},
									func() int {
										it, _ := itemAt()
										return it.member.ColorIndex
									},
									30, 12,
									func() core.Color { return a.palette().SidebarBG },
								),
								core.View{
									Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
									Children: []core.Node{
										core.View{
											Style: core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Gap:        5,
												MinWidth:   core.Pt(0),
											},
											Children: []core.Node{
												core.Text{
													ContentFunc: func() string {
														it, _ := itemAt()
														return it.member.DisplayName
													},
													MaxLines:      1,
													EllipsizeMode: core.EllipsizeTail,
													StyleFunc: func() core.Style {
														p := a.palette()
														c := p.Subtext1
														if it, ok := itemAt(); ok && it.member.PowerLevel >= 50 {
															c = p.UserColor(it.member.ColorIndex)
														}
														return core.Style{
															FlexShrink: core.Shrink(1),
															MinWidth:   core.Pt(0),
															FontSize:   13.5,
															LineHeight: 17,
															FontWeight: core.FontWeightMedium,
															Color:      c,
														}
													},
												},
												a.adwRoleShieldBadge(cx, func() int {
													it, ok := itemAt()
													if !ok || it.isHeader || it.member.PowerLevel < 50 {
														return 0
													}
													rid := a.selectedRoom.Get()
													var isDM bool
													a.store.WithRLock(func(st *state.Store) {
														if r := st.Rooms[rid]; r != nil {
															isDM = r.DMUserID != ""
														}
													})
													if isDM {
														return 0
													}
													return it.member.PowerLevel
												}),
											},
										},
										core.Show{
											When: func() bool { return memberStatus() != "" },
											Then: func(cx *core.Scope) core.Node {
												return core.Text{
													ContentFunc:   memberStatus,
													MaxLines:      1,
													EllipsizeMode: core.EllipsizeTail,
													StyleFunc: func() core.Style {
														return core.Style{FontSize: 11.5, LineHeight: 13, Color: a.palette().Overlay1}
													},
												}
											},
										},
									},
								},
							},
						},
					)
				},
			}
		},
	}

	footerNode := core.View{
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
			core.Show{
				When: func() bool {
					rid := a.selectedRoom.Get()
					if rid == "" || a.matrix == nil || !a.roomModerationCaps(rid).CanBan {
						return false
					}
					return len(a.matrix.GetBannedMembers(context.Background(), rid)) > 0
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						OnPress: func(core.PressEvent) {
							a.openBannedMembersDialog(a.selectedRoom.Get())
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Padding:      edgesXY(8, 3),
								CornerRadius: 6,
								Hover:        &core.Style{Background: a.palette().HoverBG},
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									_ = a.rev.Get()
									rid := a.selectedRoom.Get()
									if rid == "" || a.matrix == nil {
										return ""
									}
									return locales.MembersBannedCount(cx, strconv.Itoa(len(a.matrix.GetBannedMembers(context.Background(), rid))))
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext0}
								},
							},
						},
					}
				},
			},
		},
	}

	return append(topNodes, listNode, footerNode)
}
