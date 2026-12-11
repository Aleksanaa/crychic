// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/locales"
	"crychic/internal/profiling"
	"crychic/internal/uiprof"
)

// exportDiagnostics collects app metadata, startup crash traces, recent log
// segments, the last finished profile recording, and UI trace recordings
// into a zip archive off the engine goroutine, then prompts where to save
// it. cx must outlive the settings page (the root scope).
func (a *App) exportDiagnostics(cx *core.Scope) {
	if a.diagnosticsExporting == nil || a.diagnosticsExporting.Get() {
		return
	}
	a.diagnosticsExporting.Set(true)

	logsDir := a.dirs.Logs
	cacheDir := a.dirs.Cache
	langPref := ""
	if a.language != nil {
		langPref = a.language.Get()
	}
	locale := cx.Env().Locale()
	crashes := append([]applog.Crash(nil), a.startupCrashes...)
	capturedEnv := a.collectEnvironment(cx)

	// The recorder flushes every event, so the live trace file under
	// traces/ is complete up to the moment of export; no stop is needed.
	currentTrace := ""
	if a.prof != nil {
		currentTrace = a.prof.Path()
	}

	go func() {
		logs, err := applog.Segments(logsDir)
		var profiles, traces []string
		if err == nil && cacheDir != "" {
			profiles, err = profiling.LatestFiles(profiling.Dir(cacheDir))
		}
		if err == nil && cacheDir != "" {
			traces, err = uiprof.TraceFiles(cacheDir)
		}
		if err == nil && currentTrace != "" && !tracesContain(traces, currentTrace) {
			// Custom --trace-out path outside traces/: still export the live recording.
			traces = append(traces, currentTrace)
		}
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
				Crashes:  crashes,
				Logs:     logs,
				Profiles: profiles,
				Traces:   traces,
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
// tracesContain reports whether path (cleaned) is already in traces, so a
// custom --trace-out inside traces/ is not exported twice under one name.
func tracesContain(traces []string, path string) bool {
	for _, t := range traces {
		if filepath.Clean(t) == filepath.Clean(path) {
			return true
		}
	}
	return false
}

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

// profileState is the developer profile recording lifecycle.
type profileState int

const (
	profileIdle profileState = iota
	profileRecording
	profileSaving
)

// SetProfileRecording hands a recording started at launch to the App, so the
// developer settings can show and stop it. Call before Root.
func (a *App) SetProfileRecording(rec *profiling.Recorder) {
	a.profileMu.Lock()
	a.profileRec = rec
	a.profileMu.Unlock()
}

// StopProfileRecording stops the running recording, if any. main calls it
// on exit; it is safe to call more than once.
func (a *App) StopProfileRecording() error {
	a.profileMu.Lock()
	rec := a.profileRec
	a.profileRec = nil
	a.profileMu.Unlock()
	return rec.Stop()
}

// profileStartedAt is when the running recording began, or zero.
func (a *App) profileStartedAt() time.Time {
	a.profileMu.Lock()
	defer a.profileMu.Unlock()
	if a.profileRec == nil {
		return time.Time{}
	}
	return a.profileRec.Started()
}

// toggleProfileRecording starts a recording of profiling.AllKinds, or
// stops the running one off the engine goroutine because the final heap
// snapshot forces a garbage collection.
func (a *App) toggleProfileRecording(cx *core.Scope) {
	switch a.profileState.Get() {
	case profileIdle:
		if a.dirs.Cache == "" {
			a.showToast(locales.SettingsDevProfileUnavailable(cx))
			return
		}
		rec, err := profiling.Start(profiling.Dir(a.dirs.Cache), profiling.AllKinds)
		if err != nil {
			a.showToast(locales.SettingsDevProfileFailed(cx, err.Error()))
			return
		}
		a.SetProfileRecording(rec)
		a.profileState.Set(profileRecording)
	case profileRecording:
		a.profileState.Set(profileSaving)
		go func() {
			err := a.StopProfileRecording()
			cx.Post(func() {
				a.profileState.Set(profileIdle)
				if err != nil {
					a.showToast(locales.SettingsDevProfileFailed(cx, err.Error()))
					return
				}
				a.showToast(locales.SettingsDevProfileSaved(cx))
			})
		}()
	}
}

// profileBanner is a top-center accent pill shown while a profile is
// recording, so the run is visibly not in its normal state. Pressing it opens Developer
// settings, where the recording can be stopped.
func (a *App) profileBanner(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.profileState != nil && a.profileState.Get() != profileIdle },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Position:       core.Absolute,
					Top:            core.Pt(0),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					PointerEvents:  core.PointerEventsNone,
				},
				Children: []core.Node{
					core.View{
						OnPress:       func(core.PressEvent) { a.openSettingsTab("development") },
						PointerEvents: core.PointerEventsOn,
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Background:   p.Blue,
								Cursor:       core.CursorPointer,
								CornerRadius: 999,
								Padding:      edgesXY(14, 6),
								Margin:       core.Edges{Top: 12},
								Direction:    core.Row,
								AlignItems:   core.AlignCenter,
								Gap:          8,
								Hover:        &core.Style{Background: p.Lavender},
							}
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CircleDot(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.palette().AccentFG}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.ProfileBanner(cx) },
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().AccentFG,
										FontSize:   13,
										FontWeight: core.FontWeightMedium,
									}
								},
							},
						},
					},
				},
			}
		},
	}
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
	profileState         *core.Signal[profileState]
	profileMu            sync.Mutex
	profileRec           *profiling.Recorder
}
