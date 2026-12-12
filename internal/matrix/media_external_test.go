// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"crychic/internal/cache"
)

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 0x33, G: 0x66, B: 0x99, A: 0xff})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestFetchExternalCachesRasterAndSkipsNetwork(t *testing.T) {
	pngData := testPNGBytes(t)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer srv.Close()

	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer func() { _ = store.Close() }()

	mm := NewMediaManager(nil, store)
	mm.publicClient = srv.Client()

	url := srv.URL + "/Moraxyc.png?size=96"
	mi, err := mm.FetchExternal(context.Background(), url)
	if err != nil {
		t.Fatalf("first FetchExternal: %v", err)
	}
	if mi == nil || len(mi.Still) == 0 {
		t.Fatalf("expected still image, got %+v", mi)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 network hit, got %d", hits.Load())
	}

	// Second call hits L1 memory cache.
	if peeked := mm.PeekExternal(url); peeked == nil {
		t.Fatal("expected PeekExternal hit after FetchExternal")
	}
	if _, err := mm.FetchExternal(context.Background(), url); err != nil {
		t.Fatalf("second FetchExternal: %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected L1 cache hit without network, got %d hits", hits.Load())
	}

	// Fresh MediaManager with same disk cache hits L2 without network.
	mm2 := NewMediaManager(nil, store)
	mm2.publicClient = srv.Client()
	mi2, err := mm2.FetchExternal(context.Background(), url)
	if err != nil {
		t.Fatalf("L2 FetchExternal: %v", err)
	}
	if mi2 == nil || len(mi2.Still) == 0 {
		t.Fatalf("expected still image from L2 cache, got %+v", mi2)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected L2 disk cache hit without network, got %d hits", hits.Load())
	}
}

func TestFetchExternalCachesSVG(t *testing.T) {
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16"><circle cx="8" cy="8" r="6" fill="#000"/></svg>`)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "image/svg+xml")
		_, _ = w.Write(svgData)
	}))
	defer srv.Close()

	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer func() { _ = store.Close() }()

	mm := NewMediaManager(nil, store)
	mm.publicClient = srv.Client()

	url := srv.URL + "/sable.svg"
	mi, err := mm.FetchExternal(context.Background(), url)
	if err != nil {
		t.Fatalf("FetchExternal SVG: %v", err)
	}
	if mi == nil || len(mi.SVG) == 0 {
		t.Fatalf("expected SVG MediaImage, got %+v", mi)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 hit, got %d", hits.Load())
	}
}

func TestFetchExternalSlowBackoffAndRecovery(t *testing.T) {
	pngData := testPNGBytes(t)
	var failReq atomic.Bool
	failReq.Store(true)
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if failReq.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(pngData)
	}))
	defer srv.Close()

	mm := NewMediaManager(nil, nil)
	mm.publicClient = srv.Client()
	url := srv.URL + "/flaky.png"

	if _, err := mm.FetchExternal(context.Background(), url); err == nil {
		t.Fatal("expected error on 503")
	}
	wait := mm.ExternalRetryAfter(url)
	if wait <= 0 || wait > externalRetryBackoffs[0] {
		t.Fatalf("expected first backoff <= %v, got %v", externalRetryBackoffs[0], wait)
	}

	// Immediate retry is suppressed by backoff.
	if _, err := mm.FetchExternal(context.Background(), url); err == nil {
		t.Fatal("expected backoff error")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected backoff to suppress second hit, got %d", hits.Load())
	}

	// Simulate backoff expiry and another failure -> escalates to second delay.
	key := externalMediaKey(url)
	mm.mu.Lock()
	mm.failed[key] = failedFetch{retryAfter: time.Now().Add(-time.Second)}
	mm.mu.Unlock()
	if _, err := mm.FetchExternal(context.Background(), url); err == nil {
		t.Fatal("expected second error on 503")
	}
	wait2 := mm.ExternalRetryAfter(url)
	if wait2 <= externalRetryBackoffs[0] || wait2 > externalRetryBackoffs[1] {
		t.Fatalf("expected escalated backoff in (%v, %v], got %v", externalRetryBackoffs[0], externalRetryBackoffs[1], wait2)
	}

	// Recover and expire backoff -> succeeds and clears failure state.
	failReq.Store(false)
	mm.mu.Lock()
	mm.failed[key] = failedFetch{retryAfter: time.Now().Add(-time.Second)}
	mm.mu.Unlock()
	mi, err := mm.FetchExternal(context.Background(), url)
	if err != nil {
		t.Fatalf("expected recovery, got %v", err)
	}
	if mi == nil || len(mi.Still) == 0 {
		t.Fatalf("expected recovered image, got %+v", mi)
	}
	if rem := mm.ExternalRetryAfter(url); rem != 0 {
		t.Fatalf("expected backoff cleared after success, got %v", rem)
	}
}

func TestFetchExternalRejectsNonImage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>not an image</html>"))
	}))
	defer srv.Close()

	store, err := cache.Open(filepath.Join(t.TempDir(), "cache.db"), 1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	defer func() { _ = store.Close() }()

	mm := NewMediaManager(nil, store)
	mm.publicClient = srv.Client()

	url := srv.URL + "/bad"
	if _, err := mm.FetchExternal(context.Background(), url); err == nil {
		t.Fatal("expected error for HTML response")
	}
	if _, _, ok, _ := store.GetMedia(context.Background(), externalMediaKey(url)); ok {
		t.Fatal("HTML response must not be stored in media cache")
	}
}
