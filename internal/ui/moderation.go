// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

type moderationTarget struct {
	RoomID      id.RoomID
	UserID      id.UserID
	DisplayName string
	Action      string // "kick" or "ban"
}

func (a *App) roomModerationCaps(roomID id.RoomID) matrix.RoomModerationCaps {
	if a.matrix == nil || roomID == "" {
		return matrix.RoomModerationCaps{}
	}
	_ = a.rev.Get()
	return a.matrix.GetRoomModerationCaps(context.Background(), roomID)
}

func (a *App) memberPowerLevel(roomID id.RoomID, userID id.UserID) int {
	if a.matrix == nil || roomID == "" || userID == "" {
		return 0
	}
	_ = a.rev.Get()
	return a.matrix.GetMemberPowerLevel(context.Background(), roomID, userID)
}

func (a *App) openInviteDialog(roomID id.RoomID) {
	if roomID == "" || a.inviteRoomTarget == nil {
		return
	}
	a.inviteRoomTarget.Set(roomID)
}

func (a *App) openModerationConfirm(roomID id.RoomID, userID id.UserID, displayName, action string) {
	if roomID == "" || userID == "" || a.modActionTarget == nil {
		return
	}
	if displayName == "" {
		displayName = string(userID)
	}
	a.modActionTarget.Set(&moderationTarget{
		RoomID:      roomID,
		UserID:      userID,
		DisplayName: displayName,
		Action:      action,
	})
}

func (a *App) openBannedMembersDialog(roomID id.RoomID) {
	if roomID == "" || a.bannedRoomTarget == nil {
		return
	}
	a.bannedRoomTarget.Set(roomID)
}

func (a *App) inviteUserDialog(cx *core.Scope) core.Node {
	userInput := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	closePopup := func() {
		userInput.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.inviteRoomTarget.Set("")
	}

	submit := func() {
		rid := a.inviteRoomTarget.Get()
		uid := strings.TrimSpace(userInput.Get())
		if rid == "" || busy.Get() || a.matrix == nil {
			return
		}
		if uid == "" {
			errMsg.Set(locales.ModInviteEmptyErr(cx))
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.InviteUser(context.Background(), rid, id.UserID(uid))
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				a.showToast(locales.CmdFeedbackInvited(cx, uid))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.inviteRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.ModInviteTitle(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 16, Bottom: 8}, Gap: 12},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModInviteDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.SettingsMatrixID(cx) }, func() string { return "@alice:example.org" }, userInput, false, submit),
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			core.View{
				OnPress: func(core.PressEvent) { submit() },
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(34),
						MinWidth:       core.Pt(88),
						Padding:        edgesXY(18, 0),
						CornerRadius:   999,
						Background:     p.Blue,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						Gap:            8,
						Hover:          &core.Style{Opacity: core.Alpha(0.9)},
					}
				},
				Children: []core.Node{
					core.Show{
						When: busy.Get,
						Then: func(cx *core.Scope) core.Node {
							return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().AccentFG }}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if busy.Get() {
								return locales.ModInviting(cx)
							}
							return locales.ModInviteButton(cx)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, FontWeight: core.FontWeightBold, Color: a.palette().AccentFG}
						},
					},
				},
			},
		},
	})
}

func (a *App) moderationConfirmDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	closePopup := func() {
		reason.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.modActionTarget.Set(nil)
	}

	confirm := func() {
		target := a.modActionTarget.Get()
		if target == nil || busy.Get() || a.matrix == nil {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		r := reason.Get()
		go func() {
			var err error
			if target.Action == "ban" {
				err = a.matrix.BanUser(context.Background(), target.RoomID, target.UserID, r)
			} else {
				err = a.matrix.KickUser(context.Background(), target.RoomID, target.UserID, r)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				label := locales.CmdFeedbackKicked(cx, target.DisplayName)
				if target.Action == "ban" {
					label = locales.CmdFeedbackBanned(cx, target.DisplayName)
				}
				closePopup()
				if a.userDetailsID != nil && a.userDetailsID.Get() == target.UserID {
					a.userDetailsID.Set("")
				}
				a.showToast(label)
			})
		}()
	}

	targetPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID: func() id.UserID {
			if t := a.modActionTarget.Get(); t != nil {
				return t.UserID
			}
			return ""
		},
		RoomID: func() id.RoomID {
			if t := a.modActionTarget.Get(); t != nil {
				return t.RoomID
			}
			return ""
		},
		FallbackName: func() string {
			if t := a.modActionTarget.Get(); t != nil {
				return t.DisplayName
			}
			return ""
		},
		TestID: "moderation-user-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.modActionTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string {
			if t := a.modActionTarget.Get(); t != nil && t.Action == "ban" {
				return locales.ModBanMemberTitle(cx)
			}
			return locales.ModKickMemberTitle(cx)
		},
		Width: 400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 16, Bottom: 8}, Gap: 12},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							t := a.modActionTarget.Get()
							if t == nil {
								return nil
							}
							msgs := locales.For(cx)
							template := msgs.ModKickConfirmDesc
							if t.Action == "ban" {
								template = msgs.ModBanConfirmDesc
							}
							return userWithIDSpans(msgs, template, t.UserID, t.DisplayName, targetPill)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.palette().Subtext1}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModReasonPlaceholder(cx) }, reason, false, confirm),
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			a.adwCompactButton(cx, func() string {
				t := a.modActionTarget.Get()
				if t != nil && t.Action == "ban" {
					if busy.Get() {
						return locales.ModBanning(cx)
					}
					return locales.ModBan(cx)
				}
				if busy.Get() {
					return locales.ModKicking(cx)
				}
				return locales.ModKick(cx)
			}, adwButtonDestructive, confirm),
		},
	})
}

func (a *App) bannedMembersDialog(cx *core.Scope) core.Node {
	unbanning := core.NewSignal[id.UserID](cx, "")

	closePopup := func() {
		unbanning.Set("")
		a.bannedRoomTarget.Set("")
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.bannedRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string { return locales.ModBannedUsersTitle(cx) },
		Width:     420,
		Height:    460,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						_ = a.rev.Get()
						rid := a.bannedRoomTarget.Get()
						if rid == "" || a.matrix == nil {
							return core.View{}
						}
						banned := a.matrix.GetBannedMembers(context.Background(), rid)
						if len(banned) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.ShieldCheck(),
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 28, Color: a.palette().Overlay1}
										},
									},
									core.Text{
										ContentFunc: func() string { return locales.ModNoBannedUsers(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}

						rows := make([]core.Node, 0, len(banned))
						for _, b := range banned {
							member := b
							sub := string(member.UserID)
							if member.Reason != "" {
								sub = fmt.Sprintf("%s  |  %s", member.UserID, member.Reason)
							}
							rows = append(rows, core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        10,
									Padding:    edgesXY(14, 10),
								},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return member.AvatarMXC },
										func() string { return member.Abbr },
										func() int { return member.ColorIndex },
										34, 999, 13,
									),
									core.View{
										Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
										Children: []core.Node{
											core.Text{
												Content:  member.DisplayName,
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
												},
											},
											core.Text{
												Content:  sub,
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 12, Color: a.palette().Subtext0}
												},
											},
										},
									},
									a.adwCompactButton(cx, func() string {
										if unbanning.Get() == member.UserID {
											return locales.ModUnbanning(cx)
										}
										return locales.ModUnban(cx)
									}, adwButtonRegular, func() {
										if unbanning.Get() != "" || a.matrix == nil {
											return
										}
										unbanning.Set(member.UserID)
										go func() {
											err := a.matrix.UnbanUser(context.Background(), rid, member.UserID)
											cx.Post(func() {
												unbanning.Set("")
												if err != nil {
													a.showToast(locales.ModUnbanFailed(cx, formatMatrixError(locales.For(cx), err)))
													return
												}
												a.showToast(locales.CmdFeedbackUnbanned(cx, member.DisplayName))
												a.NotifyStateChanged()
											})
										}()
									}),
								},
							})
						}

						return core.View{
							Style:    core.Style{Padding: core.All(16)},
							Children: []core.Node{a.adwBoxedList(cx, rows...)},
						}
					}),
				},
			},
		},
	})
}
