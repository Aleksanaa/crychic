// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/state"
)

var (
	quickReactionRow1 = []string{"👍", "👎", "😄", "🎉"}
	quickReactionRow2 = []string{"😕", "❤️", "🚀"}
)

func messageHasOwnReaction(m *state.Message, key string) bool {
	if m == nil {
		return false
	}
	for _, r := range m.Reactions {
		if r.Key == key && r.Reacted {
			return true
		}
	}
	return false
}

// messageReactionMenuBar renders the 2x4 quick-reaction emoji grid at the top
// of a message right-click menu (7 common reactions + a circular "..." button
// that swaps the menu in place into the full Unicode emoji picker).
func (a *App) messageReactionMenuBar(
	cx *core.Scope,
	msgAt func() *state.Message,
	reactWith func(key string),
	openMore func(),
) core.Node {
	emojiBtn := func(emoji string) core.Node {
		return base.MenuItem{
			Label:    "React " + emoji,
			OnSelect: func() { reactWith(emoji) },
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if messageHasOwnReaction(msgAt(), emoji) {
					bg = p.ActiveBG
				}
				return core.Style{
					Width:          core.Pt(38),
					Height:         core.Pt(38),
					CornerRadius:   999,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					Content: emoji,
					Style:   core.Style{FontSize: 20},
				},
			},
		}
	}

	row1 := make([]core.Node, 0, len(quickReactionRow1))
	for _, em := range quickReactionRow1 {
		row1 = append(row1, emojiBtn(em))
	}
	row2 := make([]core.Node, 0, len(quickReactionRow2)+1)
	for _, em := range quickReactionRow2 {
		row2 = append(row2, emojiBtn(em))
	}
	row2 = append(row2, base.MenuItem{
		Label:           "More reactions",
		NoCloseOnSelect: true,
		OnSelect:        openMore,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:          core.Pt(38),
				Height:         core.Pt(38),
				CornerRadius:   999,
				Background:     p.Surface0,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Ellipsis(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: 16,
						Color:    a.palette().Text,
					}
				},
			},
		},
	})

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   edgesXY(6, 4),
			Gap:       6,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            4,
				},
				Children: row1,
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            4,
				},
				Children: row2,
			},
		},
	}
}

// adwMessageContextMenu renders a message right-click popover with the 2x4
// quick-reaction bar at the top and swaps in place to nsui.EmojiPicker when
// the user clicks "More reactions" ("...").
func (a *App) adwMessageContextMenu(
	cx *core.Scope,
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	msgAt func() *state.Message,
	reactWith func(key string),
	items ...core.Node,
) core.Node {
	menuOpen := core.NewSignal(cx, false)
	showPicker := core.NewSignal(cx, false)

	closeMenu := func() {
		menuOpen.Set(false)
		showPicker.Set(false)
	}

	normalItems := make([]core.Node, 0, 2+len(items))
	normalItems = append(normalItems,
		a.messageReactionMenuBar(cx, msgAt, reactWith, func() {
			showPicker.Set(true)
		}),
		a.adwContextMenuSeparator(),
	)
	normalItems = append(normalItems, items...)

	return base.ContextMenu{
		Open: menuOpen.Get,
		OnOpenChange: func(open bool, r base.Reason) {
			menuOpen.Set(open)
			if !open {
				showPicker.Set(false)
			}
			if onOpenChange != nil {
				onOpenChange(open, r)
			}
		},
		Style:         style,
		Offset:        4,
		Margin:        8,
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
			p := a.palette()
			if showPicker.Get() {
				return core.Style{
					Padding:      core.All(0),
					CornerRadius: 10,
					Background:   core.Transparent,
					BorderWidth:  0,
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
					Transition: core.Transition{
						Duration:   140 * time.Millisecond,
						Easing:     snappyCurve,
						Properties: core.TransitionOpacity | core.TransitionTransform,
					},
				}
			}
			return core.Style{
				MinWidth:     core.Pt(184),
				Padding:      core.All(5),
				CornerRadius: 10,
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Color:        p.Text,
				Gap:          2,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Trigger: trigger,
		Children: []core.Node{
			core.Show{
				When: showPicker.Get,
				Then: func(pickerCx *core.Scope) core.Node {
					return nsui.EmojiPicker{
						AutoFocus: true,
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								CornerRadius: 10,
								Background:   p.PopoverBG,
								BorderColor:  p.CardBorder,
							}
						},
						OnCancel: closeMenu,
						OnSelect: func(em base.Emoji) {
							closeMenu()
							if em.Emoji != "" {
								reactWith(em.Emoji)
							}
						},
					}
				},
				Else: func(*core.Scope) core.Node {
					return core.Group(normalItems)
				},
			},
		},
	}
}
