// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

//go:build linux

package ui

import (
	"fmt"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/nsgo-dev/nsgo/core"
)

var (
	gtkMenuOnce     sync.Once
	gtkMenuMu       sync.Mutex
	gtkMenuProvider uintptr
	gtkMenuLastCSS  string

	gdkDisplayGetDefaultFn         func() uintptr
	gtkCssProviderNewFn            func() uintptr
	gtkCssProviderLoadFromStringFn func(uintptr, string)
	gtkStyleContextAddForDisplayFn func(uintptr, uintptr, uint32)
)

func initGTKMenuCSS() bool {
	gtkMenuOnce.Do(func() {
		lib, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		purego.RegisterLibFunc(&gdkDisplayGetDefaultFn, lib, "gdk_display_get_default")
		purego.RegisterLibFunc(&gtkCssProviderNewFn, lib, "gtk_css_provider_new")
		purego.RegisterLibFunc(&gtkCssProviderLoadFromStringFn, lib, "gtk_css_provider_load_from_string")
		purego.RegisterLibFunc(&gtkStyleContextAddForDisplayFn, lib, "gtk_style_context_add_provider_for_display")
	})
	return gdkDisplayGetDefaultFn != nil && gtkCssProviderNewFn != nil &&
		gtkCssProviderLoadFromStringFn != nil && gtkStyleContextAddForDisplayFn != nil
}

func gtkCSSRGBA(c core.Color) string {
	r, g, b, a := c.Components()
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", int(r*255+0.5), int(g*255+0.5), int(b*255+0.5), a)
}

// buildInputMenuCSS generates GTK4 CSS that restores opaque Libadwaita styling
// on native GtkTextView / GtkEntry right-click popover menus, which nsgo v0.5.0
// inadvertently strips via its `#nsgo-input-N * { background: none }` rule at
// priority 800.
func buildInputMenuCSS(p Palette) string {
	bg := gtkCSSRGBA(p.PopoverBG)
	border := gtkCSSRGBA(p.CardBorder)
	shadow := gtkCSSRGBA(p.ShadowColor)
	text := gtkCSSRGBA(p.Text)
	hover := gtkCSSRGBA(p.HoverBG)
	active := gtkCSSRGBA(p.ActiveBG)
	muted := gtkCSSRGBA(p.Overlay0)
	hairline := gtkCSSRGBA(p.Hairline)

	return fmt.Sprintf(`
popover.menu > contents,
popover.menu > arrow {
	background-color: %s;
	background-image: none;
	border: 1px solid %s;
	color: %s;
}
popover.menu > contents {
	border-radius: 10px;
	padding: 5px;
	box-shadow: 0 6px 18px %s;
}
popover.menu modelbutton {
	min-height: 30px;
	padding: 4px 10px;
	border-radius: 7px;
	background-color: transparent;
	color: %s;
	font-size: 13.5px;
}
popover.menu modelbutton:hover,
popover.menu modelbutton:selected {
	background-color: %s;
}
popover.menu modelbutton:active {
	background-color: %s;
}
popover.menu modelbutton:disabled,
popover.menu modelbutton:disabled label {
	color: %s;
}
popover.menu separator {
	min-height: 1px;
	margin: 4px 6px;
	background-color: %s;
}
`, bg, border, text, shadow, text, hover, active, muted, hairline)
}

func syncInputMenuTheme(p Palette) {
	if !initGTKMenuCSS() {
		return
	}
	display := gdkDisplayGetDefaultFn()
	if display == 0 {
		return
	}
	css := buildInputMenuCSS(p)

	gtkMenuMu.Lock()
	defer gtkMenuMu.Unlock()
	if gtkMenuProvider == 0 {
		gtkMenuProvider = gtkCssProviderNewFn()
		// Priority 801 overrides nsgo's editor CSS provider (priority 800).
		gtkStyleContextAddForDisplayFn(display, gtkMenuProvider, 801)
	}
	if css != gtkMenuLastCSS {
		gtkCssProviderLoadFromStringFn(gtkMenuProvider, css)
		gtkMenuLastCSS = css
	}
}
