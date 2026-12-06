// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/config"
)

// Two-tone communication SVG templates (24x24 viewBox). Each template uses
// {fill} / {fillOp} for the secondary duotone tint and {stroke} / {strokeOp}
// for the primary outline.
var commBackdropTemplates = []string{
	// 0: Chat bubble
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<path d="M21 11.5a8.38 8.38 0 0 1-.9 3.8 8.5 8.5 0 0 1-7.6 4.7 8.38 8.38 0 0 1-3.8-.9L3 21l1.9-5.7a8.38 8.38 0 0 1-.9-3.8 8.5 8.5 0 0 1 4.7-7.6 8.38 8.38 0 0 1 3.8-.9h.5a8.48 8.48 0 0 1 8 8v.5z" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<circle cx="9" cy="12" r="0.9" fill="{stroke}" fill-opacity="{strokeOp}"/>` +
		`<circle cx="12" cy="12" r="0.9" fill="{stroke}" fill-opacity="{strokeOp}"/>` +
		`<circle cx="15" cy="12" r="0.9" fill="{stroke}" fill-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 1: Paper plane (send)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<polygon points="22 2 15 22 11 13 2 9 22 2" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<line x1="22" y1="2" x2="11" y2="13" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 2: Envelope (mail)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<rect x="2" y="4" width="20" height="16" rx="3" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<path d="m22 7-8.97 5.7a1.94 1.94 0 0 1-2.06 0L2 7" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 3: Encrypted shield
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<path d="M12 22s8-4 8-10V5l-8-3-8 3v7c0 6 8 10 8 10z" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<path d="m9 12 2 2 4-4" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 4: At-sign (mention / Matrix ID)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<circle cx="12" cy="12" r="4" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<path d="M16 8v5a3 3 0 0 0 6 0v-1a10 10 0 1 0-4 8" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 5: Hash (room / channel)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<rect x="7" y="7" width="10" height="10" rx="2" fill="{fill}" fill-opacity="{fillOp}"/>` +
		`<line x1="4" y1="9" x2="20" y2="9" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<line x1="4" y1="15" x2="20" y2="15" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<line x1="10" y1="3" x2="8" y2="21" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<line x1="16" y1="3" x2="14" y2="21" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 6: Bell (notifications)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<path d="M10.3 21a1.94 1.94 0 0 0 3.4 0" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
	// 7: Globe (federation)
	`<svg viewBox="0 0 24 24" fill="none" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">` +
		`<circle cx="12" cy="12" r="9.5" fill="{fill}" fill-opacity="{fillOp}" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<ellipse cx="12" cy="12" rx="4.2" ry="9.5" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`<line x1="2.5" y1="12" x2="21.5" y2="12" stroke="{stroke}" stroke-opacity="{strokeOp}"/>` +
		`</svg>`,
}

type backdropSlot struct {
	icon   int
	accent int
	left   float32 // percentage 0..100
	top    float32 // percentage 0..100
	size   core.Points
	rotate float32 // degrees
}

// Organic scattered layout framing the centered setup card without visual
// clutter behind foreground text.
var commBackdropSlots = []backdropSlot{
	{icon: 0, accent: 0, left: 6, top: 10, size: 36, rotate: -14},
	{icon: 1, accent: 2, left: 22, top: 7, size: 28, rotate: 18},
	{icon: 4, accent: 3, left: 76, top: 8, size: 32, rotate: -12},
	{icon: 7, accent: 4, left: 90, top: 14, size: 38, rotate: 10},

	{icon: 2, accent: 1, left: 14, top: 27, size: 30, rotate: 12},
	{icon: 5, accent: 5, left: 83, top: 29, size: 30, rotate: -16},

	{icon: 3, accent: 2, left: 5, top: 48, size: 34, rotate: -10},
	{icon: 6, accent: 0, left: 19, top: 53, size: 26, rotate: 20},
	{icon: 0, accent: 3, left: 79, top: 50, size: 34, rotate: -18},
	{icon: 1, accent: 4, left: 92, top: 44, size: 28, rotate: 14},

	{icon: 5, accent: 1, left: 11, top: 72, size: 32, rotate: -20},
	{icon: 7, accent: 0, left: 25, top: 82, size: 30, rotate: 12},
	{icon: 2, accent: 2, left: 74, top: 78, size: 32, rotate: -10},
	{icon: 3, accent: 5, left: 88, top: 70, size: 36, rotate: 16},

	{icon: 6, accent: 3, left: 6, top: 89, size: 28, rotate: 15},
	{icon: 4, accent: 4, left: 46, top: 90, size: 26, rotate: -8},
	{icon: 1, accent: 1, left: 60, top: 6, size: 26, rotate: 14},
	{icon: 0, accent: 2, left: 91, top: 89, size: 30, rotate: -14},
}

var (
	backdropSVGsOnce sync.Once
	mochaBackdropSVG []*core.SVG
	latteBackdropSVG []*core.SVG
)

func initBackdropSVGs() {
	mochaAccents := []string{"#89b4fa", "#b4befe", "#94e2d5", "#cba6f7", "#74c7ec", "#89dceb"}
	latteAccents := []string{"#1e66f5", "#7287fd", "#179299", "#8839ef", "#209fb5", "#04a5e5"}

	mochaBackdropSVG = make([]*core.SVG, len(commBackdropSlots))
	latteBackdropSVG = make([]*core.SVG, len(commBackdropSlots))

	for i, slot := range commBackdropSlots {
		tmpl := commBackdropTemplates[slot.icon%len(commBackdropTemplates)]
		mRep := strings.NewReplacer(
			"{fill}", mochaAccents[slot.accent%len(mochaAccents)],
			"{fillOp}", "0.13",
			"{stroke}", "#7f849c",
			"{strokeOp}", "0.22",
		)
		mochaBackdropSVG[i] = core.MustParseSVG([]byte(mRep.Replace(tmpl)))

		lRep := strings.NewReplacer(
			"{fill}", latteAccents[slot.accent%len(latteAccents)],
			"{fillOp}", "0.14",
			"{stroke}", "#8c8fa1",
			"{strokeOp}", "0.26",
		)
		latteBackdropSVG[i] = core.MustParseSVG([]byte(lRep.Replace(tmpl)))
	}
}

// setupBackdrop renders subtle scattered two-color communication SVG icons
// behind the setup / login flow. It never intercepts pointer events.
func (a *App) setupBackdrop() core.Node {
	backdropSVGsOnce.Do(initBackdropSVGs)

	icons := make([]core.Node, 0, len(commBackdropSlots))
	for i, slot := range commBackdropSlots {
		idx := i
		s := slot
		icons = append(icons, core.View{
			Style: core.Style{
				Position:      core.Absolute,
				Left:          core.Pct(s.left),
				Top:           core.Pct(s.top),
				Transform:     core.Transform{Rotate: s.rotate},
				PointerEvents: core.PointerEventsNone,
			},
			Children: []core.Node{
				core.Icon{
					SVGFunc: func() *core.SVG {
						if a.palette().Mode == config.ThemeLatte {
							return latteBackdropSVG[idx]
						}
						return mochaBackdropSVG[idx]
					},
					Style: core.Style{
						Width:  core.Pt(s.size),
						Height: core.Pt(s.size),
					},
				},
			},
		})
	}

	return core.View{
		Style: core.Style{
			Position:      core.Absolute,
			Top:           core.Pt(0),
			Left:          core.Pt(0),
			Right:         core.Pt(0),
			Bottom:        core.Pt(0),
			Overflow:      core.Hidden,
			PointerEvents: core.PointerEventsNone,
		},
		Children: icons,
	}
}
