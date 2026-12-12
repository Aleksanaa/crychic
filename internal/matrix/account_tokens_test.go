// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func openTokenTestDB(t *testing.T, path string) (*sql.DB, *database.Database) {
	t.Helper()
	raw, err := sqlite.Open("file:" + path + "?_pragma=journal_mode(WAL)&_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	wrapped, err := dbutil.NewWithDB(raw, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := database.New(wrapped)
	if err := db.Upgrade(context.Background()); err != nil {
		t.Fatal(err)
	}
	return raw, db
}

func TestEncryptedAccountTokensMigrationRefreshRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "matrix.db")
	raw, db := openTokenTestDB(t, path)
	key := bytes.Repeat([]byte{3}, 32)
	account := &database.Account{UserID: "@alice:example.org", DeviceID: "DEVICE", HomeserverURL: "https://example.org", AccessToken: "legacy-access-token-unique-marker", RefreshToken: "legacy-refresh-token-unique-marker", ClientID: "client", Expiry: jsontime.UM(time.Now().Add(time.Hour))}
	if err := db.Account.Put(ctx, account); err != nil {
		t.Fatal(err)
	}
	if err := db.Account.EncryptTokens(ctx, key); err != nil {
		t.Fatal(err)
	}
	var version, compat int
	if err := raw.QueryRow("SELECT version, compat FROM version").Scan(&version, &compat); err != nil {
		t.Fatal(err)
	}
	if version != 33 || compat != 10 {
		t.Fatalf("upstream version changed to %d, compat %d", version, compat)
	}
	if err := raw.QueryRow("SELECT version FROM hicli_account_token_version").Scan(&version); err != nil || version != 1 {
		t.Fatalf("extension version: %d, %v", version, err)
	}
	got, err := db.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != account.AccessToken || got.RefreshToken != account.RefreshToken {
		t.Fatalf("migrated account: %v", err)
	}
	var plainAccess, plainRefresh, encryptedAccess, encryptedRefresh string
	if err := raw.QueryRow("SELECT a.access_token,a.refresh_token,t.access_token,t.refresh_token FROM account a JOIN hicli_account_tokens t ON a.user_id=t.user_id").Scan(&plainAccess, &plainRefresh, &encryptedAccess, &encryptedRefresh); err != nil {
		t.Fatal(err)
	}
	if plainAccess != "" || plainRefresh != "" || encryptedAccess == "" || encryptedRefresh == "" {
		t.Fatal("tokens were not migrated")
	}
	for _, file := range []string{path, path + "-wal"} {
		contents, err := os.ReadFile(file)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(contents, []byte(account.AccessToken)) || bytes.Contains(contents, []byte(account.RefreshToken)) {
			t.Fatalf("legacy token remains in %s", filepath.Base(file))
		}
	}
	expiry := time.Now().Add(2 * time.Hour).Truncate(time.Millisecond)
	if err := db.Account.PutRefreshToken(ctx, account.UserID, "rotated-refresh", "rotated-access", expiry); err != nil {
		t.Fatal(err)
	}
	got, err = db.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != "rotated-access" || got.RefreshToken != "rotated-refresh" || !got.Expiry.Time.Equal(expiry) {
		t.Fatalf("refresh round trip: %v", err)
	}
	fresh := *account
	fresh.UserID = id.UserID("@bob:example.org")
	if err := db.Account.Put(ctx, &fresh); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}
	_, reopened := openTokenTestDB(t, path)
	if _, err := reopened.Account.Get(ctx, account.UserID); err == nil {
		t.Fatal("read encrypted tokens without a key")
	}
	if err := reopened.Account.Put(ctx, account); err == nil {
		t.Fatal("overwrote encrypted account without a key")
	}
	if err := reopened.Account.PutRefreshToken(ctx, account.UserID, "r", "a", expiry); err == nil {
		t.Fatal("refreshed encrypted account without a key")
	}
	if err := reopened.Account.EncryptTokens(ctx, key); err != nil {
		t.Fatal(err)
	}
	got, err = reopened.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != "rotated-access" || got.RefreshToken != "rotated-refresh" {
		t.Fatalf("restart round trip: %v", err)
	}
}

func TestEncryptedAccountTokensCleanupRetry(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "matrix.db")
	raw, db := openTokenTestDB(t, path)
	account := &database.Account{UserID: "@alice:example.org", DeviceID: "D", HomeserverURL: "https://example.org", AccessToken: "legacy"}
	if err := db.Account.Put(ctx, account); err != nil {
		t.Fatal(err)
	}
	reader, err := raw.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := reader.QueryRow("SELECT count(*) FROM account").Scan(&count); err != nil {
		t.Fatal(err)
	}
	key := bytes.Repeat([]byte{4}, 32)
	if err := db.Account.EncryptTokens(ctx, key); err == nil {
		t.Fatal("expected a checkpoint blocked by reader")
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := db.Account.EncryptTokens(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err := raw.QueryRow("SELECT count(*) FROM hicli_account_token_cleanup").Scan(&count); err != nil || count != 0 {
		t.Fatalf("cleanup pending: %v", err)
	}
	got, err := db.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != "legacy" {
		t.Fatalf("retry account: %v", err)
	}
}

func TestEncryptedAccountTokensFailedRefresh(t *testing.T) {
	ctx := context.Background()
	raw, db := openTokenTestDB(t, filepath.Join(t.TempDir(), "matrix.db"))
	key := bytes.Repeat([]byte{5}, 32)
	if err := db.Account.EncryptTokens(ctx, key); err != nil {
		t.Fatal(err)
	}
	account := &database.Account{UserID: "@alice:example.org", DeviceID: "D", HomeserverURL: "https://example.org", AccessToken: "old-access", RefreshToken: "old-refresh"}
	if err := db.Account.Put(ctx, account); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER fail_refresh BEFORE UPDATE OF access_token ON hicli_account_tokens BEGIN SELECT RAISE(ABORT, 'synthetic write failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Account.PutRefreshToken(ctx, account.UserID, "new-refresh", "new-access", time.Now()); err == nil {
		t.Fatal("expected write failure")
	}
	got, err := db.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != "old-access" || got.RefreshToken != "old-refresh" {
		t.Fatalf("partial refresh: %v", err)
	}
	if _, err := raw.Exec("DROP TRIGGER fail_refresh"); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER fail_expiry BEFORE UPDATE OF expiry ON account BEGIN SELECT RAISE(ABORT, 'synthetic expiry failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := db.Account.PutRefreshToken(ctx, account.UserID, "new-refresh", "new-access", time.Now()); err == nil {
		t.Fatal("expected expiry write failure")
	}
	got, err = db.Account.Get(ctx, account.UserID)
	if err != nil || got.AccessToken != "old-access" || got.RefreshToken != "old-refresh" {
		t.Fatalf("token update escaped transaction rollback: %v", err)
	}
	if _, err := raw.Exec("DROP TRIGGER fail_expiry"); err != nil {
		t.Fatal(err)
	}
	if err := db.Account.EncryptTokens(ctx, bytes.Repeat([]byte{6}, 32)); err == nil {
		t.Fatal("accepted the wrong key")
	}
	if err := db.Account.EncryptTokens(ctx, key); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE hicli_account_tokens SET refresh_token=access_token`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Account.Get(ctx, account.UserID); err == nil {
		t.Fatal("accepted a swapped token field")
	}
}
