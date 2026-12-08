// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"os"
	"strings"
)

func currentPlatform() platformInfo {
	p := platformInfo{os: "Linux"}
	for _, path := range []string{"/sys/class/dmi/id/product_name", "/proc/device-tree/model"} {
		data, err := os.ReadFile(path)
		if model := uaSegment(string(data)); err == nil && model != "" && !isPlaceholderDeviceModel(model) {
			p.model = model
			break
		}
	}
	for _, path := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		if data, err := os.ReadFile(path); err == nil {
			if name, version := parseOSRelease(string(data)); name != "" {
				p.os, p.osVersion = name, version
			}
			break
		}
	}
	return p
}

// parseOSRelease returns the distribution's first NAME word and VERSION_ID.
// MAS splits the OS segment at its first space, so a multi-word NAME such as
// "Arch Linux" would leak "Linux" into the version.
func parseOSRelease(data string) (name, version string) {
	for line := range strings.Lines(data) {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		value = strings.Trim(value, "\"'")
		switch key {
		case "NAME":
			if fields := strings.Fields(value); len(fields) > 0 {
				name = fields[0]
			}
		case "VERSION_ID":
			version = value
		}
	}
	return name, version
}
