// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
)

func TestLogoutWipesStoredAccountAcrossRestart(t *testing.T) {
	tmp := t.TempDir()
	dirs := config.Dirs{
		Config: filepath.Join(tmp, "config"),
		Data:   filepath.Join(tmp, "data"),
		Cache:  filepath.Join(tmp, "cache"),
	}
	for _, d := range []string{dirs.Config, dirs.Data, dirs.Cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	cacheStore, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), 8*1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer func() { _ = cacheStore.Close() }()

	ctx := context.Background()
	store := state.NewStore()
	svc, err := NewService(dirs, zerolog.Nop(), store, cacheStore, func() {})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	if err := svc.LoadLocal(ctx); err != nil {
		t.Fatalf("load local: %v", err)
	}

	// Seed a logged-in account row in matrix.db.
	if err := svc.client.DB.Account.Put(ctx, &database.Account{
		UserID:        id.UserID("@alice:example.org"),
		DeviceID:      id.DeviceID("DEV123"),
		HomeserverURL: "https://example.org",
		NextBatch:     "s1_2_3",
	}); err != nil {
		t.Fatalf("put account: %v", err)
	}

	if err := svc.Logout(ctx); err != nil {
		t.Fatalf("logout: %v", err)
	}
	svc.Stop()

	// Simulate app restart against the same data directory.
	store2 := state.NewStore()
	svc2, err := NewService(dirs, zerolog.Nop(), store2, cacheStore, func() {})
	if err != nil {
		t.Fatalf("new service after restart: %v", err)
	}
	defer svc2.Stop()
	if err := svc2.LoadLocal(ctx); err != nil {
		t.Fatalf("load local after restart: %v", err)
	}
	var acc state.AccountState
	store2.WithRLock(func(st *state.Store) { acc = st.Account })
	if !acc.Initialized {
		t.Fatalf("expected account to be initialized after restart")
	}
	if acc.LoggedIn {
		t.Fatalf("expected account to be logged out after restart, got user %q", acc.UserID)
	}
}
