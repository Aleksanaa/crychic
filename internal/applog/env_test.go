// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
)

func TestParseDirectRequires(t *testing.T) {
	sample := `module crychic

go 1.27.4

require (
	github.com/ebitengine/purego v0.11.3
	github.com/liustack/sqlite v0.5.0 // comment
	github.com/nsgo-dev/nsgo v0.5.1
)

require (
	github.com/mattn/go-sqlite3 v1.14.53 // indirect
	golang.org/x/sys v0.50.0 //indirect
)

require example.com/single v1.2.3
require example.com/single-indirect v0.1.0 // indirect
`

	got := parseDirectRequires(sample)
	for _, want := range []string{
		"github.com/ebitengine/purego",
		"github.com/liustack/sqlite",
		"github.com/nsgo-dev/nsgo",
		"example.com/single",
	} {
		if !got[want] {
			t.Errorf("direct[%q] = false, want true", want)
		}
	}
	for _, unwanted := range []string{
		"github.com/mattn/go-sqlite3",
		"golang.org/x/sys",
		"example.com/single-indirect",
	} {
		if got[unwanted] {
			t.Errorf("direct[%q] = true, want false", unwanted)
		}
	}
}

func TestResolveBuildDetailsFiltersDirectAndReplace(t *testing.T) {
	goMod := `module crychic

require (
	github.com/nsgo-dev/nsgo v0.5.1
	github.com/rs/zerolog v1.35.1
)

require (
	golang.org/x/sys v0.50.0 // indirect
	example.com/replaced-indirect v0.1.0 // indirect
)
`
	fake := &debug.BuildInfo{
		GoVersion: "go1.27.4",
		Settings: []debug.BuildSetting{
			{Key: "-tags", Value: "goolm,sqlite_fts5"},
			{Key: "CGO_ENABLED", Value: "0"},
		},
		Deps: []*debug.Module{
			{Path: "golang.org/x/sys", Version: "v0.50.0"},
			{Path: "github.com/rs/zerolog", Version: "v1.35.1"},
			{
				Path:    "github.com/nsgo-dev/nsgo",
				Version: "v0.5.1",
				Replace: &debug.Module{Path: "github.com/crychic-dev/nsgo", Version: "v0.0.0-20261210"},
			},
			{
				Path:    "example.com/replaced-indirect",
				Version: "v0.1.0",
				Replace: &debug.Module{Path: "example.com/fork", Version: "v0.2.0"},
			},
		},
	}

	goVer, tags, cgo, deps := resolveBuildDetails(goMod, func() (*debug.BuildInfo, bool) { return fake, true })
	if goVer != "go1.27.4" || tags != "goolm,sqlite_fts5" || cgo != "0" {
		t.Fatalf("build meta = %q %q %q", goVer, tags, cgo)
	}
	if len(deps) != 3 {
		t.Fatalf("len(deps) = %d, want 3: %+v", len(deps), deps)
	}
	if deps[0].Path != "example.com/replaced-indirect" || deps[0].ReplacePath != "example.com/fork" {
		t.Fatalf("deps[0] = %+v", deps[0])
	}
	if deps[1].Path != "github.com/nsgo-dev/nsgo" || deps[1].ReplacePath != "github.com/crychic-dev/nsgo" {
		t.Fatalf("deps[1] = %+v", deps[1])
	}
	if deps[2].Path != "github.com/rs/zerolog" || deps[2].ReplacePath != "" {
		t.Fatalf("deps[2] = %+v", deps[2])
	}
}

func TestSanitizeDeviceModel(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"To Be Filled By O.E.M.\x00\n", ""},
		{"System Product Name", ""},
		{"Default string", ""},
		{"ThinkPad X1 Carbon\x00", "ThinkPad X1 Carbon"},
	}
	for _, tc := range cases {
		if got := sanitizeDeviceModel(tc.in); got != tc.want {
			t.Errorf("sanitizeDeviceModel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestCollectEnvironmentAndFormatText(t *testing.T) {
	gpu := true
	dark := true
	report := CollectEnvironment(EnvironmentInput{
		AppName:       "Crychic",
		AppID:         "moe.aleksana.crychic",
		AppBuild:      "1",
		Development:   true,
		OS:            "linux",
		OSVersion:     "6.12",
		DeviceModel:   "To Be Filled By O.E.M.",
		CPUCores:      8,
		MemoryGiB:     32,
		DisplayServer: "wayland",
		SupportsGPU:   &gpu,
		PixelRatio:    1.5,
		WindowWidth:   1200,
		WindowHeight:  800,
		Displays: []DisplaySnapshot{
			{Width: 2560, Height: 1440, Scale: 1.5, RefreshRate: 144, Main: true, HDR: true},
		},
		Appearance:  "dark",
		ColorScheme: "catppuccin",
		Accent:      "blue",
		Dark:        &dark,
		Language:    "zh-Hans",
		Locale:      "zh-Hans",
	})

	if report.App.Platform != runtime.GOOS+"/"+runtime.GOARCH {
		t.Fatalf("Platform = %q", report.App.Platform)
	}
	if len(report.Dependencies) == 0 {
		t.Log("Dependencies empty under test runner (BuildInfo deps omitted in test binary)")
	}
	hasSQLite := false
	for _, lib := range report.RuntimeLibs {
		if lib.Name == "SQLite" && lib.Version != "" {
			hasSQLite = true
		}
	}
	if !hasSQLite {
		t.Fatalf("expected SQLite runtime library version, got %+v", report.RuntimeLibs)
	}
	if report.System.DeviceModel == "To Be Filled By O.E.M." {
		t.Fatalf("placeholder device model leaked: %q", report.System.DeviceModel)
	}

	txt := report.FormatText()
	for _, want := range []string{
		"App: Crychic",
		"Runtime:",
		"SQLite:",
		"System:",
		"display=wayland",
		"gpu=true, pixel_ratio=1.5, window=1200x800",
		"Display 1: 2560x1440@1.5x 144Hz [main] [hdr]",
		"UI: appearance=dark, scheme=catppuccin, accent=blue, dark=true, language=zh-Hans, locale=zh-Hans",
	} {
		if !strings.Contains(txt, want) {
			t.Errorf("FormatText() missing %q:\n%s", want, txt)
		}
	}
}

func TestDiagnosticsWriteZipWithEnvironment(t *testing.T) {
	report := CollectEnvironment(EnvironmentInput{AppName: "Crychic", Language: "en", Locale: "en"})
	diag := Diagnostics{
		Info: DiagnosticsInfo{
			Version:     report.App.Version,
			Platform:    report.App.Platform,
			Language:    "en",
			Locale:      "en",
			ExportedAt:  "2026-12-10T10:00:00Z",
			Environment: &report,
		},
	}
	var buf bytes.Buffer
	if err := diag.WriteZip(&buf); err != nil {
		t.Fatalf("WriteZip: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var rawInfo []byte
	for _, f := range zr.File {
		if f.Name == "info.json" {
			rc, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			var b bytes.Buffer
			_, _ = b.ReadFrom(rc)
			rc.Close()
			rawInfo = b.Bytes()
		}
	}
	var decoded DiagnosticsInfo
	if err := json.Unmarshal(rawInfo, &decoded); err != nil {
		t.Fatalf("unmarshal info.json: %v", err)
	}
	if decoded.Environment == nil || decoded.Environment.App.Platform != report.App.Platform {
		t.Fatalf("decoded.Environment = %+v", decoded.Environment)
	}
}
