// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
)

func (s *settingsState) storagePage(cx *core.Scope) core.Node {
	cachePresets := []int{256, 512, 1024, 2048, 4096}
	cacheOpts := make([]adwToggleOption, 0, len(cachePresets))
	for _, preset := range cachePresets {
		mb := preset
		cacheOpts = append(cacheOpts, adwToggleOption{
			Label:  s.formatCacheLimit(mb),
			Active: func() bool { return s.app.mediaCacheMB.Get() == mb },
			OnPress: func() {
				if s.app.mediaCacheMB.Get() != mb {
					s.app.setMediaCacheMB(mb)
					s.refreshStats()
				}
			},
		})
	}
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsStorageGroupCache(cx) }, nil,
				core.View{
					Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.SettingsStorageCacheLimit(cx) },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: s.app.palette().Text}
									},
								},
								core.Text{
									ContentFunc: func() string { return s.formatCacheLimit(s.app.mediaCacheMB.Get()) },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 12, Color: s.app.palette().Subtext0}
									},
								},
							},
						},
						s.app.adwToggleGroup(cx, cacheOpts...),
					},
				},
				s.app.adwActionRowFunc(
					cx,
					func() string { return locales.SettingsStorageCachedMedia(cx) },
					s.cacheInfoText,
					s.app.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonDestructive, func() {
						if s.app.matrix != nil {
							go func() {
								_ = s.app.matrix.ClearMediaCache(context.Background())
								s.refreshStats()
								s.cx.Post(func() { s.app.showToast(locales.SettingsStorageCacheCleared(cx)) })
							}()
						}
					}),
					nil,
				),
			),
		},
	}
}
