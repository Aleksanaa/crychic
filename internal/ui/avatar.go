// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// adwAvatar renders a circular or squircle avatar. A cached avatar renders
// on the first frame; colored initials show while it loads.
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

	avatar := a.trackMedia(cx, func() matrix.MediaRef {
		return matrix.MediaRef{MXC: mxc(), Use: matrix.MediaAvatar, Size: fetchSize}
	}, nil)

	return core.View{
		Style: core.Style{
			Width:          core.Pt(size),
			Height:         core.Pt(size),
			CornerRadius:   radius,
			Overflow:       core.Hidden,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			avatar.View(mediaViewSpec{
				Fit:   core.Cover,
				Style: core.Style{Width: core.Pt(size), Height: core.Pt(size)},
				Placeholder: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(size),
								Height:         core.Pt(size),
								Background:     a.palette().UserColor(colorIdx()),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: abbr,
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Crust,
										FontSize:   fontSize,
										FontWeight: core.FontWeightBold,
									}
								},
							},
						},
					}
				},
			}),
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

// userStatusMessage returns the presence status message uid has set, if any.
func (a *App) userStatusMessage(uid id.UserID) string {
	if a.rev != nil {
		_ = a.rev.Get()
	}
	var msg string
	a.store.WithRLock(func(s *state.Store) {
		msg = s.StatusMessages[uid]
	})
	return msg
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

	statusMsg := func() string {
		if userID == nil {
			return ""
		}
		return a.userStatusMessage(userID())
	}

	return core.View{
		Tooltip: core.Show{
			When: func() bool { return statusMsg() != "" },
			Then: func(cx *core.Scope) core.Node { return a.tooltipFunc(statusMsg) },
		},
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
