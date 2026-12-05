// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

type presetHomeserver struct {
	Domain      string
	Description string
}

var commonHomeservers = []presetHomeserver{
	{Domain: "matrix.org", Description: "The main public Matrix homeserver"},
	{Domain: "mozilla.org", Description: "Mozilla community"},
	{Domain: "nixos.org", Description: "NixOS community"},
	{Domain: "kde.org", Description: "KDE community"},
}

func (a *App) loginView(cx *core.Scope) core.Node {
	customServer := core.NewSignal(cx, "")
	loginInfo := core.NewSignal[*matrix.LoginInfo](cx, nil)

	username := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	recoveryKey := core.NewSignal(cx, "")

	checkingTarget := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	waitingBrowser := core.NewSignal(cx, false)
	errMsg := core.NewSignal(cx, "")

	var cancelMu sync.Mutex
	var browserCancel context.CancelFunc
	cancelBrowser := func() {
		cancelMu.Lock()
		fn := browserCancel
		browserCancel = nil
		cancelMu.Unlock()
		if fn != nil {
			fn()
		}
	}

	checkServer := func(slotKey, target string) {
		if busy.Get() || a.matrix == nil {
			return
		}
		if target == "" {
			errMsg.Set("Enter a homeserver address.")
			return
		}
		busy.Set(true)
		checkingTarget.Set(slotKey)
		errMsg.Set("")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15_000_000_000)
			defer cancel()
			info, err := a.matrix.DiscoverAndGetFlows(ctx, target)
			cx.Post(func() {
				busy.Set(false)
				checkingTarget.Set("")
				if err != nil {
					errMsg.Set(err.Error())
					return
				}
				loginInfo.Set(info)
				if info.PrefillUser != "" {
					username.Set(info.PrefillUser)
				}
				password.Set("")
				errMsg.Set("")
			})
		}()
	}

	doBrowserLogin := func() {
		info := loginInfo.Get()
		if info == nil || busy.Get() || waitingBrowser.Get() || a.matrix == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancelMu.Lock()
		browserCancel = cancel
		cancelMu.Unlock()

		waitingBrowser.Set(true)
		errMsg.Set("")
		go func() {
			defer cancel()
			err := a.matrix.LoginBrowser(ctx, info, func(authURL string) {
				cx.Post(func() {
					cx.OpenURL(authURL, nil)
				})
			})
			cx.Post(func() {
				waitingBrowser.Set(false)
				cancelMu.Lock()
				browserCancel = nil
				cancelMu.Unlock()
				if err != nil {
					if errors.Is(err, context.Canceled) {
						return
					}
					errMsg.Set(err.Error())
					return
				}
				a.prefs.LastHomeserver = info.HomeserverURL
				a.showToast("Signed in")
			})
		}()
	}

	doPasswordLogin := func() {
		info := loginInfo.Get()
		if info == nil || busy.Get() || waitingBrowser.Get() || a.matrix == nil {
			return
		}
		user := username.Get()
		pass := password.Get()
		if user == "" || pass == "" {
			errMsg.Set("Enter your username and password.")
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.Login(context.Background(), info.HomeserverURL, user, pass)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(err.Error())
					return
				}
				a.prefs.LastHomeserver = info.HomeserverURL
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
			// Flat AdwHeaderBar: Back button on step 2, theme toggle on the right
			core.View{
				Style: core.Style{
					Height:         core.Pt(46),
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        edgesXY(10, 0),
				},
				Children: []core.Node{
					core.View{
						Children: []core.Node{
							core.Show{
								When: func() bool { return !isVerifying() && loginInfo.Get() != nil },
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButton(cx, lucide.ArrowLeft, "Back", nil, func() {
										cancelBrowser()
										waitingBrowser.Set(false)
										loginInfo.Set(nil)
										errMsg.Set("")
									})
								},
							},
						},
					},
					a.adwIconButton(cx, lucide.SunMoon, "Switch color scheme", nil, func() {
						a.toggleTheme(cx)
					}),
				},
			},

			// Centered AdwClamp directly on window canvas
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
							Width:    core.Pct(100),
							MaxWidth: core.Pt(380),
							Gap:      20,
						},
						Children: []core.Node{
							// Step 3: Verify device
							core.Show{
								When: isVerifying,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 20},
										Children: []core.Node{
											core.View{
												Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													core.Text{
														Content: "Verify This Device",
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:   24,
																FontWeight: core.FontWeightBold,
																Color:      a.palette().Text,
															}
														},
													},
													core.Text{
														Content: "Enter your recovery key to decrypt message history.",
														StyleFunc: func() core.Style {
															return core.Style{
																FontSize:  13.5,
																Color:     a.palette().Subtext0,
																TextAlign: core.TextAlignCenter,
															}
														},
													},
												},
											},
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
									return core.Show{
										When: func() bool { return loginInfo.Get() == nil },
										// Step 1: Homeserver introduction page
										Then: func(cx *core.Scope) core.Node {
											rows := make([]core.Node, 0, len(commonHomeservers)+1)
											for _, hs := range commonHomeservers {
												preset := hs
												rows = append(rows, a.adwActionRow(
													cx,
													preset.Domain,
													func() string { return preset.Description },
													core.View{
														Style: core.Style{
															Width:          core.Pt(24),
															Height:         core.Pt(24),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.Show{
																When: func() bool { return checkingTarget.Get() == preset.Domain },
																Then: func(cx *core.Scope) core.Node {
																	return nsui.Spinner{
																		Size:      16,
																		LineWidth: 2,
																		Tint:      func() core.Color { return a.palette().Blue },
																	}
																},
																Else: func(cx *core.Scope) core.Node {
																	return core.Icon{
																		SVG: lucide.ChevronRight(),
																		StyleFunc: func() core.Style {
																			return core.Style{FontSize: 16, Color: a.palette().Overlay1}
																		},
																	}
																},
															},
														},
													},
													func() { checkServer(preset.Domain, preset.Domain) },
												))
											}

											// Last row: Custom homeserver entry with in-place spinner
											rows = append(rows, core.View{
												StyleFunc: func() core.Style {
													return core.Style{
														Direction:  core.Row,
														AlignItems: core.AlignCenter,
														MinHeight:  core.Pt(56),
														Padding:    core.Edges{Left: 14, Right: 10, Top: 7, Bottom: 7},
														Gap:        8,
														Hover:      &core.Style{Background: a.palette().HoverBG},
													}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
														Children: []core.Node{
															core.Text{
																Content: "Custom homeserver",
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   11.5,
																		FontWeight: core.FontWeightMedium,
																		Color:      a.palette().Subtext0,
																	}
																},
															},
															core.Input{
																Value:       customServer.Get,
																Placeholder: "example.org",
																OnChange:    func(s string) { customServer.Set(s) },
																OnSubmit:    func(s string) { checkServer("__custom__", s) },
																StyleFunc: func() core.Style {
																	return core.Style{
																		Height:   core.Pt(24),
																		FontSize: 14,
																		Color:    a.palette().Text,
																	}
																},
															},
														},
													},
													core.View{
														Style: core.Style{
															Width:          core.Pt(32),
															Height:         core.Pt(32),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.Show{
																When: func() bool { return checkingTarget.Get() == "__custom__" },
																Then: func(cx *core.Scope) core.Node {
																	return nsui.Spinner{
																		Size:      16,
																		LineWidth: 2,
																		Tint:      func() core.Color { return a.palette().Blue },
																	}
																},
																Else: func(cx *core.Scope) core.Node {
																	return a.adwIconButton(cx, lucide.ArrowRight, "Continue", nil, func() {
																		checkServer("__custom__", customServer.Get())
																	})
																},
															},
														},
													},
												},
											})

											return core.View{
												Style: core.Style{Gap: 20},
												Children: []core.Node{
													core.View{
														Style: core.Style{AlignItems: core.AlignCenter, Gap: 10},
														Children: []core.Node{
															core.Text{
																Content: "Choose a Homeserver",
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   24,
																		FontWeight: core.FontWeightBold,
																		Color:      a.palette().Text,
																	}
																},
															},
															// Structural Matrix ID visual: @user : [ example.org ]
															core.View{
																StyleFunc: func() core.Style {
																	p := a.palette()
																	return core.Style{
																		Direction:    core.Row,
																		AlignItems:   core.AlignCenter,
																		Gap:          2,
																		Padding:      core.Edges{Left: 12, Right: 6, Top: 5, Bottom: 5},
																		CornerRadius: 999,
																		Background:   p.CardBG,
																		BorderWidth:  1,
																		BorderColor:  p.Hairline,
																	}
																},
																Children: []core.Node{
																	core.Text{
																		Content: "@user",
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontFamily: core.FontMonospace,
																				FontSize:   13,
																				Color:      a.palette().Overlay1,
																			}
																		},
																	},
																	core.Text{
																		Content: ":",
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontFamily: core.FontMonospace,
																				FontSize:   13,
																				Color:      a.palette().Overlay0,
																				Margin:     edgesXY(2, 0),
																			}
																		},
																	},
																	core.View{
																		StyleFunc: func() core.Style {
																			p := a.palette()
																			return core.Style{
																				Padding:      edgesXY(9, 2),
																				CornerRadius: 999,
																				Background:   p.AccentSoft,
																				BorderWidth:  1,
																				BorderColor:  p.AccentBorder,
																			}
																		},
																		Children: []core.Node{
																			core.Text{
																				ContentFunc: func() string {
																					if s := customServer.Get(); s != "" {
																						return s
																					}
																					return "example.org"
																				},
																				StyleFunc: func() core.Style {
																					return core.Style{
																						FontFamily: core.FontMonospace,
																						FontSize:   13,
																						FontWeight: core.FontWeightSemibold,
																						Color:      a.palette().Blue,
																					}
																				},
																			},
																		},
																	},
																},
															},
														},
													},
													a.adwBoxedList(cx, rows...),
												},
											}
										},
										// Step 2: Authentication methods detected from the server
										Else: func(cx *core.Scope) core.Node {
											return core.Dynamic(func(cx *core.Scope) core.Node {
												info := loginInfo.Get()
												if info == nil {
													return core.View{}
												}

												var children []core.Node
												children = append(children, core.View{
													Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														core.Text{
															Content: "Log in to " + info.ServerName,
															StyleFunc: func() core.Style {
																return core.Style{
																	FontSize:   24,
																	FontWeight: core.FontWeightBold,
																	Color:      a.palette().Text,
																}
															},
														},
														core.Text{
															Content: info.HomeserverURL,
															StyleFunc: func() core.Style {
																return core.Style{
																	FontSize: 12.5,
																	Color:    a.palette().Subtext0,
																}
															},
														},
													},
												})

												if info.SupportsBrowser() {
													children = append(children, core.View{
														Style: core.Style{AlignItems: core.AlignCenter, Gap: 8},
														Children: []core.Node{
															core.View{
																OnPress: func(core.PressEvent) { doBrowserLogin() },
																StyleFunc: func() core.Style {
																	p := a.palette()
																	return core.Style{
																		Height:         core.Pt(38),
																		MinWidth:       core.Pt(190),
																		Padding:        edgesXY(22, 0),
																		CornerRadius:   999,
																		Background:     p.Blue,
																		Direction:      core.Row,
																		AlignItems:     core.AlignCenter,
																		JustifyContent: core.JustifyCenter,
																		Gap:            8,
																		Hover:          &core.Style{Opacity: core.Alpha(0.9)},
																	}
																},
																Children: []core.Node{
																	core.Show{
																		When: waitingBrowser.Get,
																		Then: func(cx *core.Scope) core.Node {
																			return nsui.Spinner{
																				Size:      15,
																				LineWidth: 2,
																				Tint:      func() core.Color { return a.palette().AccentFG },
																			}
																		},
																	},
																	core.Text{
																		ContentFunc: func() string {
																			if waitingBrowser.Get() {
																				return "Waiting for Browser"
																			}
																			return "Continue in Browser"
																		},
																		StyleFunc: func() core.Style {
																			return core.Style{
																				Color:      a.palette().AccentFG,
																				FontSize:   14,
																				FontWeight: core.FontWeightBold,
																			}
																		},
																	},
																},
															},
															// Fixed-height slot for Cancel so button never shifts layout
															core.View{
																Style: core.Style{
																	Height:         core.Pt(34),
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																},
																Children: []core.Node{
																	core.Show{
																		When: waitingBrowser.Get,
																		Then: func(cx *core.Scope) core.Node {
																			return a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonFlat, func() {
																				cancelBrowser()
																				waitingBrowser.Set(false)
																			})
																		},
																	},
																},
															},
														},
													})
												}

												if info.SupportsBrowser() && info.SupportsPassword {
													children = append(children, core.View{
														Style: core.Style{
															Direction:  core.Row,
															AlignItems: core.AlignCenter,
															Gap:        12,
														},
														Children: []core.Node{
															core.View{StyleFunc: func() core.Style {
																return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.palette().Hairline}
															}},
															core.Text{
																Content: "or",
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 12, Color: a.palette().Overlay1}
																},
															},
															core.View{StyleFunc: func() core.Style {
																return core.Style{FlexGrow: 1, Height: core.Pt(1), Background: a.palette().Hairline}
															}},
														},
													})
												}

												if info.SupportsPassword {
													btnKind := adwButtonSuggested
													if info.SupportsBrowser() {
														btnKind = adwButtonRegular
													}
													children = append(children,
														a.adwBoxedList(cx,
															a.adwEntryRow(cx, "Username", "alice", username, false, doPasswordLogin),
															a.adwEntryRow(cx, "Password", "Password", password, true, doPasswordLogin),
														),
														core.View{
															Style: core.Style{AlignItems: core.AlignCenter},
															Children: []core.Node{
																a.adwPillButton(cx, func() string {
																	if busy.Get() {
																		return "Logging in..."
																	}
																	return "Log In"
																}, btnKind, doPasswordLogin),
															},
														},
													)
												}

												return core.View{
													Style:    core.Style{Gap: 18},
													Children: children,
												}
											})
										},
									}
								},
							},

							// Fixed-height error slot so appearing/disappearing errors never shift UI
							core.View{
								Style: core.Style{
									MinHeight:      core.Pt(20),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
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
			},
		},
	}
}
