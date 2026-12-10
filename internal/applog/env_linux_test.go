// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux && !android

package applog

import "testing"

func TestParseOSReleaseDistro(t *testing.T) {
	pretty := parseOSReleaseDistro(`NAME="NixOS"
VERSION_ID="26.05"
PRETTY_NAME="NixOS 26.05 (Yarara)"
`)
	if pretty != "NixOS 26.05 (Yarara)" {
		t.Fatalf("pretty = %q", pretty)
	}

	fallback := parseOSReleaseDistro(`NAME="Arch Linux"
`)
	if fallback != "Arch Linux" {
		t.Fatalf("fallback = %q", fallback)
	}
}

func TestLinuxProbesSafeWithoutLoadedLibraries(t *testing.T) {
	if v := probeGTKVersion(""); v != "" {
		t.Fatalf("probeGTKVersion empty = %q, want empty", v)
	}
	if v := probeGStreamerVersion(""); v != "" {
		t.Fatalf("probeGStreamerVersion empty = %q, want empty", v)
	}
}
