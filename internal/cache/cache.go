// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liustack/sqlite"
)

const (
	defaultMaxMediaBytes = 1024 * 1024 * 1024 // 1 GiB default disk cap for MXC media/avatars
	defaultMaxMediaAge   = 30 * 24 * time.Hour
	defaultTouchInterval = time.Hour
	// staleFileAge is how old a file in the files directory without a row
	// must be before Open deletes it, so a file another writer is about to
	// commit survives.
	staleFileAge      = time.Hour
	partialFileSuffix = ".part"
)

// Store is a bounded local SQLite cache for immutable MXC media/avatars with
// strict LRU + TTL eviction (Crychic's native equivalent of a browser media cache).
// Media too large for a blob, such as videos a player opens by path, live as
// files in a directory beside the database, under the same budget.
type Store struct {
	db       *sql.DB
	filesDir string
	maxBytes atomic.Int64
	maxAge   time.Duration

	closed        atomic.Bool
	evictingMedia atomic.Bool
	wg            sync.WaitGroup
}

// Stats summarizes current disk media cache usage.
type Stats struct {
	MediaCount int64
	MediaBytes int64
}

// Open initializes or opens the media cache database at path. Media files
// live in the "media" directory beside it.
func Open(path string, maxBytes int64) (*Store, error) {
	if maxBytes <= 0 {
		maxBytes = defaultMaxMediaBytes
	}
	dsn := fmt.Sprintf("file:%s?_pragma=synchronous(NORMAL)&_pragma=temp_store(MEMORY)", path)
	db, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open cache db: %w", err)
	}

	s := &Store{
		db:       db,
		filesDir: filepath.Join(filepath.Dir(path), "media"),
		maxAge:   defaultMaxMediaAge,
	}
	s.maxBytes.Store(maxBytes)
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	s.runAsync(s.removeStaleFiles)
	return s, nil
}

// SetMaxBytes updates the global media cache byte limit and schedules LRU eviction if over budget.
func (s *Store) SetMaxBytes(maxBytes int64) {
	if s == nil || maxBytes <= 0 {
		return
	}
	s.maxBytes.Store(maxBytes)
	s.scheduleMediaEviction()
}

// MaxBytes returns the media cache byte limit.
func (s *Store) MaxBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxBytes.Load()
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
		CREATE TABLE IF NOT EXISTS media_files (
			key         TEXT PRIMARY KEY,
			name        TEXT NOT NULL,
			size_bytes  INTEGER NOT NULL,
			accessed_at INTEGER NOT NULL
		);
		CREATE INDEX IF NOT EXISTS idx_media_files_accessed ON media_files(accessed_at);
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
	if int64(len(data)) > s.maxBytes.Load() {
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

	if s.maxAge > 0 {
		cutoff := time.Now().Add(-s.maxAge).UnixMilli()
		_, _ = s.db.ExecContext(ctx, `DELETE FROM media_cache WHERE accessed_at < ?`, cutoff)
		if names, err := s.deleteFileRows(ctx, `SELECT name FROM media_files WHERE accessed_at < ?`, `DELETE FROM media_files WHERE accessed_at < ?`, cutoff); err == nil {
			s.removeFiles(names)
		}
	}

	st, err := s.Stats(ctx)
	if err != nil {
		return
	}
	capBytes := s.maxBytes.Load()
	if st.MediaBytes <= capBytes {
		return
	}
	excess := st.MediaBytes - capBytes*8/10
	// Blobs and files leave in one least recently used order.
	const oldest = `
		SELECT file, key, name FROM (
			SELECT file, key, name, size_bytes,
			       SUM(size_bytes) OVER (ORDER BY accessed_at ASC, key ASC) AS running
			FROM (
				SELECT 0 AS file, key, '' AS name, size_bytes, accessed_at FROM media_cache
				UNION ALL
				SELECT 1, key, name, size_bytes, accessed_at FROM media_files
			)
		) WHERE (running - size_bytes) < ?`
	rows, err := s.db.QueryContext(ctx, oldest, excess)
	if err != nil {
		return
	}
	var blobKeys, fileKeys, names []string
	for rows.Next() {
		var file int
		var key, name string
		if rows.Scan(&file, &key, &name) != nil {
			continue
		}
		if file == 1 {
			fileKeys = append(fileKeys, key)
			names = append(names, name)
		} else {
			blobKeys = append(blobKeys, key)
		}
	}
	_ = rows.Close()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	for _, key := range blobKeys {
		_, _ = tx.ExecContext(ctx, `DELETE FROM media_cache WHERE key = ?`, key)
	}
	for _, key := range fileKeys {
		_, _ = tx.ExecContext(ctx, `DELETE FROM media_files WHERE key = ?`, key)
	}
	if tx.Commit() == nil {
		s.removeFiles(names)
	}
}

// Stats returns current disk media cache count and total size in bytes.
func (s *Store) Stats(ctx context.Context) (Stats, error) {
	if s == nil || s.db == nil {
		return Stats{}, nil
	}
	var st Stats
	err := s.db.QueryRowContext(
		ctx,
		`SELECT
			(SELECT COUNT(*) FROM media_cache) + (SELECT COUNT(*) FROM media_files),
			(SELECT COALESCE(SUM(size_bytes), 0) FROM media_cache) + (SELECT COALESCE(SUM(size_bytes), 0) FROM media_files)`,
	).Scan(&st.MediaCount, &st.MediaBytes)
	return st, err
}

// ClearMedia removes all cached media blobs and files.
func (s *Store) ClearMedia(ctx context.Context) error {
	if s == nil || s.db == nil {
		return nil
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM media_cache`); err != nil {
		return err
	}
	names, err := s.deleteFileRows(ctx, `SELECT name FROM media_files`, `DELETE FROM media_files`)
	if err != nil {
		return err
	}
	s.removeFiles(names)
	return nil
}

// MediaFile returns the path of the file cached under key, if any.
func (s *Store) MediaFile(ctx context.Context, key string) (path string, ok bool, err error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return "", false, nil
	}
	var name string
	var accessedAt int64
	err = s.db.QueryRowContext(ctx, `SELECT name, accessed_at FROM media_files WHERE key = ?`, key).Scan(&name, &accessedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	path = filepath.Join(s.filesDir, name)
	now := time.Now().UnixMilli()
	_, statErr := os.Stat(path)
	if statErr != nil || (s.maxAge > 0 && now-accessedAt > s.maxAge.Milliseconds()) {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `DELETE FROM media_files WHERE key = ? AND name = ?`, key, name)
			s.removeFiles([]string{name})
		})
		return "", false, nil
	}
	if now-accessedAt > defaultTouchInterval.Milliseconds() {
		s.runAsync(func() {
			_, _ = s.db.ExecContext(context.Background(), `UPDATE media_files SET accessed_at = ? WHERE key = ?`, now, key)
		})
	}
	return path, true, nil
}

// CreateMediaFile opens a new file to write media into, for PutMediaFile to
// commit under a key. A caller that does not commit it removes it.
func (s *Store) CreateMediaFile() (*os.File, error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return nil, errors.New("media cache is closed")
	}
	if err := os.MkdirAll(s.filesDir, 0o700); err != nil {
		return nil, fmt.Errorf("create media files directory: %w", err)
	}
	return os.CreateTemp(s.filesDir, "*"+partialFileSuffix)
}

// PutMediaFile moves the closed file at tmp, made by CreateMediaFile, into
// the cache under key and returns its new path. ext, such as ".mp4", ends
// the file's name, since players tell formats apart by it.
func (s *Store) PutMediaFile(ctx context.Context, key, ext, tmp string) (string, error) {
	if s == nil || s.db == nil || s.closed.Load() {
		return "", errors.New("media cache is closed")
	}
	if filepath.Dir(tmp) != s.filesDir {
		return "", fmt.Errorf("media file %q is outside the cache", tmp)
	}
	info, err := os.Stat(tmp)
	if err != nil {
		return "", err
	}
	if info.Size() > s.maxBytes.Load() {
		return "", fmt.Errorf("media file of %d bytes exceeds the cache budget", info.Size())
	}
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:]) + mediaFileExt(ext)
	path := filepath.Join(s.filesDir, name)
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(
		ctx,
		`INSERT INTO media_files (key, name, size_bytes, accessed_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET
		   name = excluded.name,
		   size_bytes = excluded.size_bytes,
		   accessed_at = excluded.accessed_at`,
		key, name, info.Size(), time.Now().UnixMilli(),
	)
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	s.scheduleMediaEviction()
	return path, nil
}

// mediaFileExt keeps ext when it is a plain extension, as a file name from
// an event may carry anything.
func mediaFileExt(ext string) string {
	ext = strings.ToLower(ext)
	if len(ext) < 2 || len(ext) > 16 || ext[0] != '.' {
		return ""
	}
	for _, c := range ext[1:] {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			return ""
		}
	}
	return ext
}

// deleteFileRows deletes the media_files rows del matches and returns the
// names query, run with the same args, found for them.
func (s *Store) deleteFileRows(ctx context.Context, query, del string, args ...any) ([]string, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			names = append(names, name)
		}
	}
	_ = rows.Close()
	if _, err := tx.ExecContext(ctx, del, args...); err != nil {
		return nil, err
	}
	return names, tx.Commit()
}

// removeFiles deletes cached files. A file a player still holds open may
// fail to go on Windows; removeStaleFiles collects it on a later start.
func (s *Store) removeFiles(names []string) {
	for _, name := range names {
		_ = os.Remove(filepath.Join(s.filesDir, name))
	}
}

// removeStaleFiles deletes files that no row names, left by a crash, a
// failed removal or an interrupted download.
func (s *Store) removeStaleFiles() {
	entries, err := os.ReadDir(s.filesDir)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT name FROM media_files`)
	if err != nil {
		return
	}
	known := make(map[string]bool)
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			known[name] = true
		}
	}
	_ = rows.Close()
	cutoff := time.Now().Add(-staleFileAge)
	for _, e := range entries {
		if known[e.Name()] {
			continue
		}
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.RemoveAll(filepath.Join(s.filesDir, e.Name()))
		}
	}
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
