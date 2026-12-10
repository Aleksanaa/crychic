// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package applog

import (
	"fmt"
	"os"
	"strings"
	"unsafe"

	"github.com/ebitengine/purego"
)

// rtldNOLOAD matches glibc's RTLD_NOLOAD (bits/dlfcn.h), checked only after
// confirming the library is already present in /proc/self/maps.
const rtldNOLOAD = 0x00004

func collectPlatformSnapshot() platformSnapshot {
	p := platformSnapshot{
		kernel:      readTrimmedFile("/proc/sys/kernel/osrelease"),
		desktop:     strings.TrimSpace(os.Getenv("XDG_CURRENT_DESKTOP")),
		sessionType: strings.TrimSpace(os.Getenv("XDG_SESSION_TYPE")),
		gdkBackend:  strings.TrimSpace(os.Getenv("GDK_BACKEND")),
		gskRenderer: strings.TrimSpace(os.Getenv("GSK_RENDERER")),
	}
	for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if data, err := os.ReadFile(path); err == nil {
			if p.distro = parseOSReleaseDistro(string(data)); p.distro != "" {
				break
			}
		}
	}
	for _, path := range []string{"/sys/class/dmi/id/product_name", "/proc/device-tree/model"} {
		if model := sanitizeDeviceModel(readTrimmedFile(path)); model != "" {
			p.deviceModel = model
			break
		}
	}
	return p
}

func parseOSReleaseDistro(data string) string {
	var pretty, name, versionID string
	for line := range strings.Lines(data) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, "\"'")
		switch key {
		case "PRETTY_NAME":
			pretty = value
		case "NAME":
			name = value
		case "VERSION_ID":
			versionID = value
		}
	}
	if pretty != "" {
		return pretty
	}
	return strings.TrimSpace(strings.Join([]string{name, versionID}, " "))
}

func collectPlatformRuntimeLibs() []RuntimeLib {
	mapsText := readTrimmedFile("/proc/self/maps")
	var libs []RuntimeLib

	if v := probeGTKVersion(mapsText); v != "" {
		libs = append(libs, RuntimeLib{Name: "GTK", Version: v})
	}
	if v := probeAdwaitaVersion(mapsText); v != "" {
		libs = append(libs, RuntimeLib{Name: "Libadwaita", Version: v})
	}
	if v := probeGLibVersion(mapsText); v != "" {
		libs = append(libs, RuntimeLib{Name: "GLib", Version: v})
	}
	if v := probeCStringVersion(mapsText, "libpango-1.0.so", []string{"libpango-1.0.so.0", "libpango-1.0.so"}, "pango_version_string"); v != "" {
		libs = append(libs, RuntimeLib{Name: "Pango", Version: v})
	}
	if v := probeCStringVersion(mapsText, "libcairo.so", []string{"libcairo.so.2", "libcairo.so"}, "cairo_version_string"); v != "" {
		libs = append(libs, RuntimeLib{Name: "Cairo", Version: v})
	}
	if v := probeGStreamerVersion(mapsText); v != "" {
		libs = append(libs, RuntimeLib{Name: "GStreamer", Version: v})
	}
	return libs
}

func openLoadedLibrary(mapsText, marker string, candidates []string) (uintptr, func(), bool) {
	if mapsText == "" || !strings.Contains(mapsText, marker) {
		return 0, nil, false
	}
	for _, name := range candidates {
		h, err := purego.Dlopen(name, purego.RTLD_LAZY|rtldNOLOAD)
		if err == nil && h != 0 {
			return h, func() { _ = purego.Dlclose(h) }, true
		}
	}
	return 0, nil, false
}

func lookupLoadedSymbol(mapsText, marker string, candidates []string, symName string) (uintptr, func()) {
	if sym, err := purego.Dlsym(purego.RTLD_DEFAULT, symName); err == nil && sym != 0 {
		return sym, nil
	}
	h, closeFn, ok := openLoadedLibrary(mapsText, marker, candidates)
	if !ok {
		return 0, nil
	}
	sym, err := purego.Dlsym(h, symName)
	if err != nil || sym == 0 {
		closeFn()
		return 0, nil
	}
	return sym, closeFn
}

func probeMajorMinorMicro(mapsText, marker string, candidates []string, majSym, minSym, micSym string) string {
	sMaj, closeMaj := lookupLoadedSymbol(mapsText, marker, candidates, majSym)
	if closeMaj != nil {
		defer closeMaj()
	}
	sMin, closeMin := lookupLoadedSymbol(mapsText, marker, candidates, minSym)
	if closeMin != nil {
		defer closeMin()
	}
	sMic, closeMic := lookupLoadedSymbol(mapsText, marker, candidates, micSym)
	if closeMic != nil {
		defer closeMic()
	}
	if sMaj == 0 || sMin == 0 || sMic == 0 {
		return ""
	}
	var majFn, minFn, micFn func() uint32
	purego.RegisterFunc(&majFn, sMaj)
	purego.RegisterFunc(&minFn, sMin)
	purego.RegisterFunc(&micFn, sMic)
	return fmt.Sprintf("%d.%d.%d", majFn(), minFn(), micFn())
}

func probeGTKVersion(mapsText string) string {
	return probeMajorMinorMicro(
		mapsText,
		"libgtk-4.so",
		[]string{"libgtk-4.so.1", "libgtk-4.so.0", "libgtk-4.so"},
		"gtk_get_major_version",
		"gtk_get_minor_version",
		"gtk_get_micro_version",
	)
}

func probeAdwaitaVersion(mapsText string) string {
	return probeMajorMinorMicro(
		mapsText,
		"libadwaita-1.so",
		[]string{"libadwaita-1.so.0", "libadwaita-1.so"},
		"adw_get_major_version",
		"adw_get_minor_version",
		"adw_get_micro_version",
	)
}

func probeGLibVersion(mapsText string) string {
	sMaj, closeMaj := lookupLoadedSymbol(mapsText, "libglib-2.0.so", []string{"libglib-2.0.so.0", "libglib-2.0.so"}, "glib_major_version")
	if closeMaj != nil {
		defer closeMaj()
	}
	sMin, closeMin := lookupLoadedSymbol(mapsText, "libglib-2.0.so", []string{"libglib-2.0.so.0", "libglib-2.0.so"}, "glib_minor_version")
	if closeMin != nil {
		defer closeMin()
	}
	sMic, closeMic := lookupLoadedSymbol(mapsText, "libglib-2.0.so", []string{"libglib-2.0.so.0", "libglib-2.0.so"}, "glib_micro_version")
	if closeMic != nil {
		defer closeMic()
	}
	if sMaj == 0 || sMin == 0 || sMic == 0 {
		return ""
	}
	// glib_*_version symbols are exported const guint globals, not functions.
	maj := **(**uint32)(unsafe.Pointer(&sMaj))
	min := **(**uint32)(unsafe.Pointer(&sMin))
	mic := **(**uint32)(unsafe.Pointer(&sMic))
	return fmt.Sprintf("%d.%d.%d", maj, min, mic)
}

func probeCStringVersion(mapsText, marker string, candidates []string, symName string) string {
	sym, closeFn := lookupLoadedSymbol(mapsText, marker, candidates, symName)
	if closeFn != nil {
		defer closeFn()
	}
	if sym == 0 {
		return ""
	}
	var fn func() string
	purego.RegisterFunc(&fn, sym)
	return strings.TrimSpace(fn())
}

func probeGStreamerVersion(mapsText string) string {
	sym, closeFn := lookupLoadedSymbol(mapsText, "libgstreamer-1.0.so", []string{"libgstreamer-1.0.so.0", "libgstreamer-1.0.so"}, "gst_version")
	if closeFn != nil {
		defer closeFn()
	}
	if sym == 0 {
		return ""
	}
	var fn func(major, minor, micro, nano *uint32)
	purego.RegisterFunc(&fn, sym)
	var maj, min, mic, nano uint32
	fn(&maj, &min, &mic, &nano)
	if nano > 0 {
		return fmt.Sprintf("%d.%d.%d.%d", maj, min, mic, nano)
	}
	return fmt.Sprintf("%d.%d.%d", maj, min, mic)
}
