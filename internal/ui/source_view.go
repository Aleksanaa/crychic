// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

// sourceDoc is raw protocol data shown in the source dialog.
type sourceDoc struct {
	Title string
	Body  string
}

func (a *App) openSource(title, body string) {
	a.sourceDoc.Set(&sourceDoc{Title: title, Body: body})
}

func (a *App) sourceDialog(cx *core.Scope) core.Node {
	field := func(get func(*sourceDoc) string) func() string {
		return func() string {
			if d := a.sourceDoc.Get(); d != nil {
				return get(d)
			}
			return ""
		}
	}
	title := field(func(d *sourceDoc) string { return d.Title })
	body := field(func(d *sourceDoc) string { return d.Body })
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return a.sourceDoc.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				a.sourceDoc.Set(nil)
			}
		},
		TitleFunc: title,
		Width:     580,
		Height:    560,
		Body: []core.Node{
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style:    core.Style{Padding: core.Edges{Left: 16, Top: 14, Right: 16, Bottom: 16}},
						Children: []core.Node{a.jsonSourceBlock(body)},
					},
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.ModalCopySource(cx) }, adwButtonRegular, func() {
				cx.SetClipboard(body())
				a.showToast(locales.SourceCopied(cx))
			}),
			a.adwCompactButton(cx, func() string { return locales.CommonClose(cx) }, adwButtonSuggested, func() { a.sourceDoc.Set(nil) }),
		},
	})
}

// jsonSourceBlock shows pretty-printed JSON in a selectable monospace card
// that scrolls sideways instead of wrapping long lines.
func (a *App) jsonSourceBlock(content func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				CornerRadius: 10,
				Background:   p.CardBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Overflow:     core.Hidden,
			}
		},
		Children: []core.Node{
			core.Scroll{
				Horizontal: true,
				Style:      core.Style{Width: core.Pct(100)},
				Children: []core.Node{
					core.View{
						Selectable: true,
						Style:      core.Style{Padding: core.All(12), FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Text{
								ContentFunc: content,
								Selectable:  core.SelectableOn,
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										FontFamily:     "monospace",
										FontSize:       12,
										LineHeight:     18,
										Color:          p.Text,
										SelectionColor: p.SelectionBG,
									}
								},
							},
						},
					},
				},
			},
		},
	}
}
