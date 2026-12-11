// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic"
	"crychic/internal/applog"
	"crychic/internal/config"
	"crychic/internal/profiling"
	"crychic/internal/uiprof"
)

func TestAboutExportDiagnosticsIncludesInfoLogsTracesAndStartupCrashes(t *testing.T) {
	logsDir := t.TempDir()
	cacheDir := t.TempDir()
	rec, err := profiling.Start(profiling.Dir(cacheDir), []profiling.Kind{profiling.Goroutine})
	if err != nil {
		t.Fatal(err)
	}
	if err := rec.Stop(); err != nil {
		t.Fatal(err)
	}
	seg1 := filepath.Join(logsDir, "crychic-20261209T090000.000Z-000000.log")
	seg2 := filepath.Join(logsDir, "crychic-20261209T100000.000Z-000000.log")
	if err := os.WriteFile(seg1, []byte(`{"message":"first"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(seg2, []byte(`{"message":"second"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// A previous run's trace and the live trace (still open during export).
	prevTrace := filepath.Join(uiprof.Dir(cacheDir), "trace-20261209T080000.jsonl")
	if err := os.MkdirAll(filepath.Dir(prevTrace), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prevTrace, []byte("{\"event\":\"x\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	prof, err := uiprof.Open(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = prof.Close() })

	prefs := developerPrefs()
	prefs.Language = "en"
	a := NewApp(config.Dirs{Config: t.TempDir(), Logs: logsDir, Cache: cacheDir}, config.NewPrefsStore("", prefs), loggedInStoreForI18nTest())
	a.SetProfiler(prof)
	a.SetExitReport(applog.ExitReport{
		Crashes: []applog.Crash{{Time: time.Date(2026, 12, 9, 9, 30, 0, 0, time.UTC), Text: []byte("panic: crash")}},
		Logs:    []string{seg1},
	})

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	// Dismiss the startup crash toast first; diagnostics export must still include the crash trace.
	app.Find(lastExitText)
	app.Press("label:Close")
	app.Advance(0)
	if app.Exists(lastExitText) {
		t.Fatal("exit report toast still shown after Close")
	}

	a.openSettingsTab("about")
	app.Advance(0)
	app.Find("text:" + crychic.Version)
	if app.Exists("text:Export Diagnostics…") {
		t.Fatal("Export Diagnostics should live on Development tab, not About")
	}

	a.openSettingsTab("development")
	app.Advance(0)

	out := filepath.Join(t.TempDir(), "diag.zip")
	var suggested string
	app.SaveFile = func(r nsgotest.FileSave) string {
		suggested = r.Name
		return out
	}

	app.Press("text:Export Diagnostics…")
	app.WaitFor("text:Saved diag.zip", 5*time.Second)

	if !strings.HasPrefix(suggested, "crychic-diagnostics-") || !strings.HasSuffix(suggested, ".zip") {
		t.Fatalf("suggested name = %q", suggested)
	}

	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatalf("saved file is not a zip: %v", err)
	}
	defer zr.Close()

	got := map[string]string{}
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
	}

	var info applog.DiagnosticsInfo
	if err := json.Unmarshal([]byte(got["info.json"]), &info); err != nil {
		t.Fatalf("unmarshal info.json: %v", err)
	}
	if info.Version != crychic.Version {
		t.Fatalf("info.Version = %q, want %q", info.Version, crychic.Version)
	}
	if want := runtime.GOOS + "/" + runtime.GOARCH; info.Platform != want {
		t.Fatalf("info.Platform = %q, want %q", info.Platform, want)
	}
	if info.Language != "en" || info.Locale != "en" {
		t.Fatalf("info locales = %q / %q", info.Language, info.Locale)
	}
	if _, err := time.Parse(time.RFC3339, info.ExportedAt); err != nil {
		t.Fatalf("info.ExportedAt = %q: %v", info.ExportedAt, err)
	}
	if got["crash-20261209T093000Z-0.txt"] != "panic: crash" {
		t.Fatalf("crash entry = %q", got["crash-20261209T093000Z-0.txt"])
	}
	if got["logs/"+filepath.Base(seg1)] != `{"message":"first"}`+"\n" {
		t.Fatalf("seg1 = %q", got["logs/"+filepath.Base(seg1)])
	}
	if got["logs/"+filepath.Base(seg2)] != `{"message":"second"}`+"\n" {
		t.Fatalf("seg2 = %q", got["logs/"+filepath.Base(seg2)])
	}
	if got["profiles/goroutine.pprof"] == "" || got["profiles/meta.json"] == "" {
		t.Fatal("profiles/goroutine.pprof or meta.json missing from the archive")
	}
	if got["traces/trace-20261209T080000.jsonl"] != "{\"event\":\"x\"}\n" {
		t.Fatalf("prev trace = %q", got["traces/trace-20261209T080000.jsonl"])
	}
	live := "traces/" + filepath.Base(prof.Path())
	if got[live] == "" || !strings.Contains(got[live], "session.start") {
		t.Fatalf("live trace entry %q = %q, want session.start event", live, got[live])
	}
	if _, ok := got["traces/latest.jsonl"]; ok {
		t.Fatal("latest.jsonl symlink must not be exported")
	}
	if info.Environment == nil {
		t.Fatal("info.Environment is nil, want environment report in info.json")
	}
	if info.Environment.App.Version != crychic.Version {
		t.Fatalf("info.Environment.App.Version = %q, want %q", info.Environment.App.Version, crychic.Version)
	}
}

func TestAboutCopyEnvironmentInfo(t *testing.T) {
	a := NewApp(config.Dirs{Config: t.TempDir()}, config.NewPrefsStore("", developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))

	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Copy Environment Info")
	app.Advance(0)

	if !strings.Contains(app.Clipboard, "App: Crychic") {
		t.Fatalf("clipboard = %q, want environment report", app.Clipboard)
	}
	if !strings.Contains(app.Clipboard, "Libraries:") && !strings.Contains(app.Clipboard, "Runtime:") {
		t.Fatalf("clipboard missing Libraries/Runtime:\n%s", app.Clipboard)
	}
	app.Settle()
	if !app.Exists("text:Environment info copied") {
		t.Fatalf("expected Environment info copied toast, clipboard: %q", app.Clipboard)
	}
}

func TestAboutOpenLogsFolder(t *testing.T) {
	logsDir := t.TempDir()
	a := NewApp(config.Dirs{Config: t.TempDir(), Logs: logsDir}, config.NewPrefsStore("", developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Open Logs Folder")
	app.Settle()

	if len(app.OpenedFiles) != 1 {
		t.Fatalf("OpenedFiles = %v, want 1 entry", app.OpenedFiles)
	}
	if app.OpenedFiles[0].Path != logsDir || app.OpenedFiles[0].MIME != "inode/directory" {
		t.Fatalf("opened = %+v, want dir %q", app.OpenedFiles[0], logsDir)
	}
}

// linuxDesktop runs a test as a desktop app, where restarting is available.
var linuxDesktop = nsgotest.Environment(core.Environment{OS: core.OSLinux, Locale: "en-US"})

func TestDiagnosticModeRestartRequestsDiagnosticLaunch(t *testing.T) {
	dataDir := t.TempDir()
	a := NewApp(config.Dirs{Config: t.TempDir(), Data: dataDir}, config.NewPrefsStore("", developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), linuxDesktop)

	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Restart in Diagnostic Mode")
	app.Advance(0)
	if app.Restarts != 1 {
		t.Fatalf("restarts = %d, want 1", app.Restarts)
	}
	if got, err := config.TakeDiagnosticLaunch(dataDir); !got || err != nil {
		t.Fatalf("diagnostic launch requested = %v, %v", got, err)
	}
}

func TestDiagnosticModeUnavailable(t *testing.T) {
	a := NewApp(config.Dirs{Config: t.TempDir()}, config.NewPrefsStore("", developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))

	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Restart in Diagnostic Mode")
	app.Advance(0)
	app.Find("text:Diagnostic mode is unavailable")
	if app.Restarts != 0 {
		t.Fatalf("restarts = %d, want 0", app.Restarts)
	}
}

func TestDiagnosticModeLeaveExportsThenRestarts(t *testing.T) {
	cacheDir := t.TempDir()
	rec, err := profiling.Start(profiling.Dir(cacheDir), []profiling.Kind{profiling.Goroutine})
	if err != nil {
		t.Fatal(err)
	}
	a := NewApp(config.Dirs{Config: t.TempDir(), Logs: t.TempDir(), Cache: cacheDir}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	a.SetDiagnosticMode(rec)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), linuxDesktop)
	app.Find("text:Diagnostic mode")
	if !a.developerMode.GetUntracked() || !a.prefsStore.Get().DeveloperMode {
		t.Fatal("diagnostic mode launch did not turn on developer mode")
	}

	out := filepath.Join(t.TempDir(), "diag.zip")
	app.SaveFile = func(nsgotest.FileSave) string { return out }
	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Restart in Normal Mode")
	deadline := time.Now().Add(5 * time.Second)
	for app.Restarts == 0 {
		if time.Now().After(deadline) {
			t.Fatal("did not restart after export")
		}
		time.Sleep(10 * time.Millisecond)
		app.Advance(0)
	}
	zr, err := zip.OpenReader(out)
	if err != nil {
		t.Fatalf("saved file is not a zip: %v", err)
	}
	defer zr.Close()
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if !slices.Contains(names, "profiles/goroutine.pprof") {
		t.Fatalf("exported %v, want the stopped profile", names)
	}
}

func TestAboutOpenLogsFolderUnavailable(t *testing.T) {
	a := NewApp(config.Dirs{Config: t.TempDir()}, config.NewPrefsStore("", developerPrefs()), loggedInStoreForI18nTest())
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))

	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("text:Open Logs Folder")
	app.WaitFor("text:Logs folder is unavailable", 5*time.Second)

	if len(app.OpenedFiles) != 0 {
		t.Fatalf("OpenedFiles = %v, want empty", app.OpenedFiles)
	}
}
