// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// inviteAction names the invite request in flight on the invite page.
type inviteAction uint8

const (
	inviteIdle inviteAction = iota
	inviteAccepting
	inviteDeclining
)

func (a *App) inviteAvatarMXC(inv state.Invite) id.ContentURIString {
	if !a.inviteAvatarsShown() {
		return ""
	}
	if inv.AvatarMXC != "" {
		return inv.AvatarMXC
	}
	if inv.IsDirect {
		return inv.InviterAvatarMXC
	}
	return ""
}

func (a *App) acceptInviteFunc() func(context.Context, id.RoomID) error {
	if a.acceptInviteFn != nil {
		return a.acceptInviteFn
	}
	if a.matrix != nil {
		return a.matrix.AcceptInvite
	}
	return nil
}

func (a *App) rejectInviteFunc() func(context.Context, id.RoomID) error {
	if a.rejectInviteFn != nil {
		return a.rejectInviteFn
	}
	if a.matrix != nil {
		return a.matrix.RejectInvite
	}
	return nil
}

func (a *App) rejectInviteAndBlockFunc() func(context.Context, id.RoomID) error {
	if a.rejectInviteAndBlockFn != nil {
		return a.rejectInviteAndBlockFn
	}
	if a.matrix != nil {
		return a.matrix.RejectInviteAndIgnoreInviter
	}
	return nil
}

func (a *App) selectInvite(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	a.closeRoomNotification(roomID)
	a.selectedInvite.Set(roomID)
	if a.isCompact() {
		a.mobilePane.Set("chat")
	}
}

// inviteByID returns the pending invite for roomID, re-read on every store change.
func (a *App) inviteByID(roomID id.RoomID) (state.Invite, bool) {
	_ = a.rev.Get()
	var inv state.Invite
	var ok bool
	a.store.WithRLock(func(st *state.Store) {
		inv, ok = st.Invites[roomID]
	})
	return inv, ok
}

// mainPane shows the selected invite in place of the selected room.
func (a *App) mainPane(cx *core.Scope) core.Node {
	// Leave the invite page once the invite is resolved: an accepted invite
	// opens its room (or space) as soon as it arrives from sync, and a
	// declined or revoked one returns to the room shown before.
	cx.Effect(func() {
		rid := a.selectedInvite.Get()
		if rid == "" {
			return
		}
		if _, pending := a.inviteByID(rid); pending {
			return
		}
		cx.Untrack(func() {
			if a.blockInviteRoom.Get() == rid {
				a.blockInviteRoom.Set("")
			}
			var joined bool
			var isSpace bool
			a.store.WithRLock(func(st *state.Store) {
				if r, ok := st.Rooms[rid]; ok && r != nil {
					joined = true
					isSpace = r.IsSpace
				}
			})
			if joined {
				if isSpace {
					a.navigateSpace(rid)
					return
				}
				a.navigateRoom(rid)
				return
			}
			a.selectedInvite.Set("")
			if a.isCompact() {
				a.mobilePane.Set("rooms")
			}
		})
	})

	return core.Show{
		When: func() bool { return a.selectedInvite.Get() != "" },
		Then: a.invitePane,
		// The thread page covers the chat rather than replacing it, so the
		// chat keeps its scroll position and layout underneath.
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Direction: core.Column, Position: core.Relative},
				Children: []core.Node{
					a.chatPane(cx),
					// The chat stays mounted under the blank pane so opening a
					// room does not rebuild it.
					core.Show{
						When: func() bool { return a.selectedRoom.Get() == "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Position:   core.Absolute,
										Left:       core.Pt(0),
										Top:        core.Pt(0),
										Right:      core.Pt(0),
										Bottom:     core.Pt(0),
										Background: a.palette().ViewBG,
									}
								},
							}
						},
					},
					core.Show{
						When: a.threadPageOpen,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Position:  core.Absolute,
									Left:      core.Pt(0),
									Top:       core.Pt(0),
									Right:     core.Pt(0),
									Bottom:    core.Pt(0),
									Direction: core.Column,
								},
								Children: []core.Node{a.threadPage(cx)},
							}
						},
					},
				},
			}
		},
	}
}

func (a *App) inviteSidebarSection(cx *core.Scope) core.Node {
	invitesFn := func() []state.Invite {
		_ = a.rev.Get()
		_ = a.selectedSpace.Get()
		return a.store.InvitesForSpace(a.selectedSpace.Get(), stateRoomFilter(a.roomFilter.Get()).Kind)
	}
	return core.Show{
		When: func() bool { return len(invitesFn()) > 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Gap: 2},
				Children: []core.Node{
					a.sectionHeader(cx, func() string { return locales.SidebarInvites(cx) }, a.inviteCollapsed.Get, a.inviteCollapsed.Set),
					core.Show{
						When: func() bool { return !a.inviteCollapsed.Get() },
						Then: func(cx *core.Scope) core.Node {
							return core.Each(invitesFn, func(inv state.Invite) id.RoomID { return inv.RoomID }, func(cx *core.Scope, item func() state.Invite, _ func() int) core.Node {
								return a.inviteRow(cx, item)
							})
						},
					},
				},
			}
		},
	}
}

func (a *App) inviteRow(cx *core.Scope, item func() state.Invite) core.Node {
	isSelected := func() bool { return a.selectedInvite.Get() == item().RoomID }
	return core.View{
		LabelFunc: func() string { return locales.InviteRowLabel(cx, item().Name) },
		OnPress:   func(core.PressEvent) { a.selectInvite(item().RoomID) },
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
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				Children: []core.Node{
					a.adwAvatar(
						cx,
						func() id.ContentURIString { return a.inviteAvatarMXC(item()) },
						func() string { return item().Abbr },
						func() int { return item().ColorIndex },
						40, 999, 15,
					),
				},
			},
			core.View{
				Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return item().Name },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   14.5,
										FontWeight: core.FontWeightBold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return formatSidebarTimestamp(locales.For(cx), item().ReceivedAt) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{FlexShrink: core.NoShrink, FontSize: 11, Color: a.palette().Overlay1}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									inv := item()
									if inv.IsDirect {
										return locales.InviteDirectSubtitle(cx)
									}
									if inv.InviterName != "" {
										return locales.InviteInvitedBy(cx, inv.InviterName)
									}
									return locales.InviteRoomSubtitle(cx)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   12.5,
										Color:      a.palette().Subtext1,
									}
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:        core.Pt(8),
										Height:       core.Pt(8),
										CornerRadius: 999,
										Background:   a.palette().Blue,
										FlexShrink:   core.NoShrink,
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

func (a *App) invitePane(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, inviteIdle)
	errText := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = a.selectedInvite.Get()
		cx.Untrack(func() {
			busy.Set(inviteIdle)
			errText.Set("")
		})
	})

	invite := func() state.Invite {
		inv, _ := a.inviteByID(a.selectedInvite.Get())
		return inv
	}

	run := func(action inviteAction, do func(context.Context, id.RoomID) error) {
		rid := a.selectedInvite.Get()
		if busy.Get() != inviteIdle || rid == "" || do == nil {
			return
		}
		busy.Set(action)
		errText.Set("")
		go func() {
			err := do(context.Background(), rid)
			cx.Post(func() {
				if a.selectedInvite.Get() != rid {
					return
				}
				// A resolved invite leaves this page through mainPane. Joining
				// stays busy until the joined room arrives from sync.
				if err != nil || action != inviteAccepting {
					busy.Set(inviteIdle)
				}
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
				}
			})
		}()
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				MinWidth:   core.Pt(0),
				Direction:  core.Column,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Height:      core.Pt(48),
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						AlignItems:  core.AlignCenter,
						Padding:     core.Edges{Left: 16, Right: 12},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: a.palette().Hairline,
					}
				},
				Children: []core.Node{
					core.Show{
						When: a.isCompact,
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.InviteBackToRooms(cx) }, nil, func() {
								a.mobilePane.Set("rooms")
							})
						},
					},
				},
			},
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{AlignItems: core.AlignCenter, Padding: core.All(36)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(420), AlignItems: core.AlignCenter, Gap: 10},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return a.inviteAvatarMXC(invite()) },
										func() string { return invite().Abbr },
										func() int { return invite().ColorIndex },
										96, 999, 36,
									),
									core.View{
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											Gap:            6,
											Margin:         core.Edges{Top: 6},
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return invite().Name },
												MaxLines:    2,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.Shrink(1),
														FontSize:   20,
														FontWeight: core.FontWeightBold,
														Color:      a.palette().Text,
														TextAlign:  core.TextAlignCenter,
													}
												},
											},
											core.Show{
												When: func() bool { return invite().IsEncrypted },
												Then: func(*core.Scope) core.Node {
													return core.Icon{
														SVG: lucide.Lock(),
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 14, Color: a.palette().Green, FlexShrink: core.NoShrink}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool {
											inv := invite()
											return inv.CanonicalAlias != "" && string(inv.CanonicalAlias) != inv.Name
										},
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return string(invite().CanonicalAlias) },
												MaxLines:    1,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontFamily: core.FontMonospace, FontSize: 12.5, Color: a.palette().Subtext0}
												},
											}
										},
									},
									core.Show{
										When: func() bool { return invite().Topic != "" },
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return invite().Topic },
												MaxLines:    4,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13.5, Color: a.palette().Subtext1, TextAlign: core.TextAlignCenter}
												},
											}
										},
									},
									core.Show{
										When: func() bool { return invite().Inviter != "" },
										Then: func(cx *core.Scope) core.Node {
											return a.inviterLine(cx, invite)
										},
									},
									core.Show{
										When: func() bool { return invite().Reason != "" },
										Then: func(*core.Scope) core.Node {
											return core.Text{
												ContentFunc: func() string { return "“" + invite().Reason + "”" },
												MaxLines:    4,
												Selectable:  core.SelectableOn,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13.5, FontStyle: core.FontStyleItalic, Color: a.palette().Subtext0, TextAlign: core.TextAlignCenter}
												},
											}
										},
									},
									core.View{
										Style: core.Style{MinHeight: core.Pt(18), Margin: core.Edges{Top: 4}},
										Children: []core.Node{
											core.Text{
												ContentFunc: errText.Get,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 12.5, Color: a.palette().Red, TextAlign: core.TextAlignCenter}
												},
											},
										},
									},
									core.View{
										Style: core.Style{AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											a.adwPillButton(cx, func() string {
												if busy.Get() == inviteAccepting {
													return locales.InviteJoining(cx)
												}
												return locales.InviteAccept(cx)
											}, adwButtonSuggested, func() {
												run(inviteAccepting, a.acceptInviteFunc())
											}),
											a.adwPillButton(cx, func() string {
												if busy.Get() == inviteDeclining {
													return locales.InviteDeclining(cx)
												}
												return locales.InviteDecline(cx)
											}, adwButtonFlat, func() {
												run(inviteDeclining, a.rejectInviteFunc())
											}),
											core.Show{
												When: func() bool { return invite().Inviter != "" },
												Then: func(cx *core.Scope) core.Node {
													return a.adwPillButton(cx, func() string { return locales.InviteDeclineAndIgnore(cx) }, adwButtonDestructive, func() {
														if busy.Get() == inviteIdle {
															a.blockInviteRoom.Set(a.selectedInvite.Get())
														}
													})
												},
											},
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

// inviterLine names who sent the invite. The Matrix ID sits beside the
// display name because the name comes from the inviter and can impersonate.
func (a *App) inviterLine(cx *core.Scope, invite func() state.Invite) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Margin: core.Edges{Top: 8}},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.InviteInvitedByLabel(cx) },
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13, Color: a.palette().Subtext0}
				},
			},
			a.adwUserPill(cx, adwUserPillOptions{
				UserID:       func() id.UserID { return invite().Inviter },
				RoomID:       func() id.RoomID { return invite().RoomID },
				FallbackName: func() string { return invite().InviterName },
				FallbackMXC: func() id.ContentURIString {
					if !a.inviteAvatarsShown() {
						return ""
					}
					return invite().InviterAvatarMXC
				},
				LabelFormat: func(name string) string { return locales.InviteInviterLabel(cx, name) },
			}),
			core.Show{
				When: func() bool {
					inv := invite()
					return inv.InviterName != string(inv.Inviter)
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return string(invite().Inviter) },
						MaxLines:    1,
						Selectable:  core.SelectableOn,
						StyleFunc: func() core.Style {
							return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Overlay1}
						},
					}
				},
			},
		},
	}
}

func (a *App) blockInviterDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = a.blockInviteRoom.Get()
		cx.Untrack(func() {
			errText.Set("")
		})
	})

	inviter := func() (name string, uid id.UserID) {
		inv, _ := a.inviteByID(a.blockInviteRoom.Get())
		return inv.InviterName, inv.Inviter
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.blockInviteRoom.Set("")
		errText.Set("")
	}

	confirm := func() {
		rid := a.blockInviteRoom.Get()
		do := a.rejectInviteAndBlockFunc()
		if busy.Get() || rid == "" || do == nil {
			return
		}
		name, _ := inviter()
		busy.Set(true)
		errText.Set("")
		go func() {
			err := do(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.blockInviteRoom.Set("")
				a.showToast(locales.InviteIgnoredToast(cx, name))
			})
		}()
	}

	inviterPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID:       func() id.UserID { _, uid := inviter(); return uid },
		RoomID:       a.blockInviteRoom.Get,
		FallbackName: func() string { name, _ := inviter(); return name },
		FallbackMXC: func() id.ContentURIString {
			if !a.inviteAvatarsShown() {
				return ""
			}
			inv, _ := a.inviteByID(a.blockInviteRoom.Get())
			return inv.InviterAvatarMXC
		},
		TestID: "block-inviter-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.blockInviteRoom.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.InviteIgnoreTitle(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							name, uid := inviter()
							if uid == "" {
								return nil
							}
							msgs := locales.For(cx)
							return userWithIDSpans(msgs, msgs.InviteIgnoreBody, uid, name, inviterPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.palette().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Text{
								ContentFunc: errText.Get,
								StyleFunc: func() core.Style {
									return core.Style{Color: a.palette().Red, FontSize: 12.5}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.InviteIgnoring(cx)
				}
				return locales.InviteDeclineAndIgnore(cx)
			}, adwButtonDestructive, confirm),
		},
	})
}
