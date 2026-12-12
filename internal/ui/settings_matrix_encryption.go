// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/state"
)

func (s *settingsState) showMatrixEncryption() bool {
	return s.activeSection() == "privacy" && s.matrixEncryptionOpen.Get()
}

func (s *settingsState) matrixEncryptionPage(cx *core.Scope) core.Node {
	chain := core.NewMemo(cx, func() state.MatrixTrustChain { return s.accountSnapshot().TrustChain })
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 4, MaxWidth: core.Pt(480), Width: core.Pct(100), AlignSelf: core.AlignCenter},
			Children: []core.Node{
				s.app.matrixTrustKey(cx, locales.SettingsSecurityMasterKey, func() id.Ed25519 { return chain.Get().MasterKey }),
				s.app.matrixTrustLink(cx, func() state.SignatureStatus { return chain.Get().SelfSigningSignature }),
				s.app.matrixTrustKey(cx, locales.SettingsSecuritySelfSigningKey, func() id.Ed25519 { return chain.Get().SelfSigningKey }),
				s.app.matrixTrustLink(cx, func() state.SignatureStatus { return chain.Get().DeviceSignature }),
				s.app.matrixTrustKey(cx, locales.SettingsSecurityDeviceKey, func() id.Ed25519 { return chain.Get().DeviceKey }),
				core.Show{
					When: func() bool { return chain.Get().MasterKeyChanged() },
					Then: func(cx *core.Scope) core.Node {
						return s.app.adwPreferencesGroupFunc(cx, nil, nil,
							s.app.adwActionRowFunc(cx, func() string { return locales.SettingsSecurityMasterKeyChanged(cx) }, func() string {
								if chain.Get().MasterKeyDeviceSignature == state.SignatureValid {
									return locales.SettingsSecurityNewMasterKeySigned(cx)
								}
								return locales.SettingsSecurityNewMasterKeyPending(cx)
							}, nil, nil),
							s.app.matrixTrustKeyRow(cx, locales.SettingsSecurityFirstMasterKey, func() id.Ed25519 { return chain.Get().FirstMasterKey }),
						)
					},
				},
			},
		}},
	}
}

func (a *App) matrixTrustKey(cx *core.Scope, title func(*core.Scope) string, key func() id.Ed25519) core.Node {
	return a.adwPreferencesGroupFunc(cx, nil, nil, a.matrixTrustKeyRow(cx, title, key))
}

func (a *App) matrixTrustKeyRow(cx *core.Scope, title func(*core.Scope) string, key func() id.Ed25519) core.Node {
	return a.adwActionRowFunc(cx, func() string { return title(cx) }, func() string {
		if value := key(); value != "" {
			return value.Fingerprint()
		}
		return locales.CommonUnavailable(cx)
	}, core.View{
		Style: core.Style{Width: core.Pt(32), Height: core.Pt(32), FlexShrink: core.NoShrink},
		Children: []core.Node{core.Show{
			When: func() bool { return key() != "" },
			Then: func(cx *core.Scope) core.Node {
				return a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsSecurityCopyFingerprint(cx, title(cx)) }, nil, func() {
					cx.SetClipboard(key().Fingerprint())
					a.showToast(locales.SettingsSecurityCopiedFingerprint(cx))
				})
			},
		}},
	}, nil)
}

func (a *App) matrixTrustLink(cx *core.Scope, status func() state.SignatureStatus) core.Node {
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Height: core.Pt(28), Padding: core.Edges{Left: 14}},
		Children: []core.Node{
			core.Icon{
				SVG:       lucide.ArrowDown(),
				StyleFunc: func() core.Style { return core.Style{FontSize: 14, Color: a.palette().Subtext1} },
			},
			core.Text{
				ContentFunc: func() string {
					switch status() {
					case state.SignatureValid:
						return locales.SettingsSecuritySignatureValid(cx)
					case state.SignatureMissing:
						return locales.SettingsSecuritySignatureMissing(cx)
					default:
						return locales.SettingsSecurityPending(cx)
					}
				},
				StyleFunc: func() core.Style { return core.Style{FontSize: 12, Color: a.palette().Subtext0} },
			},
		},
	}
}
