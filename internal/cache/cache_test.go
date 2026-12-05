// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache_test

import (
	"bytes"
	"context"
	"path/filepath"
	"testing"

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
