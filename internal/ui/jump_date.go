// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
)

// jumpDateStatusHeight reserves two caption lines under the calendar so the
// loading and error states never resize the popover.
const jumpDateStatusHeight core.Points = 36

func (a *App) jumpToDate(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error) {
	if a.jumpToDateFn != nil {
		return a.jumpToDateFn(ctx, roomID, day)
	}
	if a.matrix == nil {
		return "", nil
	}
	return a.matrix.JumpToDate(ctx, roomID, day)
}

// jumpDatePicker is a jump-to-date popover's state. Picking a day loads the
// timeline there and closes the popover; a failure stays inline so another
// day can be picked.
type jumpDatePicker struct {
	a       *App
	cx      *core.Scope
	open    *core.Signal[bool]
	picked  *core.Signal[base.DateValue]
	loading *core.Signal[bool]
	failure *core.Signal[error]
	cancel  context.CancelFunc
	seq     uint64
	// onClose hears the popover close, jumped after a successful jump.
	onClose func(jumped bool)
}

func (a *App) newJumpDatePicker(cx *core.Scope, onClose func(jumped bool)) *jumpDatePicker {
	j := &jumpDatePicker{
		a:       a,
		cx:      cx,
		open:    core.NewSignal(cx, false),
		picked:  core.NewSignal(cx, base.DateValue{}),
		loading: core.NewSignal(cx, false),
		failure: core.NewSignal[error](cx, nil),
		onClose: onClose,
	}
	cx.Cleanup(func() {
		j.seq++
		if j.cancel != nil {
			j.cancel()
		}
	})
	return j
}

func (j *jumpDatePicker) stop() {
	j.seq++
	if j.cancel != nil {
		j.cancel()
		j.cancel = nil
	}
	j.loading.Set(false)
}

// SetOpen opens the popover with initial selected, or closes it.
func (j *jumpDatePicker) SetOpen(v bool, initial base.DateValue) {
	j.stop()
	if v {
		j.picked.Set(initial)
		j.failure.Set(nil)
	}
	wasOpen := j.open.GetUntracked()
	j.open.Set(v)
	if wasOpen && !v && j.onClose != nil {
		j.onClose(false)
	}
}

func (j *jumpDatePicker) jump(v base.DateValue) {
	a, cx := j.a, j.cx
	roomID := a.selectedRoom.Get()
	if !v.IsSet() || roomID == "" {
		return
	}
	j.stop()
	j.picked.Set(v)
	j.failure.Set(nil)
	j.loading.Set(true)
	y, m, d := v.Start.Date()
	day := time.Date(y, m, d, 0, 0, 0, 0, cx.WallTime().Location())
	ctx, c := context.WithCancel(context.Background())
	j.cancel = c
	j.seq++
	mine := j.seq
	go func() {
		resolved, err := a.jumpToDate(ctx, roomID, day)
		cx.Post(func() {
			if mine != j.seq {
				return
			}
			j.cancel = nil
			c()
			j.loading.Set(false)
			if err != nil {
				j.failure.Set(err)
				return
			}
			if a.selectedRoom.Get() != roomID {
				return
			}
			j.open.Set(false)
			if j.onClose != nil {
				j.onClose(true)
			}
			if resolved != "" {
				a.chatView.JumpToMessage(roomID, resolved)
			}
		})
	}()
}

func (j *jumpDatePicker) popupStyle() core.Style {
	p := j.a.palette()
	return core.Style{
		Padding:      core.All(12),
		Gap:          8,
		CornerRadius: 10,
		Background:   p.PopoverBG,
		BorderWidth:  1,
		BorderColor:  p.CardBorder,
		Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
		Transition: core.Transition{
			Duration:   140 * time.Millisecond,
			Easing:     snappyCurve,
			Properties: core.TransitionOpacity | core.TransitionTransform,
		},
	}
}

// content is the popover's calendar and status line; testID prefixes their
// test IDs.
func (j *jumpDatePicker) content(testID string) core.Node {
	return core.Show{
		When: j.open.Get,
		Then: func(popCx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Gap: 8},
				Children: []core.Node{
					nsui.Calendar{
						Value:           j.picked.Get,
						DisabledMatcher: func(day time.Time) bool { return isFutureDay(day, popCx.WallTime()) },
						OnChange:        j.jump,
						TestID:          testID + "-calendar",
					},
					j.a.jumpDateStatus(popCx, testID+"-status", j.loading.Get, j.failure.Get),
				},
			}
		},
	}
}

var (
	jumpDateStartingStyle = core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: -6}}
	jumpDateEndingStyle   = core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}}
)

// jumpDateButton is the header's calendar popover.
func (a *App) jumpDateButton(cx *core.Scope) core.Node {
	j := a.newJumpDatePicker(cx, nil)
	return base.Popover{
		Open:           j.open.Get,
		OnOpenChange:   func(v bool, _ base.Reason) { j.SetOpen(v, base.DateValue{}) },
		Placement:      core.PlaceBottom,
		Align:          core.AlignEnd,
		Offset:         4,
		Margin:         8,
		LabelFunc:      func() string { return locales.ChatJumpToDate(cx) },
		TestID:         "chat-jump-date",
		Tooltip:        a.tooltipFunc(func() string { return locales.ChatJumpToDate(cx) }),
		StartingStyle:  jumpDateStartingStyle,
		EndingStyle:    jumpDateEndingStyle,
		PopupStyleFunc: j.popupStyle,
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if j.open.Get() {
				bg = p.ActiveBG
			}
			return core.Style{
				Width:          core.Pt(32),
				Height:         core.Pt(32),
				CornerRadius:   7,
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          &core.Style{Background: p.HoverBG},
			}
		},
		Trigger: core.Icon{
			SVG: lucide.Calendar(),
			StyleFunc: func() core.Style {
				p := a.palette()
				c := p.Subtext1
				if j.open.Get() {
					c = p.Text
				}
				return core.Style{FontSize: 16, Color: c}
			},
		},
		Children: []core.Node{j.content("chat-jump-date")},
	}
}

func (a *App) jumpDateStatus(cx *core.Scope, testID string, loading func() bool, failure func() error) core.Node {
	return core.View{
		TestID: testID,
		Style: core.Style{
			Height:     core.Pt(jumpDateStatusHeight),
			Width:      core.Pct(100),
			Direction:  core.Row,
			AlignItems: core.AlignStart,
			Gap:        8,
		},
		Children: []core.Node{
			core.Show{
				When: loading,
				Then: func(*core.Scope) core.Node {
					return nsui.Spinner{Size: 14, LineWidth: 1.8, Tint: func() core.Color { return a.palette().Subtext0 }}
				},
			},
			core.Text{
				ContentFunc: func() string {
					if err := failure(); err != nil {
						return formatMatrixError(locales.For(cx), err)
					}
					if loading() {
						return locales.ChatJumpingToDate(cx)
					}
					return ""
				},
				MaxLines: 2,
				StyleFunc: func() core.Style {
					p := a.palette()
					c := p.Subtext0
					if failure() != nil {
						c = p.Red
					}
					return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontSize: 12, Color: c}
				},
			},
		},
	}
}

// isFutureDay reports whether a calendar day, a UTC date, falls after the
// local date of now.
func isFutureDay(day, now time.Time) bool {
	y, m, d := now.Date()
	return day.After(time.Date(y, m, d, 0, 0, 0, 0, time.UTC))
}
