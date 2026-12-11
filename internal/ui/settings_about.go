// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"crychic"
	"crychic/internal/locales"
)

// devModeTaps is how many taps in a row on Version toggle developer mode.
const devModeTaps = 5

// devModeTapGap is the longest pause between taps that still continues a sequence.
const devModeTapGap = 2 * time.Second

// versionTapped counts taps on the Version row and toggles developer mode on
// every fifth tap in a row.
func (s *settingsState) versionTapped() {
	now := time.Now()
	if now.Sub(s.lastVersionTap) > devModeTapGap {
		s.versionTaps = 0
	}
	s.lastVersionTap = now
	s.versionTaps++
	if s.versionTaps < devModeTaps {
		return
	}
	s.versionTaps = 0
	on := !s.app.developerMode.GetUntracked()
	s.app.setDeveloperMode(on)
	if on {
		s.app.showToast(locales.SettingsDevModeOn(s.cx))
	} else {
		s.app.showToast(locales.SettingsDevModeOff(s.cx))
	}
}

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
					s.versionTapped,
				),
				commitRow,
			),
		},
	}
}
