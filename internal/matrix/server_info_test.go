// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix"
)

// newServerInfoTestService serves routes for the client, well-known and
// federation requests alike. fedErr makes every federation request fail
// without a response.
func newServerInfoTestService(t *testing.T, routes map[string]string, fedErr error) (*Service, serverInfoEndpoints) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasSuffix(path, "/media/config") || path == "/_matrix/media/v3/config" {
			path = "media_config"
		}
		body, ok := routes[path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`))
			return
		}
		if body == "500" {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"errcode":"M_UNKNOWN","error":"boom"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	ep := serverInfoEndpoints{
		httpClient: srv.Client(),
		wellKnownURL: func(serverName, name string) string {
			if serverName != "example.org" {
				t.Errorf("well-known requested for %q, want example.org", serverName)
			}
			return srv.URL + "/.well-known/matrix/" + name
		},
		federationGet: func(_ context.Context, serverName string, path mautrix.PrefixableURLPath, dst any) ([]byte, *http.Response, error) {
			if serverName != "example.org" {
				t.Errorf("federation request for %q, want example.org", serverName)
			}
			if fedErr != nil {
				return nil, nil, fedErr
			}
			base, _ := url.Parse(srv.URL)
			resp, err := srv.Client().Get(mautrix.BuildURL(base, path.FullPath()...).String())
			if err != nil {
				return nil, nil, err
			}
			defer resp.Body.Close()
			body, err := io.ReadAll(resp.Body)
			if err == nil && resp.StatusCode != http.StatusOK {
				err = fmt.Errorf("HTTP %d", resp.StatusCode)
			}
			if err == nil && dst != nil {
				err = json.Unmarshal(body, dst)
			}
			return body, resp, err
		},
	}
	return &Service{log: zerolog.Nop(), client: &hicli.HiClient{Client: cli}}, ep
}

func TestFetchServerInfoComplete(t *testing.T) {
	routes := map[string]string{
		"/_matrix/client/versions": `{"versions":["r0.6.1","v1.12","v1.1"],"unstable_features":{"org.matrix.msc3916":true,"org.matrix.msc2666":false,"fi.mau.msc2815":true}}`,
		"/_matrix/client/v3/capabilities": `{"capabilities":{
			"m.room_versions":{"default":"10","available":{"1":"stable","10":"stable","2":"stable","org.matrix.msc4289":"unstable","11":"stable"}},
			"m.change_password":{"enabled":false},
			"m.profile_fields":{"enabled":true,"disallowed":["avatar_url"]}}}`,
		"media_config":                     `{"m.upload.size":104857600}`,
		"/_matrix/client/v3/login":         `{"flows":[{"type":"m.login.password"},{"type":"m.login.sso"}]}`,
		"/_matrix/client/v1/auth_metadata": `{"issuer":"https://auth.example.org/","account_management_uri":"https://auth.example.org/account"}`,
		"/.well-known/matrix/client":       `{"m.homeserver":{"base_url":"https://matrix.example.org"},"m.identity_server":{"base_url":"https://vector.im/"}}`,
		"/.well-known/matrix/support": `{"contacts":[
			{"matrix_id":"@admin:example.org","role":"m.role.admin"},
			{"email_address":"security@example.org","role":"m.role.security"},
			{"role":"m.role.admin"}],"support_page":"https://example.org/support"}`,
		"/.well-known/matrix/server":     `{"m.server":"matrix.example.org:443"}`,
		"/_matrix/federation/v1/version": `{"server":{"name":"Synapse","version":"1.120.0"}}`,
		"/_matrix/key/v2/server":         `{"server_name":"example.org","verify_keys":{}}`,
	}
	svc, ep := newServerInfoTestService(t, routes, nil)

	info, err := svc.fetchServerInfo(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if info.ServerName != "example.org" || !strings.HasPrefix(info.HomeserverURL, "http://127.0.0.1") {
		t.Fatalf("overview = %q %q", info.ServerName, info.HomeserverURL)
	}
	if info.Discovery == nil || info.Discovery.IdentityServer != "https://vector.im" {
		t.Fatalf("discovery = %+v", info.Discovery)
	}
	if info.Software == nil || *info.Software != (ServerSoftware{Name: "Synapse", Version: "1.120.0"}) {
		t.Fatalf("software = %+v", info.Software)
	}
	wantVersions := &ServerVersions{
		Spec:             []string{"v1.12", "v1.1", "r0.6.1"},
		UnstableFeatures: []string{"fi.mau.msc2815", "org.matrix.msc3916"},
	}
	if !reflect.DeepEqual(info.Versions, wantVersions) {
		t.Fatalf("versions = %+v, want %+v", info.Versions, wantVersions)
	}
	wantCaps := &ServerCapabilityInfo{
		DefaultRoomVersion: "10",
		RoomVersions: []ServerRoomVersion{
			{"1", true}, {"2", true}, {"10", true}, {"11", true}, {"org.matrix.msc4289", false},
		},
		ChangePassword:  false,
		SetDisplayName:  true,
		SetAvatar:       false,
		ThreePIDChanges: true,
		UploadSizeLimit: 104857600,
	}
	if !reflect.DeepEqual(info.Capabilities, wantCaps) {
		t.Fatalf("capabilities = %+v, want %+v", info.Capabilities, wantCaps)
	}
	wantAuth := &ServerAuth{OAuth: true, SSO: true, Password: true, AccountManagementURL: "https://auth.example.org/account"}
	if !reflect.DeepEqual(info.Auth, wantAuth) {
		t.Fatalf("auth = %+v, want %+v", info.Auth, wantAuth)
	}
	wantSupport := &ServerSupport{
		Contacts: []ServerContact{
			{MatrixID: "@admin:example.org", Role: ServerContactRoleAdmin},
			{Email: "security@example.org", Role: ServerContactRoleSecurity},
		},
		SupportPage: "https://example.org/support",
	}
	if !reflect.DeepEqual(info.Support, wantSupport) {
		t.Fatalf("support = %+v, want %+v", info.Support, wantSupport)
	}
	var paths []string
	for _, e := range info.Endpoints {
		paths = append(paths, e.Path)
		if e.Status != http.StatusOK || e.Err != "" || e.Body == "" {
			t.Errorf("endpoint %s = %d %q, body %q", e.Path, e.Status, e.Err, e.Body)
		}
	}
	wantPaths := []string{
		"/_matrix/client/versions", "/_matrix/client/v3/capabilities", "/_matrix/client/v1/media/config",
		"/_matrix/client/v3/login", "/_matrix/client/v1/auth_metadata",
		"/.well-known/matrix/client", "/.well-known/matrix/support", "/.well-known/matrix/server",
		"/_matrix/federation/v1/version", "/_matrix/key/v2/server",
	}
	if !slices.Equal(paths, wantPaths) {
		t.Fatalf("endpoint paths = %v, want %v", paths, wantPaths)
	}
	if got, want := info.Endpoints[7].Body, "{\n  \"m.server\": \"matrix.example.org:443\"\n}"; got != want {
		t.Fatalf("well-known server body = %q, want %q", got, want)
	}
}

// A failing endpoint leaves only its own part unknown (nil), while a missing
// .well-known document means the server has none (empty, non-nil).
func TestFetchServerInfoPartialFailure(t *testing.T) {
	routes := map[string]string{
		"/_matrix/client/versions":        `{"versions":["v1.11"]}`,
		"/_matrix/client/v3/capabilities": "500",
		"/_matrix/client/v3/login":        `{"flows":[{"type":"m.login.password"}]}`,
	}
	svc, ep := newServerInfoTestService(t, routes, errors.New("connection refused"))

	info, err := svc.fetchServerInfo(context.Background(), ep)
	if err != nil {
		t.Fatal(err)
	}
	if info.Capabilities != nil {
		t.Errorf("capabilities = %+v, want unknown", info.Capabilities)
	}
	if info.Software != nil {
		t.Errorf("software = %+v, want unknown", info.Software)
	}
	if info.Versions == nil || !slices.Equal(info.Versions.Spec, []string{"v1.11"}) || len(info.Versions.UnstableFeatures) != 0 {
		t.Errorf("versions = %+v", info.Versions)
	}
	if !reflect.DeepEqual(info.Auth, &ServerAuth{Password: true}) {
		t.Errorf("auth = %+v, want password only", info.Auth)
	}
	if !reflect.DeepEqual(info.Discovery, &ServerDiscovery{}) {
		t.Errorf("discovery = %+v, want empty", info.Discovery)
	}
	if !reflect.DeepEqual(info.Support, &ServerSupport{}) {
		t.Errorf("support = %+v, want empty", info.Support)
	}
	byPath := make(map[string]ServerEndpoint, len(info.Endpoints))
	for _, e := range info.Endpoints {
		byPath[e.Path] = e
	}
	if e := byPath["/_matrix/client/v3/capabilities"]; e.Status != http.StatusInternalServerError || e.Err == "" || !strings.Contains(e.Body, `"errcode": "M_UNKNOWN"`) {
		t.Errorf("capabilities endpoint = %+v, want the 500 error body", e)
	}
	if e := byPath["/.well-known/matrix/client"]; e.Status != http.StatusNotFound || e.Err != "" {
		t.Errorf("well-known client endpoint = %+v, want 404 without error", e)
	}
	if e := byPath["/_matrix/federation/v1/version"]; e.Status != 0 || e.Err != "connection refused" {
		t.Errorf("federation version endpoint = %+v, want no response", e)
	}
}

func TestFetchServerInfoWithoutClient(t *testing.T) {
	if _, err := (&Service{}).FetchServerInfo(context.Background()); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("err = %v, want ErrClientUnavailable", err)
	}
}

func TestCompareRoomVersions(t *testing.T) {
	got := []string{"org.matrix.hydra.11", "10", "9", "01", "1", "a"}
	slices.SortFunc(got, compareRoomVersions)
	want := []string{"1", "9", "10", "01", "a", "org.matrix.hydra.11"}
	if !slices.Equal(got, want) {
		t.Fatalf("sorted = %v, want %v", got, want)
	}
}
