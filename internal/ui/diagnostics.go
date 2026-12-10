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
	capturedEnv := a.collectEnvironment(cx)

	go func() {
		logs, err := applog.Segments(logsDir)
		var buf bytes.Buffer
		if err == nil {
			diag := applog.Diagnostics{
				Info: applog.DiagnosticsInfo{
					Version:     crychic.Version,
					Platform:    runtime.GOOS + "/" + runtime.GOARCH,
					Language:    langPref,
					Locale:      locale,
					ExportedAt:  time.Now().UTC().Format(time.RFC3339),
					Environment: &capturedEnv,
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

// collectEnvironment builds the sanitized environment report from the
// App's current UI signals and the platform environment. Values are read
// on the engine goroutine; the caller keeps the returned report.
func (a *App) collectEnvironment(cx *core.Scope) applog.EnvironmentReport {
	info := core.App()

	var langPref, appearance, scheme, accent string
	if a.language != nil {
		langPref = a.language.Get()
	}
	if a.appearance != nil {
		appearance = string(a.appearance.Get())
	}
	if a.colorScheme != nil {
		scheme = string(a.colorScheme.Get())
	}
	if a.accentColor != nil {
		accent = string(a.accentColor.Get())
	}

	var displays []applog.DisplaySnapshot
	for _, d := range cx.Env().Displays() {
		displays = append(displays, applog.DisplaySnapshot{
			Width:       int(pointToPx(d.Frame.Size.Width, d.Scale)),
			Height:      int(pointToPx(d.Frame.Size.Height, d.Scale)),
			Scale:       d.Scale,
			RefreshRate: d.RefreshRate,
			Main:        d.Main,
			HDR:         d.HDR,
		})
	}
	win := cx.Env().Window()

	gpuOK := cx.Env().SupportsGPU()
	dark := cx.Env().Dark()
	return applog.CollectEnvironment(applog.EnvironmentInput{
		AppName:       info.Name,
		AppID:         info.ID,
		AppBuild:      info.Build,
		Development:   info.Development,
		OS:            "",
		OSVersion:     "",
		DeviceModel:   cx.Env().DeviceModel(),
		CPUCores:      cx.Env().HardwareConcurrency(),
		MemoryGiB:     cx.Env().DeviceMemoryGB(),
		DisplayServer: cx.Env().DisplayServer(),
		SupportsGPU:   &gpuOK,
		PixelRatio:    cx.Env().PixelRatio(),
		WindowWidth:   int(pointToPx(win.Width, cx.Env().PixelRatio())),
		WindowHeight:  int(pointToPx(win.Height, cx.Env().PixelRatio())),
		Displays:      displays,
		Appearance:    appearance,
		ColorScheme:   scheme,
		Accent:        accent,
		Dark:          &dark,
		Language:      langPref,
		Locale:        cx.Env().Locale(),
	})
}

func pointToPx(pts core.Points, scale float32) float32 {
	if scale > 0 {
		return float32(pts) * scale
	}
	return float32(pts)
}

// copyEnvironmentInfo writes the sanitized environment report to the clipboard.
func (a *App) copyEnvironmentInfo(cx *core.Scope) {
	report := a.collectEnvironment(cx)
	cx.SetClipboard(report.FormatText())
	a.showToast(locales.SettingsAboutCopiedEnvironment(cx))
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
