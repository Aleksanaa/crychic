// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package assets holds the artwork the binary embeds.
package assets

import (
	_ "embed"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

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

//go:embed logo/crychic.svg
var appLogoSVG []byte

//go:embed icons/house-solid.svg
var houseSolidSVG []byte

//go:embed icons/users-solid.svg
var usersSolidSVG []byte

type lazySVG struct {
	once sync.Once
	svg  *core.SVG
}

func (l *lazySVG) get(raw []byte) *core.SVG {
	l.once.Do(func() {
		l.svg = core.MustParseSVG(raw)
	})
	return l.svg
}

var (
	cacheAppLogo    lazySVG
	cacheHouseSolid lazySVG
	cacheUsersSolid lazySVG
)

// AppLogo returns the full-color Crychic application logo with its rounded background.
func AppLogo() *core.SVG {
	return cacheAppLogo.get(appLogoSVG)
}

// HouseSolid returns the filled variant of the Home rail icon.
func HouseSolid() *core.SVG {
	return cacheHouseSolid.get(houseSolidSVG)
}

// UsersSolid returns the filled variant of the Contacts rail icon.
func UsersSolid() *core.SVG {
	return cacheUsersSolid.get(usersSolidSVG)
}
