// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

func (a *App) deleteMessageDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	closeDialog := func() {
		reason.Set("")
		a.deleteTarget.Set(nil)
	}
	confirmDelete := func() {
		m := a.deleteTarget.Get()
		if m == nil {
			return
		}
		r := strings.TrimSpace(reason.Get())
		roomID, evtID := m.RoomID, m.EventID
		closeDialog()
		if a.matrix == nil {
			return
		}
		go func() {
			if err := a.matrix.RedactMessage(context.Background(), roomID, evtID, r); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.ModalDeleteFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			}
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.deleteTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalDeleteTitle(cx) },
		Width:     420,
		Body: []core.Node{
			core.View{
				Style: core.Style{
					Direction: core.Column,
					Padding:   core.Edges{Left: 16, Top: 14, Right: 16, Bottom: 16},
					Gap:       12,
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.ModalDeleteDesc(cx) },
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   13,
								LineHeight: 19,
								Color:      a.palette().Subtext1,
							}
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Direction:    core.Column,
								Gap:          6,
								Padding:      edgesXY(12, 9),
								CornerRadius: 10,
								Background:   p.CardBG,
								BorderWidth:  1,
								BorderColor:  p.CardBorder,
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row},
								Children: []core.Node{
									a.adwUserPill(cx, adwUserPillOptions{
										UserID: func() id.UserID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.Sender
											}
											return ""
										},
										RoomID: func() id.RoomID {
											if m := a.deleteTarget.Get(); m != nil {
												return m.RoomID
											}
											return ""
										},
										FallbackName: func() string {
											if m := a.deleteTarget.Get(); m != nil {
												return m.SenderName
											}
											return ""
										},
										TestID: "delete-sender-pill",
									}),
								},
							},
							core.Text{
								ContentFunc: func() string {
									if m := a.deleteTarget.Get(); m != nil {
										if strings.TrimSpace(m.Body) != "" {
											return m.Body
										}
										if m.MediaFilename != "" {
											return m.MediaFilename
										}
									}
									return ""
								},
								MaxLines: 3,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13,
										LineHeight: 19,
										Color:      a.palette().Subtext0,
									}
								},
							},
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, func() string { return locales.ModalDeleteReasonPlaceholder(cx) }, reason, false, confirmDelete),
					),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string { return locales.MsgDelete(cx) }, adwButtonDestructive, confirmDelete),
		},
	})
}
