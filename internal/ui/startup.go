// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

const (
	startupPending       = "pending"
	startupProgressDelay = 200 * time.Millisecond
)

// SetStartupPending holds the app on its window background until startup completes or progress is shown. Call it before Root.
func (a *App) SetStartupPending() {
	a.startupMode = startupPending
}

func (a *App) startupView(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:       1,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(32),
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{AlignItems: core.AlignCenter, Gap: 14, Width: core.Pct(100), MaxWidth: core.Pt(420)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Height: core.Pt(32), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.startupState.Get() == "loading" },
								Then: func(*core.Scope) core.Node {
									return nsui.Spinner{Size: 28, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string {
							if a.startupState.Get() == "loading" {
								return locales.StartupUnlocking(cx)
							}
							return locales.StartupUnlockFailed(cx)
						},
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 18, FontWeight: core.FontWeightBold, Color: a.palette().Text}
						},
					},
					core.View{
						Style: core.Style{MinHeight: core.Pt(80), AlignItems: core.AlignCenter, Gap: 14},
						Children: []core.Node{
							core.Show{
								When: func() bool { return a.startupState.Get() == "error" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										core.Text{
											ContentFunc: func() string { return locales.StartupUnlockFailedDesc(cx) },
											StyleFunc:   func() core.Style { return core.Style{FontSize: 13.5, Color: a.palette().Subtext0} },
										},
										nsui.Button{
											TextFunc: func() string { return locales.CommonRetry(cx) },
											OnPress:  a.startupRetry,
											Style:    core.Style{Height: core.Pt(34), Padding: edgesXY(16, 0), CornerRadius: 8},
										},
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
