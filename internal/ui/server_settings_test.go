// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newServerSettingsTestApp(t *testing.T, fetch func(ctx context.Context, serverName string) (matrix.ServerInfo, error)) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized:   true,
			LoggedIn:      true,
			Verified:      true,
			UserID:        "@alice:example.org",
			DisplayName:   "Alice",
			HomeserverURL: "https://matrix.example.org",
			SyncStatus:    "ok",
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", developerPrefs()), st)
	a.fetchServerInfoFn = fetch
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 900))
	app.Advance(0)
	return a, app
}

func TestServerSettingsShowsDetails(t *testing.T) {
	var calls atomic.Int32
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		calls.Add(1)
		return matrix.ServerInfo{
			ServerName:    "example.org",
			HomeserverURL: "https://matrix.example.org",
			Discovery:     &matrix.ServerDiscovery{},
			Software:      &matrix.ServerSoftware{Name: "Synapse", Version: "1.120.0"},
			Versions: &matrix.ServerVersions{
				Spec:             []string{"v1.12", "v1.11"},
				UnstableFeatures: []string{"org.matrix.msc3916", "org.matrix.msc4133"},
			},
			Capabilities: &matrix.ServerCapabilityInfo{
				DefaultRoomVersion: "10",
				RoomVersions:       []matrix.ServerRoomVersion{{Version: "9", Stable: true}, {Version: "10", Stable: true}, {Version: "org.matrix.msc4289", Stable: false}},
				SetDisplayName:     true,
				UploadSizeLimit:    100 * 1024 * 1024,
			},
			Auth: &matrix.ServerAuth{OAuth: true, Password: true, AccountManagementURL: "https://auth.example.org/account"},
			Support: &matrix.ServerSupport{
				Contacts:    []matrix.ServerContact{{MatrixID: "@admin:example.org", Role: matrix.ServerContactRoleAdmin}, {Email: "abuse@example.org", Role: "org.example.abuse"}},
				SupportPage: "https://example.org/help",
			},
			Endpoints: []matrix.ServerEndpoint{
				{Path: "/_matrix/client/versions", Status: 200, Body: "{\n  \"versions\": [\"v1.12\"]\n}"},
				{Path: "/_matrix/client/v3/capabilities", Status: 500, Body: "{\n  \"errcode\": \"M_UNKNOWN\"\n}", Err: "M_UNKNOWN (HTTP 500)"},
				{Path: "/_matrix/federation/v1/version", Err: "connection refused"},
			},
		}, nil
	})

	a.openSettingsTab("profile")
	app.Settle()
	app.Press("text:Server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "Synapse 1.120.0") })

	requireTexts(t, app,
		"example.org", "https://matrix.example.org", "Connection Security", "HTTPS · Certificate not yet verified", "None",
		"v1.12", "2 features",
		"10", "9, 10", "org.matrix.msc4289", "100.0 MB",
		"OAuth 2.0 · Password", "https://auth.example.org/account",
		"Administrator", "@admin:example.org", "org.example.abuse", "abuse@example.org", "https://example.org/help",
	)
	app.Press("id:server-contact-pill")
	app.Settle()
	if got := a.userDetailsID.Get(); got != "@admin:example.org" {
		t.Fatalf("contact pill opened details for %q", got)
	}
	a.userDetailsID.Set("")
	app.Settle()
	if got := len(app.Query("text:Allowed")); got != 1 {
		t.Fatalf("Allowed rows = %d, want 1", got)
	}
	if got := len(app.Query("text:Not allowed")); got != 3 {
		t.Fatalf("Not allowed rows = %d, want 3", got)
	}

	featureList := "org.matrix.msc3916\norg.matrix.msc4133"
	if slices.Contains(app.Texts(), featureList) {
		t.Fatal("feature list visible before expanding")
	}
	app.Press("text:Unstable Features")
	app.Settle()
	requireTexts(t, app, featureList)

	requireTexts(t, app, "/_matrix/client/versions", "200", "500 · M_UNKNOWN (HTTP 500)", "connection refused")
	app.Press(`text:"/_matrix/client/versions"`)
	app.Settle()
	requireTexts(t, app, "{\n  \"versions\": [\"v1.12\"]\n}")
	a.sourceDoc.Set(nil)
	app.Settle()
	app.Press(`text:"/_matrix/federation/v1/version"`)
	app.Settle()
	if d := a.sourceDoc.Get(); d == nil || d.Body != "connection refused" {
		t.Fatalf("source dialog = %+v, want the error of a request without a response", d)
	}
	a.sourceDoc.Set(nil)
	app.Settle()

	// A refresh keeps the expanded list and refetches.
	app.Press("label:Refresh server details")
	waitUntil(t, app, "refetched", func() bool { return calls.Load() >= 2 && len(app.Query("label:Refresh server details")) == 1 })
	requireTexts(t, app, featureList)
}

func TestServerSettingsUnknownParts(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	})

	a.openSettingsTab("server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "example.org") })

	// Federation address, software, identity server, spec versions,
	// features, default room version, stable room versions, upload limit,
	// four permissions, sign-in methods and contacts.
	if got := len(app.Query("text:Unknown")); got != 14 {
		t.Fatalf("Unknown values = %d, want 14; texts %v", got, app.Texts())
	}
	if got := len(app.Query("text:Manage Account")); got != 0 {
		t.Fatalf("Manage Account rows = %d, want 0", got)
	}
}

func TestServerSettingsLocalizedAndProfileMovesHomeserver(t *testing.T) {
	a, app := newServerSettingsTestApp(t, func(context.Context, string) (matrix.ServerInfo, error) {
		return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
	})

	a.openSettingsTab("profile")
	app.Settle()
	if slices.Contains(app.Texts(), "Homeserver") {
		t.Fatal("Homeserver row still on the Profile page")
	}

	app.SetEnvironment(core.Environment{Locale: "zh-Hans"})
	a.openSettingsTab("server")
	waitUntil(t, app, "server details loaded", func() bool { return slices.Contains(app.Texts(), "example.org") })
	requireTexts(t, app, "服务器", "概览", "主服务器", "连接安全", "HTTPS · 证书待验证", "未知")
}

func TestUserDetailsOpensServerDetails(t *testing.T) {
	var remoteFetches atomic.Int32
	a, app := newServerSettingsTestApp(t, func(_ context.Context, serverName string) (matrix.ServerInfo, error) {
		if serverName == "" {
			return matrix.ServerInfo{ServerName: "example.org", HomeserverURL: "https://matrix.example.org"}, nil
		}
		remoteFetches.Add(1)
		return matrix.ServerInfo{
			ServerName:     serverName,
			HomeserverURL:  "https://matrix." + serverName,
			Remote:         true,
			FederationHost: "matrix." + serverName + ":443",
			Software:       &matrix.ServerSoftware{Name: "Conduit", Version: "0.9"},
		}, nil
	})
	openUser := func(uid id.UserID) {
		a.userDetailsData.Set(&matrix.UserDetails{UserID: uid, DisplayName: "Bob", Abbr: "B"})
		a.userDetailsID.Set(uid)
		app.Settle()
	}

	openUser("@bob:remote.org")
	app.Press(`role:dialog >> text:"Server"`)
	waitUntil(t, app, "remote server loaded", func() bool { return slices.Contains(app.Texts(), "Conduit 0.9") })
	requireTexts(t, app, "https://matrix.remote.org", "matrix.remote.org:443")
	if app.Exists(`text:"Connection Security"`) {
		t.Fatal("account connection security shown for a remote server")
	}
	if app.Exists(`text:"Capabilities"`) {
		t.Fatal("capabilities shown for a remote server")
	}
	if n := remoteFetches.Load(); n != 1 {
		t.Fatalf("remote fetches = %d, want 1", n)
	}
	a.serverDetailsName.Set("")
	a.userDetailsID.Set("")
	app.Settle()

	// The account's own server opens on the Server settings tab instead.
	openUser("@carol:example.org")
	app.Press(`role:dialog >> text:"Server"`)
	app.Settle()
	if a.userDetailsID.Get() != "" || !a.settingsOpen.Get() || a.settingsTab.Get() != "server" || a.serverDetailsName.Get() != "" {
		t.Fatalf("own server: details %q, settings %v %q, server dialog %q", a.userDetailsID.Get(), a.settingsOpen.Get(), a.settingsTab.Get(), a.serverDetailsName.Get())
	}
	a.settingsOpen.Set(false)
	app.Settle()

	a.setDeveloperMode(false)
	openUser("@bob:remote.org")
	if app.Exists(`role:dialog >> text:"Server"`) {
		t.Fatal("server row shown with developer mode off")
	}
	if n := remoteFetches.Load(); n != 1 {
		t.Fatalf("remote fetches = %d, want 1", n)
	}
}
