// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package applog

import (
	"context"
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/liustack/sqlite"

	"crychic"
)

// AppBuildInfo holds application and Go toolchain build metadata.
type AppBuildInfo struct {
	Name        string `json:"name,omitempty"`
	ID          string `json:"id,omitempty"`
	Version     string `json:"version"`
	Build       string `json:"build,omitempty"`
	Commit      string `json:"commit,omitempty"`
	Development bool   `json:"development,omitempty"`
	GoVersion   string `json:"go_version"`
	Platform    string `json:"platform"`
	BuildTags   string `json:"build_tags,omitempty"`
	CGOEnabled  string `json:"cgo_enabled,omitempty"`
}

// ModuleDep describes a Go module dependency and its replacement if any.
type ModuleDep struct {
	Path           string `json:"path"`
	Version        string `json:"version"`
	ReplacePath    string `json:"replace_path,omitempty"`
	ReplaceVersion string `json:"replace_version,omitempty"`
}

// RuntimeLib describes a runtime library version detected in the process.
type RuntimeLib struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

// DisplaySnapshot describes a connected display without user-identifying names.
type DisplaySnapshot struct {
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	Scale       float32 `json:"scale,omitempty"`
	RefreshRate float64 `json:"refresh_rate,omitempty"`
	Main        bool    `json:"main,omitempty"`
	HDR         bool    `json:"hdr,omitempty"`
}

// SystemSnapshot holds sanitized OS, hardware, desktop, and display information.
type SystemSnapshot struct {
	OS            string            `json:"os,omitempty"`
	OSVersion     string            `json:"os_version,omitempty"`
	Distro        string            `json:"distro,omitempty"`
	Kernel        string            `json:"kernel,omitempty"`
	DeviceModel   string            `json:"device_model,omitempty"`
	CPUCores      int               `json:"cpu_cores,omitempty"`
	MemoryGiB     float32           `json:"memory_gib,omitempty"`
	Desktop       string            `json:"desktop,omitempty"`
	SessionType   string            `json:"session_type,omitempty"`
	DisplayServer string            `json:"display_server,omitempty"`
	GDKBackend    string            `json:"gdk_backend,omitempty"`
	GSKRenderer   string            `json:"gsk_renderer,omitempty"`
	SupportsGPU   *bool             `json:"supports_gpu,omitempty"`
	PixelRatio    float32           `json:"pixel_ratio,omitempty"`
	WindowWidth   int               `json:"window_width,omitempty"`
	WindowHeight  int               `json:"window_height,omitempty"`
	Displays      []DisplaySnapshot `json:"displays,omitempty"`
}

// UISnapshot holds UI appearance and localization preferences.
type UISnapshot struct {
	Appearance  string `json:"appearance,omitempty"`
	ColorScheme string `json:"color_scheme,omitempty"`
	Accent      string `json:"accent,omitempty"`
	Dark        *bool  `json:"dark,omitempty"`
	Language    string `json:"language,omitempty"`
	Locale      string `json:"locale,omitempty"`
}

// EnvironmentReport is a sanitized snapshot of app, library, and system state
// suitable for issue reports and diagnostics exports.
type EnvironmentReport struct {
	App          AppBuildInfo   `json:"app"`
	Dependencies []ModuleDep    `json:"dependencies,omitempty"`
	RuntimeLibs  []RuntimeLib   `json:"runtime_libs,omitempty"`
	System       SystemSnapshot `json:"system"`
	UI           UISnapshot     `json:"ui,omitempty"`
}

// EnvironmentInput supplies runtime UI and platform values known to the caller.
type EnvironmentInput struct {
	AppName       string
	AppID         string
	AppBuild      string
	Development   bool
	OS            string
	OSVersion     string
	DeviceModel   string
	CPUCores      int
	MemoryGiB     float32
	DisplayServer string
	SupportsGPU   *bool
	PixelRatio    float32
	WindowWidth   int
	WindowHeight  int
	Displays      []DisplaySnapshot
	Appearance    string
	ColorScheme   string
	Accent        string
	Dark          *bool
	Language      string
	Locale        string
}

type platformSnapshot struct {
	osVersion   string
	distro      string
	kernel      string
	deviceModel string
	desktop     string
	sessionType string
	gdkBackend  string
	gskRenderer string
}

var placeholderDeviceModels = []string{
	"to be filled by o.e.m.",
	"system product name",
	"default string",
	"not applicable",
	"none",
}

// CollectEnvironment gathers build, dependency, runtime library, and system
// details without user-identifying paths, IDs, or credentials.
func CollectEnvironment(in EnvironmentInput) EnvironmentReport {
	goVer, tags, cgo, deps := resolveBuildDetails(crychic.GoMod, debug.ReadBuildInfo)
	plat := collectPlatformSnapshot()

	appName := strings.TrimSpace(in.AppName)
	if appName == "" {
		appName = "Crychic"
	}

	sysOS := strings.TrimSpace(in.OS)
	if sysOS == "" {
		sysOS = runtime.GOOS
	}
	sysOSVer := strings.TrimSpace(in.OSVersion)
	if sysOSVer == "" {
		sysOSVer = plat.osVersion
	}
	model := sanitizeDeviceModel(in.DeviceModel)
	if model == "" {
		model = sanitizeDeviceModel(plat.deviceModel)
	}
	cores := in.CPUCores
	if cores <= 0 {
		cores = runtime.NumCPU()
	}

	var libs []RuntimeLib
	if sv := sqliteVersion(); sv != "" {
		libs = append(libs, RuntimeLib{Name: "SQLite", Version: sv})
	}
	libs = append(libs, collectPlatformRuntimeLibs()...)

	return EnvironmentReport{
		App: AppBuildInfo{
			Name:        appName,
			ID:          strings.TrimSpace(in.AppID),
			Version:     crychic.Version,
			Build:       strings.TrimSpace(in.AppBuild),
			Commit:      crychic.Commit,
			Development: in.Development,
			GoVersion:   goVer,
			Platform:    runtime.GOOS + "/" + runtime.GOARCH,
			BuildTags:   tags,
			CGOEnabled:  cgo,
		},
		Dependencies: deps,
		RuntimeLibs:  libs,
		System: SystemSnapshot{
			OS:            sysOS,
			OSVersion:     sysOSVer,
			Distro:        plat.distro,
			Kernel:        plat.kernel,
			DeviceModel:   model,
			CPUCores:      cores,
			MemoryGiB:     in.MemoryGiB,
			Desktop:       plat.desktop,
			SessionType:   plat.sessionType,
			DisplayServer: strings.TrimSpace(in.DisplayServer),
			GDKBackend:    plat.gdkBackend,
			GSKRenderer:   plat.gskRenderer,
			SupportsGPU:   cloneBoolPtr(in.SupportsGPU),
			PixelRatio:    in.PixelRatio,
			WindowWidth:   in.WindowWidth,
			WindowHeight:  in.WindowHeight,
			Displays:      slices.Clone(in.Displays),
		},
		UI: UISnapshot{
			Appearance:  strings.TrimSpace(in.Appearance),
			ColorScheme: strings.TrimSpace(in.ColorScheme),
			Accent:      strings.TrimSpace(in.Accent),
			Dark:        cloneBoolPtr(in.Dark),
			Language:    strings.TrimSpace(in.Language),
			Locale:      strings.TrimSpace(in.Locale),
		},
	}
}

func cloneBoolPtr(b *bool) *bool {
	if b == nil {
		return nil
	}
	v := *b
	return &v
}

// FormatText renders r as a readable plain-text block for clipboard sharing.
func (r EnvironmentReport) FormatText() string {
	var b strings.Builder

	appName := r.App.Name
	if appName == "" {
		appName = "Crychic"
	}
	var appMeta []string
	if r.App.Commit != "" {
		appMeta = append(appMeta, r.App.Commit)
	}
	if r.App.Build != "" && r.App.Build != r.App.Version {
		appMeta = append(appMeta, "build "+r.App.Build)
	}
	if r.App.Development {
		appMeta = append(appMeta, "dev")
	} else {
		appMeta = append(appMeta, "release")
	}
	if r.App.ID != "" {
		appMeta = append(appMeta, "id "+r.App.ID)
	}
	fmt.Fprintf(&b, "App: %s %s", appName, r.App.Version)
	if len(appMeta) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(appMeta, ", "))
	}
	b.WriteByte('\n')

	var goMeta []string
	if r.App.Platform != "" {
		goMeta = append(goMeta, r.App.Platform)
	}
	if r.App.BuildTags != "" {
		goMeta = append(goMeta, "tags: "+r.App.BuildTags)
	}
	if r.App.CGOEnabled != "" {
		goMeta = append(goMeta, "cgo: "+r.App.CGOEnabled)
	}
	fmt.Fprintf(&b, "Go: %s", r.App.GoVersion)
	if len(goMeta) > 0 {
		fmt.Fprintf(&b, " (%s)", strings.Join(goMeta, ", "))
	}
	b.WriteByte('\n')

	if len(r.Dependencies) > 0 {
		b.WriteString("\nLibraries:\n")
		for _, dep := range r.Dependencies {
			fmt.Fprintf(&b, "  - %s %s", dep.Path, dep.Version)
			if dep.ReplacePath != "" || dep.ReplaceVersion != "" {
				b.WriteString(" =>")
				if dep.ReplacePath != "" {
					b.WriteByte(' ')
					b.WriteString(dep.ReplacePath)
				}
				if dep.ReplaceVersion != "" {
					b.WriteByte(' ')
					b.WriteString(dep.ReplaceVersion)
				}
			}
			b.WriteByte('\n')
		}
	}

	if len(r.RuntimeLibs) > 0 {
		b.WriteString("\nRuntime:\n")
		for _, lib := range r.RuntimeLibs {
			fmt.Fprintf(&b, "  - %s: %s\n", lib.Name, lib.Version)
		}
	}

	b.WriteString("\nSystem:\n")
	if line := formatOSLine(r.System); line != "" {
		fmt.Fprintf(&b, "  - OS: %s\n", line)
	}
	if line := formatDeviceLine(r.System); line != "" {
		fmt.Fprintf(&b, "  - Device: %s\n", line)
	}
	if line := formatDesktopLine(r.System); line != "" {
		fmt.Fprintf(&b, "  - Desktop: %s\n", line)
	}
	if line := formatGraphicsLine(r.System); line != "" {
		fmt.Fprintf(&b, "  - Graphics: %s\n", line)
	}
	for i, d := range r.System.Displays {
		fmt.Fprintf(&b, "  - Display %d: %s\n", i+1, formatDisplayLine(d))
	}
	if line := formatUILine(r.UI); line != "" {
		fmt.Fprintf(&b, "  - UI: %s\n", line)
	}

	return strings.TrimRight(b.String(), "\n")
}

func formatOSLine(s SystemSnapshot) string {
	head := strings.TrimSpace(strings.Join([]string{s.OS, s.OSVersion}, " "))
	var extra []string
	if s.Distro != "" {
		extra = append(extra, s.Distro)
	}
	if s.Kernel != "" {
		extra = append(extra, "kernel "+s.Kernel)
	}
	if head == "" {
		return strings.Join(extra, ", ")
	}
	if len(extra) == 0 {
		return head
	}
	return fmt.Sprintf("%s (%s)", head, strings.Join(extra, ", "))
}

func formatDeviceLine(s SystemSnapshot) string {
	var specs []string
	if s.CPUCores > 0 {
		specs = append(specs, fmt.Sprintf("%d cores", s.CPUCores))
	}
	if s.MemoryGiB > 0 {
		specs = append(specs, fmt.Sprintf("%.1f GiB", s.MemoryGiB))
	}
	switch {
	case s.DeviceModel != "" && len(specs) > 0:
		return fmt.Sprintf("%s (%s)", s.DeviceModel, strings.Join(specs, ", "))
	case s.DeviceModel != "":
		return s.DeviceModel
	default:
		return strings.Join(specs, ", ")
	}
}

func formatDesktopLine(s SystemSnapshot) string {
	var parts []string
	if s.Desktop != "" {
		parts = append(parts, s.Desktop)
	}
	if s.SessionType != "" {
		parts = append(parts, "session="+s.SessionType)
	}
	if s.DisplayServer != "" {
		parts = append(parts, "display="+s.DisplayServer)
	}
	if s.GDKBackend != "" {
		parts = append(parts, "GDK_BACKEND="+s.GDKBackend)
	}
	if s.GSKRenderer != "" {
		parts = append(parts, "GSK_RENDERER="+s.GSKRenderer)
	}
	return strings.Join(parts, ", ")
}

func formatGraphicsLine(s SystemSnapshot) string {
	var parts []string
	if s.SupportsGPU != nil {
		parts = append(parts, "gpu="+strconv.FormatBool(*s.SupportsGPU))
	}
	if s.PixelRatio > 0 {
		parts = append(parts, "pixel_ratio="+strconv.FormatFloat(float64(s.PixelRatio), 'f', -1, 32))
	}
	if s.WindowWidth > 0 && s.WindowHeight > 0 {
		parts = append(parts, fmt.Sprintf("window=%dx%d", s.WindowWidth, s.WindowHeight))
	}
	return strings.Join(parts, ", ")
}

func formatDisplayLine(d DisplaySnapshot) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%dx%d", d.Width, d.Height)
	if d.Scale > 0 {
		fmt.Fprintf(&b, "@%sx", strconv.FormatFloat(float64(d.Scale), 'f', -1, 32))
	}
	if d.RefreshRate > 0 {
		fmt.Fprintf(&b, " %sHz", strconv.FormatFloat(d.RefreshRate, 'f', -1, 64))
	}
	if d.Main {
		b.WriteString(" [main]")
	}
	if d.HDR {
		b.WriteString(" [hdr]")
	}
	return b.String()
}

func formatUILine(u UISnapshot) string {
	var parts []string
	if u.Appearance != "" {
		parts = append(parts, "appearance="+u.Appearance)
	}
	if u.ColorScheme != "" {
		parts = append(parts, "scheme="+u.ColorScheme)
	}
	if u.Accent != "" {
		parts = append(parts, "accent="+u.Accent)
	}
	if u.Dark != nil {
		parts = append(parts, "dark="+strconv.FormatBool(*u.Dark))
	}
	lang := u.Language
	if lang == "" {
		lang = "system"
	}
	if u.Locale != "" || u.Language != "" {
		parts = append(parts, "language="+lang)
	}
	if u.Locale != "" {
		parts = append(parts, "locale="+u.Locale)
	}
	return strings.Join(parts, ", ")
}

func resolveBuildDetails(goMod string, readBuildInfo func() (*debug.BuildInfo, bool)) (goVersion, buildTags, cgoEnabled string, deps []ModuleDep) {
	goVersion = runtime.Version()
	if readBuildInfo == nil {
		return goVersion, "", "", nil
	}
	info, ok := readBuildInfo()
	if !ok || info == nil {
		return goVersion, "", "", nil
	}
	if info.GoVersion != "" {
		goVersion = info.GoVersion
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "-tags":
			buildTags = s.Value
		case "CGO_ENABLED":
			cgoEnabled = s.Value
		}
	}

	direct := parseDirectRequires(goMod)
	for _, d := range info.Deps {
		if d == nil {
			continue
		}
		if !direct[d.Path] && d.Replace == nil {
			continue
		}
		dep := ModuleDep{
			Path:    d.Path,
			Version: d.Version,
		}
		if d.Replace != nil {
			dep.ReplacePath = d.Replace.Path
			dep.ReplaceVersion = d.Replace.Version
		}
		deps = append(deps, dep)
	}
	slices.SortFunc(deps, func(a, b ModuleDep) int {
		return strings.Compare(a.Path, b.Path)
	})
	return goVersion, buildTags, cgoEnabled, deps
}

// parseDirectRequires extracts non-indirect required module paths from go.mod.
func parseDirectRequires(goMod string) map[string]bool {
	direct := make(map[string]bool)
	inBlock := false
	for rawLine := range strings.Lines(goMod) {
		code, comment, hasComment := strings.Cut(rawLine, "//")
		line := strings.TrimSpace(code)
		if line == "" {
			continue
		}
		indirect := hasComment && strings.EqualFold(strings.TrimSpace(comment), "indirect")

		if inBlock {
			if line == ")" {
				inBlock = false
				continue
			}
			if indirect {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				direct[fields[0]] = true
			}
			continue
		}

		if line == "require (" {
			inBlock = true
			continue
		}
		if rest, ok := strings.CutPrefix(line, "require "); ok {
			rest = strings.TrimSpace(rest)
			if rest == "(" {
				inBlock = true
				continue
			}
			if indirect {
				continue
			}
			fields := strings.Fields(rest)
			if len(fields) >= 2 {
				direct[fields[0]] = true
			}
		}
	}
	return direct
}

func sanitizeDeviceModel(model string) string {
	cleaned := strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if r == '\x00' {
			return ' '
		}
		return r
	}, model)), " ")
	if cleaned == "" {
		return ""
	}
	lower := strings.ToLower(cleaned)
	for _, p := range placeholderDeviceModels {
		if lower == p {
			return ""
		}
	}
	return cleaned
}

func sqliteVersion() string {
	db, err := sqlite.Open(":memory:")
	if err != nil {
		return ""
	}
	defer db.Close()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	var ver string
	if err := db.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&ver); err != nil {
		return ""
	}
	return strings.TrimSpace(ver)
}

func readTrimmedFile(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ReplaceAll(string(data), "\x00", ""))
}
