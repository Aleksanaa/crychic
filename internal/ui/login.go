// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

type presetHomeserver struct {
	Domain      string
	Description func(*core.Scope) string
}

var commonHomeservers = []presetHomeserver{
	{Domain: "matrix.org", Description: locales.LoginPresetMatrixOrg},
	{Domain: "mozilla.org", Description: locales.LoginPresetMozilla},
	{Domain: "catgirl.cloud", Description: locales.LoginPresetCatgirlCloud},
	{Domain: "unredacted.org", Description: locales.LoginPresetUnredactedOrg},
}

func (a *App) loginView(cx *core.Scope) core.Node {
	customServer := core.NewSignal(cx, "")
	loginInfo := core.NewSignal[*matrix.LoginInfo](cx, nil)

	username := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	recoveryKey := core.NewSignal(cx, "")
	recoveryMode := core.NewSignal(cx, false)
	verification := a.verificationMemo(cx)

	checkingTarget := core.NewSignal(cx, "")
	busy := core.NewSignal(cx, false)
	waitingBrowser := core.NewSignal(cx, false)
	waitingDevice := core.NewSignal(cx, false)
	deviceCode := core.NewSignal[*matrix.DeviceCode](cx, nil)
	errMsg := core.NewSignal(cx, "")

	var cancelMu sync.Mutex
	var loginCancel context.CancelFunc
	cancelLoginWait := func() {
		cancelMu.Lock()
		fn := loginCancel
		loginCancel = nil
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
			errMsg.Set(locales.LoginErrEnterHomeserver(cx))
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
					errMsg.Set(formatMatrixError(locales.For(cx), err))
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

	// loginAttempt identifies the current browser or device login, so results
	// from a cancelled attempt never touch the state of a newer one.
	loginAttempt := 0
	isWaiting := func() bool { return waitingBrowser.Get() || waitingDevice.Get() }
	stopLoginWait := func() {
		cancelLoginWait()
		loginAttempt++
		waitingBrowser.Set(false)
		waitingDevice.Set(false)
		deviceCode.Set(nil)
	}
	// startLoginWait runs login in the background and reports its result on
	// the UI thread unless the user cancelled it first.
	startLoginWait := func(waiting *core.Signal[bool], login func(ctx context.Context, attempt int) error, onError func(error)) {
		info := loginInfo.Get()
		ctx, cancel := context.WithCancel(context.Background())
		cancelMu.Lock()
		loginCancel = cancel
		cancelMu.Unlock()
		loginAttempt++
		attempt := loginAttempt

		waiting.Set(true)
		errMsg.Set("")
		go func() {
			defer cancel()
			err := login(ctx, attempt)
			cx.Post(func() {
				if attempt != loginAttempt {
					return
				}
				stopLoginWait()
				if err != nil {
					if !errors.Is(err, context.Canceled) {
						onError(err)
					}
					return
				}
				a.prefsStore.Update(func(p *config.Preferences) {
					p.LastHomeserver = info.HomeserverURL
				})
				a.showToast(locales.LoginSignedIn(cx))
			})
		}()
	}
	showError := func(err error) { errMsg.Set(formatMatrixError(locales.For(cx), err)) }

	doBrowserLogin := func() {
		info := loginInfo.Get()
		if info == nil || busy.Get() || isWaiting() || a.matrix == nil {
			return
		}
		lang := i18n.Language(cx)
		startLoginWait(waitingBrowser, func(ctx context.Context, _ int) error {
			return a.matrix.LoginBrowser(ctx, info, func(acceptLang string) matrix.AuthCallbackCopy {
				return authCallbackCopyFor(lang, acceptLang)
			}, func(authURL string) {
				cx.Post(func() {
					cx.OpenURL(authURL, nil)
				})
			})
		}, showError)
	}

	doDeviceLogin := func() {
		info := loginInfo.Get()
		if info == nil || busy.Get() || isWaiting() || a.matrix == nil {
			return
		}
		startLoginWait(waitingDevice, func(ctx context.Context, attempt int) error {
			return a.matrix.LoginDeviceCode(ctx, info, func(code matrix.DeviceCode) {
				cx.Post(func() {
					if attempt == loginAttempt {
						deviceCode.Set(&code)
					}
				})
			})
		}, func(err error) {
			switch {
			case errors.Is(err, matrix.ErrDeviceCodeExpired):
				errMsg.Set(locales.LoginDeviceCodeExpired(cx))
			case errors.Is(err, matrix.ErrDeviceCodeDenied):
				errMsg.Set(locales.LoginDeviceCodeDenied(cx))
			default:
				showError(err)
			}
		})
	}

	doPasswordLogin := func() {
		info := loginInfo.Get()
		if info == nil || busy.Get() || isWaiting() || a.matrix == nil {
			return
		}
		user := username.Get()
		pass := password.Get()
		if user == "" || pass == "" {
			errMsg.Set(locales.LoginErrEnterCredentials(cx))
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.Login(context.Background(), info.HomeserverURL, user, pass)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.prefsStore.Update(func(p *config.Preferences) {
					p.LastHomeserver = info.HomeserverURL
				})
				a.showToast(locales.LoginSignedIn(cx))
			})
		}()
	}

	doVerify := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		key := recoveryKey.Get()
		if key == "" {
			errMsg.Set(locales.LoginErrEnterRecoveryKey(cx))
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.Verify(context.Background(), key)
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				a.showToast(locales.LoginDeviceVerified(cx))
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
				Position:   core.Relative,
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Direction:  core.Column,
				Overflow:   core.Hidden,
				Background: a.palette().ViewBG,
			}
		},
		Children: []core.Node{
			a.setupBackdrop(),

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
								When: func() bool {
									if isVerifying() {
										return recoveryMode.Get() && verification.Get().Phase == state.VerificationIdle
									}
									return loginInfo.Get() != nil
								},
								Then: func(cx *core.Scope) core.Node {
									return a.adwIconButtonFunc(cx, lucide.ArrowLeft, func() string { return locales.CommonBack(cx) }, nil, func() {
										errMsg.Set("")
										if isVerifying() {
											recoveryMode.Set(false)
											return
										}
										stopLoginWait()
										loginInfo.Set(nil)
									})
								},
							},
						},
					},
					a.adwIconButtonFunc(cx, lucide.SunMoon, func() string { return locales.ThemeSwitchAction(cx) }, nil, func() {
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
									return a.verifyDeviceStep(cx, verification, recoveryMode, recoveryKey, busy, errMsg, doVerify)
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
													func() string { return preset.Description(cx) },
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
											rows = append(rows, a.adwEntryRowWithSuffixFunc(
												cx,
												func() string { return locales.LoginCustomHomeserver(cx) },
												func() string { return "example.org" },
												customServer,
												false,
												func() { checkServer("__custom__", customServer.Get()) },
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
																return a.adwIconButtonFunc(cx, lucide.ArrowRight, func() string { return locales.CommonContinue(cx) }, nil, func() {
																	checkServer("__custom__", customServer.Get())
																})
															},
														},
													},
												},
											))

											return core.View{
												Style: core.Style{Gap: 20},
												Children: []core.Node{
													core.View{
														Style: core.Style{AlignItems: core.AlignCenter, Gap: 10},
														Children: []core.Node{
															core.Text{
																ContentFunc: func() string { return locales.LoginChooseHomeserver(cx) },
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
																			return core.Style{
																				Padding:      edgesXY(9, 2),
																				CornerRadius: 999,
																				Background:   a.palette().ActiveBG,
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
																						Color:      a.palette().Text,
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
												if code := deviceCode.Get(); code != nil {
													return a.deviceCodeStep(cx, *code, stopLoginWait)
												}

												var children []core.Node
												children = append(children, core.View{
													Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string { return locales.LoginLogInTo(cx, info.ServerName) },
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
													methods := []core.Node{
														a.loginMethodButton(func() string { return locales.LoginContinueInBrowser(cx) }, func() string { return locales.LoginWaitingForBrowser(cx) }, waitingBrowser.Get, adwButtonSuggested, doBrowserLogin),
													}
													if info.SupportsDeviceCode {
														methods = append(methods, a.loginMethodButton(func() string { return locales.LoginWithAnotherDevice(cx) }, func() string { return locales.LoginRequestingCode(cx) }, waitingDevice.Get, adwButtonRegular, doDeviceLogin))
													}
													// Fixed-height slot for Cancel so the buttons never shift layout
													methods = append(methods, core.View{
														Style: core.Style{
															Height:         core.Pt(34),
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifyCenter,
														},
														Children: []core.Node{
															core.Show{
																When: isWaiting,
																Then: func(cx *core.Scope) core.Node {
																	return a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, stopLoginWait)
																},
															},
														},
													})
													children = append(children, core.View{
														Style:    core.Style{AlignItems: core.AlignCenter, Gap: 8},
														Children: methods,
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
																ContentFunc: func() string { return locales.CommonOr(cx) },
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
															a.adwEntryRowFunc(cx, func() string { return locales.LoginUsername(cx) }, func() string { return "alice" }, username, false, doPasswordLogin),
															a.adwEntryRowFunc(cx, func() string { return locales.LoginPassword(cx) }, func() string { return locales.LoginPassword(cx) }, password, true, doPasswordLogin),
														),
														core.View{
															Style: core.Style{AlignItems: core.AlignCenter},
															Children: []core.Node{
																a.adwPillButton(cx, func() string {
																	if busy.Get() {
																		return locales.LoginLoggingIn(cx)
																	}
																	return locales.LoginLogIn(cx)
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

							a.inlineError(errMsg),
						},
					},
				},
			},
		},
	}
}

// loginMethodButton is a pill button that shows an in-place spinner and a
// waiting label while its login method runs.
func (a *App) loginMethodButton(label, waitingLabel func() string, waiting func() bool, kind adwButtonKind, onPress func()) core.Node {
	foreground := func() core.Color {
		if kind == adwButtonSuggested {
			return a.palette().AccentFG
		}
		return a.palette().Text
	}
	return core.View{
		OnPress: func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			st := core.Style{
				Height:         core.Pt(38),
				MinWidth:       core.Pt(240),
				Padding:        edgesXY(22, 0),
				CornerRadius:   999,
				Direction:      core.Row,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Gap:            8,
			}
			if kind == adwButtonSuggested {
				st.Background = p.Blue
				st.Hover = &core.Style{Opacity: core.Alpha(0.9)}
			} else {
				st.Background = p.Surface0
				st.Hover = &core.Style{Background: p.Surface1}
			}
			return st
		},
		Children: []core.Node{
			core.Show{
				When: waiting,
				Then: func(cx *core.Scope) core.Node {
					return nsui.Spinner{Size: 15, LineWidth: 2, Tint: foreground}
				},
			},
			core.Text{
				ContentFunc: func() string {
					if waiting() {
						return waitingLabel()
					}
					return label()
				},
				StyleFunc: func() core.Style {
					return core.Style{Color: foreground(), FontSize: 14, FontWeight: core.FontWeightBold}
				},
			},
		},
	}
}

func authCallbackCopyFor(lang, acceptLang string) matrix.AuthCallbackCopy {
	candidate := strings.TrimSpace(lang)
	if candidate == "" {
		candidate = strings.TrimSpace(acceptLang)
	}
	matched := locales.Catalog.Match(candidate)
	if matched == "" {
		matched = locales.Source
	}
	msgs := locales.In(matched)
	return matrix.AuthCallbackCopy{
		Lang:          matched,
		SignedInTitle: msgs.AuthCallbackSignedInTitle(),
		FailedTitle:   msgs.AuthCallbackFailedTitle(),
		Success:       msgs.AuthCallbackSuccess(),
		Cancelled:     msgs.AuthCallbackCancelled,
		StateMismatch: msgs.AuthCallbackStateMismatch(),
		MissingCode:   msgs.AuthCallbackMissingCode(),
		MissingToken:  msgs.AuthCallbackMissingToken(),
	}
}
