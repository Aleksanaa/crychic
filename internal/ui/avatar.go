// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"image"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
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
	// One size for every avatar, so each is fetched, decoded and kept once
	// however many places show it.
	const fetchSize = 96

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

// userPresence returns the latest Matrix presence reported for uid.
func (a *App) userPresence(uid id.UserID) state.PresenceState {
	if uid == "" {
		return state.PresenceUnknown
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var st state.PresenceState
	a.store.WithRLock(func(s *state.Store) {
		st = s.Presence[uid]
	})
	return st
}

// adwAvatarWithPresence renders a large circular user avatar with a Matrix
// presence dot at the bottom-right edge when the user's homeserver reports
// them as online (green), unavailable/idle (yellow), or offline (grey).
// Users with unknown/unsupported presence render with no dot.
func (a *App) adwAvatarWithPresence(
	cx *core.Scope,
	userID func() id.UserID,
	mxc func() id.ContentURIString,
	abbr func() string,
	colorIdx func() int,
	size core.Points,
	fontSize core.Points,
	ringColor func() core.Color,
) core.Node {
	dotSize := core.Points(10)
	if size >= 34 {
		dotSize = 11
	}
	presence := func() state.PresenceState {
		if userID == nil {
			return state.PresenceUnknown
		}
		return a.userPresence(userID())
	}

	return core.View{
		Style: core.Style{
			Width:      core.Pt(size),
			Height:     core.Pt(size),
			FlexShrink: core.NoShrink,
			Position:   core.Relative,
		},
		Children: []core.Node{
			a.adwAvatar(cx, mxc, abbr, colorIdx, size, 999, fontSize),
			core.Show{
				When: func() bool {
					return presence() != state.PresenceUnknown
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							bg := p.Subtext0
							switch presence() {
							case state.PresenceOnline:
								bg = p.Green
							case state.PresenceUnavailable:
								bg = p.Yellow
							}
							return core.Style{
								Position:     core.Absolute,
								Right:        core.Pt(-1),
								Bottom:       core.Pt(-1),
								Width:        core.Pt(dotSize),
								Height:       core.Pt(dotSize),
								CornerRadius: 999,
								Background:   bg,
								BorderWidth:  2,
								BorderColor:  ringColor(),
							}
						},
					}
				},
			},
		},
	}
}
