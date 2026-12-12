// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

func TestParseKeyBackup(t *testing.T) {
	tests := []struct {
		raw          string
		stable, flag state.KeyBackupPreference
	}{
		{raw: `{"enabled":true}`, stable: state.KeyBackupOn, flag: state.KeyBackupUnset},
		{raw: `{"enabled":false}`, stable: state.KeyBackupOff, flag: state.KeyBackupUnset},
		{raw: `{"disabled":true}`, stable: state.KeyBackupUnset, flag: state.KeyBackupOff},
		{raw: `{"disabled":false}`, stable: state.KeyBackupUnset, flag: state.KeyBackupOn},
		{raw: `{"enabled":true,"other":1}`, stable: state.KeyBackupOn, flag: state.KeyBackupUnset},
		{raw: ``},
		{raw: `null`},
		{raw: `{}`},
		{raw: `not json`},
		{raw: `[true]`},
		{raw: `{"enabled":null,"disabled":null}`},
		{raw: `{"enabled":"true","disabled":"false"}`},
		{raw: `{"enabled":1,"disabled":0}`},
	}
	for _, tt := range tests {
		if got := parseKeyBackup([]byte(tt.raw)); got != tt.stable {
			t.Errorf("parseKeyBackup(%q) = %v, want %v", tt.raw, got, tt.stable)
		}
		if got := parseKeyBackupDisabled([]byte(tt.raw)); got != tt.flag {
			t.Errorf("parseKeyBackupDisabled(%q) = %v, want %v", tt.raw, got, tt.flag)
		}
	}
}

func TestKeyBackupPrefsResolve(t *testing.T) {
	const (
		unset = state.KeyBackupUnset
		on    = state.KeyBackupOn
		off   = state.KeyBackupOff
	)
	tests := []struct {
		stable, unstable, want state.KeyBackupPreference
	}{
		{unset, unset, unset},
		{unset, off, off},
		{unset, on, on},
		{on, off, on},
		{off, on, off},
	}
	for _, tt := range tests {
		if got := (keyBackupPrefs{stable: tt.stable, unstable: tt.unstable}).resolve(); got != tt.want {
			t.Errorf("resolve(%v, %v) = %v, want %v", tt.stable, tt.unstable, got, tt.want)
		}
	}
}

func TestBuildKeyBackupFlagKeepsOtherFields(t *testing.T) {
	got := buildKeyBackupFlag([]byte(`{"enabled":true,"future":{"n":1}}`), keyBackupEnabledKey, false)
	raw, _ := json.Marshal(got)
	if string(raw) != `{"enabled":false,"future":{"n":1}}` {
		t.Fatalf("got %s", raw)
	}
	got = buildKeyBackupFlag([]byte(`not json`), keyBackupDisabledKey, true)
	raw, _ = json.Marshal(got)
	if string(raw) != `{"disabled":true}` {
		t.Fatalf("invalid existing content: got %s", raw)
	}
}

func TestSetKeyBackupPrefWritesBothEvents(t *testing.T) {
	var mu sync.Mutex
	stored := map[string]string{
		keyBackupDisabledType: `{"disabled":true,"extra":"kept"}`,
	}
	failPut := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefix := "/_matrix/client/v3/user/" + string(inviteSelf) + "/account_data/"
		typ, ok := strings.CutPrefix(r.URL.Path, prefix)
		if !ok {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			body, ok := stored[typ]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND"}`)
				return
			}
			_, _ = io.WriteString(w, body)
		case http.MethodPut:
			if typ == failPut {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN"}`)
				return
			}
			body, _ := io.ReadAll(r.Body)
			stored[typ] = string(body)
			_, _ = io.WriteString(w, "{}")
		}
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, inviteSelf, "token")
	if err != nil {
		t.Fatal(err)
	}
	notified := 0
	svc := &Service{
		store:    state.NewStore(),
		client:   &hicli.HiClient{Client: cli},
		onChange: func() { notified++ },
	}
	ctx := context.Background()
	pref := func() (p state.KeyBackupPreference) {
		svc.store.WithRLock(func(st *state.Store) { p = st.Account.KeyBackup })
		return
	}

	if err := svc.SetKeyBackupPref(ctx, true); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if stored[keyBackupType] != `{"enabled":true}` {
		t.Fatalf("stable = %s", stored[keyBackupType])
	}
	assertLegacyChoice := func(disabled bool) {
		t.Helper()
		mu.Lock()
		raw := stored[keyBackupDisabledType]
		mu.Unlock()
		var content struct {
			Disabled *bool
			Extra    string
		}
		if err := json.Unmarshal([]byte(raw), &content); err != nil || content.Disabled == nil || *content.Disabled != disabled || content.Extra != "kept" {
			t.Fatalf("unstable = %s, want disabled=%v with extra preserved", raw, disabled)
		}
	}
	assertLegacyChoice(false)
	if pref() != state.KeyBackupOn || notified != 1 {
		t.Fatalf("pref = %v notified = %d", pref(), notified)
	}

	if err := svc.SetKeyBackupPref(ctx, false); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if stored[keyBackupType] != `{"enabled":false}` {
		t.Fatalf("stable after disable = %s", stored[keyBackupType])
	}
	assertLegacyChoice(true)
	if pref() != state.KeyBackupOff {
		t.Fatalf("pref = %v", pref())
	}

	// A failed stable write is reported and leaves the recorded choice alone.
	mu.Lock()
	failPut = keyBackupType
	mu.Unlock()
	if err := svc.SetKeyBackupPref(ctx, true); err == nil {
		t.Fatal("expected error when the stable write fails")
	}
	if pref() != state.KeyBackupOff {
		t.Fatalf("pref after failed stable write = %v, want off", pref())
	}
}

func TestKeyBackupPrefSyncAndLocalDBLoad(t *testing.T) {
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()
	pref := func() (p state.KeyBackupPreference) {
		svc.store.WithRLock(func(st *state.Store) { p = st.Account.KeyBackup })
		return
	}
	syncAD := func(typ event.Type, raw string) {
		svc.applySyncComplete(&jsoncmd.SyncComplete{
			AccountData: map[event.Type]*database.AccountData{typ: {Content: json.RawMessage(raw)}},
		})
	}

	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, accountDataKeyBackupDisabled, json.RawMessage(`{"disabled":true}`)); err != nil {
		t.Fatal(err)
	}
	svc.loadKeyBackupPref(ctx)
	if pref() != state.KeyBackupOff {
		t.Fatalf("unstable only from DB = %v, want off", pref())
	}

	// The stable event wins once it records a choice.
	syncAD(accountDataKeyBackup, `{"enabled":true}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("stable on over unstable off = %v", pref())
	}
	// A batch with only the unstable event keeps the stable choice.
	syncAD(accountDataKeyBackupDisabled, `{"disabled":false}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("after unstable-only batch = %v", pref())
	}
	// An invalid stable value falls back to the unstable one.
	syncAD(accountDataKeyBackup, `{"enabled":"yes"}`)
	if pref() != state.KeyBackupOn {
		t.Fatalf("invalid stable over unstable on = %v", pref())
	}
	syncAD(accountDataKeyBackupDisabled, `{}`)
	if pref() != state.KeyBackupUnset {
		t.Fatalf("both unset = %v", pref())
	}

	syncAD(accountDataKeyBackup, `{"enabled":false}`)
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	if pref() != state.KeyBackupUnset {
		t.Fatalf("after clear state = %v", pref())
	}
}
