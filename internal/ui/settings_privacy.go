// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

func (s *settingsState) privacyPage(pageCx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.roomKeysGroup(pageCx),
			s.securityStatusGroup(pageCx),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupActivity(pageCx) }, nil,
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyPrivateReadReceipts(pageCx) },
					func() string { return locales.SettingsPrivacyPrivateReadReceiptsDesc(pageCx) },
					s.app.privateReadReceipts.Get,
					nil,
					s.app.setPrivateReadReceipts,
				),
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyTypingNotifications(pageCx) },
					func() string { return locales.SettingsPrivacyTypingNotificationsDesc(pageCx) },
					func() bool { return !s.app.disableTypingNotifications.Get() },
					nil,
					s.app.setSendTypingNotifications,
				),
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupMedia(pageCx) }, nil,
				s.app.mediaPreviewSettingRows(pageCx, s.accountSnapshot)...,
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupLinks(pageCx) }, nil,
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyURLPreviews(pageCx) },
					func() string {
						if !s.app.previewURLEnabled.Get() {
							return locales.SettingsPrivacyURLPreviewsUnavailable(pageCx)
						}
						return locales.SettingsPrivacyURLPreviewsDesc(pageCx)
					},
					func() bool { return s.app.previewURLEnabled.Get() && !s.app.disableURLPreviews.Get() },
					func() bool { return !s.app.previewURLEnabled.Get() },
					s.app.setURLPreviews,
				),
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyURLPreviewsEncrypted(pageCx) },
					func() string { return locales.SettingsPrivacyURLPreviewsEncryptedDesc(pageCx) },
					func() bool {
						return s.app.previewURLEnabled.Get() && !s.app.disableURLPreviews.Get() && s.app.urlPreviewsInEncrypted.Get()
					},
					func() bool { return !s.app.previewURLEnabled.Get() || s.app.disableURLPreviews.Get() },
					s.app.setURLPreviewsInEncrypted,
				),
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupInvites(pageCx) }, nil,
				s.app.adwActionRowFunc(
					pageCx,
					func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
					func() string { return locales.SettingsPrivacyBlockInvitesDesc(pageCx) },
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        8,
							FlexShrink: core.NoShrink,
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(16),
									Height:         core.Pt(16),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									FlexShrink:     core.NoShrink,
								},
								Children: []core.Node{
									core.Show{
										When: s.savingBlockInvites.Get,
										Then: func(pageCx *core.Scope) core.Node {
											return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }}
										},
									},
								},
							},
							s.app.adwSwitch(
								pageCx,
								func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
								s.blockInvitesValue,
								s.savingBlockInvites.Get,
								s.setBlockInvites,
							),
						},
					},
					nil,
				),
			),
			s.app.ignoredUsersGroup(pageCx),
		},
	}
}
