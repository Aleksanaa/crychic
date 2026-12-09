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

	"crychic/internal/state"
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

	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1", Timestamp: ts1}); err != nil {
		t.Fatalf("save rid1: %v", err)
	}
	if err := saveReadPositionDB(ctx, db, rid2, state.ReadPosition{EventID: "$ev2", Timestamp: ts2, ScrollAnchorID: "$old2", ScrollAnchorOffset: 18.5}); err != nil {
		t.Fatalf("save rid2: %v", err)
	}
	// Upsert rid1 to a newer event with a scroll anchor and pixel offset.
	ts1New := time.UnixMilli(1700000005000)
	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1b", Timestamp: ts1New, ScrollAnchorID: "$anchor1", ScrollAnchorOffset: 42.25}); err != nil {
		t.Fatalf("update rid1: %v", err)
	}

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("loaded %d positions, want 2", len(loaded))
	}
	if loaded[rid1].EventID != "$ev1b" || loaded[rid1].Timestamp.UnixMilli() != ts1New.UnixMilli() || loaded[rid1].ScrollAnchorID != "$anchor1" || loaded[rid1].ScrollAnchorOffset != 42.25 {
		t.Fatalf("rid1 = %+v, want $ev1b @ %v anchor $anchor1 offset 42.25", loaded[rid1], ts1New)
	}
	if loaded[rid2].EventID != "$ev2" || loaded[rid2].Timestamp.UnixMilli() != ts2.UnixMilli() || loaded[rid2].ScrollAnchorID != "$old2" || loaded[rid2].ScrollAnchorOffset != 18.5 {
		t.Fatalf("rid2 = %+v, want $ev2 @ %v anchor $old2 offset 18.5", loaded[rid2], ts2)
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

func TestEarliestTimelineRowIDIncludesNegative(t *testing.T) {
	msgs := []*state.Message{
		{EventID: "$a", TimelineRowID: -42},
		{EventID: "$b", TimelineRowID: -5},
		{EventID: "$c", TimelineRowID: 0},
		{EventID: "$d", TimelineRowID: 10},
	}
	got, ok := earliestTimelineRowID(msgs)
	if !ok || got != -42 {
		t.Fatalf("earliestTimelineRowID = (%d, %v), want (-42, true)", got, ok)
	}
	if _, ok := earliestTimelineRowID([]*state.Message{{EventID: "$p", TimelineRowID: 0}}); ok {
		t.Fatal("expected ok=false when only zero TimelineRowIDs are present")
	}
}

func TestServiceQueueAndFlushReadPositions(t *testing.T) {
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

	svc := &Service{sqlDB: db, readSaveDebounce: time.Hour}
	r1 := id.RoomID("!r1:example.org")
	r2 := id.RoomID("!r2:example.org")
	ts := time.UnixMilli(1700000009000)

	// Debounced write stays queued until flushed, coalescing newer values.
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$old", Timestamp: ts}, false)
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$new", Timestamp: ts, ScrollAnchorID: "$a1", ScrollAnchorOffset: 12.5}, false)
	svc.QueueReadPosition(r2, state.ReadPosition{EventID: "$e2", Timestamp: ts}, false)
	svc.FlushReadPositions()

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded[r1]; got.EventID != "$new" || got.ScrollAnchorID != "$a1" || got.ScrollAnchorOffset != 12.5 {
		t.Fatalf("r1 = %+v, want $new with anchor $a1 @ 12.5", got)
	}
	if got := loaded[r2]; got.EventID != "$e2" {
		t.Fatalf("r2 = %+v, want $e2", got)
	}
}
