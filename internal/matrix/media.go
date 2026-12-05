// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"

	"crychic/internal/cache"
)

const (
	maxAvatarDownloadBytes = 4 * 1024 * 1024 // 4 MiB safety cap per avatar
	maxMemoryAvatars       = 512
	maxConcurrentFetches   = 8
)

type inflightFetch struct {
	done chan struct{}
	img  *image.RGBA
	err  error
}

// MediaManager fetches and caches MXC avatars as premultiplied *image.RGBA
// pixels (L1 memory) backed by compressed bytes in the local disk cache (L2)
// and Matrix homeserver thumbnails (L3), with single-flight deduplication and
// bounded concurrency.
type MediaManager struct {
	client     *hicli.HiClient
	cache      *cache.Store
	httpClient *http.Client
	sem        chan struct{}

	mu       sync.RWMutex
	mem      map[string]*image.RGBA
	inFlight map[string]*inflightFetch
	failed   map[string]time.Time
}

// NewMediaManager creates a MediaManager.
func NewMediaManager(client *hicli.HiClient, cacheStore *cache.Store) *MediaManager {
	return &MediaManager{
		client: client,
		cache:  cacheStore,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		sem:      make(chan struct{}, maxConcurrentFetches),
		mem:      make(map[string]*image.RGBA),
		inFlight: make(map[string]*inflightFetch),
		failed:   make(map[string]time.Time),
	}
}

func avatarCacheKey(mxc id.ContentURIString, size int) string {
	if size <= 0 {
		size = 96
	}
	return fmt.Sprintf("avatar:%d:%s", size, mxc)
}

// PeekAvatar returns already-decoded RGBA pixels from L1 memory without I/O.
func (m *MediaManager) PeekAvatar(mxc id.ContentURIString, size int) *image.RGBA {
	if m == nil || mxc == "" {
		return nil
	}
	key := avatarCacheKey(mxc, size)
	m.mu.RLock()
	img := m.mem[key]
	m.mu.RUnlock()
	return img
}

// FetchAvatar resolves an MXC avatar asynchronously (intended to be called
// from NSGo core.NewResource fetchers). Concurrent callers for the same avatar
// share a single in-flight fetch.
func (m *MediaManager) FetchAvatar(ctx context.Context, mxc id.ContentURIString, size int) (*image.RGBA, error) {
	if m == nil || mxc == "" {
		return nil, nil
	}
	if size <= 0 {
		size = 96
	}
	key := avatarCacheKey(mxc, size)

	// Fast path: L1 memory hit.
	m.mu.RLock()
	if img, ok := m.mem[key]; ok {
		m.mu.RUnlock()
		return img, nil
	}
	if failedAt, ok := m.failed[key]; ok && time.Since(failedAt) < 2*time.Minute {
		m.mu.RUnlock()
		return nil, errors.New("avatar fetch in backoff")
	}
	existing := m.inFlight[key]
	m.mu.RUnlock()

	if existing != nil {
		return waitFetch(ctx, existing)
	}

	// Single-flight registration.
	m.mu.Lock()
	if img, ok := m.mem[key]; ok {
		m.mu.Unlock()
		return img, nil
	}
	if existing = m.inFlight[key]; existing != nil {
		m.mu.Unlock()
		return waitFetch(ctx, existing)
	}
	call := &inflightFetch{done: make(chan struct{})}
	m.inFlight[key] = call
	m.mu.Unlock()

	go m.runFetch(key, mxc, size, call)
	return waitFetch(ctx, call)
}

func waitFetch(ctx context.Context, call *inflightFetch) (*image.RGBA, error) {
	select {
	case <-call.done:
		return call.img, call.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *MediaManager) runFetch(key string, mxc id.ContentURIString, size int, call *inflightFetch) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, key)
		m.mu.Unlock()
		close(call.done)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Check local disk cache (fast, no network semaphore needed).
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, key); err == nil && ok && len(data) > 0 {
			if rgba, err := decodeToRGBA(data); err == nil {
				m.storeMem(key, rgba)
				call.img = rgba
				return
			}
		}
	}

	// 2. Download from Matrix homeserver with bounded concurrency.
	if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		call.err = errors.New("client not logged in")
		return
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(key)
		call.err = err
		return
	}

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		call.err = ctx.Err()
		return
	}

	data, mimeType := m.downloadThumbnailOrFull(ctx, parsed, size)
	if len(data) == 0 {
		m.markFailed(key)
		call.err = errors.New("empty avatar response")
		return
	}

	rgba, err := decodeToRGBA(data)
	if err != nil {
		m.markFailed(key)
		call.err = err
		return
	}

	if m.cache != nil {
		_ = m.cache.PutMedia(ctx, key, mimeType, data)
	}
	m.storeMem(key, rgba)
	call.img = rgba
}

func (m *MediaManager) downloadThumbnailOrFull(ctx context.Context, parsed id.ContentURI, size int) ([]byte, string) {
	cli := m.client.Client
	if cli == nil || cli.HomeserverURL == nil || cli.AccessToken == "" {
		return nil, ""
	}
	baseURL := strings.TrimRight(cli.HomeserverURL.String(), "/")
	server := url.PathEscape(parsed.Homeserver)
	fileID := url.PathEscape(parsed.FileID)

	// Try Matrix v1.11 authenticated thumbnail endpoint first (no retries on 502/404).
	thumbURL := fmt.Sprintf("%s/_matrix/client/v1/media/thumbnail/%s/%s?width=%d&height=%d&method=crop",
		baseURL, server, fileID, size, size)
	if data, mime, status := m.fetchMediaURL(ctx, thumbURL, cli.AccessToken); len(data) > 0 {
		return data, mime
	} else if status >= 500 || status == http.StatusNotFound {
		// Dead/unreachable remote server or missing media: don't waste another request.
		return nil, ""
	}

	// Fallback to authenticated full download if thumbnailing isn't supported for this asset.
	dlURL := fmt.Sprintf("%s/_matrix/client/v1/media/download/%s/%s", baseURL, server, fileID)
	data, mime, _ := m.fetchMediaURL(ctx, dlURL, cli.AccessToken)
	return data, mime
}

func (m *MediaManager) fetchMediaURL(ctx context.Context, reqURL, token string) ([]byte, string, int) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", 0
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := m.httpClient.Do(req)
	if err != nil || resp == nil {
		return nil, "", 0
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, "", resp.StatusCode
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarDownloadBytes))
	if err != nil || len(data) == 0 {
		return nil, "", resp.StatusCode
	}
	mime := resp.Header.Get("Content-Type")
	if mime == "" {
		mime = http.DetectContentType(data)
	}
	return data, mime, resp.StatusCode
}

func decodeToRGBA(data []byte) (*image.RGBA, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	return rgba, nil
}

func (m *MediaManager) storeMem(key string, img *image.RGBA) {
	m.mu.Lock()
	if len(m.mem) >= maxMemoryAvatars {
		clear(m.mem)
	}
	m.mem[key] = img
	delete(m.failed, key)
	m.mu.Unlock()
}

func (m *MediaManager) markFailed(key string) {
	m.mu.Lock()
	m.failed[key] = time.Now()
	m.mu.Unlock()
}
