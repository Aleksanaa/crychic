// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"archive/zip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/applog"
	"crychic/internal/config"
)

const lastExitText = "text:Crychic closed unexpectedly last time"

func exitReportApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	seg := filepath.Join(t.TempDir(), "crychic-20261209T100000.000Z-000000.log")
	if err := os.WriteFile(seg, []byte("{\"message\":\"last words\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := NewApp(config.Dirs{Config: t.TempDir()}, config.NewPrefsStore("", config.DefaultPreferences()), loggedInStoreForI18nTest())
	a.SetExitReport(applog.ExitReport{
		Crashes: []applog.Crash{{Time: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC), Text: []byte("panic: boom")}},
		Logs:    []string{seg},
	})
	return a, nsgotest.Start(t, a.Root, nsgotest.Size(960, 680))
}

func TestExitReportToastStaysUnderTransientToasts(t *testing.T) {
	a, app := exitReportApp(t)
	app.Find(lastExitText)

	app.Post(func() { a.toastText.Set("Copied") })
	app.Advance(0)
	app.Find("text:Copied")
	if app.Exists(lastExitText) {
		t.Fatal("exit report toast shown under a transient toast")
	}

	app.Post(func() { a.toastText.Set("") })
	app.Advance(0)
	app.Find(lastExitText)

	app.Press("label:Close")
	app.Advance(0)
	if app.Exists(lastExitText) {
		t.Fatal("exit report toast still shown after Close")
	}
}

func TestExitReportToastSavesZip(t *testing.T) {
	_, app := exitReportApp(t)
	out := filepath.Join(t.TempDir(), "report.zip")
	var suggested string
	app.SaveFile = func(r nsgotest.FileSave) string {
		suggested = r.Name
		return out
	}

	app.Press("text:Save Report…")
	app.WaitForGone(lastExitText, 5*time.Second)

	if !strings.HasPrefix(suggested, "crychic-report-") || !strings.HasSuffix(suggested, ".zip") {
		t.Fatalf("suggested name = %q", suggested)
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
	want := "crash-20261209T100000Z-0.txt logs/crychic-20261209T100000.000Z-000000.log"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("zip entries = %q, want %q", got, want)
	}
	app.Find("text:Saved report.zip")
}
