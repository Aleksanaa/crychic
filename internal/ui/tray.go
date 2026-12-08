// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"runtime"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"

	"crychic/assets"
	"crychic/internal/locales"
)

// InstallTray adds the tray icon and, while the icon shows, hides the main
// window to it on close instead of quitting.
func (a *App) InstallTray(cx *core.Scope) {
	mainWindow := desktop.MainWindow(cx)
	opts := desktop.TrayOptions{
		Tooltip: locales.AppName(cx),
		OnClick: mainWindow.Focus,
		Menu: func() []desktop.MenuItem {
			return []desktop.MenuItem{
				{Label: locales.TrayShowApp(cx), OnSelect: mainWindow.Focus},
				{Separator: true},
				{Label: locales.TrayQuit(cx), Role: desktop.MenuQuit},
			}
		},
	}
	// A tray host looks an icon name up in its own theme, which lacks the
	// app's icon until it is installed, so every platform gets pixels.
	opts.Icon = assets.TrayIcon
	if runtime.GOOS == "darwin" {
		opts.Icon, opts.Template = assets.TrayTemplateIcon, true
	}
	tray := desktop.NewTray(cx, opts)

	// Without a visible icon, as on GNOME without AppIndicator support, a
	// hidden window could not be brought back, so closing still quits.
	mainWindow.OnClosing(cx, func(c *desktop.WindowClosing) {
		if tray.Visible() {
			c.Cancel()
			mainWindow.Hide()
		}
	})
}
