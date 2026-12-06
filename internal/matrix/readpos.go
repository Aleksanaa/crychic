// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func ensureReadPositionSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	const schema = `
		CREATE TABLE IF NOT EXISTS crychic_read_positions (
			room_id         TEXT PRIMARY KEY,
			last_read_event TEXT NOT NULL,
			last_read_ts    INTEGER NOT NULL,
			updated_at      INTEGER NOT NULL
		);
	`
	_, err := db.ExecContext(ctx, schema)
	return err
}

func saveReadPositionDB(ctx context.Context, db *sql.DB, roomID id.RoomID, eventID id.EventID, ts time.Time) error {
	if db == nil || roomID == "" || eventID == "" {
		return nil
	}
	var tsMs int64
	if !ts.IsZero() {
		tsMs = ts.UnixMilli()
	}
	now := time.Now().UnixMilli()
	_, err := db.ExecContext(
		ctx,
		`INSERT INTO crychic_read_positions (room_id, last_read_event, last_read_ts, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(room_id) DO UPDATE SET
		   last_read_event = excluded.last_read_event,
		   last_read_ts = excluded.last_read_ts,
		   updated_at = excluded.updated_at`,
		string(roomID), string(eventID), tsMs, now,
	)
	return err
}

func loadReadPositionsDB(ctx context.Context, db *sql.DB) (map[id.RoomID]state.ReadPosition, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT room_id, last_read_event, last_read_ts FROM crychic_read_positions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[id.RoomID]state.ReadPosition)
	for rows.Next() {
		var roomStr, eventStr string
		var tsMs int64
		if err := rows.Scan(&roomStr, &eventStr, &tsMs); err != nil {
			return nil, err
		}
		if roomStr == "" || eventStr == "" {
			continue
		}
		var ts time.Time
		if tsMs > 0 {
			ts = time.UnixMilli(tsMs)
		}
		out[id.RoomID(roomStr)] = state.ReadPosition{
			EventID:   id.EventID(eventStr),
			Timestamp: ts,
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func clearReadPositionsDB(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `DELETE FROM crychic_read_positions`)
	return err
}

func (s *Service) ensureReadPositionTable(ctx context.Context) error {
	return ensureReadPositionSchema(ctx, s.sqlDB)
}

func (s *Service) loadReadPositions(ctx context.Context) {
	positions, err := loadReadPositionsDB(ctx, s.sqlDB)
	if err != nil || len(positions) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		for rid, pos := range positions {
			st.ReadPositions[rid] = pos
		}
	})
}

// SaveReadPosition persists a room's last read event to the local SQLite database.
func (s *Service) SaveReadPosition(ctx context.Context, roomID id.RoomID, eventID id.EventID, ts time.Time) error {
	if s == nil || s.sqlDB == nil || roomID == "" || eventID == "" {
		return nil
	}
	return saveReadPositionDB(ctx, s.sqlDB, roomID, eventID, ts)
}

// ClearReadPositions deletes all persisted room read positions (e.g. on logout).
func (s *Service) ClearReadPositions(ctx context.Context) error {
	if s == nil || s.sqlDB == nil {
		return nil
	}
	return clearReadPositionsDB(ctx, s.sqlDB)
}
