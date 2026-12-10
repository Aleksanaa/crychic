// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

// joinVia holds the servers from the link that pre-filled the Join Room
// dialog. They apply only while the address is left unchanged.
type joinVia struct {
	target  string
	servers []string
}

// joinRoomDialog is the manual "Join room" address dialog.
// NOTE: Subject to removal; a unified search will replace this dialog.
func (a *App) openJoinRoom(target string, via []string) {
	target = strings.TrimSpace(target)
	a.joinVia = joinVia{target: target, servers: via}
	if a.joinTarget != nil {
		a.joinTarget.Set(target)
	}
	if a.joinOpen != nil {
		a.joinOpen.Set(true)
	}
}

func (a *App) joinRoomDialog(cx *core.Scope) core.Node {
	alias := a.joinTarget
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	submit := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		target := alias.Get()
		if target == "" {
			return
		}
		var via []string
		if a.joinVia.target == target {
			via = a.joinVia.servers
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			rid, err := a.matrix.JoinRoom(context.Background(), target, via)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				alias.Set("")
				a.joinOpen.Set(false)
				a.navigateRoom(rid)
				a.showToast(locales.ModalJoinedTarget(cx, target))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.joinOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.joinOpen.Set(open)
		},
		TitleFunc: func() string { return locales.RoomJoin(cx) },
		Width:     420,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 12},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModalJoinDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, Color: a.palette().Subtext0}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModalJoinAddressLabel(cx) }, func() string { return "#nixos:nixos.org" }, alias, false, submit),
					),
					core.Show{
						When: func() bool { return errText.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: errText.Get,
								StyleFunc:   func() core.Style { return core.Style{Color: a.palette().Red, FontSize: 12.5} },
							}
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, func() { a.joinOpen.Set(false) }),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.ModalJoining(cx)
				}
				return locales.ModalJoinButton(cx)
			}, adwButtonSuggested, submit),
		},
	})
}
