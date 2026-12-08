// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "testing"

func TestParseOSRelease(t *testing.T) {
	tests := []struct {
		data, wantName, wantVersion string
	}{
		{"NAME=NixOS\nID=nixos\nVERSION_ID=\"26.05\"\n", "NixOS", "26.05"},
		{"NAME=\"Arch Linux\"\nID=arch\n", "Arch", ""},
		{"NAME='Debian GNU/Linux'\nVERSION_ID=\"12\"", "Debian", "12"},
		{"# comment\n\n", "", ""},
	}
	for _, tt := range tests {
		name, version := parseOSRelease(tt.data)
		if name != tt.wantName || version != tt.wantVersion {
			t.Errorf("parseOSRelease(%q) = %q, %q, want %q, %q", tt.data, name, version, tt.wantName, tt.wantVersion)
		}
	}
}
