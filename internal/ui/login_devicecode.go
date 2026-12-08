// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// deviceCodeStep shows the code the user approves on another device while the
// login waits for that approval.
func (a *App) deviceCodeStep(cx *core.Scope, code matrix.DeviceCode, onCancel func()) core.Node {
	return a.verificationStep(cx, func() string { return locales.LoginWithAnotherDevice(cx) }, 24,
		func() string { return locales.LoginDeviceCodeDesc(cx) },
		core.View{
			Style: core.Style{AlignItems: core.AlignCenter, Gap: 12},
			Children: []core.Node{
				a.qrCodeView(cx, []byte(code.ApprovalURL), func() string { return locales.LoginDeviceCodeQRLabel(cx) }, 200),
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
						a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.LoginCopyCode(cx) }, nil, func() {
							cx.SetClipboard(code.UserCode)
							a.showToast(locales.LoginCopiedCode(cx))
						}),
					},
				},
				core.View{
					Tooltip: a.tooltipFunc(func() string { return locales.LoginOpenInBrowser(cx) }),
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
							ContentFunc: func() string { return locales.LoginWaitingApproval(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 12.5, Color: a.palette().Subtext0}
							},
						},
					},
				},
			},
		},
		a.adwPillButton(cx, func() string { return locales.LoginOpenOnThisDevice(cx) }, adwButtonRegular, func() {
			cx.OpenURL(code.ApprovalURL, nil)
		}),
		a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, onCancel),
	)
}
