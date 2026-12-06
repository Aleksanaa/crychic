// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type reactionTarget struct {
	RoomID  id.RoomID
	EventID id.EventID
}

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
// that opens the full Unicode emoji picker).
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
		Label:    "More reactions",
		OnSelect: openMore,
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

func (a *App) reactionPickerDialog(cx *core.Scope) core.Node {
	closePopup := func() {
		a.reactionTarget.Set(nil)
	}
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.reactionTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
			}
		},
		Title:  "Add Reaction",
		Label:  "Add Reaction",
		Width:  356,
		Height: 430,
		Body: []core.Node{
			core.View{
				Style: core.Style{
					FlexGrow:  1,
					MinHeight: core.Pt(0),
					Padding:   core.All(8),
				},
				Children: []core.Node{
					nsui.EmojiPicker{
						AutoFocus: true,
						Style: core.Style{
							Width:     core.Pct(100),
							FlexGrow:  1,
							MinHeight: core.Pt(0),
						},
						OnCancel: closePopup,
						OnSelect: func(em base.Emoji) {
							tgt := a.reactionTarget.Get()
							closePopup()
							if em.Emoji == "" || tgt == nil || a.matrix == nil {
								return
							}
							roomID, evtID, key := tgt.RoomID, tgt.EventID, em.Emoji
							go func() {
								_ = a.matrix.ToggleReaction(context.Background(), roomID, evtID, key)
							}()
						},
					},
				},
			},
		},
	})
}
