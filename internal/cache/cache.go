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

// Store is a local cache for downloaded MXC media/avatars and lightweight KV state with LRU eviction.
type Store struct {
	db       *sql.DB
	maxBytes int64
	closed   atomic.Bool
	wg       sync.WaitGroup
}

// Stats summarizes current cache usage.
type Stats struct {
	MediaCount int64
	MediaBytes int64
}

// Open initializes or opens the cache database at path.
func Open(path string, maxBytes int64) (*Store, error) {
	if maxBytes <= 0 {
		maxBytes = 256 * 1024 * 1024 // 256 MiB default media cache cap
	}
	dsn := fmt.Sprintf("file:%s?_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)&_pragma=cache_size(-16000)", path)
	db, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}

	s := &Store{db: db, maxBytes: maxBytes}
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

// GetMedia retrieves a cached media blob and updates its LRU access timestamp asynchronously.
func (s *Store) GetMedia(ctx context.Context, key string) (data []byte, mimeType string, ok bool, err error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, "", false, nil
	}
	err = s.db.QueryRowContext(
		ctx,
		`SELECT data, mime_type FROM media_cache WHERE key = ?`,
		key,
	).Scan(&data, &mimeType)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	if !s.closed.Load() {
		now := time.Now().UnixMilli()
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			if s.closed.Load() {
				return
			}
			_, _ = s.db.ExecContext(context.Background(), `UPDATE media_cache SET accessed_at = ? WHERE key = ?`, now, key)
		}()
	}
	return data, mimeType, true, nil
}

// PutMedia inserts or updates a media blob and triggers LRU eviction when over budget.
func (s *Store) PutMedia(ctx context.Context, key, mimeType string, data []byte) error {
	if s == nil || s.db == nil || len(data) == 0 || s.closed.Load() {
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
	if !s.closed.Load() {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			if s.closed.Load() {
				return
			}
			s.evictIfNeeded()
		}()
	}
	return nil
}

func (s *Store) evictIfNeeded() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size_bytes), 0) FROM media_cache`).Scan(&total); err != nil {
		return
	}
	if total <= s.maxBytes {
		return
	}
	target := s.maxBytes * 8 / 10
	excess := total - target
	_, _ = s.db.ExecContext(ctx, `
		DELETE FROM media_cache
		WHERE key IN (
			SELECT key FROM (
				SELECT key, SUM(size_bytes) OVER (ORDER BY accessed_at ASC) AS running
				FROM media_cache
			) WHERE running <= ?
		)
	`, excess)
}

// Stats returns current media cache count and total size in bytes.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	if s == nil || s.db == nil {
		return Stats{}, nil
	}
	var st Stats
	err := s.db.QueryRowContext(
		ctx,
		`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM media_cache`,
	).Scan(&st.MediaCount, &st.MediaBytes)
	return st, err
}

// ClearMedia removes all cached media blobs.
func (s *Store) ClearMedia(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM media_cache`)
	return err
}
