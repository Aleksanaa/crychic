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

// jumpDateButton is the header's calendar popover. Picking a day loads the
// timeline there and closes the popover; a failure stays inline so another
// day can be picked.
func (a *App) jumpDateButton(cx *core.Scope) core.Node {
	open := core.NewSignal(cx, false)
	picked := core.NewSignal(cx, base.DateValue{})
	loading := core.NewSignal(cx, false)
	failure := core.NewSignal[error](cx, nil)
	var cancel context.CancelFunc
	var seq uint64

	stop := func() {
		seq++
		if cancel != nil {
			cancel()
			cancel = nil
		}
		loading.Set(false)
	}
	setOpen := func(v bool) {
		stop()
		if v {
			picked.Set(base.DateValue{})
			failure.Set(nil)
		}
		open.Set(v)
	}
	jump := func(v base.DateValue) {
		roomID := a.selectedRoom.Get()
		if !v.IsSet() || roomID == "" {
			return
		}
		stop()
		picked.Set(v)
		failure.Set(nil)
		loading.Set(true)
		y, m, d := v.Start.Date()
		day := time.Date(y, m, d, 0, 0, 0, 0, cx.WallTime().Location())
		ctx, c := context.WithCancel(context.Background())
		cancel = c
		seq++
		mine := seq
		go func() {
			resolved, err := a.jumpToDate(ctx, roomID, day)
			cx.Post(func() {
				if mine != seq {
					return
				}
				cancel = nil
				c()
				loading.Set(false)
				if err != nil {
					failure.Set(err)
					return
				}
				if a.selectedRoom.Get() != roomID {
					return
				}
				open.Set(false)
				if resolved != "" {
					a.chatView.JumpToMessage(roomID, resolved)
				}
			})
		}()
	}
	cx.Cleanup(func() {
		seq++
		if cancel != nil {
			cancel()
		}
	})

	return base.Popover{
		Open:          open.Get,
		OnOpenChange:  func(v bool, _ base.Reason) { setOpen(v) },
		Placement:     core.PlaceBottom,
		Align:         core.AlignEnd,
		Offset:        4,
		Margin:        8,
		LabelFunc:     func() string { return locales.ChatJumpToDate(cx) },
		TestID:        "chat-jump-date",
		Tooltip:       a.tooltipFunc(func() string { return locales.ChatJumpToDate(cx) }),
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: -6}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if open.Get() {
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
		PopupStyleFunc: func() core.Style {
			p := a.palette()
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
		},
		Trigger: core.Icon{
			SVG: lucide.Calendar(),
			StyleFunc: func() core.Style {
				p := a.palette()
				c := p.Subtext1
				if open.Get() {
					c = p.Text
				}
				return core.Style{FontSize: 16, Color: c}
			},
		},
		Children: []core.Node{
			core.Show{
				When: open.Get,
				Then: func(popCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 8},
						Children: []core.Node{
							nsui.Calendar{
								Value:           picked.Get,
								DisabledMatcher: func(day time.Time) bool { return isFutureDay(day, popCx.WallTime()) },
								OnChange:        jump,
								TestID:          "chat-jump-date-calendar",
							},
							a.jumpDateStatus(popCx, loading.Get, failure.Get),
						},
					}
				},
			},
		},
	}
}

func (a *App) jumpDateStatus(cx *core.Scope, loading func() bool, failure func() error) core.Node {
	return core.View{
		TestID: "chat-jump-date-status",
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
