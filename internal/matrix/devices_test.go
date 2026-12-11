// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/oauth"
)

func TestAccountManagementDeviceURL(t *testing.T) {
	all := []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceList, oauth.AccountManagementActionDeviceDelete, oauth.AccountManagementActionDeviceView}
	tests := []struct {
		name     string
		mgmt     *AccountManagement
		deviceID id.DeviceID
		want     string
	}{
		{"no page", &AccountManagement{Actions: all}, "DEV", ""},
		{"delete action", &AccountManagement{URI: "https://auth.example.org/account?lang=en", Actions: all}, "DEV", "https://auth.example.org/account?action=org.matrix.device_delete&device_id=DEV&lang=en"},
		{"view fallback", &AccountManagement{URI: "https://auth.example.org/account", Actions: []oauth.AccountManagementAction{oauth.AccountManagementActionDeviceView}}, "DEV", "https://auth.example.org/account?action=org.matrix.device_view&device_id=DEV"},
		{"device list", &AccountManagement{URI: "https://auth.example.org/account", Actions: all}, "", "https://auth.example.org/account?action=org.matrix.devices_list"},
		{"no actions", &AccountManagement{URI: "https://auth.example.org/account"}, "DEV", "https://auth.example.org/account"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.mgmt.DeviceURL(tt.deviceID); got != tt.want {
				t.Fatalf("DeviceURL = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestAccountManagementWithoutOAuth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`))
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "", "")
	if err != nil {
		t.Fatal(err)
	}
	mgmt, err := accountManagement(context.Background(), cli)
	if mgmt != nil || err != nil {
		t.Fatalf("accountManagement = %+v, %v; want nil, nil", mgmt, err)
	}
}

// uiaServer answers delete_devices like a homeserver that wants a password,
// and records each request body.
func uiaServer(t *testing.T, bodies *[]map[string]any) *mautrix.Client {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		*bodies = append(*bodies, body)
		w.Header().Set("Content-Type", "application/json")
		auth, _ := body["auth"].(map[string]any)
		switch {
		case auth == nil:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]},{"stages":["m.login.sso"]}],"params":{}}`))
		case auth["password"] == "right":
			_, _ = w.Write([]byte(`{}`))
		default:
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"session":"S","flows":[{"stages":["m.login.password"]}],"params":{},"errcode":"M_FORBIDDEN","error":"Invalid password"}`))
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@alice:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return cli
}

func TestDeleteDevicesUIA(t *testing.T) {
	var bodies []map[string]any
	cli := uiaServer(t, &bodies)
	ctx := context.Background()
	devices := []id.DeviceID{"A", "B"}

	err := deleteDevices(ctx, cli, "@alice:example.org", devices, nil)
	var uia *UIARequiredError
	if !errors.As(err, &uia) || uia.Session != "S" || !uia.PasswordFlow || uia.NextStage != mautrix.AuthTypePassword || uia.Rejected {
		t.Fatalf("first attempt = %#v", err)
	}

	err = deleteDevices(ctx, cli, "@alice:example.org", devices, &DeviceAuth{Session: "S", Password: "wrong"})
	if !errors.As(err, &uia) || !uia.Rejected {
		t.Fatalf("wrong password = %#v", err)
	}

	if err = deleteDevices(ctx, cli, "@alice:example.org", devices, &DeviceAuth{Session: "S", Password: "right"}); err != nil {
		t.Fatalf("right password: %v", err)
	}
	auth := bodies[2]["auth"].(map[string]any)
	ident := auth["identifier"].(map[string]any)
	if auth["type"] != "m.login.password" || auth["session"] != "S" || ident["type"] != "m.id.user" || ident["user"] != "@alice:example.org" {
		t.Fatalf("password auth = %v", auth)
	}
	if got := bodies[2]["devices"].([]any); len(got) != 2 || got[0] != "A" {
		t.Fatalf("devices = %v", got)
	}
}

func TestNewUIARequiredErrorFallbackStage(t *testing.T) {
	err := newUIARequiredError(&mautrix.RespUserInteractive{
		Session:   "S",
		Flows:     []mautrix.UIAFlow{{Stages: []mautrix.AuthType{mautrix.AuthTypeSSO, "m.login.terms"}}},
		Completed: []string{"m.login.sso"},
	}, true)
	if err.PasswordFlow || err.NextStage != "m.login.terms" || err.Rejected {
		t.Fatalf("err = %+v", err)
	}
}
