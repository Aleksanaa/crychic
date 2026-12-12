// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) createRoomDialog(cx *core.Scope) core.Node {
	name := core.NewSignal(cx, "")
	topic := core.NewSignal(cx, "")
	public := core.NewSignal(cx, false)
	encrypted := core.NewSignal(cx, true)
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	createdRoom := core.NewSignal[id.RoomID](cx, "")
	ready := func() bool {
		_ = a.rev.Get()
		roomID := createdRoom.Get()
		var joined bool
		a.store.WithRLock(func(store *state.Store) {
			joined = store.Rooms[roomID] != nil
		})
		return roomID != "" && joined
	}
	closeDialog := func() { a.createRoomOpen.Set(false) }
	submit := func() {
		if busy.Get() {
			return
		}
		if roomID := createdRoom.Get(); roomID != "" {
			if ready() {
				closeDialog()
				a.navigateSpace(state.SpaceIDHome)
				a.navigateRoom(roomID)
				createdRoom.Set("")
				name.Set("")
				topic.Set("")
				public.Set(false)
				encrypted.Set(true)
			}
			return
		}
		if strings.TrimSpace(name.Get()) == "" {
			errText.Set(locales.CreateRoomNameRequired(cx))
			return
		}
		create := a.createRoomHook
		if create == nil && a.matrix != nil {
			create = a.matrix.CreateRoom
		}
		if create == nil {
			errText.Set(locales.ErrClientUnavailable(cx))
			return
		}
		options := matrix.CreateRoomOptions{Name: name.Get(), Topic: topic.Get(), Public: public.Get(), Encrypted: encrypted.Get()}
		busy.Set(true)
		errText.Set("")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			roomID, err := create(ctx, options)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				createdRoom.Set(roomID)
			})
		}()
	}
	const (
		submitHeight = 34
		spinnerSize  = 14
		spinnerInset = 16
		spinnerGap   = 8
	)
	return a.adwPopup(cx, adwPopupSpec{
		Open:         a.createRoomOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) { a.createRoomOpen.Set(open) },
		TitleFunc:    func() string { return locales.CreateRoomTitle(cx) },
		Width:        420,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(16), Gap: 12},
						Children: []core.Node{
							core.Show{
								When: func() bool { return createdRoom.Get() == "" },
								Then: func(cx *core.Scope) core.Node {
									return a.adwBoxedList(cx,
										a.adwEntryRowFunc(cx, func() string { return locales.RoomSettingsNameLabel(cx) }, nil, name, false, submit),
										a.adwEntryRowFunc(cx, func() string { return locales.RoomSettingsTopicLabel(cx) }, nil, topic, false, submit),
										a.adwSwitchRowFunc(cx, func() string { return locales.CreateRoomPublic(cx) }, nil, public.Get, busy.Get, public.Set),
										a.adwSwitchRowFunc(cx, func() string { return locales.CreateRoomEncrypted(cx) }, nil, encrypted.Get, busy.Get, encrypted.Set),
									)
								},
								Else: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: func() string {
											if ready() {
												return locales.CreateRoomCreated(cx)
											}
											return locales.CreateRoomWaiting(cx)
										},
										StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: a.palette().Text} },
									}
								},
							},
							core.View{
								Style: core.Style{MinHeight: core.Pt(36)},
								Children: []core.Node{
									core.Text{
										ContentFunc: errText.Get,
										StyleFunc:   func() core.Style { return core.Style{FontSize: 12.5, Color: a.palette().Red} },
									},
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonRegular, closeDialog),
			core.View{
				TestID: "create-room-submit",
				LabelFunc: func() string {
					if createdRoom.Get() != "" {
						return locales.CreateRoomOpen(cx)
					}
					return locales.CreateRoomSubmit(cx)
				},
				Disabled: func() bool { return busy.Get() || (createdRoom.Get() != "" && !ready()) },
				OnPress:  func(core.PressEvent) { submit() },
				StyleFunc: func() core.Style {
					return core.Style{
						Height: core.Pt(submitHeight), Padding: edgesXY(spinnerInset+spinnerSize+spinnerGap, 0), CornerRadius: 8,
						Position: core.Relative, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter,
						Background: a.palette().Blue,
						Hover:      &core.Style{Opacity: core.Alpha(0.9)},
						Disabled:   &core.Style{Opacity: core.Alpha(0.5)},
					}
				},
				Children: []core.Node{
					core.Show{
						When: busy.Get,
						Then: func(*core.Scope) core.Node {
							return core.View{
								Style:    core.Style{Position: core.Absolute, Left: core.Pt(spinnerInset), Top: core.Pt((submitHeight - spinnerSize) / 2)},
								Children: []core.Node{nsui.Spinner{Size: spinnerSize, LineWidth: 1.8, Tint: func() core.Color { return a.palette().AccentFG }}},
							}
						},
					},
					core.Text{
						ContentFunc: func() string {
							if createdRoom.Get() != "" {
								return locales.CreateRoomOpen(cx)
							}
							return locales.CreateRoomSubmit(cx)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, Color: a.palette().AccentFG}
						},
					},
				},
			},
		},
	})
}
