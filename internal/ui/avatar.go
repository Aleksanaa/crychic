// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"image"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// adwAvatar renders a circular or squircle avatar backed by NSGo's native
// core.NewResource. Premultiplied RGBA pixels render synchronously on frame 0
// once cached (zero async decode flash) and fall back to colored initials while loading.
func (a *App) adwAvatar(
	cx *core.Scope,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	radius core.Points,
	fontSize core.Points,
) core.Node {
	fetchSize := 96
	if size <= 24 {
		fetchSize = 64
	}

	res := core.NewResource(
		cx,
		func() (id.ContentURIString, bool) {
			uri := mxc()
			if uri == "" || a.matrix == nil {
				return "", false
			}
			if a.matrix.Media().PeekAvatar(uri, fetchSize) != nil {
				return "", false
			}
			return uri, true
		},
		func(ctx context.Context, uri id.ContentURIString, _ core.ResourceInfo) (*image.RGBA, error) {
			return a.matrix.Media().FetchAvatar(ctx, uri, fetchSize)
		},
	)

	currentPixels := func() *image.RGBA {
		uri := mxc()
		if uri == "" || a.matrix == nil {
			return nil
		}
		if rgba := a.matrix.Media().PeekAvatar(uri, fetchSize); rgba != nil {
			return rgba
		}
		if rgba, ok := res.Get(); ok && rgba != nil {
			return rgba
		}
		return nil
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				Width:          core.Pt(size),
				Height:         core.Pt(size),
				CornerRadius:   radius,
				Overflow:       core.Hidden,
				Background:     a.palette().UserColor(colorIdx()),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			}
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return currentPixels() != nil },
				Then: func(cx *core.Scope) core.Node {
					return core.Image{
						SourceFunc: func() core.ImageSource {
							rgba := currentPixels()
							if rgba == nil {
								return core.ImageSource{}
							}
							return core.ImageSource{Pixels: rgba, Version: 1}
						},
						ResizeMode: core.Cover,
						Style: core.Style{
							Width:        core.Pt(size),
							Height:       core.Pt(size),
							CornerRadius: radius,
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: abbr,
						StyleFunc: func() core.Style {
							return core.Style{
								Color:      a.palette().Crust,
								FontSize:   fontSize,
								FontWeight: core.FontWeightBold,
							}
						},
					}
				},
			},
		},
	}
}
