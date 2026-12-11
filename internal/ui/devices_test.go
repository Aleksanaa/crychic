// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

var devicesTestNow = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)

func devicesTestList() []matrix.OwnDeviceInfo {
	return []matrix.OwnDeviceInfo{
		{DeviceID: "CUR", DisplayName: "Laptop", IsCurrent: true, Verified: true, TrustState: id.TrustStateCrossSignedVerified, LastSeen: devicesTestNow},
		{DeviceID: "PHONE", DisplayName: "Phone", LastSeen: devicesTestNow.Add(-time.Hour), LastSeenIP: "192.0.2.1", Fingerprint: "AAAA"},
		{DeviceID: "NOSEEN", DisplayName: "Unknown"},
		{DeviceID: "OLD", DisplayName: "Old Tablet", LastSeen: devicesTestNow.Add(-91 * 24 * time.Hour)},
	}
}

func TestGroupOwnDevices(t *testing.T) {
	g := groupOwnDevices(devicesTestList(), devicesTestNow)
	if g.current == nil || g.current.DeviceID != "CUR" {
		t.Fatalf("current = %+v", g.current)
	}
	ids := func(list []matrix.OwnDeviceInfo) []id.DeviceID {
		var out []id.DeviceID
		for _, d := range list {
			out = append(out, d.DeviceID)
		}
		return out
	}
	if got := ids(g.active); !slices.Equal(got, []id.DeviceID{"PHONE", "NOSEEN"}) {
		t.Fatalf("active = %v", got)
	}
	if got := ids(g.inactive); !slices.Equal(got, []id.DeviceID{"OLD"}) {
		t.Fatalf("inactive = %v", got)
	}
}

func newDevicesTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@alice:example.org", SyncStatus: "ok"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.nowFn = func() time.Time { return devicesTestNow }
	a.getOwnDevicesFn = func(context.Context) ([]matrix.OwnDeviceInfo, error) { return devicesTestList(), nil }
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("devices")
	app.Settle()
	return a, app
}

func TestDevicesPageGroupsAndInactiveCollapse(t *testing.T) {
	_, app := newDevicesTestApp(t)
	requireTexts(t, app, "This Device", "Laptop", "Other Devices", "Phone", "Unknown", "Inactive Devices", "Not used for more than 90 days", "1 device")
	if slices.Contains(app.Texts(), "Old Tablet") {
		t.Fatal("inactive devices should start collapsed")
	}
	app.Press("text:1 device")
	app.Settle()
	requireTexts(t, app, "Old Tablet")
}

func TestDeviceDetailsDialogOpensFromRow(t *testing.T) {
	_, app := newDevicesTestApp(t)
	app.Press("label:Phone")
	app.Settle()
	requireTexts(t, app, "Session ID", "PHONE", "Verification", "Unverified", "IP Address", "192.0.2.1")
}

func TestDeviceDetailsRename(t *testing.T) {
	a, app := newDevicesTestApp(t)
	var gotID id.DeviceID
	var gotName string
	a.renameOwnDeviceFn = func(_ context.Context, deviceID id.DeviceID, name string) error {
		gotID, gotName = deviceID, name
		return nil
	}
	app.Press("label:Phone")
	app.Settle()
	app.Type("role:dialog Phone >> role:textbox", " 2 ")
	app.Press("id:device-save-name")
	waitUntil(t, app, "device renamed", func() bool { return gotName != "" })
	app.Settle()
	if gotID != "PHONE" || gotName != "Phone 2" {
		t.Fatalf("rename(%q, %q)", gotID, gotName)
	}
	if dev, _ := a.ownDevices.ownDevice("PHONE"); dev.DisplayName != "Phone 2" {
		t.Fatalf("listed name = %q", dev.DisplayName)
	}
}

func TestDeviceDetailsVerify(t *testing.T) {
	a, app := newDevicesTestApp(t)
	started := make(chan struct{}, 1)
	a.startDeviceVerificationFn = func(context.Context) error {
		started <- struct{}{}
		return nil
	}

	app.Press("label:Laptop")
	app.Settle()
	if slices.Contains(app.Texts(), "Verify Device") {
		t.Fatal("this device should not offer verification")
	}
	a.ownDevices.detailsID.Set("")
	app.Settle()

	app.Press("label:Unknown")
	app.Settle()
	if slices.Contains(app.Texts(), "Verify Device") {
		t.Fatal("a device without encryption keys should not offer verification")
	}
	a.ownDevices.detailsID.Set("")
	app.Settle()

	app.Press("label:Phone")
	app.Settle()
	app.Press("text:Verify Device")
	waitUntil(t, app, "verification started", func() bool { return len(started) == 1 })
	if a.ownDevices.detailsID.Get() != "" {
		t.Fatal("device details should close when verification starts")
	}
}
