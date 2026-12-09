// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/locales"
)

// exportDiagnostics collects app metadata, startup crash traces, and recent
// log segments into a zip archive off the engine goroutine, then prompts
// where to save it. cx must outlive the settings page (the root scope).
func (a *App) exportDiagnostics(cx *core.Scope) {
	if a.diagnosticsExporting == nil || a.diagnosticsExporting.Get() {
		return
	}
	a.diagnosticsExporting.Set(true)

	logsDir := a.dirs.Logs
	langPref := ""
	if a.language != nil {
		langPref = a.language.Get()
	}
	locale := cx.Env().Locale()
	crashes := append([]applog.Crash(nil), a.startupCrashes...)

	go func() {
		logs, err := applog.Segments(logsDir)
		var buf bytes.Buffer
		if err == nil {
			diag := applog.Diagnostics{
				Info: applog.DiagnosticsInfo{
					Version:    crychic.Version,
					Platform:   runtime.GOOS + "/" + runtime.GOARCH,
					Language:   langPref,
					Locale:     locale,
					ExportedAt: time.Now().UTC().Format(time.RFC3339),
				},
				Crashes: crashes,
				Logs:    logs,
			}
			err = diag.WriteZip(&buf)
		}
		cx.Post(func() {
			if err != nil {
				a.diagnosticsExporting.Set(false)
				a.showToast(locales.SettingsAboutExportFailed(cx, err.Error()))
				return
			}
			name := "crychic-diagnostics-" + time.Now().Format("20060102-150405") + ".zip"
			cx.SaveFile(core.SaveOptions{Name: name, Data: buf.Bytes()}, func(saved bool, path string, err error) {
				a.diagnosticsExporting.Set(false)
				switch {
				case err != nil:
					a.showToast(locales.SettingsAboutExportFailed(cx, err.Error()))
				case saved:
					a.showToast(locales.DlSavedToast(cx, filepath.Base(path)))
				}
			})
		})
	}()
}

// openLogsFolder opens the logs directory in the system file manager.
func (a *App) openLogsFolder(cx *core.Scope) {
	dir := a.dirs.Logs
	if dir == "" {
		a.showToast(locales.SettingsAboutOpenLogsUnavailable(cx))
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		a.showToast(locales.SettingsAboutOpenLogsFailed(cx, err.Error()))
		return
	}
	cx.OpenFile(core.SharedFile{Path: dir}, func(opened bool, err error) {
		switch {
		case err != nil:
			a.showToast(locales.SettingsAboutOpenLogsFailed(cx, err.Error()))
		case !opened:
			a.showToast(locales.SettingsAboutOpenLogsUnavailable(cx))
		}
	})
}

// diagState holds diagnostics export state and exitReport, the report the
// last launch left when it crashed or was killed, until the user saves or
// dismisses it. Transient toasts cover its toast.
type diagState struct {
	exitReport           *core.Signal[*applog.ExitReport]
	exitReportAtStart    *applog.ExitReport
	exitReportSaving     bool
	startupCrashes       []applog.Crash
	diagnosticsExporting *core.Signal[bool]
}
