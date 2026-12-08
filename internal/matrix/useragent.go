// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"fmt"
	"strings"

	"maunium.net/go/mautrix"

	"crychic"
)

// fallbackDeviceModel names the device when the hardware model is unknown or a
// firmware placeholder.
const fallbackDeviceModel = "PC"

var placeholderDeviceModels = []string{
	"to be filled by o.e.m.",
	"system product name",
	"default string",
	"not applicable",
	"none",
}

type platformInfo struct {
	model     string
	os        string
	osVersion string
}

// userAgent follows the "Name/Version (model; OS version; ...)" convention of
// native Matrix clients. MAS parses it to name the session after the device
// model instead of showing an unknown device.
func userAgent() string {
	return formatUserAgent(currentPlatform())
}

func formatUserAgent(p platformInfo) string {
	model := uaSegment(p.model)
	if model == "" || isPlaceholderDeviceModel(model) {
		model = fallbackDeviceModel
	}
	osName := uaSegment(strings.Join([]string{p.os, p.osVersion}, " "))
	library := strings.ReplaceAll(mautrix.DefaultUserAgent, " ", "; ")
	return fmt.Sprintf("Crychic/%s (%s; %s; %s)", crychic.Version, model, osName, library)
}

// uaSegment strips the separators of the parenthesised user agent comment so a
// value cannot shift the model and OS positions.
func uaSegment(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case ';', '(', ')', '\x00':
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func isPlaceholderDeviceModel(model string) bool {
	lower := strings.ToLower(model)
	for _, p := range placeholderDeviceModels {
		if lower == p {
			return true
		}
	}
	return false
}
