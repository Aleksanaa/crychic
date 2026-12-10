// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

type reportKind uint8

const (
	reportKindMessage reportKind = iota + 1
	reportKindRoom
	reportKindUser
)

type reportTarget struct {
	Kind    reportKind
	RoomID  id.RoomID
	EventID id.EventID
	UserID  id.UserID
	Sender  id.UserID
	IsSpace bool
}

func (a *App) canReportMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && !m.IsPending && m.EventID != "" && m.Sender != a.selfUserID()
}

func (a *App) openReportMessage(m *state.Message) {
	if a.canReportMessage(m) {
		a.reportTarget.Set(&reportTarget{Kind: reportKindMessage, RoomID: m.RoomID, EventID: m.EventID, Sender: m.Sender})
	}
}

func (a *App) openReportRoom(roomID id.RoomID, isSpace bool) {
	if roomID != "" {
		a.reportTarget.Set(&reportTarget{Kind: reportKindRoom, RoomID: roomID, IsSpace: isSpace})
	}
}

func (a *App) openReportUser(userID id.UserID) {
	if userID != "" && !a.isSelfUser(userID) {
		a.reportTarget.Set(&reportTarget{Kind: reportKindUser, UserID: userID})
	}
}

func reportRoomLabel(cx *core.Scope, isSpace bool) string {
	if isSpace {
		return locales.ReportSpace(cx)
	}
	return locales.ReportRoom(cx)
}

func (a *App) reportDialog(cx *core.Scope) core.Node {
	reason := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")
	var reqSeq uint64

	closePopup := func() {
		reqSeq++
		reason.Set("")
		busy.Set(false)
		errMsg.Set("")
		a.reportTarget.Set(nil)
	}

	submit := func() {
		t := a.reportTarget.Get()
		if t == nil || busy.Get() || a.matrix == nil {
			return
		}
		reqSeq++
		seq := reqSeq
		busy.Set(true)
		errMsg.Set("")
		r := reason.Get()
		go func() {
			ctx := context.Background()
			var err error
			switch t.Kind {
			case reportKindMessage:
				err = a.matrix.ReportEvent(ctx, t.RoomID, t.EventID, r)
			case reportKindRoom:
				err = a.matrix.ReportRoom(ctx, t.RoomID, r)
			case reportKindUser:
				err = a.matrix.ReportUser(ctx, t.UserID, r)
			}
			cx.Post(func() {
				if seq != reqSeq {
					return
				}
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				closePopup()
				a.showToast(locales.ReportSent(cx))
			})
		}()
	}

	targetUser := func() id.UserID {
		if t := a.reportTarget.Get(); t != nil {
			if t.Kind == reportKindMessage {
				return t.Sender
			}
			return t.UserID
		}
		return ""
	}
	targetRoom := func() id.RoomID {
		if t := a.reportTarget.Get(); t != nil && t.RoomID != "" {
			return t.RoomID
		}
		return a.selectedRoom.Get()
	}
	userPill := a.adwUserPill(cx, adwUserPillOptions{
		UserID: targetUser,
		RoomID: targetRoom,
		TestID: "report-user-pill",
	})
	roomPill := a.adwRoomPill(cx, adwRoomPillOptions{
		Target: func() string { return string(targetRoom()) },
		TestID: "report-room-pill",
	})

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.reportTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		TitleFunc: func() string {
			t := a.reportTarget.Get()
			if t == nil {
				return ""
			}
			switch t.Kind {
			case reportKindRoom:
				return reportRoomLabel(cx, t.IsSpace)
			case reportKindUser:
				return locales.ReportUser(cx)
			default:
				return locales.ReportMessage(cx)
			}
		},
		Width: 400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 16, Bottom: 8}, Gap: 12},
				Children: []core.Node{
					core.Text{
						SpansFunc: func() []core.Span {
							t := a.reportTarget.Get()
							if t == nil {
								return nil
							}
							msgs := locales.For(cx)
							room := pillSlot{Token: pillTokenA, Text: string(t.RoomID), Pill: roomPill}
							user := pillSlot{Token: pillTokenA, Text: string(targetUser()), Pill: userPill}
							switch t.Kind {
							case reportKindRoom:
								if t.IsSpace {
									return spliceTemplateSpans(msgs.ReportSpaceDesc(pillTokenA), room)
								}
								return spliceTemplateSpans(msgs.ReportRoomDesc(pillTokenA), room)
							case reportKindUser:
								return spliceTemplateSpans(msgs.ReportUserDesc(pillTokenA), user)
							default:
								return spliceTemplateSpans(msgs.ReportMessageDesc(pillTokenA), user)
							}
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, LineHeight: 20, Color: a.palette().Subtext1}
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModReasonLabel(cx) }, nil, reason, false, submit),
					),
					a.inlineError(errMsg),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closePopup),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.ReportSending(cx)
				}
				return locales.ReportButton(cx)
			}, adwButtonDestructive, submit),
		},
	})
}
