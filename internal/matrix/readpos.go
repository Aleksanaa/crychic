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
			room_id              TEXT PRIMARY KEY,
			last_read_event      TEXT NOT NULL,
			last_read_ts         INTEGER NOT NULL,
			scroll_anchor_event  TEXT NOT NULL DEFAULT '',
			scroll_anchor_offset REAL NOT NULL DEFAULT 0,
			updated_at           INTEGER NOT NULL
		);
	`
	if _, err := db.ExecContext(ctx, schema); err != nil {
		return err
	}
	return nil
}

func saveReadPositionDB(ctx context.Context, db *sql.DB, roomID id.RoomID, pos state.ReadPosition) error {
	if db == nil || roomID == "" || (pos.EventID == "" && pos.ScrollAnchorID == "") {
		return nil
	}
	var tsMs int64
	if !pos.Timestamp.IsZero() {
		tsMs = pos.Timestamp.UnixMilli()
	}
	now := time.Now().UnixMilli()
	_, err := db.ExecContext(
		ctx,
		`INSERT INTO crychic_read_positions (room_id, last_read_event, last_read_ts, scroll_anchor_event, scroll_anchor_offset, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT(room_id) DO UPDATE SET
		   last_read_event = excluded.last_read_event,
		   last_read_ts = excluded.last_read_ts,
		   scroll_anchor_event = excluded.scroll_anchor_event,
		   scroll_anchor_offset = excluded.scroll_anchor_offset,
		   updated_at = excluded.updated_at`,
		string(roomID), string(pos.EventID), tsMs, string(pos.ScrollAnchorID), float64(pos.ScrollAnchorOffset), now,
	)
	return err
}

func loadReadPositionsDB(ctx context.Context, db *sql.DB) (map[id.RoomID]state.ReadPosition, error) {
	if db == nil {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT room_id, last_read_event, last_read_ts, scroll_anchor_event, scroll_anchor_offset FROM crychic_read_positions`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[id.RoomID]state.ReadPosition)
	for rows.Next() {
		var roomStr, eventStr, anchorStr string
		var tsMs int64
		var anchorOffset float64
		if err := rows.Scan(&roomStr, &eventStr, &tsMs, &anchorStr, &anchorOffset); err != nil {
			return nil, err
		}
		if roomStr == "" || (eventStr == "" && anchorStr == "") {
			continue
		}
		var ts time.Time
		if tsMs > 0 {
			ts = time.UnixMilli(tsMs)
		}
		out[id.RoomID(roomStr)] = state.ReadPosition{
			EventID:            id.EventID(eventStr),
			Timestamp:          ts,
			ScrollAnchorID:     id.EventID(anchorStr),
			ScrollAnchorOffset: float32(anchorOffset),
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
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load room read positions")
		return
	}
	if len(positions) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		for rid, pos := range positions {
			st.ReadPositions[rid] = pos
		}
	})
}

const defaultReadPosSaveDebounce = 400 * time.Millisecond

// QueueReadPosition schedules a coalesced SQLite write for roomID's read
// position and viewport anchor. When immediate is true, all queued positions
// are flushed asynchronously right away.
func (s *Service) QueueReadPosition(roomID id.RoomID, pos state.ReadPosition, immediate bool) {
	if s == nil || s.sqlDB == nil || roomID == "" || (pos.EventID == "" && pos.ScrollAnchorID == "") {
		return
	}
	s.readSaveMu.Lock()
	if s.pendingReadPos == nil {
		s.pendingReadPos = make(map[id.RoomID]state.ReadPosition)
	}
	s.pendingReadPos[roomID] = pos
	if immediate {
		batch := s.drainReadPositionsLocked()
		s.readSaveMu.Unlock()
		s.flushReadPositionsAsync(batch)
		return
	}
	if s.readSaveTimer != nil {
		s.readSaveTimer.Stop()
	}
	delay := s.readSaveDebounce
	if delay <= 0 {
		delay = defaultReadPosSaveDebounce
	}
	s.readSaveTimer = time.AfterFunc(delay, func() {
		s.readSaveMu.Lock()
		batch := s.drainReadPositionsLocked()
		s.readSaveMu.Unlock()
		s.flushReadPositionsAsync(batch)
	})
	s.readSaveMu.Unlock()
}

// FlushReadPositionsAsync persists all queued read positions asynchronously.
func (s *Service) FlushReadPositionsAsync() {
	if s == nil {
		return
	}
	s.readSaveMu.Lock()
	batch := s.drainReadPositionsLocked()
	s.readSaveMu.Unlock()
	s.flushReadPositionsAsync(batch)
}

// FlushReadPositions synchronously persists all queued read positions to SQLite.
func (s *Service) FlushReadPositions() {
	if s == nil {
		return
	}
	s.readSaveMu.Lock()
	batch := s.drainReadPositionsLocked()
	s.readSaveMu.Unlock()
	s.readSaveWG.Wait()
	s.writeReadPositionBatch(batch)
}

func (s *Service) discardPendingReadPositions() {
	if s == nil {
		return
	}
	s.readSaveMu.Lock()
	_ = s.drainReadPositionsLocked()
	s.readSaveMu.Unlock()
	s.readSaveWG.Wait()
}

func (s *Service) drainReadPositionsLocked() map[id.RoomID]state.ReadPosition {
	if s.readSaveTimer != nil {
		s.readSaveTimer.Stop()
		s.readSaveTimer = nil
	}
	batch := s.pendingReadPos
	s.pendingReadPos = nil
	return batch
}

func (s *Service) flushReadPositionsAsync(batch map[id.RoomID]state.ReadPosition) {
	if len(batch) == 0 {
		return
	}
	s.readSaveWG.Add(1)
	go func() {
		defer s.readSaveWG.Done()
		s.writeReadPositionBatch(batch)
	}()
}

func (s *Service) writeReadPositionBatch(batch map[id.RoomID]state.ReadPosition) {
	if len(batch) == 0 {
		return
	}
	ctx := context.Background()
	for rid, pos := range batch {
		_ = s.SaveReadPosition(ctx, rid, pos)
	}
}

// SaveReadPosition persists a room's last read event and viewport anchor to SQLite.
func (s *Service) SaveReadPosition(ctx context.Context, roomID id.RoomID, pos state.ReadPosition) error {
	if s == nil || s.sqlDB == nil || roomID == "" || (pos.EventID == "" && pos.ScrollAnchorID == "") {
		return nil
	}
	if err := saveReadPositionDB(ctx, s.sqlDB, roomID, pos); err != nil {
		s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to save room read position")
		return err
	}
	return nil
}

// ClearReadPositions deletes all persisted room read positions (e.g. on logout).
func (s *Service) ClearReadPositions(ctx context.Context) error {
	if s == nil || s.sqlDB == nil {
		return nil
	}
	return clearReadPositionsDB(ctx, s.sqlDB)
}
