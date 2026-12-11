// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"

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
			core.Dynamic(func(cx *core.Scope) core.Node {
				dev := device.Get()
				if dev == nil {
					return nil
				}
				return core.View{
					Style:    core.Style{Padding: core.Edges{Left: 20, Right: 20, Top: 12, Bottom: 20}, Gap: 14},
					Children: a.deviceDetailsGroups(cx, *dev),
				}
			}),
		},
	})
}

func (a *App) deviceDetailsGroups(cx *core.Scope, dev matrix.OwnDeviceInfo) []core.Node {
	deviceID := string(dev.DeviceID)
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
			func() string { return formatTrustStateLabel(locales.For(cx), dev.TrustState) },
			deviceShieldIcon(a, dev.Verified),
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
	return []core.Node{a.adwPreferencesGroupFunc(cx, nil, nil, rows...)}
}

func deviceShieldIcon(a *App, verified bool) core.Node {
	svg := lucide.ShieldAlert()
	if verified {
		svg = lucide.ShieldCheck()
	}
	return adwRowTrailingIcon(core.Icon{
		SVG: svg,
		StyleFunc: func() core.Style {
			p := a.palette()
			c := p.Overlay1
			if verified {
				c = p.Green
			}
			return core.Style{FontSize: 16, Color: c}
		},
	})
}
