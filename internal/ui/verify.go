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
func (a *App) verificationPanel(cx *core.Scope, verification *core.Memo[state.Verification], dismissLabel string, headingSize core.Points, errMsg *core.Signal[string]) core.Node {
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
					errMsg.Set(err.Error())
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
		return "the other device"
	}
	phase := core.NewMemo(cx, func() state.VerificationPhase { return verification.Get().Phase })

	return core.Dynamic(func(cx *core.Scope) core.Node {
		switch phase.Get() {
		case state.VerificationIncoming:
			return a.verificationStep(cx, "Verification Request", headingSize,
				func() string {
					return otherDevice() + " wants to verify with this device. Accept only if you started this."
				},
				nil,
				a.adwPillButton(cx, func() string { return "Accept" }, adwButtonSuggested, func() {
					run(a.matrix.AcceptVerification)
				}),
				a.adwCompactButton(cx, func() string { return "Decline" }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationWaiting:
			return a.verificationStep(cx, "Waiting for Other Device", headingSize,
				func() string {
					v := verification.Get()
					if v.DeviceID == "" && !v.Incoming {
						return "Accept the request on one of your other signed-in devices."
					}
					return "Continue on " + otherDevice() + "."
				},
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationShowQR:
			actions := []core.Node{}
			if verification.GetUntracked().EmojiAvailable {
				actions = append(actions, a.adwCompactButton(cx, func() string { return "Compare Emoji Instead" }, adwButtonRegular, func() {
					run(a.matrix.StartEmojiVerification)
				}))
			}
			actions = append(actions, a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonFlat, cancel(false)))
			return a.verificationStep(cx, "Scan the Code", headingSize,
				func() string { return "Scan this code with " + otherDevice() + "." },
				a.qrCodeView(verification.GetUntracked().QRCode, "Verification code", 240),
				actions...,
			)
		case state.VerificationConfirmScan:
			return a.verificationStep(cx, "Confirm Scan", headingSize,
				func() string { return "Does " + otherDevice() + " show that the code was scanned?" },
				nil,
				a.adwPillButton(cx, func() string { return "Yes" }, adwButtonSuggested, func() {
					run(a.matrix.ConfirmQRScan)
				}),
				a.adwCompactButton(cx, func() string { return "No" }, adwButtonFlat, cancel(true)),
			)
		case state.VerificationCompare:
			return a.verificationStep(cx, "Compare Emoji", headingSize,
				func() string {
					if len(verification.Get().Emojis) == 0 {
						return "Confirm that " + otherDevice() + " shows the same numbers."
					}
					return "Confirm that " + otherDevice() + " shows the same emoji in the same order."
				},
				a.sasView(verification),
				a.adwPillButton(cx, func() string { return "They Match" }, adwButtonSuggested, func() {
					run(a.matrix.ConfirmVerification)
				}),
				a.adwCompactButton(cx, func() string { return "They Don't Match" }, adwButtonFlat, cancel(true)),
			)
		case state.VerificationConfirmed:
			return a.verificationStep(cx, "Waiting for Other Device", headingSize,
				func() string { return "Confirm the match on " + otherDevice() + " too." },
				a.verificationSpinner(),
				a.adwCompactButton(cx, func() string { return "Cancel" }, adwButtonFlat, cancel(false)),
			)
		case state.VerificationFinishing:
			return a.verificationStep(cx, "Getting Keys", headingSize,
				func() string {
					if verification.Get().DeviceID == "" {
						return "Copying encryption keys from your other devices."
					}
					return "Copying encryption keys from " + otherDevice() + "."
				},
				a.verificationSpinner(),
			)
		case state.VerificationCancelled:
			return a.verificationStep(cx, "Verification Cancelled", headingSize,
				func() string { return verification.Get().CancelReason },
				nil,
				a.adwPillButton(cx, func() string { return dismissLabel }, adwButtonRegular, dismiss),
			)
		}
		return core.View{}
	})
}

// verificationStep lays out one verification step: heading, optional body and
// centered actions.
func (a *App) verificationStep(cx *core.Scope, title string, headingSize core.Points, description func() string, body core.Node, actions ...core.Node) core.Node {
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

// pageHeading renders the centered title and description used on the login pages.
func (a *App) pageHeading(title string, description func() string) core.Node {
	return a.pageHeadingSized(title, 24, description)
}

func (a *App) pageHeadingSized(title string, titleSize core.Points, description func() string) core.Node {
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Text{
				Content: title,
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
func (a *App) sasView(verification *core.Memo[state.Verification]) core.Node {
	v := verification.GetUntracked()
	cells := make([]core.Node, 0, max(len(v.Emojis), len(v.Decimals)))
	for _, e := range v.Emojis {
		cells = append(cells, core.View{
			Style: core.Style{Width: core.Pt(76), AlignItems: core.AlignCenter, Gap: 4},
			Children: []core.Node{
				core.Text{Content: e.Emoji, Style: core.Style{FontSize: 36}},
				core.Text{
					Content:  e.Description,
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
					errMsg.Set(err.Error())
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
			return a.verificationPanel(cx, verification, "Back", 24, errMsg)
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Dynamic(func(cx *core.Scope) core.Node {
				e := enc.Get()
				switch {
				case !e.checked:
					return a.verificationSpinner()
				case !e.crossSigning:
					return a.verificationStep(cx, "Encryption Not Set Up", 24,
						func() string { return "Set up encryption in another Matrix app, then sign in here again." },
						nil,
						a.adwCompactButton(cx, func() string { return "Log Out" }, adwButtonFlat, logOut),
					)
				}
				return core.Show{
					When: recoveryMode.Get,
					Then: func(cx *core.Scope) core.Node {
						return a.verificationStep(cx, "Enter Recovery Key", 24,
							func() string { return "Enter your recovery key or passphrase to decrypt message history." },
							a.adwBoxedList(cx,
								a.adwEntryRow(cx, "Recovery Key", "EsT...", recoveryKey, false, submitRecoveryKey),
							),
							a.adwPillButton(cx, func() string {
								if busy.Get() {
									return "Verifying..."
								}
								return "Verify"
							}, adwButtonSuggested, submitRecoveryKey),
						)
					},
					Else: func(cx *core.Scope) core.Node {
						rows := []core.Node{
							a.adwActionRow(cx, "Use Another Device",
								func() string { return "Compare emoji with a device that is already signed in" },
								chevron(busy.Get), startSelfVerification),
						}
						if e.recoveryKey {
							rows = append(rows, a.adwActionRow(cx, "Use Recovery Key",
								func() string { return "Enter the key you saved when you set up encryption" },
								chevron(func() bool { return false }), func() {
									errMsg.Set("")
									recoveryMode.Set(true)
								}))
						}
						return a.verificationStep(cx, "Verify This Device", 24,
							func() string { return "Confirm it's you to read your encrypted messages." },
							a.adwBoxedList(cx, rows...),
							a.adwCompactButton(cx, func() string { return "Log Out" }, adwButtonFlat, logOut),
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
		Title: "Device Verification",
		Width: 420,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.Edges{Left: 24, Right: 24, Top: 20, Bottom: 12}, Gap: 12},
				Children: []core.Node{
					a.verificationPanel(cx, verification, "Close", 18, errMsg),
					a.inlineError(errMsg),
				},
			},
		},
	})
}
