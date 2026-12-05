// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

	"crychic/internal/state"
)

func (a *App) loginView(cx *core.Scope) core.Node {
	homeserver := core.NewSignal(cx, a.prefs.LastHomeserver)
	username := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	recoveryKey := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	doLogin := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		hs := homeserver.Get()
		user := username.Get()
		pass := password.Get()
		if user == "" || pass == "" {
			errMsg.Set("Enter your username and password.")
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.Login(context.Background(), hs, user, pass)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(err.Error())
					return
				}
				a.prefs.LastHomeserver = hs
				a.showToast("Signed in")
			})
		}()
	}

	doVerify := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		key := recoveryKey.Get()
		if key == "" {
			errMsg.Set("Enter your recovery key.")
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.Verify(context.Background(), key)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(err.Error())
					return
				}
				a.showToast("Device verified")
			})
		}()
	}

	isVerifying := func() bool {
		_ = a.rev.Get()
		var loggedIn bool
		a.store.WithRLock(func(st *state.Store) { loggedIn = st.Account.LoggedIn })
		return loggedIn
	}

	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Direction:  core.Column,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			// Flat AdwHeaderBar (no border on un-scrolled welcome canvas)
			core.View{
				Style: core.Style{
					Height:         core.Pt(46),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
					Padding:        edgesXY(10, 0),
				},
				Children: []core.Node{
					a.adwIconButton(cx, lucide.SunMoon, nil, func() {
						a.toggleTheme(cx)
					}),
				},
			},

			// Centered AdwClamp directly on the window background
			core.View{
				Style: core.Style{
					FlexGrow:       1,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Padding:        core.Edges{Left: 24, Right: 24, Bottom: 46},
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width: core.Pt(360),
							Gap:   24,
						},
						Children: []core.Node{
							// Title-1 + concise dim-label subtitle
							core.View{
								Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string {
											if isVerifying() {
												return "Verify This Device"
											}
											return "Log in to Matrix"
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   24,
												FontWeight: core.FontWeightBold,
												Color:      a.palette().Text,
											}
										},
									},
									core.Text{
										ContentFunc: func() string {
											if isVerifying() {
												return "Enter your recovery key to decrypt message history."
											}
											return "Enter your homeserver and account credentials."
										},
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 13.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
								},
							},

							// Boxed list form + centered pill actions
							core.Show{
								When: isVerifying,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 20},
										Children: []core.Node{
											a.adwBoxedList(cx,
												a.adwEntryRow(cx, "Recovery Key", "EsT...", recoveryKey, false, doVerify),
											),
											core.View{
												Style: core.Style{AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													a.adwPillButton(cx, func() string {
														if busy.Get() {
															return "Verifying..."
														}
														return "Verify"
													}, adwButtonSuggested, doVerify),
													a.adwCompactButton(cx, func() string { return "Skip for Now" }, adwButtonFlat, func() {
														if a.matrix != nil {
															a.matrix.SkipVerification()
														}
													}),
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 20},
										Children: []core.Node{
											a.adwBoxedList(cx,
												a.adwEntryRow(cx, "Homeserver", "matrix.org", homeserver, false, doLogin),
												a.adwEntryRow(cx, "Username", "@alice:matrix.org", username, false, doLogin),
												a.adwEntryRow(cx, "Password", "Password", password, true, doLogin),
											),
											core.View{
												Style: core.Style{AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													a.adwPillButton(cx, func() string {
														if busy.Get() {
															return "Logging in..."
														}
														return "Log In"
													}, adwButtonSuggested, doLogin),
												},
											},
										},
									}
								},
							},

							// Inline error message
							core.Show{
								When: func() bool { return errMsg.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										ContentFunc: errMsg.Get,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:  12.5,
												Color:     a.palette().Red,
												TextAlign: core.TextAlignCenter,
											}
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}
}
