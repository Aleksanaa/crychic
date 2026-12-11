// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"

	"crychic"
	"crychic/internal/locales"
)

func (s *settingsState) aboutPage(pageCx *core.Scope) core.Node {
	var commitRow core.Node
	if commit := crychic.Commit; commit != "" {
		var suffix core.Node
		var onPress func()
		if commitURL := crychic.CommitURL(commit); commitURL != "" {
			suffix = s.app.adwExternalLinkIcon()
			onPress = func() { pageCx.OpenURL(commitURL, nil) }
		}
		commitRow = s.app.adwMonoActionRowFunc(
			pageCx,
			func() string { return locales.SettingsAboutCommit(pageCx) },
			func() string { return commit },
			suffix,
			onPress,
		)
	}

	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.AppName(pageCx) }, nil,
				s.app.adwMonoActionRowFunc(
					pageCx,
					func() string { return locales.SettingsAboutVersion(pageCx) },
					func() string { return crychic.Version },
					nil,
					nil,
				),
				commitRow,
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsDevMode(pageCx) },
					func() string { return locales.SettingsDevModeDesc(pageCx) },
					s.app.developerMode.Get,
					nil,
					s.app.setDeveloperMode,
				),
			),
		},
	}
}
