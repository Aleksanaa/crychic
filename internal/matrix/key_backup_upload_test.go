// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/backup"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestKeyBackupUploadWaitsForFirstSync(t *testing.T) {
	for _, scenario := range []struct {
		name   string
		cached string
		events string
		full   bool
		upload bool
	}{
		{name: "remote off overrides cached on", cached: "true", events: `[{"type":"m.key_backup","content":{"enabled":false}}]`},
		{name: "incremental sync keeps cached off", cached: "false", events: `[]`},
		{name: "legacy off on full sync", events: `[{"type":"m.org.matrix.custom.backup_disabled","content":{"disabled":true}}]`, full: true},
		{name: "remote on overrides cached off", cached: "false", events: `[{"type":"m.key_backup","content":{"enabled":true}}]`, upload: true},
		{name: "unset preserves uploads", events: `[]`, upload: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			uploads := make(chan mautrix.ReqKeyBackup, 2)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch {
				case req.Method == http.MethodPut && req.URL.Path == "/_matrix/client/v3/room_keys/keys":
					var body mautrix.ReqKeyBackup
					if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
						t.Errorf("decode backup request: %v", err)
						http.Error(w, "invalid request", http.StatusBadRequest)
						return
					}
					select {
					case uploads <- body:
					default:
						t.Error("unexpected repeated uploads")
					}
				case req.Method == http.MethodPost && req.URL.Path == "/_matrix/client/v3/keys/upload":
				case req.URL.Path == "/_matrix/client/v3/presence/"+inviteSelf.String()+"/status":
				default:
					t.Errorf("unexpected request: %s %s", req.Method, req.URL)
					http.NotFound(w, req)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{}`))
			}))
			defer server.Close()

			dirs := config.Dirs{Data: t.TempDir()}
			svc, err := NewService(dirs, zerolog.Nop(), state.NewStore(), nil, func() {})
			if err != nil {
				t.Fatal(err)
			}
			defer svc.Stop()
			if err := svc.LoadLocal(ctx); err != nil {
				t.Fatal(err)
			}
			client := svc.client
			account := &database.Account{UserID: inviteSelf, DeviceID: "DEV", HomeserverURL: server.URL}
			if !scenario.full {
				account.NextBatch = "old"
			}
			if err := client.DB.Account.Put(ctx, account); err != nil {
				t.Fatal(err)
			}
			client.Account = account
			client.Client.UserID = account.UserID
			client.Client.HomeserverURL, err = mautrix.ParseAndNormalizeBaseURL(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			if err := client.Crypto.Load(ctx); err != nil {
				t.Fatal(err)
			}
			if scenario.cached != "" {
				raw := json.RawMessage(`{"enabled":` + scenario.cached + `}`)
				if _, err := client.DB.AccountData.Put(ctx, account.UserID, accountDataKeyBackup, raw); err != nil {
					t.Fatal(err)
				}
			}
			client.KeyBackupVersion = "1"
			client.KeyBackupKey, err = backup.NewMegolmBackupKey()
			if err != nil {
				t.Fatal(err)
			}
			pending := storeTestSession(t, client.Crypto)

			runQueue := func(duration time.Duration) {
				queueCtx, stop := context.WithTimeout(ctx, duration)
				defer stop()
				client.RunRequestQueue(queueCtx)
			}
			runQueue(75 * time.Millisecond)
			select {
			case <-uploads:
				t.Fatal("uploaded before the first sync")
			default:
			}
			var resp mautrix.RespSync
			if err := json.Unmarshal([]byte(`{"next_batch":"new","account_data":{"events":`+scenario.events+`}}`), &resp); err != nil {
				t.Fatal(err)
			}
			if err := client.Client.Syncer.ProcessResponse(ctx, &resp, account.NextBatch); err != nil {
				t.Fatal(err)
			}
			if !scenario.upload {
				runQueue(75 * time.Millisecond)
				select {
				case <-uploads:
					t.Fatal("uploaded with an explicit off choice")
				default:
				}
				return
			}
			queueCtx, stopQueue := context.WithCancel(ctx)
			queueDone := make(chan struct{})
			go func() {
				defer close(queueDone)
				client.RunRequestQueue(queueCtx)
			}()
			defer func() {
				stopQueue()
				<-queueDone
			}()
			select {
			case body := <-uploads:
				if _, ok := body.Rooms[testKeyRoom].Sessions[pending]; !ok {
					t.Fatal("upload omitted the pending session")
				}
			case <-ctx.Done():
				t.Fatal("no upload after applying the first sync")
			}
		})
	}
}
