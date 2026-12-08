// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"regexp"
	"strings"
	"testing"
)

// masUserAgentRegex is the native client pattern MAS matches before falling
// back to browser detection (crates/data-model/src/user_agent.rs).
var masUserAgentRegex = regexp.MustCompile(`^(?P<name>[^/]+)/(?P<version>[^ ]+) \((?P<segments>.+)\)$`)

func TestFormatUserAgentParsesAsMASNativeClient(t *testing.T) {
	tests := []struct {
		name          string
		platform      platformInfo
		wantModel     string
		wantOS        string
		wantOSVersion string
	}{
		{"macOS", platformInfo{model: "Mac14,2", os: "macOS", osVersion: "15.2"}, "Mac14,2", "macOS", "15.2"},
		{"rolling distribution", platformInfo{model: "ThinkPad X1 Carbon Gen 11", os: "Arch"}, "ThinkPad X1 Carbon Gen 11", "Arch", ""},
		{"firmware placeholder", platformInfo{model: "To Be Filled By O.E.M.", os: "NixOS", osVersion: "26.05"}, fallbackDeviceModel, "NixOS", "26.05"},
		{"missing model", platformInfo{os: "Windows"}, fallbackDeviceModel, "Windows", ""},
		{"separators in model", platformInfo{model: "Board (rev 2); x\x00", os: "Debian", osVersion: "12"}, "Board rev 2 x", "Debian", "12"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ua := formatUserAgent(tt.platform)
			m := masUserAgentRegex.FindStringSubmatch(ua)
			if m == nil {
				t.Fatalf("user agent %q does not match the MAS native client pattern", ua)
			}
			if name := m[masUserAgentRegex.SubexpIndex("name")]; name != "Crychic" {
				t.Errorf("name = %q, want Crychic", name)
			}
			segments := strings.Split(m[masUserAgentRegex.SubexpIndex("segments")], ";")
			if model := strings.TrimSpace(segments[0]); model != tt.wantModel {
				t.Errorf("model = %q, want %q", model, tt.wantModel)
			}
			osName, osVersion, _ := strings.Cut(strings.TrimSpace(segments[1]), " ")
			if osName != tt.wantOS || osVersion != tt.wantOSVersion {
				t.Errorf("os = %q %q, want %q %q", osName, osVersion, tt.wantOS, tt.wantOSVersion)
			}
		})
	}
}
