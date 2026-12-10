// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/locales"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

func (a *App) pinnedMessagesDialog(cx *core.Scope) core.Node {
	closeDialog := func() { a.pinnedOpen.Set(false) }

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.pinnedOpen.Get() },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ModalPinnedTitle(cx) },
		Width:     460,
		Height:    480,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						rid := a.selectedRoom.Get()
						pins, _ := a.splitRoomPins(rid)
						if len(pins) == 0 {
							return core.View{
								Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.ModalNoPinned(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
										},
									},
								},
							}
						}
						canPin := a.canPinInRoom(rid)
						rows := make([]core.Node, 0, len(pins))
						for _, pm := range pins {
							item := pm
							var trailing core.Node
							if canPin {
								trailing = a.adwIconButtonFunc(cx, lucide.PinOff, func() string { return locales.ModalUnpinMessage(cx) }, nil, func() {
									a.togglePinMessage(cx, rid, item.EventID)
								})
							}
							rows = append(rows, core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Padding:    edgesXY(14, 10),
										Gap:        10,
										Hover:      &core.Style{Background: a.palette().HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										LabelFunc: func() string { return locales.ChatJumpToPinned(cx) },
										OnPress: func(core.PressEvent) {
											closeDialog()
											a.jumpToMessage(rid, item.EventID)
										},
										Style: core.Style{
											FlexGrow:   1,
											FlexShrink: core.Shrink(1),
											MinWidth:   core.Pt(0),
											Gap:        4,
											Cursor:     core.CursorPointer,
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{
													Direction:  core.Row,
													AlignItems: core.AlignCenter,
													Gap:        8,
												},
												Children: []core.Node{
													core.Show{
														When: func() bool { return item.Sender != "" },
														Then: func(cx *core.Scope) core.Node {
															return a.adwUserPill(cx, adwUserPillOptions{
																UserID:       func() id.UserID { return item.Sender },
																RoomID:       func() id.RoomID { return rid },
																FallbackName: func() string { return item.SenderName },
															})
														},
													},
													core.Show{
														When: func() bool { return !item.Timestamp.IsZero() },
														Then: func(tsCx *core.Scope) core.Node {
															ts := item.Timestamp.Local()
															return core.Text{
																ContentFunc: func() string { return locales.DateMonthDayTime(tsCx, ts) },
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 11.5, Color: a.palette().Overlay1}
																},
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string { return formatPinnedSnippet(locales.For(cx), item) },
												MaxLines:    2,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13, Color: a.palette().Text}
												},
											},
										},
									},
									trailing,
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
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
		},
	})
}
