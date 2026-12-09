// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"crychic/internal/cache"
)

func TestMediaCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 1024*1024)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	key := "mxc://matrix.org/test-avatar"
	payload := []byte("png-binary-payload-123456")

	if err := st.PutMedia(ctx, key, "image/png", payload); err != nil {
		t.Fatalf("PutMedia failed: %v", err)
	}

	got, mime, ok, err := st.GetMedia(ctx, key)
	if err != nil {
		t.Fatalf("GetMedia failed: %v", err)
	}
	if !ok {
		t.Fatal("expected cache hit")
	}
	if mime != "image/png" {
		t.Fatalf("mime = %q, want image/png", mime)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("payload mismatch")
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.MediaCount != 1 || stats.MediaBytes != int64(len(payload)) {
		t.Fatalf("unexpected stats: %+v", stats)
	}

	if err := st.ClearMedia(ctx); err != nil {
		t.Fatalf("ClearMedia failed: %v", err)
	}
	_, _, ok, err = st.GetMedia(ctx, key)
	if err != nil || ok {
		t.Fatalf("expected cache miss after clear, got ok=%v err=%v", ok, err)
	}
}

func TestMediaCacheLRUEviction(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 100)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	blob := bytes.Repeat([]byte("a"), 45)
	if err := st.PutMedia(ctx, "k1", "image/png", blob); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := st.PutMedia(ctx, "k2", "image/png", blob); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if err := st.PutMedia(ctx, "k3", "image/png", blob); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		stats, err := st.Stats(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stats.MediaBytes <= 100 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.MediaBytes > 100 {
		t.Fatalf("expected eviction to enforce 100-byte cap, got %d bytes (%d items)", stats.MediaBytes, stats.MediaCount)
	}
	if _, _, ok, _ := st.GetMedia(ctx, "k1"); ok {
		t.Fatal("expected oldest entry k1 to be evicted")
	}
	if _, _, ok, _ := st.GetMedia(ctx, "k3"); !ok {
		t.Fatal("expected newest entry k3 to remain")
	}
}

func putTestFile(t *testing.T, st *cache.Store, key string, size int) string {
	t.Helper()
	f, err := st.CreateMediaFile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(bytes.Repeat([]byte("v"), size)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	path, err := st.PutMediaFile(context.Background(), key, ".mp4", f.Name())
	if err != nil {
		t.Fatalf("PutMediaFile: %v", err)
	}
	return path
}

func TestMediaFileRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()

	if _, ok, err := st.MediaFile(ctx, "video:a"); err != nil || ok {
		t.Fatalf("MediaFile before put = ok %v, err %v", ok, err)
	}
	path := putTestFile(t, st, "video:a", 300)
	if filepath.Dir(path) != filepath.Join(dir, "media") || filepath.Ext(path) != ".mp4" {
		t.Fatalf("path = %q, want an .mp4 in the media directory", path)
	}
	got, ok, err := st.MediaFile(ctx, "video:a")
	if err != nil || !ok || got != path {
		t.Fatalf("MediaFile = %q, %v, %v; want %q", got, ok, err, path)
	}
	if err := st.PutMedia(ctx, "blob", "image/png", []byte("12345")); err != nil {
		t.Fatal(err)
	}
	stats, err := st.Stats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.MediaCount != 2 || stats.MediaBytes != 305 {
		t.Fatalf("stats = %+v, want 2 entries of 305 bytes", stats)
	}

	if err := st.ClearMedia(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file after ClearMedia: %v, want it removed", err)
	}
	if _, ok, _ := st.MediaFile(ctx, "video:a"); ok {
		t.Fatal("MediaFile hit after ClearMedia")
	}
}

func TestMediaFileRejectsForeignPathAndOddExtension(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 1024*1024)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	outside := filepath.Join(dir, "elsewhere.part")
	if err := os.WriteFile(outside, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutMediaFile(context.Background(), "k", ".mp4", outside); err == nil {
		t.Fatal("PutMediaFile accepted a file outside the cache")
	}

	f, err := st.CreateMediaFile()
	if err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	path, err := st.PutMediaFile(context.Background(), "k", "./../x", f.Name())
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != filepath.Join(dir, "media") || filepath.Ext(path) != "" {
		t.Fatalf("path = %q, want a plain name in the media directory", path)
	}
}

func TestMediaFilesShareTheLRUBudget(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 100)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	ctx := context.Background()

	oldest := putTestFile(t, st, "video:old", 45)
	time.Sleep(5 * time.Millisecond)
	if err := st.PutMedia(ctx, "blob", "image/png", bytes.Repeat([]byte("a"), 45)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	newest := putTestFile(t, st, "video:new", 45)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if stats, err := st.Stats(ctx); err == nil && stats.MediaBytes <= 100 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stats, _ := st.Stats(ctx); stats.MediaBytes > 100 {
		t.Fatalf("stats = %+v, want at most 100 bytes", stats)
	}
	if _, err := os.Stat(oldest); !os.IsNotExist(err) {
		t.Fatalf("oldest file: %v, want it evicted", err)
	}
	if _, ok, _ := st.MediaFile(ctx, "video:new"); !ok {
		t.Fatal("newest file evicted")
	}
	if _, err := os.Stat(newest); err != nil {
		t.Fatal(err)
	}
}
