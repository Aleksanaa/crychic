// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"container/list"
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
	"strconv"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"

	"crychic/internal/cache"
)

const (
	maxAvatarDownloadBytes = 4 * 1024 * 1024  // 4 MiB safety cap per avatar download
	maxMemoryAvatars       = 512              // L1 decoded avatar entry cap
	maxMemoryAvatarBytes   = 32 * 1024 * 1024 // L1 decoded RGBA pixel cap (32 MiB)
	maxFailedEntries       = 1024             // Bounded negative cache cap
	maxConcurrentFetches   = 8

	transientBackoff = 2 * time.Minute
	permanentBackoff = 15 * time.Minute
)

type inflightFetch struct {
	done chan struct{}
	img  *image.RGBA
	err  error
}

type memAvatarEntry struct {
	key   string
	img   *image.RGBA
	bytes int64
}

type failedFetch struct {
	retryAfter time.Time
}

// MediaManager fetches and caches MXC avatars as premultiplied *image.RGBA
// pixels in a strictly bounded O(1) LRU (L1 memory), backed by compressed bytes
// in the local disk cache (L2) and Matrix homeserver thumbnails (L3), with
// single-flight deduplication, HTTP Cache-Control awareness, and bounded
// negative caching.
type MediaManager struct {
	client     *hicli.HiClient
	cache      *cache.Store
	httpClient *http.Client
	sem        chan struct{}

	mu       sync.Mutex
	lru      *list.List
	mem      map[string]*list.Element
	memBytes int64
	inFlight map[string]*inflightFetch
	failed   map[string]failedFetch
	maxItems int
	maxBytes int64
}

// NewMediaManager creates a MediaManager with bounded L1/L2 caches.
func NewMediaManager(client *hicli.HiClient, cacheStore *cache.Store) *MediaManager {
	return &MediaManager{
		client: client,
		cache:  cacheStore,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		sem:      make(chan struct{}, maxConcurrentFetches),
		lru:      list.New(),
		mem:      make(map[string]*list.Element),
		inFlight: make(map[string]*inflightFetch),
		failed:   make(map[string]failedFetch),
		maxItems: maxMemoryAvatars,
		maxBytes: maxMemoryAvatarBytes,
	}
}

func avatarCacheKey(mxc id.ContentURIString, size int) string {
	if size <= 0 {
		size = 96
	}
	return fmt.Sprintf("avatar:%d:%s", size, mxc)
}

// Clear drops all in-memory decoded avatars and negative backoff entries.
func (m *MediaManager) Clear() {
	if m == nil {
		return
	}
	m.mu.Lock()
	m.lru.Init()
	clear(m.mem)
	m.memBytes = 0
	clear(m.failed)
	m.mu.Unlock()
}

// PrewarmFromDisk synchronously decodes up to maxPrewarm already-cached avatars
// from the local disk cache into L1 RAM (zero network I/O) so frame 0 renders
// cached room and space avatars immediately without flashing initials.
func (m *MediaManager) PrewarmFromDisk(ctx context.Context, mxcs []id.ContentURIString, size int) {
	if m == nil || m.cache == nil || len(mxcs) == 0 {
		return
	}
	if size <= 0 {
		size = 96
	}
	const maxPrewarm = 48
	seen := make(map[id.ContentURIString]struct{}, min(len(mxcs), maxPrewarm))
	unique := make([]id.ContentURIString, 0, min(len(mxcs), maxPrewarm))
	for _, u := range mxcs {
		if u == "" {
			continue
		}
		if _, dup := seen[u]; dup {
			continue
		}
		if m.PeekAvatar(u, size) != nil {
			continue
		}
		seen[u] = struct{}{}
		unique = append(unique, u)
		if len(unique) >= maxPrewarm {
			break
		}
	}
	if len(unique) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, u := range unique {
		uri := u
		key := avatarCacheKey(uri, size)
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if data, _, ok, err := m.cache.GetMedia(ctx, key); err == nil && ok && len(data) > 0 {
				if rgba, err := decodeToRGBA(data); err == nil {
					m.storeMem(key, rgba)
				}
			}
		}()
	}
	wg.Wait()
}

// PeekAvatar returns already-decoded RGBA pixels from L1 memory without I/O
// and promotes the entry in the LRU.
func (m *MediaManager) PeekAvatar(mxc id.ContentURIString, size int) *image.RGBA {
	if m == nil || mxc == "" {
		return nil
	}
	key := avatarCacheKey(mxc, size)
	m.mu.Lock()
	el, ok := m.mem[key]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	m.lru.MoveToFront(el)
	img := el.Value.(*memAvatarEntry).img
	m.mu.Unlock()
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

	m.mu.Lock()
	if el, ok := m.mem[key]; ok {
		m.lru.MoveToFront(el)
		img := el.Value.(*memAvatarEntry).img
		m.mu.Unlock()
		return img, nil
	}
	if fail, ok := m.failed[key]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, errors.New("avatar fetch in backoff")
		}
		delete(m.failed, key)
	}
	if existing := m.inFlight[key]; existing != nil {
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
		m.markFailed(key, permanentBackoff)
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

	res := m.downloadThumbnailOrFull(ctx, parsed, size)
	if len(res.data) == 0 {
		m.markFailed(key, res.backoff)
		call.err = errors.New("empty avatar response")
		return
	}

	rgba, err := decodeToRGBA(res.data)
	if err != nil {
		m.markFailed(key, permanentBackoff)
		call.err = err
		return
	}

	if m.cache != nil && !res.noStore {
		_ = m.cache.PutMedia(ctx, key, res.mimeType, res.data)
	}
	m.storeMem(key, rgba)
	call.img = rgba
}

type mediaFetchResult struct {
	data     []byte
	mimeType string
	status   int
	noStore  bool
	backoff  time.Duration
}

func (m *MediaManager) downloadThumbnailOrFull(ctx context.Context, parsed id.ContentURI, size int) mediaFetchResult {
	cli := m.client.Client
	if cli == nil || cli.HomeserverURL == nil || cli.AccessToken == "" {
		return mediaFetchResult{backoff: transientBackoff}
	}
	baseURL := strings.TrimRight(cli.HomeserverURL.String(), "/")
	server := url.PathEscape(parsed.Homeserver)
	fileID := url.PathEscape(parsed.FileID)

	// Try Matrix v1.11 authenticated thumbnail endpoint first (no retries on 502/404).
	thumbURL := fmt.Sprintf("%s/_matrix/client/v1/media/thumbnail/%s/%s?width=%d&height=%d&method=crop",
		baseURL, server, fileID, size, size)
	res := m.fetchMediaURL(ctx, thumbURL, cli.AccessToken)
	if len(res.data) > 0 {
		return res
	}
	// Dead/unreachable remote server, rate-limited, forbidden, or missing media: don't waste a second request.
	if res.status >= 500 || res.status == http.StatusNotFound || res.status == http.StatusGone ||
		res.status == http.StatusForbidden || res.status == http.StatusTooManyRequests {
		return res
	}

	// Fallback to authenticated full download if thumbnailing isn't supported for this asset.
	dlURL := fmt.Sprintf("%s/_matrix/client/v1/media/download/%s/%s", baseURL, server, fileID)
	return m.fetchMediaURL(ctx, dlURL, cli.AccessToken)
}

func (m *MediaManager) fetchMediaURL(ctx context.Context, reqURL, token string) mediaFetchResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return mediaFetchResult{backoff: transientBackoff}
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := m.httpClient.Do(req)
	if err != nil || resp == nil {
		return mediaFetchResult{backoff: transientBackoff}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return mediaFetchResult{
			status:  resp.StatusCode,
			backoff: backoffForHTTPStatus(resp.StatusCode, resp.Header.Get("Retry-After")),
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarDownloadBytes))
	if err != nil || len(data) == 0 {
		return mediaFetchResult{status: resp.StatusCode, backoff: transientBackoff}
	}
	mime := resp.Header.Get("Content-Type")
	if mime == "" {
		mime = http.DetectContentType(data)
	}
	cc := strings.ToLower(resp.Header.Get("Cache-Control"))
	return mediaFetchResult{
		data:     data,
		mimeType: mime,
		status:   resp.StatusCode,
		noStore:  strings.Contains(cc, "no-store"),
	}
}

func backoffForHTTPStatus(status int, retryAfterHeader string) time.Duration {
	switch status {
	case http.StatusNotFound, http.StatusGone, http.StatusForbidden:
		return permanentBackoff
	case http.StatusTooManyRequests:
		if secs, err := strconv.Atoi(strings.TrimSpace(retryAfterHeader)); err == nil && secs > 0 {
			d := time.Duration(secs) * time.Second
			if d < 5*time.Second {
				d = 5 * time.Second
			}
			if d > 5*time.Minute {
				d = 5 * time.Minute
			}
			return d
		}
		return transientBackoff
	default:
		return transientBackoff
	}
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
	if img == nil {
		return
	}
	sizeBytes := int64(len(img.Pix))
	if sizeBytes <= 0 {
		sizeBytes = int64(img.Bounds().Dx() * img.Bounds().Dy() * 4)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.failed, key)

	if el, ok := m.mem[key]; ok {
		entry := el.Value.(*memAvatarEntry)
		m.memBytes -= entry.bytes
		entry.img = img
		entry.bytes = sizeBytes
		m.memBytes += sizeBytes
		m.lru.MoveToFront(el)
	} else {
		entry := &memAvatarEntry{key: key, img: img, bytes: sizeBytes}
		el := m.lru.PushFront(entry)
		m.mem[key] = el
		m.memBytes += sizeBytes
	}

	for (m.lru.Len() > m.maxItems || m.memBytes > m.maxBytes) && m.lru.Len() > 1 {
		tail := m.lru.Back()
		if tail == nil {
			break
		}
		evicted := tail.Value.(*memAvatarEntry)
		m.lru.Remove(tail)
		delete(m.mem, evicted.key)
		m.memBytes -= evicted.bytes
	}
}

func (m *MediaManager) markFailed(key string, backoff time.Duration) {
	if backoff <= 0 {
		backoff = transientBackoff
	}
	now := time.Now()
	m.mu.Lock()
	if len(m.failed) >= maxFailedEntries {
		// Prune expired entries first; if still at cap, clear oldest half.
		for k, v := range m.failed {
			if now.After(v.retryAfter) {
				delete(m.failed, k)
			}
		}
		if len(m.failed) >= maxFailedEntries {
			clear(m.failed)
		}
	}
	m.failed[key] = failedFetch{retryAfter: now.Add(backoff)}
	m.mu.Unlock()
}
