// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/matrix"
)

// deviceCodeStep shows the code the user approves on another device while the
// login waits for that approval.
func (a *App) deviceCodeStep(cx *core.Scope, code matrix.DeviceCode, onCancel func()) core.Node {
	return a.verificationStep(cx, "Log In with Another Device", 24,
		func() string { return "Scan the code, or open the link and enter the code." },
		core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Gap: 12},
			Children: []core.Node{
				a.qrCodeView([]byte(code.ApprovalURL), "Login code", 200),
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						core.Text{
							Content:    code.UserCode,
							Selectable: core.SelectableOn,
							StyleFunc: func() core.Style {
								return core.Style{FontFamily: core.FontMonospace, FontSize: 22, FontWeight: core.FontWeightBold, Color: a.palette().Text}
							},
						},
						a.adwIconButton(cx, lucide.Copy, "Copy code", nil, func() {
							cx.SetClipboard(code.UserCode)
							a.showToast("Copied code")
						}),
					},
				},
				core.View{
					Tooltip: a.tooltip("Open in browser"),
					OnPress: func(core.PressEvent) { cx.OpenURL(code.VerificationURI, nil) },
					Style:   core.Style{Cursor: core.CursorPointer},
					Children: []core.Node{
						core.Text{
							Content: code.VerificationURI,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13.5, Color: a.palette().Blue, TextDecoration: core.TextDecorationUnderline, TextAlign: core.TextAlignCenter}
							},
						},
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Margin: core.Edges{Top: 4}},
					Children: []core.Node{
						nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }},
						core.Text{
							Content: "Waiting for approval",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, Color: a.palette().Subtext0}
							},
						},
					},
				},
			},
		},
		a.adwPillButton(cx, func() string { return "Open on This Device" }, adwButtonRegular, func() {
			cx.OpenURL(code.ApprovalURL, nil)
		}),
		a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonFlat, onCancel),
	)
}
