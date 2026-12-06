// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"maunium.net/go/mautrix/id"
)

func TestReadPositionsDBRoundTrip(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "matrix.db")
	db, err := sqlite.Open("file:" + dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := ensureReadPositionSchema(ctx, db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	rid1 := id.RoomID("!r1:example.org")
	rid2 := id.RoomID("!r2:example.org")
	ts1 := time.UnixMilli(1700000001000)
	ts2 := time.UnixMilli(1700000002000)

	if err := saveReadPositionDB(ctx, db, rid1, "$ev1", ts1); err != nil {
		t.Fatalf("save rid1: %v", err)
	}
	if err := saveReadPositionDB(ctx, db, rid2, "$ev2", ts2); err != nil {
		t.Fatalf("save rid2: %v", err)
	}
	// Upsert rid1 to a newer event.
	ts1New := time.UnixMilli(1700000005000)
	if err := saveReadPositionDB(ctx, db, rid1, "$ev1b", ts1New); err != nil {
		t.Fatalf("update rid1: %v", err)
	}

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("loaded %d positions, want 2", len(loaded))
	}
	if loaded[rid1].EventID != "$ev1b" || loaded[rid1].Timestamp.UnixMilli() != ts1New.UnixMilli() {
		t.Fatalf("rid1 = %+v, want $ev1b @ %v", loaded[rid1], ts1New)
	}
	if loaded[rid2].EventID != "$ev2" || loaded[rid2].Timestamp.UnixMilli() != ts2.UnixMilli() {
		t.Fatalf("rid2 = %+v, want $ev2 @ %v", loaded[rid2], ts2)
	}

	if err := clearReadPositionsDB(ctx, db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	loaded, err = loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load after clear: %v", err)
	}
	if len(loaded) != 0 {
		t.Fatalf("expected 0 positions after clear, got %d", len(loaded))
	}
}
