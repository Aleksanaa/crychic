// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
)

func (a *App) leaveRoomDialog(cx *core.Scope) core.Node {
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	roomName := func() string {
		rid := a.leaveRoomTarget.Get()
		if rid == "" || a.store == nil {
			return ""
		}
		var name string
		a.store.WithRLock(func(st *state.Store) {
			if r := st.Rooms[rid]; r != nil && r.Name != "" {
				name = r.Name
			}
		})
		if name == "" {
			return string(rid)
		}
		return name
	}

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.leaveRoomTarget.Set("")
		errText.Set("")
	}

	confirm := func() {
		if busy.Get() {
			return
		}
		rid := a.leaveRoomTarget.Get()
		if rid == "" {
			return
		}
		name := roomName()
		if a.matrix == nil {
			a.leaveRoomTarget.Set("")
			return
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.matrix.LeaveRoom(context.Background(), rid)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.leaveRoomTarget.Set("")
				a.showToast(locales.ModalLeftTarget(cx, name))
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.leaveRoomTarget.Get() != "" },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalLeaveRoomTitle(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							return locales.ModalLeaveRoomConfirm(cx, roomName())
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, Color: a.palette().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.palette().Red, FontSize: 12.5}
										},
									}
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
					return locales.DetailsLeaving(cx)
				}
				return locales.RoomLeave(cx)
			}, adwButtonDestructive, confirm),
		},
	})
}
