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

func TestParseInvitePermissionConfig(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{name: "block", raw: `{"default_action":"block"}`, want: true},
		{name: "block with extra fields", raw: `{"default_action":"block","custom_rule":123,"nested":{"k":"v"}}`, want: true},
		{name: "empty object", raw: `{}`, want: false},
		{name: "empty bytes", raw: "", want: false},
		{name: "null", raw: "null", want: false},
		{name: "invalid json", raw: "not json", want: false},
		{name: "unknown action", raw: `{"default_action":"allow"}`, want: false},
		{name: "empty action string", raw: `{"default_action":""}`, want: false},
		{name: "null action", raw: `{"default_action":null}`, want: false},
		{name: "non-string action", raw: `{"default_action":123}`, want: false},
		{name: "only extra fields", raw: `{"extra":true}`, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseInvitePermissionConfig([]byte(tt.raw)); got != tt.want {
				t.Fatalf("parseInvitePermissionConfig(%q) = %v, want %v", tt.raw, got, tt.want)
			}
		})
	}
}

func TestSetBlockInvitesPreservesUnknownFieldsAndOmitsDefaultAction(t *testing.T) {
	var mu sync.Mutex
	var stored []byte
	var putBodies []string

	hs := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wantSuffix := "/_matrix/client/v3/user/" + string(inviteSelf) + "/account_data/m.invite_permission_config"
		if !strings.HasSuffix(r.URL.Path, wantSuffix) {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodGet:
			if stored == nil {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"Account data not found"}`)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(stored)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			stored = append([]byte(nil), body...)
			putBodies = append(putBodies, string(body))
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "{}")
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	srv := httptest.NewServer(hs)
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

	// 1. Enable when server returns M_NOT_FOUND: writes {"default_action":"block"}.
	if err := svc.SetBlockInvites(ctx, true); err != nil {
		t.Fatalf("SetBlockInvites(true) from M_NOT_FOUND: %v", err)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if !st.Account.BlockInvites {
			t.Fatal("expected store BlockInvites = true")
		}
	})
	if notified != 1 {
		t.Fatalf("notified = %d, want 1", notified)
	}
	var got1 map[string]any
	if err := json.Unmarshal([]byte(putBodies[0]), &got1); err != nil {
		t.Fatalf("unmarshal put[0]: %v", err)
	}
	if got1["default_action"] != "block" || len(got1) != 1 {
		t.Fatalf("put[0] = %s, want only default_action=block", putBodies[0])
	}

	// 2. Simulate unknown future fields stored on server, then enable again.
	mu.Lock()
	stored = []byte(`{"future_flag":true,"nested":{"limit":5}}`)
	mu.Unlock()
	if err := svc.SetBlockInvites(ctx, true); err != nil {
		t.Fatalf("SetBlockInvites(true) with extra fields: %v", err)
	}
	var got2 map[string]any
	if err := json.Unmarshal([]byte(putBodies[1]), &got2); err != nil {
		t.Fatalf("unmarshal put[1]: %v", err)
	}
	if got2["default_action"] != "block" || got2["future_flag"] != true {
		t.Fatalf("put[1] = %s, want default_action=block and preserved extra fields", putBodies[1])
	}
	nested, ok := got2["nested"].(map[string]any)
	if !ok || nested["limit"] != float64(5) {
		t.Fatalf("put[1] lost nested field: %s", putBodies[1])
	}

	// 3. Disable: MUST remove default_action completely (not "" or null) and keep extra fields.
	if err := svc.SetBlockInvites(ctx, false); err != nil {
		t.Fatalf("SetBlockInvites(false): %v", err)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.Account.BlockInvites {
			t.Fatal("expected store BlockInvites = false")
		}
	})
	var got3 map[string]any
	if err := json.Unmarshal([]byte(putBodies[2]), &got3); err != nil {
		t.Fatalf("unmarshal put[2]: %v", err)
	}
	if _, exists := got3["default_action"]; exists {
		t.Fatalf("put[2] must omit default_action completely, got %s", putBodies[2])
	}
	if got3["future_flag"] != true {
		t.Fatalf("put[2] lost future_flag: %s", putBodies[2])
	}
	if nested, ok := got3["nested"].(map[string]any); !ok || nested["limit"] != float64(5) {
		t.Fatalf("put[2] lost nested field: %s", putBodies[2])
	}

	// 4. Disable when only default_action existed: writes empty JSON object {}.
	mu.Lock()
	stored = []byte(`{"default_action":"block"}`)
	mu.Unlock()
	if err := svc.SetBlockInvites(ctx, false); err != nil {
		t.Fatalf("SetBlockInvites(false) clean: %v", err)
	}
	if strings.TrimSpace(putBodies[3]) != "{}" {
		t.Fatalf("put[3] = %q, want {}", putBodies[3])
	}
}

func TestSetBlockInvitesErrorDoesNotMutateStore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN","error":"boom"}`)
	}))
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, inviteSelf, "token")
	if err != nil {
		t.Fatal(err)
	}
	svc := &Service{
		store:  state.NewStore(),
		client: &hicli.HiClient{Client: cli},
	}
	if err := svc.SetBlockInvites(context.Background(), true); err == nil {
		t.Fatal("expected error from 500 response")
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.Account.BlockInvites {
			t.Fatal("store BlockInvites mutated on server error")
		}
	})
}

func TestInvitePermissionSyncAndLocalDBLoad(t *testing.T) {
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()

	// Seed local hicli DB with m.invite_permission_config and verify startup load.
	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, accountDataInvitePermissionConfig, json.RawMessage(`{"default_action":"block"}`)); err != nil {
		t.Fatalf("put local account data: %v", err)
	}
	svc.loadInvitePermissionConfig(ctx)
	svc.store.WithRLock(func(st *state.Store) {
		if !st.Account.BlockInvites {
			t.Fatal("expected loadInvitePermissionConfig to set BlockInvites = true")
		}
	})

	// Unrelated account data sync must leave BlockInvites unchanged.
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		AccountData: map[event.Type]*database.AccountData{
			{Type: "m.direct", Class: event.AccountDataEventType}: {Content: json.RawMessage(`{}`)},
		},
	})
	svc.store.WithRLock(func(st *state.Store) {
		if !st.Account.BlockInvites {
			t.Fatal("unrelated account data cleared BlockInvites")
		}
	})

	// Sync update removing default_action turns BlockInvites off.
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		AccountData: map[event.Type]*database.AccountData{
			accountDataInvitePermissionConfig: {Content: json.RawMessage(`{}`)},
		},
	})
	svc.store.WithRLock(func(st *state.Store) {
		if st.Account.BlockInvites {
			t.Fatal("expected sync update to set BlockInvites = false")
		}
	})

	// Sync update with default_action=block turns BlockInvites back on.
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		AccountData: map[event.Type]*database.AccountData{
			accountDataInvitePermissionConfig: {Content: json.RawMessage(`{"default_action":"block","extra":1}`)},
		},
	})
	svc.store.WithRLock(func(st *state.Store) {
		if !st.Account.BlockInvites {
			t.Fatal("expected sync update to set BlockInvites = true")
		}
	})

	// ClearState sync without invite permission config resets BlockInvites to false.
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	svc.store.WithRLock(func(st *state.Store) {
		if st.Account.BlockInvites {
			t.Fatal("expected ClearState sync to reset BlockInvites = false")
		}
	})
}

func TestInviteBlockedErrorMapping(t *testing.T) {
	inviteBlockedHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"errcode":"M_INVITE_BLOCKED","error":"User blocks invites"}`)
	})
	svc := newHicliTestService(t, inviteBlockedHandler)
	ctx := context.Background()

	// 1. InviteUser
	if err := svc.InviteUser(ctx, "!room:example.org", "@bob:example.org"); !errors.Is(err, ErrInviteBlocked) {
		t.Fatalf("InviteUser err = %v, want ErrInviteBlocked", err)
	}

	// 2. OpenOrCreateDM (CreateRoom)
	if _, err := svc.OpenOrCreateDM(ctx, "@bob:example.org"); !errors.Is(err, ErrInviteBlocked) {
		t.Fatalf("OpenOrCreateDM err = %v, want ErrInviteBlocked", err)
	}

	// 3. /invite slash command
	if _, err := svc.ExecuteSlashCommand(ctx, "!room:example.org", "/invite @bob:example.org", Relation{}); !errors.Is(err, ErrInviteBlocked) {
		t.Fatalf("/invite err = %v, want ErrInviteBlocked", err)
	}

	// 4. Other 403 errors pass through untouched (not mapped to ErrInviteBlocked).
	forbiddenHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"Not allowed"}`)
	})
	svc2 := newHicliTestService(t, forbiddenHandler)
	if err := svc2.InviteUser(ctx, "!room:example.org", "@bob:example.org"); errors.Is(err, ErrInviteBlocked) || !errors.Is(err, mautrix.MForbidden) {
		t.Fatalf("M_FORBIDDEN err = %v, want MForbidden (not ErrInviteBlocked)", err)
	}
}
