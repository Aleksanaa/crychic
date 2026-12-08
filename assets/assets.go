// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package assets holds the artwork the binary embeds.
package assets

import _ "embed"

// TrayIcon is the full-color tray icon, rendered from
// logo/linux/hicolor/scalable/apps/crychic.svg at 64 px, the largest pixmap
// a Linux tray publishes.
//
//go:embed logo/tray/crychic-color.png
var TrayIcon []byte

// TrayTemplateIcon is the macOS menu bar template image, rendered from
// logo/tray/crychic-tray.svg at 36 px for the 18 pt menu bar at 2x.
//
//go:embed logo/tray/crychic-tray.png
var TrayTemplateIcon []byte
