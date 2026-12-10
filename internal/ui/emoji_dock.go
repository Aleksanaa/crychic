// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

const emojiRightPane = "emoji"

// emojiPickerDocked reports whether the composer's picker sits in the right
// sidebar.
func (a *App) emojiPickerDocked() bool {
	return a.rightPane != nil && a.rightPane.Get() == emojiRightPane && a.isWide() && a.selectedInvite.Get() == ""
}

// composerEmojiButton shows cs's picker in a card while the pointer rests on
// it. Pressing it docks the picker in the right sidebar when the window has
// room for one and the sidebar holds no thread, and otherwise keeps the card
// open.
func (a *App) composerEmojiButton(cx *core.Scope, cs *composerState, open *core.Signal[bool]) core.Node {
	// The thread composer sits in the right sidebar, so its picker never docks.
	docked := func() bool { return cs.isMain() && a.emojiPickerDocked() }
	canDock := func() bool { return cs.isMain() && a.isWide() && a.threadRoot.Get() == "" }
	active := func() bool { return open.Get() || docked() }
	// pinned marks a card opened by a press: the pointer and the focus
	// leaving no longer close it, only a press outside, Escape or a pick.
	pinned := core.NewSignal(cx, false)
	setOpen := func(next, byPress bool) {
		pinned.Set(next && byPress)
		open.Set(next)
	}
	return base.HoverCard{
		Open: func() bool { return open.Get() && !docked() },
		OnOpenChange: func(next bool, reason base.Reason) {
			if next && core.Untracked(cx, docked) {
				return
			}
			if !next && core.Untracked(cx, pinned.Get) && (reason == base.ReasonHover || reason == base.ReasonFocus) {
				return
			}
			setOpen(next, reason == base.ReasonTriggerPress)
		},
		OpenDelay:     200 * time.Millisecond,
		Placement:     core.PlaceTop,
		Align:         core.AlignEnd,
		Offset:        8,
		Margin:        8,
		TestID:        "composer-emoji-hover",
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.96, TranslateY: 6}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Padding:      core.All(0),
				CornerRadius: 10,
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Overflow:     core.Hidden,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Trigger: core.View{
			LabelFunc: func() string { return locales.ChatEmojisStickers(cx) },
			TestID:    "composer-emoji-button",
			Role:      core.RoleButton,
			OnPress: func(core.PressEvent) {
				if core.Untracked(cx, canDock) {
					setOpen(false, false)
					a.toggleRightPane(emojiRightPane)
					return
				}
				if core.Untracked(cx, cx.Env().Desktop) {
					// The card may already be up from hovering: a press pins it.
					setOpen(true, true)
					return
				}
				setOpen(!core.Untracked(cx, open.Get), true)
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if active() {
					bg = p.ActiveBG
				}
				return core.Style{
					Width:          core.Pt(32),
					Height:         core.Pt(32),
					FlexShrink:     core.NoShrink,
					CornerRadius:   999,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: lucide.FaceSlightlySmiling(),
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext1
						if active() {
							c = p.Text
						}
						return core.Style{FontSize: 16, Color: c}
					},
				},
			},
		},
		Children: []core.Node{
			core.Show{
				When: open.Get,
				Then: func(pickerCx *core.Scope) core.Node {
					opts := a.composerPickerOptions(cx, cs, func() { setOpen(false, false) }, false)
					// Opened by hovering, the focus stays in the composer, so
					// moving away from the button and the card closes it.
					opts.NoAutoFocus = !core.Untracked(pickerCx, pinned.Get)
					return a.emojiPickerPanel(pickerCx, opts)
				},
			},
		},
	}
}

// composerPickerOptions inserts emoji into cs and sends stickers where cs
// posts. done runs after each pick; the docked picker passes nil
// and stays open.
func (a *App) composerPickerOptions(cx *core.Scope, cs *composerState, done func(), docked bool) emojiPickerOptions {
	finish := func() {
		if done != nil {
			done()
		}
	}
	return emojiPickerOptions{
		RoomID:           a.selectedRoom.Get,
		AllowCustomPacks: true,
		AllowStickers:    true,
		Docked:           docked,
		OnCancel:         done,
		OnSelect: func(emoji string) {
			cs.text.Set(cs.text.Get() + emoji)
			finish()
		},
		OnSelectCustom: func(pack state.CustomEmojiPack, em state.CustomEmoji) {
			cs.text.Set(appendComposerCustomEmoji(cs.text.Get(), matrix.QualifiedEmojiShortcode(pack, em.Shortcode)))
			finish()
		},
		OnSelectSticker: func(pack state.CustomEmojiPack, em state.CustomEmoji) {
			finish()
			rid := a.selectedRoom.Get()
			if rid == "" || a.matrix == nil {
				return
			}
			rel := cs.relation(cs.replyTo.Get())
			cs.replyTo.Set(nil)
			var srcRef *matrix.ImageSourcePackRef
			if pack.RoomID != "" {
				srcRef = &matrix.ImageSourcePackRef{
					RoomID:    pack.RoomID,
					StateKey:  pack.StateKey,
					Shortcode: em.Shortcode,
				}
			}
			go func() {
				if err := a.matrix.SendSticker(context.Background(), rid, em, srcRef, rel); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.ChatSendStickerFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			}()
		},
	}
}

// emojiPaneBody is the right sidebar's picker, rebuilt for each room so its
// sticker and emoji packs follow the conversation.
func (a *App) emojiPaneBody(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		a.selectedRoom.Get()
		return core.Untracked(cx, func() core.Node {
			return a.emojiPickerPanel(cx, a.composerPickerOptions(cx, a.composer, nil, true))
		})
	})
}
