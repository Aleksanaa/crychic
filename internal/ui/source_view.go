// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "github.com/nsgo-dev/nsgo/core"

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
