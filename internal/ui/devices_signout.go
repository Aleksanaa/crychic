// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// deviceSignOutDialog confirms signing devices out through the client-server
// API, asking for the password or a browser step when the server wants one.
func (a *App) deviceSignOutDialog(cx *core.Scope) core.Node {
	d := a.ownDevices
	busy := core.NewSignal(cx, false)
	errText := core.NewSignal(cx, "")
	password := core.NewSignal(cx, "")
	uia := core.NewSignal[*matrix.UIARequiredError](cx, nil)

	reset := func() {
		errText.Set("")
		password.Set("")
		uia.Set(nil)
	}
	closeDialog := func() {
		if busy.Get() {
			return
		}
		d.signOut.Set(nil)
		reset()
	}
	usePassword := func() bool {
		u := uia.Get()
		return u != nil && u.PasswordFlow
	}
	useBrowser := func() bool {
		u := uia.Get()
		return u != nil && !u.PasswordFlow
	}
	openFallback := func() {
		u := uia.GetUntracked()
		if u == nil || a.matrix == nil {
			return
		}
		cx.OpenURL(a.matrix.UIAFallbackURL(u.NextStage, u.Session), nil)
	}

	confirm := func() {
		deviceIDs := d.signOutIDs()
		if busy.Get() || len(deviceIDs) == 0 {
			return
		}
		var auth *matrix.DeviceAuth
		if u := uia.Get(); u != nil {
			auth = &matrix.DeviceAuth{Session: u.Session}
			if u.PasswordFlow {
				if password.Get() == "" {
					return
				}
				auth.Password = password.Get()
			}
		}
		busy.Set(true)
		errText.Set("")
		go func() {
			err := a.deleteOwnDevices(context.Background(), deviceIDs, auth)
			cx.Post(func() {
				busy.Set(false)
				var need *matrix.UIARequiredError
				switch {
				case errors.As(err, &need):
					uia.Set(need)
					password.Set("")
					if need.Rejected {
						errText.Set(locales.DeviceSignOutAuthFailed(cx))
					}
				case err != nil:
					errText.Set(formatMatrixError(locales.For(cx), err))
				default:
					d.signOut.Set(nil)
					reset()
					if d.detailsID.GetUntracked() != "" {
						d.detailsID.Set("")
					}
					a.showToast(locales.DeviceSignedOut(cx, len(deviceIDs)))
					a.refreshOwnDevices(cx)
				}
			})
		}()
	}

	prompt := func() string {
		deviceIDs := d.signOutIDs()
		if len(deviceIDs) == 1 {
			if dev, ok := d.ownDevice(deviceIDs[0]); ok {
				return locales.DeviceSignOutConfirmOne(cx, dev.DisplayName)
			}
		}
		return locales.DeviceSignOutConfirmMany(cx, len(deviceIDs))
	}

	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return len(d.signOutIDs()) > 0 },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closeDialog()
			}
		},
		TitleFunc: func() string { return locales.DeviceSignOutTitle(cx) },
		Width:     400,
		Body: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 10},
				Children: []core.Node{
					core.Text{
						ContentFunc: prompt,
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 13.5, Color: a.palette().Text}
						},
					},
					core.Show{
						When: usePassword,
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx, a.adwEntryRowFunc(cx,
								func() string { return locales.DeviceSignOutPassword(cx) }, nil,
								password, true, confirm))
						},
					},
					core.Show{
						When: useBrowser,
						Then: func(cx *core.Scope) core.Node {
							return a.adwBoxedList(cx, a.adwActionRowFunc(cx,
								func() string { return locales.DeviceSignOutBrowser(cx) },
								func() string { return locales.DeviceSignOutBrowserDesc(cx) },
								a.adwExternalLinkIcon(), openFallback))
						},
					},
					a.inlineError(errText),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return locales.CommonCancel(cx) }, adwButtonRegular, closeDialog),
			withTestID(a.adwCompactButton(cx, func() string {
				switch {
				case busy.Get():
					return locales.DeviceSigningOut(cx)
				case useBrowser():
					return locales.DeviceSignOutContinue(cx)
				default:
					return locales.DeviceSignOut(cx)
				}
			}, adwButtonDestructive, confirm), "device-sign-out-confirm"),
		},
	})
}
