// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// deviceInactiveAfter matches the inactivity threshold of other Matrix clients.
const deviceInactiveAfter = 90 * 24 * time.Hour

// ownDevicesState is the signed-in device list shared by the Devices settings
// tab and the device details dialog.
type ownDevicesState struct {
	list             *core.Signal[*[]matrix.OwnDeviceInfo]
	loading          *core.Signal[bool]
	err              *core.Signal[string]
	detailsID        *core.Signal[id.DeviceID]
	inactiveExpanded *core.Signal[bool]
}

func newOwnDevicesState(cx *core.Scope) ownDevicesState {
	return ownDevicesState{
		list:             core.NewSignal[*[]matrix.OwnDeviceInfo](cx, nil),
		loading:          core.NewSignal(cx, false),
		err:              core.NewSignal(cx, ""),
		detailsID:        core.NewSignal[id.DeviceID](cx, ""),
		inactiveExpanded: core.NewSignal(cx, false),
	}
}

func (a *App) getOwnDevices(ctx context.Context) ([]matrix.OwnDeviceInfo, error) {
	if a.getOwnDevicesFn != nil {
		return a.getOwnDevicesFn(ctx)
	}
	if a.matrix == nil {
		return nil, matrix.ErrClientUnavailable
	}
	return a.matrix.GetOwnDevices(ctx)
}

func (a *App) refreshOwnDevices(cx *core.Scope) {
	d := a.ownDevices
	if d.loading.GetUntracked() {
		return
	}
	d.loading.Set(true)
	d.err.Set("")
	go func() {
		list, err := a.getOwnDevices(context.Background())
		cx.Post(func() {
			d.loading.Set(false)
			if err != nil {
				d.err.Set(formatMatrixError(locales.For(cx), err))
				return
			}
			d.list.Set(&list)
		})
	}()
}

func (a *App) renameOwnDevice(ctx context.Context, deviceID id.DeviceID, name string) error {
	if a.renameOwnDeviceFn != nil {
		return a.renameOwnDeviceFn(ctx, deviceID, name)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.RenameOwnDevice(ctx, deviceID, name)
}

func (a *App) startDeviceVerification(ctx context.Context) error {
	if a.startDeviceVerificationFn != nil {
		return a.startDeviceVerificationFn(ctx)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.StartSelfVerification(ctx)
}

// canVerifyOwnDevice reports whether this device can verify dev. Devices
// without encryption keys cannot take part in verification.
func canVerifyOwnDevice(dev matrix.OwnDeviceInfo) bool {
	return !dev.IsCurrent && !dev.Verified && dev.Fingerprint != ""
}

// setOwnDeviceName updates a listed device's name after a rename succeeded.
func (d ownDevicesState) setOwnDeviceName(deviceID id.DeviceID, name string) {
	p := d.list.GetUntracked()
	if p == nil {
		return
	}
	list := slices.Clone(*p)
	for i := range list {
		if list[i].DeviceID == deviceID {
			list[i].DisplayName = name
		}
	}
	d.list.Set(&list)
}

// ownDevice returns the listed device with the given ID.
func (d ownDevicesState) ownDevice(deviceID id.DeviceID) (matrix.OwnDeviceInfo, bool) {
	p := d.list.Get()
	if p == nil || deviceID == "" {
		return matrix.OwnDeviceInfo{}, false
	}
	for _, dev := range *p {
		if dev.DeviceID == deviceID {
			return dev, true
		}
	}
	return matrix.OwnDeviceInfo{}, false
}

type ownDeviceGroups struct {
	current  *matrix.OwnDeviceInfo
	active   []matrix.OwnDeviceInfo
	inactive []matrix.OwnDeviceInfo
}

// groupOwnDevices splits devices into this device, recently active devices
// and devices unused for deviceInactiveAfter. Devices without a last-seen
// time count as active, since nothing shows they are unused. Input order is kept.
func groupOwnDevices(list []matrix.OwnDeviceInfo, now time.Time) ownDeviceGroups {
	var g ownDeviceGroups
	for i := range list {
		dev := list[i]
		switch {
		case dev.IsCurrent:
			g.current = &dev
		case !dev.LastSeen.IsZero() && now.Sub(dev.LastSeen) > deviceInactiveAfter:
			g.inactive = append(g.inactive, dev)
		default:
			g.active = append(g.active, dev)
		}
	}
	return g
}
