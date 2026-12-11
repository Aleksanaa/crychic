// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
)

func (s *settingsState) developmentPage(pageCx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
		Children: []core.Node{
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsDevGroupTools(pageCx) }, nil,
				s.app.adwSwitchRowFunc(
					pageCx,
					func() string { return locales.SettingsDevShowMessageProperties(pageCx) },
					nil,
					s.app.showMessageProperties.Get,
					nil,
					s.app.setShowMessageProperties,
				),
				s.app.adwActionRowFunc(
					pageCx,
					func() string {
						if s.app.diagnosticState.Get() == diagnosticOff {
							return locales.SettingsDevDiagnosticEnter(pageCx)
						}
						return locales.SettingsDevDiagnosticLeave(pageCx)
					},
					func() string {
						switch s.app.diagnosticState.Get() {
						case diagnosticOn:
							return locales.SettingsDevDiagnosticActive(pageCx, locales.TimeShort(pageCx, s.app.diagnosticSince.Local()))
						case diagnosticLeaving:
							return locales.SettingsDevDiagnosticExporting(pageCx)
						}
						return locales.SettingsDevDiagnosticDesc(pageCx)
					},
					core.Show{
						When: func() bool { return s.app.diagnosticState.Get() == diagnosticLeaving },
						Then: func(pageCx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
						},
						Else: func(pageCx *core.Scope) core.Node {
							return adwRowTrailingIcon(core.Icon{
								SVG: lucide.RotateCw(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 15, Color: s.app.palette().Subtext1}
								},
							})
						},
					},
					func() {
						if s.app.diagnosticState.Get() == diagnosticOff {
							s.app.restartInDiagnosticMode(s.cx)
							return
						}
						s.app.restartInNormalMode(s.cx)
					},
				),
			),
			s.app.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsAboutGroupDiagnostics(pageCx) }, nil,
				s.app.adwActionRowFunc(
					pageCx,
					func() string { return locales.SettingsAboutCopyEnvironment(pageCx) },
					func() string { return locales.SettingsAboutCopyEnvironmentDesc(pageCx) },
					adwRowTrailingIcon(core.Icon{
						SVG: lucide.Copy(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: s.app.palette().Subtext1}
						},
					}),
					func() { s.app.copyEnvironmentInfo(s.cx) },
				),
				s.app.adwActionRowFunc(
					pageCx,
					func() string { return locales.SettingsAboutExportDiagnostics(pageCx) },
					func() string { return locales.SettingsAboutExportDiagnosticsDesc(pageCx) },
					core.Show{
						When: s.app.diagnosticsExporting.Get,
						Then: func(pageCx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
						},
						Else: func(pageCx *core.Scope) core.Node {
							return adwRowTrailingIcon(core.Icon{
								SVG: lucide.ChevronRight(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 15, Color: s.app.palette().Subtext1}
								},
							})
						},
					},
					func() { s.app.exportDiagnostics(s.cx, nil) },
				),
				s.app.adwActionRowFunc(
					pageCx,
					func() string { return locales.SettingsAboutOpenLogs(pageCx) },
					func() string { return locales.SettingsAboutOpenLogsDesc(pageCx) },
					adwRowTrailingIcon(core.Icon{
						SVG: lucide.FolderOpen(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 15, Color: s.app.palette().Subtext1}
						},
					}),
					func() { s.app.openLogsFolder(s.cx) },
				),
			),
		},
	}
}
