// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package cache_test

import (
	"bytes"
	"context"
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
	// 100-byte cap: inserting three 45-byte items (135 > 100) must evict oldest
	// even though oldest (45 bytes) is larger than excess (135 - 80 = 55 -> fits, or 110 - 80 = 30 < 45).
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

	// Wait briefly for coalesced background eviction.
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
	// k1 (oldest) should be evicted, k3 (newest) must remain.
	if _, _, ok, _ := st.GetMedia(ctx, "k1"); ok {
		t.Fatal("expected oldest entry k1 to be evicted")
	}
	if _, _, ok, _ := st.GetMedia(ctx, "k3"); !ok {
		t.Fatal("expected newest entry k3 to remain")
	}
}

func TestProfileCacheRoundTripAndInvalidation(t *testing.T) {
	dir := t.TempDir()
	st, err := cache.Open(filepath.Join(dir, "cache.db"), 1024*1024)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = st.Close() }()

	ctx := context.Background()
	err = st.PutProfiles(ctx, []cache.ProfileEntry{
		{RoomID: "!room1:example.org", UserID: "@alice:example.org", DisplayName: "Alice", AvatarMXC: "mxc://example.org/a1", Membership: "join"},
		{RoomID: "!room1:example.org", UserID: "@bob:example.org", DisplayName: "Bob", AvatarMXC: "mxc://example.org/b1", Membership: "join"},
	})
	if err != nil {
		t.Fatalf("PutProfiles failed: %v", err)
	}

	// Simulate Bob leaving without repeating displayname/avatar_url:
	// membership updates to "leave" while preserving historical name/avatar.
	err = st.PutProfiles(ctx, []cache.ProfileEntry{
		{RoomID: "!room1:example.org", UserID: "@bob:example.org", Membership: "leave"},
	})
	if err != nil {
		t.Fatalf("PutProfiles leave update failed: %v", err)
	}

	got, err := st.GetRoomProfiles(ctx, "!room1:example.org")
	if err != nil {
		t.Fatalf("GetRoomProfiles failed: %v", err)
	}
	if len(got) != 2 {
		t.Fatalf("got %d profiles, want 2", len(got))
	}
	byUser := make(map[string]cache.ProfileEntry)
	for _, p := range got {
		byUser[p.UserID] = p
	}
	if bob := byUser["@bob:example.org"]; bob.Membership != "leave" || bob.DisplayName != "Bob" || bob.AvatarMXC != "mxc://example.org/b1" {
		t.Fatalf("unexpected Bob profile after leave: %+v", bob)
	}

	// Leaving the room deletes all its cached profiles.
	if err := st.DeleteRoomProfiles(ctx, "!room1:example.org"); err != nil {
		t.Fatalf("DeleteRoomProfiles failed: %v", err)
	}
	got, err = st.GetRoomProfiles(ctx, "!room1:example.org")
	if err != nil || len(got) != 0 {
		t.Fatalf("expected 0 profiles after room deletion, got %d (err=%v)", len(got), err)
	}
}
