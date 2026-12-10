// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

const (
	// chatDayPillHold is how long the date pill stays after the last scroll.
	chatDayPillHold                  = 1500 * time.Millisecond
	chatDayPillTop       core.Points = 8
	chatDayPillHeight    core.Points = 28
	chatDayPillProbeRows             = 8
)

// chatDayPill is the floating date pill's state. A user scroll shows it with
// the day under it, and it fades chatDayPillHold after the last scroll unless
// the pointer rests on it or its calendar is open. It is touched only on the
// UI thread.
type chatDayPill struct {
	cx         *core.Scope
	day        *core.Signal[time.Time]
	shown      *core.Signal[bool]
	hovered    bool
	opened     bool
	lastActive time.Time
	stop       func() bool
}

func newChatDayPill(cx *core.Scope) *chatDayPill {
	return &chatDayPill{
		cx:    cx,
		day:   core.NewSignalFunc(cx, time.Time{}, time.Time.Equal),
		shown: core.NewSignal(cx, false),
	}
}

// Show marks a user scroll with day under the pill.
func (p *chatDayPill) Show(day time.Time) {
	p.day.Set(day)
	p.keep()
}

func (p *chatDayPill) SetHovered(hovered bool) {
	if p.hovered != hovered {
		p.hovered = hovered
		p.release()
	}
}

func (p *chatDayPill) SetOpened(opened bool) {
	if p.opened != opened {
		p.opened = opened
		p.release()
	}
}

// release restarts the hold once neither the pointer nor the calendar keeps
// the pill.
func (p *chatDayPill) release() {
	if !p.hovered && !p.opened && p.shown.GetUntracked() {
		p.keep()
	}
}

// selected is the pill's day as a calendar value.
func (p *chatDayPill) selected() base.DateValue {
	day := p.day.GetUntracked()
	if day.IsZero() {
		return base.DateValue{}
	}
	y, m, d := day.Date()
	return base.DateValue{Start: base.NewDate(y, m, d, base.TimeOfDay{})}
}

func (p *chatDayPill) Hide() {
	if p.stop != nil {
		p.stop()
		p.stop = nil
	}
	p.shown.Set(false)
}

// keep restarts the hold. One timer runs at a time and re-arms for what is
// left on expiry, so a scroll every frame does not start a timer every frame.
func (p *chatDayPill) keep() {
	p.lastActive = p.cx.Now()
	p.shown.Set(true)
	if p.stop == nil {
		p.arm(chatDayPillHold)
	}
}

// arm starts the hold timer under the pill's own scope. AfterFunc belongs to
// whichever owner runs now, and the calendar popup's owner, which closes the
// popover, is disposed with it.
func (p *chatDayPill) arm(d time.Duration) {
	p.cx.Run(func() { p.stop = p.cx.AfterFunc(d, p.expire) })
}

func (p *chatDayPill) expire() {
	p.stop = nil
	if p.hovered || p.opened {
		return
	}
	if left := chatDayPillHold - p.cx.Now().Sub(p.lastActive); left > 0 {
		p.arm(left)
		return
	}
	p.shown.Set(false)
}

// chatRowTime is when a row's message, or its status run's first event, was
// sent.
func chatRowTime(r chatRow) time.Time {
	if r.Msg != nil {
		return r.Msg.Timestamp
	}
	for _, it := range r.StatusItems {
		if it != nil && !it.Timestamp.IsZero() {
			return it.Timestamp
		}
	}
	return time.Time{}
}

// dayUnderPillLocked is the local day of the row under the pill's bottom
// edge, or zero when no nearby row has a time.
func (v *chatView) dayUnderPillLocked(loc *time.Location) time.Time {
	if v.model == nil {
		return time.Time{}
	}
	idx := v.layout.IndexAtY(v.scrollY + chatDayPillTop + chatDayPillHeight)
	if idx < 0 {
		return time.Time{}
	}
	for i := idx; i < v.model.Len() && i < idx+chatDayPillProbeRows; i++ {
		if t := chatRowTime(v.model.Rows[i]); !t.IsZero() {
			y, m, d := t.In(loc).Date()
			return time.Date(y, m, d, 0, 0, 0, 0, loc)
		}
	}
	return time.Time{}
}

// formatDayPill names day relative to now in day's time zone.
func formatDayPill(msgs locales.Messages, day, now time.Time) string {
	now = now.In(day.Location())
	y, m, d := day.Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return msgs.DateToday()
	}
	if yy, ym, yd := now.AddDate(0, 0, -1).Date(); y == yy && m == ym && d == yd {
		return msgs.DateYesterday()
	}
	if y == ny {
		return msgs.DateMonthDay(day)
	}
	return msgs.DateYearMonthDay(day)
}

func (a *App) chatDayPillView(cx *core.Scope) core.Node {
	pill := a.chatView.dayPill
	picker := a.newJumpDatePicker(cx, func(jumped bool) {
		// The timeline moves to the picked day, so the old day would mislead.
		if jumped {
			pill.opened = false
			pill.Hide()
			return
		}
		pill.SetOpened(false)
	})
	cx.Effect(func() {
		a.selectedRoom.Get()
		cx.Untrack(func() {
			picker.SetOpen(false, base.DateValue{})
			pill.Hide()
		})
	})
	hidden := func() bool { return !pill.shown.Get() }
	dayText := func() string {
		day := pill.day.Get()
		if day.IsZero() {
			return ""
		}
		return formatDayPill(locales.For(cx), day, cx.WallTime())
	}
	return core.View{
		Style: core.Style{
			Position:      core.Absolute,
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Top:           core.Pt(chatDayPillTop),
			ZIndex:        10,
			AlignItems:    core.AlignCenter,
			PointerEvents: core.PointerEventsBoxNone,
		},
		Children: []core.Node{
			core.View{
				AccessibilityElementsHidden: hidden,
				OnMouseEnter:                func(core.MouseEvent) { pill.SetHovered(true) },
				OnMouseLeave:                func(core.MouseEvent) { pill.SetHovered(false) },
				StyleFunc: func() core.Style {
					s := core.Style{
						Transition: core.Transition{
							Duration:   160 * time.Millisecond,
							Easing:     snappyCurve,
							Properties: core.TransitionOpacity | core.TransitionTransform,
						},
					}
					if hidden() {
						s.Opacity = core.Alpha(0)
						s.Transform = core.Transform{TranslateY: -4}
						s.PointerEvents = core.PointerEventsNone
					}
					return s
				},
				Children: []core.Node{
					base.Popover{
						Open: picker.open.Get,
						OnOpenChange: func(v bool, _ base.Reason) {
							if v {
								pill.SetOpened(true)
								picker.SetOpen(true, pill.selected())
								return
							}
							picker.SetOpen(false, base.DateValue{})
						},
						Placement:      core.PlaceBottom,
						Align:          core.AlignCenter,
						Offset:         8,
						Margin:         8,
						LabelFunc:      dayText,
						TestID:         "chat-day-pill",
						Tooltip:        a.tooltipFunc(func() string { return locales.ChatJumpToDate(cx) }),
						StartingStyle:  jumpDateStartingStyle,
						EndingStyle:    jumpDateEndingStyle,
						PopupStyleFunc: picker.popupStyle,
						StyleFunc: func() core.Style {
							p := a.palette()
							bg := p.PopoverBG
							if picker.open.Get() {
								bg = p.Surface1
							}
							return core.Style{
								Height:         core.Pt(chatDayPillHeight),
								Padding:        edgesXY(12, 0),
								CornerRadius:   999,
								Background:     bg,
								BorderWidth:    1,
								BorderColor:    p.CardBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
								Cursor:         core.CursorPointer,
								Shadows:        []core.BoxShadow{{Offset: core.Point{Y: 4}, Blur: 14, Color: p.ShadowColor}},
								Hover:          &core.Style{Background: p.Surface0},
								Active:         &core.Style{Background: p.Surface1},
							}
						},
						Trigger: core.Text{
							ContentFunc: dayText,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
							},
						},
						Children: []core.Node{picker.content("chat-day-pill")},
					},
				},
			},
		},
	}
}
