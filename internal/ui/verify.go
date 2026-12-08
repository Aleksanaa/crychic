// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"

	"crychic/internal/locales"
	"crychic/internal/state"
)

// verificationMemo tracks the store's interactive verification, notifying
// readers only when it changes.
func (a *App) verificationMemo(cx *core.Scope) *core.Memo[state.Verification] {
	return core.NewMemoFunc(cx, func() state.Verification {
		_ = a.rev.Get()
		var v state.Verification
		a.store.WithRLock(func(st *state.Store) { v = st.Verification })
		return v
	}, state.Verification.Equal)
}

// verificationPanel shows the steps of the active verification. dismissLabel
// names the button that closes a cancelled verification; headingSize controls
// the step title scale (24pt on the full-window login page, 18pt inside the
// workspace dialog); errMsg receives action errors.
func (a *App) verificationPanel(cx *core.Scope, verification *core.Memo[state.Verification], dismissLabel func() string, headingSize core.Points, errMsg *core.Signal[string]) core.Node {
	busy := core.NewSignal(cx, false)
	run := func(fn func(ctx context.Context) error) {
		if busy.Get() || a.matrix == nil {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := fn(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
				}
			})
		}()
	}
	cancel := func(mismatch bool) func() {
		return func() {
			run(func(ctx context.Context) error { return a.matrix.CancelVerification(ctx, mismatch) })
		}
	}
	dismiss := func() {
		if a.matrix != nil {
			a.matrix.DismissVerification()
		}
	}
	otherDevice := func() string {
		v := verification.Get()
		switch {
		case v.DeviceName != "":
			return v.DeviceName
		case v.DeviceID != "":
			return string(v.DeviceID)
		}
		return locales.VerifyOtherDeviceFallback(cx)
	}
	phase := core.NewMemo(cx, func() state.VerificationPhase { return verification.Get().Phase })

	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch phase.Get() {
		case state.VerificationIncoming:
			return a.verificationStep(cx, func() string { return locales.VerifyRequestTitle(cx) }, headingSize,
				func() string {
					return locales.VerifyRequestDesc(cx, otherDevice())
				},
				nil,
				a.adwPillButton(cx, func() string { return locales.VerifyAccept(cx) }, adwButtonSuggested, func() {
					run(a.matrix.AcceptVerification)
				}),
				a.adwCompactButton(cx, func() string { return locales.VerifyDecline(cx) }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationWaiting:
			return a.verificationStep(cx, func() string { return locales.VerifyWaitingTitle(cx) }, headingSize,
				func() string {
					v := verification.Get()
					if v.DeviceID == "" && !v.Incoming {
						return locales.VerifyWaitingAnyDesc(cx)
					}
					return locales.VerifyWaitingDeviceDesc(cx, otherDevice())
				},
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationShowQR:
			actions := []core.Node{}
			if verification.GetUntracked().EmojiAvailable {
				actions = append(actions, a.adwCompactButton(cx, func() string { return locales.VerifyCompareEmojiInstead(cx) }, adwButtonRegular, func() {
					run(a.matrix.StartEmojiVerification)
				}))
			}
			actions = append(actions, a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)))
			return a.verificationStep(cx, func() string { return locales.VerifyScanTitle(cx) }, headingSize,
				func() string { return locales.VerifyScanDesc(cx, otherDevice()) },
				a.qrCodeView(cx, verification.GetUntracked().QRCode, func() string { return locales.VerifyQRLabel(cx) }, 240),
				actions...,
			)
		case state.VerificationConfirmScan:
			return a.verificationStep(cx, func() string { return locales.VerifyConfirmScanTitle(cx) }, headingSize,
				func() string { return locales.VerifyConfirmScanDesc(cx, otherDevice()) },
				nil,
				a.adwPillButton(cx, func() string { return locales.CommonYes(cx) }, adwButtonSuggested, func() {
					run(a.matrix.ConfirmQRScan)
				}),
				a.adwCompactButton(cx, func() string { return locales.CommonNo(cx) }, adwButtonFlat, cancel(true)),
			)
		case state.VerificationCompare:
			return a.verificationStep(cx, func() string { return locales.VerifyCompareTitle(cx) }, headingSize,
				func() string {
					if len(verification.Get().Emojis) == 0 {
						return locales.VerifyCompareNumbersDesc(cx, otherDevice())
					}
					return locales.VerifyCompareEmojiDesc(cx, otherDevice())
				},
				a.sasView(cx, verification),
				a.adwPillButton(cx, func() string { return locales.VerifyTheyMatch(cx) }, adwButtonSuggested, func() {
					run(a.matrix.ConfirmVerification)
				}),
				a.adwCompactButton(cx, func() string { return locales.VerifyTheyDontMatch(cx) }, adwButtonFlat, cancel(true)),
			)
		case state.VerificationConfirmed:
			return a.verificationStep(cx, func() string { return locales.VerifyWaitingTitle(cx) }, headingSize,
				func() string { return locales.VerifyConfirmMatchDesc(cx, otherDevice()) },
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationFinishing:
			return a.verificationStep(cx, func() string { return locales.VerifyGettingKeysTitle(cx) }, headingSize,
				func() string {
					if verification.Get().DeviceID == "" {
						return locales.VerifyGettingKeysAnyDesc(cx)
					}
					return locales.VerifyGettingKeysDeviceDesc(cx, otherDevice())
				},
				a.verificationSpinner(),
			)
		case state.VerificationCancelled:
			return a.verificationStep(cx, func() string { return locales.VerifyCancelledTitle(cx) }, headingSize,
				func() string { return formatVerificationCancelReason(locales.For(cx), verification.Get().CancelKind) },
				nil,
				a.adwPillButton(cx, dismissLabel, adwButtonRegular, dismiss),
			)
		}
		return core.View{}
	})
}

// verificationStep lays out one verification step: heading, optional body and
// centered actions.
func (a *App) verificationStep(cx *core.Scope, title func() string, headingSize core.Points, description func() string, body core.Node, actions ...core.Node) core.Node {
	children := []core.Node{a.pageHeadingSized(title, headingSize, description)}
	if body != nil {
		children = append(children, body)
	}
	if len(actions) > 0 {
		children = append(children, core.View{
			Style:    core.Style{AlignItems: core.AlignCenter, Gap: 8},
			Children: actions,
		})
	}
	return core.View{Style: core.Style{Gap: 20}, Children: children}
}

func (a *App) pageHeadingSized(title func() string, titleSize core.Points, description func() string) core.Node {
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: titleSize, FontWeight: core.FontWeightBold, Color: a.palette().Text, TextAlign: core.TextAlignCenter}
				},
			},
			core.Text{
				ContentFunc: description,
				StyleFunc: func() core.Style {
					return core.Style{FontSize: 13.5, Color: a.palette().Subtext0, TextAlign: core.TextAlignCenter}
				},
			},
		},
	}
}

func (a *App) verificationSpinner() core.Node {
	return core.View{
		Style: core.Style{Height: core.Pt(48), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			nsui.Spinner{Size: 32, LineWidth: 3, Tint: func() core.Color { return a.palette().Blue }},
		},
	}
}

// sasView shows the short authentication string: emoji with their names, or
// three numbers when the other device does not support emoji.
func (a *App) sasView(cx *core.Scope, verification *core.Memo[state.Verification]) core.Node {
	v := verification.GetUntracked()
	cells := make([]core.Node, 0, max(len(v.Emojis), len(v.Decimals)))
	for _, e := range v.Emojis {
		specName := e.Description
		cells = append(cells, core.View{
			Style: core.Style{Width: core.Pt(76), AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				core.Text{Content: e.Emoji, Style: core.Style{FontSize: 36}},
				core.Text{
					ContentFunc: func() string {
						return formatSASEmojiName(locales.For(cx), specName)
					},
					MaxLines: 2,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 12, Color: a.palette().Subtext0, TextAlign: core.TextAlignCenter}
					},
				},
			},
		})
	}
	if len(v.Emojis) == 0 {
		for _, d := range v.Decimals {
			cells = append(cells, core.Text{
				Content: strconv.Itoa(d),
				StyleFunc: func() core.Style {
					return core.Style{FontFamily: core.FontMonospace, FontSize: 28, FontWeight: core.FontWeightBold, Color: a.palette().Text}
				},
			})
		}
	}
	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			Wrap:           core.Wrap,
			JustifyContent: core.JustifyCenter,
			Gap:            12,
		},
		Children: cells,
	}
}

// verifyDeviceStep is the login step for a signed-in but unverified device.
func (a *App) verifyDeviceStep(
	cx *core.Scope,
	verification *core.Memo[state.Verification],
	recoveryMode *core.Signal[bool],
	recoveryKey *core.Signal[string],
	busy *core.Signal[bool],
	errMsg *core.Signal[string],
	submitRecoveryKey func(),
) core.Node {
	type encryptionState struct{ checked, crossSigning, recoveryKey bool }
	enc := core.NewMemo(cx, func() encryptionState {
		_ = a.rev.Get()
		var e encryptionState
		a.store.WithRLock(func(st *state.Store) {
			e = encryptionState{st.Account.VerificationChecked, st.Account.HasCrossSigning, st.Account.HasSSSS}
		})
		return e
	})
	startSelfVerification := func() {
		if busy.Get() || a.matrix == nil {
			return
		}
		busy.Set(true)
		errMsg.Set("")
		go func() {
			err := a.matrix.StartSelfVerification(context.Background())
			cx.Post(func() {
				busy.Set(false)
				if err != nil {
					errMsg.Set(formatMatrixError(locales.For(cx), err))
				}
			})
		}()
	}
	logOut := func() {
		if a.matrix == nil {
			return
		}
		go func() { _ = a.matrix.Logout(context.Background()) }()
	}
	chevron := func(spinning func() bool) core.Node {
		return core.View{
			Style: core.Style{Width: core.Pt(24), Height: core.Pt(24), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
			Children: []core.Node{
				core.Show{
					When: spinning,
					Then: func(cx *core.Scope) core.Node {
						return nsui.Spinner{Size: 16, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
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
		}
	}

	return core.Show{
		When: func() bool { return verification.Get().Phase != state.VerificationIdle },
		Then: func(cx *core.Scope) core.Node {
			return a.verificationPanel(cx, verification, func() string { return locales.CommonBack(cx) }, 24, errMsg)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				e := enc.Get()
				switch {
				case !e.checked:
					return a.verificationSpinner()
				case !e.crossSigning:
					return a.verificationStep(cx, func() string { return locales.VerifyEncNotSetUpTitle(cx) }, 24,
						func() string { return locales.VerifyEncNotSetUpDesc(cx) },
						nil,
						a.adwCompactButton(cx, func() string { return locales.CommonLogOut(cx) }, adwButtonFlat, logOut),
					)
				}
				return core.Show{
					When: recoveryMode.Get,
					Then: func(cx *core.Scope) core.Node {
						return a.verificationStep(cx, func() string { return locales.VerifyEnterRecoveryTitle(cx) }, 24,
							func() string { return locales.VerifyEnterRecoveryDesc(cx) },
							a.adwBoxedList(cx,
								a.adwEntryRowFunc(cx, func() string { return locales.VerifyRecoveryKeyLabel(cx) }, func() string { return "EsT..." }, recoveryKey, false, submitRecoveryKey),
							),
							a.adwPillButton(cx, func() string {
								if busy.Get() {
									return locales.VerifyVerifying(cx)
								}
								return locales.VerifyAction(cx)
							}, adwButtonSuggested, submitRecoveryKey),
						)
					},
					Else: func(cx *core.Scope) core.Node {
						rows := []core.Node{
							a.adwActionRowFunc(cx, func() string { return locales.VerifyUseAnotherDevice(cx) },
								func() string { return locales.VerifyUseAnotherDeviceDesc(cx) },
								chevron(busy.Get), startSelfVerification),
						}
						if e.recoveryKey {
							rows = append(rows, a.adwActionRowFunc(cx, func() string { return locales.VerifyUseRecoveryKey(cx) },
								func() string { return locales.VerifyUseRecoveryKeyDesc(cx) },
								chevron(func() bool { return false }), func() {
									errMsg.Set("")
									recoveryMode.Set(true)
								}))
						}
						return a.verificationStep(cx, func() string { return locales.VerifyThisDeviceTitle(cx) }, 24,
							func() string { return locales.VerifyThisDeviceDesc(cx) },
							a.adwBoxedList(cx, rows...),
							a.adwCompactButton(cx, func() string { return locales.CommonLogOut(cx) }, adwButtonFlat, logOut),
						)
					},
				}
			})
		},
	}
}

// verificationDialog shows verifications while the workspace is open, such as
// requests from the user's other devices.
func (a *App) verificationDialog(cx *core.Scope) core.Node {
	verification := a.verificationMemo(cx)
	inWorkspace := core.NewMemo(cx, func() bool {
		_ = a.rev.Get()
		var ok bool
		a.store.WithRLock(func(st *state.Store) { ok = st.Account.LoggedIn && st.Account.Verified })
		return ok
	})
	errMsg := core.NewSignal(cx, "")
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool {
			return inWorkspace.Get() && verification.Get().Phase != state.VerificationIdle
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			if open || a.matrix == nil {
				return
			}
			errMsg.Set("")
			if verification.GetUntracked().Active() {
				go func() { _ = a.matrix.CancelVerification(context.Background(), false) }()
				return
			}
			a.matrix.DismissVerification()
		},
		TitleFunc: func() string { return locales.VerifyDialogTitle(cx) },
		Width:     420,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 24, Right: 24, Top: 20, Bottom: 12}, Gap: 12},
				Children: []core.Node{
					a.verificationPanel(cx, verification, func() string { return locales.CommonClose(cx) }, 18, errMsg),
					a.inlineError(errMsg),
				},
			},
		},
	})
}
