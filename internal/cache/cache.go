// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liustack/sqlite"
)

const (
	defaultMaxMediaBytes = 256 * 1024 * 1024 // 256 MiB disk cap for MXC media/avatars
	defaultMaxMediaAge   = 30 * 24 * time.Hour
	defaultTouchInterval = time.Hour
	maxProfileEntries    = 10000
	profileEvictTarget   = 8000
)

// ProfileEntry represents a cached per-room Matrix member profile (m.room.member).
type ProfileEntry struct {
	RoomID      string
	UserID      string
	DisplayName string
	AvatarMXC   string
	Membership  string
}

// Store is a bounded local SQLite cache for immutable MXC media/avatars and
// per-room member profiles with strict LRU + TTL eviction.
type Store struct {
	db       *sql.DB
	maxBytes int64
	maxAge   time.Duration

	closed          atomic.Bool
	evictingMedia   atomic.Bool
	evictingProfile atomic.Bool
	wg              sync.WaitGroup
}

// Stats summarizes current disk cache usage.
type Stats struct {
	MediaCount   int64
	MediaBytes   int64
	ProfileCount int64
}

// Open initializes or opens the cache database at path.
func Open(path string, maxBytes int64) (*Store, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxMediaBytes
	}
	dsn := fmt.Sprintf("file:%s?_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)", path)
	db, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}

	s := &Store{
		db:       db,
		maxBytes: maxBytes,
		maxAge:   defaultMaxMediaAge,
	}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
		CREATE TABLE IF NOT EXISTS media_cache (
			key         TEXT PRIMARY KEY,
			mime_type   TEXT NOT NULL,
			data        BLOB NOT NULL,
			size_bytes  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_media_cache_accessed ON media_cache(accessed_at);

		CREATE TABLE IF NOT EXISTS profile_cache (
			room_id      TEXT NOT NULL,
			user_id      TEXT NOT NULL,
			display_name TEXT NOT NULL,
			avatar_mxc   TEXT NOT NULL,
			membership   TEXT NOT NULL,
			updated_at   INTEGER NOT NULL,
			accessed_at  INTEGER NOT NULL,
			PRIMARY KEY (room_id, user_id)
		);
		CREATE INDEX IF NOT EXISTS idx_profile_cache_accessed ON profile_cache(accessed_at);

		CREATE TABLE IF NOT EXISTS kv_cache (
			key        TEXT PRIMARY KEY,
			value      BLOB NOT NULL,
			updated_at INTEGER NOT NULL
		);
	`
	_, err := s.db.ExecContext(ctx, schema)
	return err
}

// Close waits for background maintenance tasks and closes the underlying cache database.
func (s *Store) Close() error {
	if s == nil || s.db == nil {
		return nil
	}
	s.closed.Store(true)
	s.wg.Wait()
	return s.db.Close()
}

// GetMedia retrieves a cached media blob and throttles LRU access timestamp updates.
func (s *Store) GetMedia(ctx context.Context, key string) (data []byte, mimeType string, ok bool, err error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, "", false, nil
	}
	var accessedAt int64
	err = s.db.QueryRowContext(
		ctx,
		`SELECT data, mime_type, accessed_at FROM media_cache WHERE key = ?`,
		key,
	).Scan(&data, &mimeType, &accessedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}

	now := time.Now().UnixMilli()
	if s.maxAge > 0 && now-accessedAt > s.maxAge.Milliseconds() {
		// Entry expired past maxAge; delete asynchronously and treat as miss.
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM media_cache WHERE key = ?`, key)
		})
		return nil, "", false, nil
	}

	// Throttle LRU timestamp writes to avoid write amplification during scrolling.
	if now-accessedAt > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE media_cache SET accessed_at = ? WHERE key = ?`, now, key)
		})
	}
	return data, mimeType, true, nil
}

// PutMedia inserts or updates a media blob and triggers coalesced LRU + TTL eviction when over budget.
func (s *Store) PutMedia(ctx context.Context, key, mimeType string, data []byte) error {
	if s == nil || s.db == nil || len(data) == 0 || s.closed.Load() {
		return nil
	}
	// Refuse single items larger than the entire cache budget.
	if int64(len(data)) > s.maxBytes {
		return nil
	}
	now := time.Now().UnixMilli()
	_, err := s.db.ExecContext(
		ctx,
		`INSERT INTO media_cache (key, mime_type, data, size_bytes, accessed_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   mime_type = excluded.mime_type,
		   data = excluded.data,
		   size_bytes = excluded.size_bytes,
		   accessed_at = excluded.accessed_at`,
		key, mimeType, data, len(data), now,
	)
	if err != nil {
		return err
	}
	s.scheduleMediaEviction()
	return nil
}

func (s *Store) scheduleMediaEviction() {
	if s.closed.Load() || !s.evictingMedia.CompareAndSwap(false, true) {
		return
	}
	s.runAsync(func() {
		defer s.evictingMedia.Store(false)
		s.evictMediaIfNeeded()
	})
}

func (s *Store) evictMediaIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Prune entries older than maxAge.
	if s.maxAge > 0 {
		cutoff := time.Now().Add(-s.maxAge).UnixMilli()
		_, _ = s.db.ExecContext(ctx, `DELETE FROM media_cache WHERE accessed_at < ?`, cutoff)
	}

	// 2. Enforce strict byte cap via LRU eviction down to 80% target.
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM media_cache`).Scan(&total); err != nil {
		return
	}
	if total <= s.maxBytes {
		return
	}
	target := s.maxBytes * 8 / 10
	excess := total - target
	// Using (running - size_bytes) < excess guarantees we always evict at least
	// enough oldest rows to drop below target, even if the oldest row exceeds excess.
	_, _ = s.db.ExecContext(ctx, `
		DELETE FROM media_cache
		WHERE key IN (
			SELECT key FROM (
				SELECT key, size_bytes,
				       SUM(size_bytes) OVER (ORDER BY accessed_at ASC, key ASC) AS running
				FROM media_cache
			) WHERE (running - size_bytes) < ?
		)
	`, excess)
}

// GetRoomProfiles loads cached member profiles for a room and refreshes their access timestamp.
func (s *Store) GetRoomProfiles(ctx context.Context, roomID string) ([]ProfileEntry, error) {
	if s == nil || s.db == nil || roomID == "" || s.closed.Load() {
		return nil, nil
	}
	rows, err := s.db.QueryContext(
		ctx,
		`SELECT user_id, display_name, avatar_mxc, membership FROM profile_cache WHERE room_id = ?`,
		roomID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var out []ProfileEntry
	for rows.Next() {
		e := ProfileEntry{RoomID: roomID}
		if err := rows.Scan(&e.UserID, &e.DisplayName, &e.AvatarMXC, &e.Membership); err != nil {
			return out, err
		}
		out = append(out, e)
	}
	if len(out) > 0 {
		now := time.Now().UnixMilli()
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE profile_cache SET accessed_at = ? WHERE room_id = ?`, now, roomID)
		})
	}
	return out, rows.Err()
}

// PutProfiles upserts a batch of per-room member profiles and enforces the LRU entry cap.
func (s *Store) PutProfiles(ctx context.Context, entries []ProfileEntry) error {
	if s == nil || s.db == nil || len(entries) == 0 || s.closed.Load() {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
		INSERT INTO profile_cache (room_id, user_id, display_name, avatar_mxc, membership, updated_at, accessed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(room_id, user_id) DO UPDATE SET
		  display_name = CASE WHEN excluded.display_name != '' THEN excluded.display_name ELSE profile_cache.display_name END,
		  avatar_mxc   = CASE WHEN excluded.avatar_mxc != '' THEN excluded.avatar_mxc ELSE profile_cache.avatar_mxc END,
		  membership   = excluded.membership,
		  updated_at   = excluded.updated_at,
		  accessed_at  = excluded.accessed_at
	`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	now := time.Now().UnixMilli()
	for _, e := range entries {
		if e.RoomID == "" || e.UserID == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, e.RoomID, e.UserID, e.DisplayName, e.AvatarMXC, e.Membership, now, now); err != nil {
			_ = stmt.Close()
			_ = tx.Rollback()
			return err
		}
	}
	_ = stmt.Close()
	if err := tx.Commit(); err != nil {
		return err
	}
	s.scheduleProfileEviction()
	return nil
}

// DeleteRoomProfiles removes all cached profiles for a room (e.g. when leaving a room).
func (s *Store) DeleteRoomProfiles(ctx context.Context, roomID string) error {
	if s == nil || s.db == nil || roomID == "" || s.closed.Load() {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM profile_cache WHERE room_id = ?`, roomID)
	return err
}

func (s *Store) scheduleProfileEviction() {
	if s.closed.Load() || !s.evictingProfile.CompareAndSwap(false, true) {
		return
	}
	s.runAsync(func() {
		defer s.evictingProfile.Store(false)
		s.evictProfilesIfNeeded()
	})
}

func (s *Store) evictProfilesIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var count int64
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM profile_cache`).Scan(&count); err != nil {
		return
	}
	if count <= maxProfileEntries {
		return
	}
	excess := count - profileEvictTarget
	_, _ = s.db.ExecContext(ctx, `
		DELETE FROM profile_cache
		WHERE rowid IN (
			SELECT rowid FROM profile_cache
			ORDER BY accessed_at ASC
			LIMIT ?
		)
	`, excess)
}

// Stats returns current disk cache counts and total media size in bytes.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	if s == nil || s.db == nil {
		return Stats{}, nil
	}
	var st Stats
	if err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM media_cache`,
	).Scan(&st.MediaCount, &st.MediaBytes); err != nil {
		return st, err
	}
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM profile_cache`).Scan(&st.ProfileCount)
	return st, nil
}

// ClearMedia removes all cached media blobs.
func (s *Store) ClearMedia(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM media_cache`)
	return err
}

// ClearAll removes all cached media, profiles, and KV entries (used on logout / ClearState).
func (s *Store) ClearAll(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM media_cache; DELETE FROM profile_cache; DELETE FROM kv_cache;`)
	return err
}

func (s *Store) runAsync(fn func()) {
	if s.closed.Load() {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		if s.closed.Load() {
			return
		}
		fn()
	}()
}
