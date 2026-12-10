// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
)

func (a *App) saveCustomEmojiDialog(cx *core.Scope) core.Node {
	shortcode := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")

	cx.Effect(func() {
		t := a.saveEmojiTarget.Get()
		cx.Untrack(func() {
			if t != nil {
				shortcode.Set(t.SuggestedShortcode)
				errText.Set("")
				busy.Set(false)
			}
		})
	})

	preview := a.trackMedia(cx, func() matrix.MediaRef {
		t := a.saveEmojiTarget.Get()
		if t == nil {
			return matrix.MediaRef{}
		}
		return matrix.MediaRef{MXC: t.MXC, Use: matrix.MediaInline, Size: customEmojiThumbMaxEdge}
	}, nil)

	closeDialog := func() {
		if busy.Get() {
			return
		}
		a.saveEmojiTarget.Set(nil)
		errText.Set("")
	}

	submit := func() {
		if busy.Get() {
			return
		}
		t := a.saveEmojiTarget.Get()
		if t == nil || t.MXC == "" {
			return
		}
		sc := matrix.SanitizeEmojiShortcode(shortcode.Get())
		if sc == "" {
			errText.Set(locales.ModalShortcodeEmpty(cx))
			return
		}
		if a.matrix == nil {
			errText.Set(locales.ModalNotConnected(cx))
			return
		}
		busy.Set(true)
		errText.Set("")
		mxc := t.MXC
		isSticker := t.IsSticker
		var info map[string]any
		if isSticker {
			info = make(map[string]any)
			if t.MIME != "" {
				info["mimetype"] = t.MIME
			}
			if t.Width > 0 {
				info["w"] = t.Width
			}
			if t.Height > 0 {
				info["h"] = t.Height
			}
			if t.Size > 0 {
				info["size"] = t.Size
			}
		}
		go func() {
			var err error
			if isSticker {
				err = a.matrix.SaveStickerToPersonalPack(context.Background(), sc, mxc, info)
			} else {
				err = a.matrix.SaveEmojiToPersonalPack(context.Background(), sc, mxc)
			}
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errText.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.saveEmojiTarget.Set(nil)
				if isSticker {
					a.showToast(locales.ModalSavedStickerPack(cx))
				} else {
					a.showToast(locales.ModalSavedEmojiPack(cx, sc))
				}
			})
		}()
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.saveEmojiTarget.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.ReactionSavePersonalPack(cx) },
		Width:     380,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 12},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        12,
						},
						Children: []core.Node{
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:          core.Pt(40),
										Height:         core.Pt(40),
										CornerRadius:   10,
										Background:     a.palette().Surface0,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									}
								},
								Children: []core.Node{
									preview.View(mediaViewSpec{
										Fit:   core.Contain,
										Style: core.Style{Width: core.Pt(30), Height: core.Pt(30)},
										Placeholder: func(*core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Image(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 18, Color: a.palette().Subtext1}
												},
											}
										},
									}),
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.ModalSaveEmojiDesc(cx) },
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   13,
										Color:      a.palette().Subtext0,
									}
								},
							},
						},
					},
					a.adwBoxedList(cx,
						a.adwEntryRowFunc(cx, func() string { return locales.ModalShortcodeLabel(cx) }, func() string { return "blobcat" }, shortcode, false, submit),
					),
					core.View{
						Style: core.Style{MinHeight: core.Pt(18)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return errText.Get() != "" },
								Then: func(*core.Scope) core.Node {
									return core.Text{
										ContentFunc: errText.Get,
										StyleFunc: func() core.Style {
											return core.Style{Color: a.palette().Red, FontSize: 12.5}
										},
									}
								},
							},
						},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			a.adwCompactButton(cx, func() string {
				if busy.Get() {
					return locales.DetailsSaving(cx)
				}
				return locales.ModalSave(cx)
			}, adwButtonSuggested, submit),
		},
	})
}
