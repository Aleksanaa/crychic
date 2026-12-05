// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type memberListItem struct {
	isHeader bool
	accent   bool
	label    string
	member   state.Member
}

func (a *App) memberSidebar(cx *core.Scope) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:       core.Pt(254),
				Direction:   core.Column,
				Background:  p.SidebarBG,
				Borders:     core.Edges{Left: 1},
				BorderColor: p.Hairline,
			}
		},
		Children: a.memberListChildren(cx, false),
	}
}

// membersDialog presents the room member list in a popup dialog when the
// window is too narrow to show the member sidebar inline.
func (a *App) membersDialog(cx *core.Scope) core.Node {
	return nsui.Dialog{
		Open: func() bool { return a.membersPopupOpen.Get() && !a.isWide() },
		OnOpenChange: func(open bool, _ base.Reason) {
			a.membersPopupOpen.Set(open)
		},
		Label: "Members",
		Bare:  true,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:       core.Pt(340),
				Height:      core.Pt(520),
				Direction:   core.Column,
				Background:  p.SidebarBG,
				BorderColor: p.CardBorder,
			}
		},
		Children: a.memberListChildren(cx, true),
	}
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

		lastRole := ""
		for _, m := range raw {
			if q != "" && !strings.Contains(strings.ToLower(m.DisplayName), q) && !strings.Contains(strings.ToLower(string(m.UserID)), q) {
				continue
			}
			if m.RoleLabel != lastRole {
				lastRole = m.RoleLabel
				snap.items = append(snap.items, memberListItem{
					isHeader: true,
					accent:   m.PowerLevel >= 50,
					label:    m.RoleLabel,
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
		return fmt.Sprintf("%d members", count)
	}

	searchBox := core.View{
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
	}

	var topNodes []core.Node
	if inPopup {
		topNodes = append(topNodes,
			// Popup header bar with title + close button
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(46),
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 8},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						Content: "Members",
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					a.adwIconButton(cx, lucide.X, "Close", nil, func() {
						a.membersPopupOpen.Set(false)
					}),
				},
			},
			// Search strip inside popup
			core.View{
				Style: core.Style{
					Direction: core.Row,
					Padding:   core.Edges{Left: 12, Top: 10, Right: 12, Bottom: 4},
				},
				Children: []core.Node{searchBox},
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
				Children: []core.Node{searchBox},
			},
		)
	}

	listNode := core.List{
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
			itemAt := func() (memberListItem, bool) {
				list := itemsFn()
				idx := row.Index()
				if idx < 0 || idx >= len(list) {
					return memberListItem{}, false
				}
				return list[idx], true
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
									return it.label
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
					return core.View{
						OnPress: func(core.PressEvent) {
							if it, ok := itemAt(); ok && !it.isHeader {
								a.showToast(fmt.Sprintf("%s (%s)", it.member.DisplayName, it.member.UserID))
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
							a.adwAvatar(
								cx,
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
								30, 999, 12,
							),
							core.Text{
								ContentFunc: func() string {
									it, _ := itemAt()
									return it.member.DisplayName
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									p := a.palette()
									c := p.Subtext1
									if it, ok := itemAt(); ok && it.member.PowerLevel >= 50 {
										c = p.UserColor(it.member.ColorIndex)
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
		},
	}

	return append(topNodes, listNode, footerNode)
}
