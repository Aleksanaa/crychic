// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"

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

// newDevicesTestApp opens the Devices tab. setup installs hooks before the list loads.
func newDevicesTestApp(t *testing.T, setup ...func(*App)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@alice:example.org", SyncStatus: "ok"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.nowFn = func() time.Time { return devicesTestNow }
	a.getOwnDevicesFn = func(context.Context) ([]matrix.OwnDeviceInfo, error) { return devicesTestList(), nil }
	a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) { return nil, nil }
	for _, fn := range setup {
		fn(a)
	}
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

func TestCurrentDeviceDetailsFollowTrustChain(t *testing.T) {
	a, app := newDevicesTestApp(t, func(a *App) {
		a.matrix = matrix.NewLocalService(a.store)
		a.store.WithLock(func(st *state.Store) {
			st.Account.DeviceID = "CUR"
			st.Account.TrustChain = state.MatrixTrustChain{
				Loaded: true, MasterKey: "master", FirstMasterKey: "master", SelfSigningKey: "signer", DeviceKey: "device",
				SelfSigningSignature: state.SignatureValid, DeviceSignature: state.SignatureMissing, MasterKeyDeviceSignature: state.SignatureValid,
			}
		})
	})
	app.Press("label:Laptop")
	app.Settle()
	app.Find(`role:dialog Laptop >> text:"Unverified"`)

	app.Post(func() {
		a.store.WithLock(func(st *state.Store) {
			st.Account.TrustChain.DeviceSignature = state.SignatureValid
		})
		a.NotifyStateChanged()
	})
	app.Settle()
	app.Find(`role:dialog Laptop >> text:"Verified"`)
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

func TestDeviceSignOutWithPassword(t *testing.T) {
	var calls []*matrix.DeviceAuth
	var gotIDs []id.DeviceID
	a, app := newDevicesTestApp(t, func(a *App) {
		a.deleteOwnDevicesFn = func(_ context.Context, deviceIDs []id.DeviceID, auth *matrix.DeviceAuth) error {
			calls = append(calls, auth)
			gotIDs = deviceIDs
			switch {
			case auth == nil:
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true}
			case auth.Password != "pw":
				return &matrix.UIARequiredError{Session: "S", PasswordFlow: true, Rejected: true}
			}
			return nil
		}
	})
	app.Press("label:Phone")
	app.Settle()
	app.Press("id:device-sign-out")
	app.Settle()
	requireTexts(t, app, "Phone will be signed out.")

	confirm := "id:device-sign-out-confirm"
	app.Press(confirm)
	waitUntil(t, app, "password asked", func() bool { return slices.Contains(app.Texts(), "Password") })

	app.Type("role:dialog Sign Out Devices? >> role:textbox", "bad")
	app.Press(confirm)
	waitUntil(t, app, "rejected", func() bool { return slices.Contains(app.Texts(), "Authentication failed") })

	app.Type("role:dialog Sign Out Devices? >> role:textbox", "pw")
	app.Press(confirm)
	waitUntil(t, app, "signed out", func() bool { return a.ownDevices.signOut.Get() == nil })
	if len(calls) != 3 || calls[2].Session != "S" || calls[2].Password != "pw" || !slices.Equal(gotIDs, []id.DeviceID{"PHONE"}) {
		t.Fatalf("calls = %+v, ids = %v", calls, gotIDs)
	}
	if a.ownDevices.detailsID.Get() != "" {
		t.Fatal("device details should close after sign-out")
	}
	if got := a.toastText.Get(); got != "Signed out 1 device" {
		t.Fatalf("toast = %q", got)
	}
}

func TestDeviceSignOutOthers(t *testing.T) {
	var gotIDs []id.DeviceID
	_, app := newDevicesTestApp(t, func(a *App) {
		a.deleteOwnDevicesFn = func(_ context.Context, deviceIDs []id.DeviceID, _ *matrix.DeviceAuth) error {
			gotIDs = deviceIDs
			return nil
		}
	})
	app.Press("text:Sign Out of Other Devices")
	app.Settle()
	requireTexts(t, app, "3 devices will be signed out.")
	app.Press("id:device-sign-out-confirm")
	waitUntil(t, app, "signed out", func() bool { return gotIDs != nil })
	if !slices.Equal(gotIDs, []id.DeviceID{"PHONE", "NOSEEN", "OLD"}) {
		t.Fatalf("ids = %v", gotIDs)
	}
}

func TestDeviceSignOutOpensAccountManagement(t *testing.T) {
	_, app := newDevicesTestApp(t, func(a *App) {
		a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) {
			return &matrix.AccountManagement{
				URI:     "https://auth.example.org/account",
				Actions: []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceDelete, oauth.AccountManagementActionDeviceList},
			}, nil
		}
		a.deleteOwnDevicesFn = func(context.Context, []id.DeviceID, *matrix.DeviceAuth) error {
			t.Fatal("OAuth 2.0 servers must not get delete requests")
			return nil
		}
	})
	app.Press("text:Sign Out of Other Devices")
	app.Settle()
	app.Press("label:Phone")
	app.Settle()
	app.Press("id:device-sign-out")
	app.Settle()
	want := []string{
		"https://auth.example.org/account?action=org.matrix.devices_list",
		"https://auth.example.org/account?action=org.matrix.device_delete&device_id=PHONE",
	}
	if !slices.Equal(app.OpenedURLs, want) {
		t.Fatalf("opened = %v", app.OpenedURLs)
	}
}

func TestDeviceSignOutHiddenWhenUnknown(t *testing.T) {
	_, app := newDevicesTestApp(t, func(a *App) {
		a.accountManagementFn = func(context.Context) (*matrix.AccountManagement, error) {
			return nil, errors.New("network down")
		}
	})
	if slices.Contains(app.Texts(), "Sign Out of Other Devices") {
		t.Fatal("sign-out must stay hidden until the server's OAuth 2.0 support is known")
	}
}
