// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// deviceDetailsDialog shows one of the user's signed-in devices.
func (a *App) deviceDetailsDialog(cx *core.Scope) core.Node {
	d := a.ownDevices
	device := core.NewMemo(cx, func() *matrix.OwnDeviceInfo {
		dev, ok := d.ownDevice(d.detailsID.Get())
		if !ok {
			return nil
		}
		return &dev
	})
	// A finished verification changes some device's trust, so reload the list.
	verification := a.verificationMemo(cx)
	wasActive := false
	cx.Effect(func() {
		active := verification.Get().Active()
		if wasActive && !active && d.list.GetUntracked() != nil {
			cx.Untrack(func() { a.refreshOwnDevices(cx) })
		}
		wasActive = active
	})
	return a.adwPopup(cx, adwPopupSpec{
		Open: func() bool { return device.Get() != nil },
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				d.detailsID.Set("")
			}
		},
		TitleFunc: func() string {
			if dev := device.Get(); dev != nil {
				return dev.DisplayName
			}
			return ""
		},
		Width: 420,
		Body: []core.Node{
			// Rebuild only when another device opens, so a list refresh keeps the name draft.
			core.Dynamic(func(cx *core.Scope) core.Node {
				var dev matrix.OwnDeviceInfo
				var ok bool
				deviceID := d.detailsID.Get()
				cx.Untrack(func() { dev, ok = d.ownDevice(deviceID) })
				if !ok {
					return nil
				}
				return core.View{
					Style:    core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 12, Bottom: 20}, Gap: 14},
					Children: a.deviceDetailsGroups(cx, dev),
				}
			}),
		},
	})
}

func (a *App) deviceDetailsGroups(cx *core.Scope, dev matrix.OwnDeviceInfo) []core.Node {
	deviceID := string(dev.DeviceID)
	nameInput := core.NewSignal(cx, dev.DisplayName)
	savedName := core.NewSignal(cx, dev.DisplayName)
	saving := core.NewSignal(cx, false)
	hasNameChanges := func() bool {
		name := strings.TrimSpace(nameInput.Get())
		return name != "" && name != savedName.Get()
	}
	saveName := func() {
		if saving.Get() || !hasNameChanges() {
			return
		}
		name := strings.TrimSpace(nameInput.Get())
		saving.Set(true)
		go func() {
			err := a.renameOwnDevice(context.Background(), dev.DeviceID, name)
			cx.Post(func() {
				saving.Set(false)
				if err != nil {
					a.showToast(locales.DeviceRenameFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(name)
				nameInput.Set(name)
				a.ownDevices.setOwnDeviceName(dev.DeviceID, name)
			})
		}()
	}
	nameRow := a.adwEntryRowWithSuffixFunc(cx,
		func() string { return locales.DeviceName(cx) },
		nil,
		nameInput, false, saveName,
		a.adwEntrySaveSuffix("device-save-name", hasNameChanges, saving.Get, saveName),
	)
	rows := []core.Node{
		a.adwMonoActionRowFunc(cx,
			func() string { return locales.DeviceSessionID(cx) },
			func() string { return deviceID },
			a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.DeviceCopySessionID(cx) }, nil, func() {
				cx.SetClipboard(deviceID)
				a.showToast(locales.DeviceCopiedSessionID(cx))
			}),
			nil,
		),
		a.adwActionRowFunc(cx,
			func() string { return locales.DeviceVerification(cx) },
			func() string {
				trust := a.ownDeviceTrust(dev)
				if dev.IsCurrent && trust == id.TrustStateUnknownDevice {
					return locales.SettingsSecurityPending(cx)
				}
				return formatTrustStateLabel(locales.For(cx), trust)
			},
			a.deviceShieldIcon(dev),
			nil,
		),
	}
	if !dev.LastSeen.IsZero() {
		rows = append(rows, a.adwActionRowFunc(cx,
			func() string { return locales.DeviceLastActivity(cx) },
			func() string { return locales.DateTimeFull(cx, dev.LastSeen.Local()) },
			nil, nil,
		))
	}
	if dev.LastSeenIP != "" {
		ip := dev.LastSeenIP
		rows = append(rows, a.adwMonoActionRowFunc(cx,
			func() string { return locales.DeviceLastIP(cx) },
			func() string { return ip },
			nil, nil,
		))
	}
	groups := []core.Node{
		a.adwPreferencesGroupFunc(cx, nil, nil, nameRow),
		a.adwPreferencesGroupFunc(cx, nil, nil, rows...),
	}
	var actions []core.Node
	if canVerifyOwnDevice(dev) {
		actions = append(actions, a.adwPillButton(cx, func() string { return locales.DeviceVerify(cx) }, adwButtonSuggested, func() {
			a.ownDevices.detailsID.Set("")
			go func() {
				if err := a.startDeviceVerification(context.Background()); err != nil {
					cx.Post(func() { a.showToast(locales.DeviceVerifyFailed(cx, formatMatrixError(locales.For(cx), err))) })
				}
			}()
		}))
	}
	if !dev.IsCurrent {
		actions = append(actions, core.Show{
			When: func() bool { return a.ownDevices.signOutVia.Get().available() },
			Then: func(cx *core.Scope) core.Node {
				return withTestID(a.adwPillButton(cx, func() string { return locales.DeviceSignOut(cx) }, adwButtonDestructive, func() {
					a.beginDeviceSignOut(cx, []id.DeviceID{dev.DeviceID})
				}), "device-sign-out")
			},
		})
	}
	if len(actions) > 0 {
		groups = append(groups, core.View{
			Style:    core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Gap: 12},
			Children: actions,
		})
	}
	return groups
}

func (a *App) deviceShieldIcon(device matrix.OwnDeviceInfo) core.Node {
	return adwRowTrailingIcon(core.Dynamic(func(*core.Scope) core.Node {
		verified := device.Verified
		if device.IsCurrent && a.matrix != nil {
			trust := a.ownDeviceTrust(device)
			verified = trust == id.TrustStateCrossSignedVerified || trust == id.TrustStateCrossSignedTOFU
		}
		svg := lucide.ShieldAlert()
		if verified {
			svg = lucide.ShieldCheck()
		}
		return core.Icon{
			SVG:       svg,
			StyleFunc: func() core.Style { return core.Style{FontSize: 16, Color: a.palette().Subtext1} },
		}
	}))
}
