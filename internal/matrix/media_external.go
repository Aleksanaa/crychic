// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	externalCachePrefix  = "ext:"
	externalFetchTimeout = 10 * time.Second
)

// externalRetryBackoffs is the slow escalating backoff schedule used when
// fetching an external avatar fails.
var externalRetryBackoffs = []time.Duration{
	15 * time.Second,
	30 * time.Second,
	60 * time.Second,
	2 * time.Minute,
	5 * time.Minute,
}

func externalMediaKey(rawURL string) string {
	return externalCachePrefix + rawURL
}

func externalRetryDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return externalRetryBackoffs[0]
	}
	idx := attempts - 1
	if idx >= len(externalRetryBackoffs) {
		idx = len(externalRetryBackoffs) - 1
	}
	return externalRetryBackoffs[idx]
}

// PeekExternal returns a cached external picture (such as a GitHub or Matrix
// ecosystem avatar) from L1 memory without performing I/O.
func (m *MediaManager) PeekExternal(rawURL string) *MediaImage {
	if m == nil || rawURL == "" {
		return nil
	}
	return m.peek(externalMediaKey(rawURL))
}

// ExternalRetryAfter returns how long callers should wait before retrying a
// failed external avatar fetch, or 0 if no backoff is active.
func (m *MediaManager) ExternalRetryAfter(rawURL string) time.Duration {
	if m == nil || rawURL == "" {
		return 0
	}
	key := externalMediaKey(rawURL)
	m.mu.Lock()
	defer m.mu.Unlock()
	fail, ok := m.failed[key]
	if !ok {
		return 0
	}
	rem := time.Until(fail.retryAfter)
	if rem < 0 {
		return 0
	}
	return rem
}

// FetchExternal resolves a public HTTPS image or SVG from L1 memory, the
// shared L2 media cache, or the network. Downloaded assets are written to the
// media cache so subsequent loads never re-fetch them. Failed fetches record
// an escalating slow backoff.
func (m *MediaManager) FetchExternal(ctx context.Context, rawURL string) (*MediaImage, error) {
	if m == nil || rawURL == "" {
		return nil, errNoMedia
	}
	key := externalMediaKey(rawURL)

	m.mu.Lock()
	if mi := m.memGetLocked(key); mi != nil {
		m.mu.Unlock()
		return mi, nil
	}
	if fail, ok := m.failed[key]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, errMediaBackoff
		}
		delete(m.failed, key)
	}
	m.mu.Unlock()

	ch := m.group.DoChan(key, func() (any, error) {
		m.mu.Lock()
		if mi := m.memGetLocked(key); mi != nil {
			m.mu.Unlock()
			return mi, nil
		}
		if fail, ok := m.failed[key]; ok {
			if time.Now().Before(fail.retryAfter) {
				m.mu.Unlock()
				return nil, errMediaBackoff
			}
			delete(m.failed, key)
		}
		m.mu.Unlock()

		fetchCtx, cancel := context.WithTimeout(context.Background(), externalFetchTimeout)
		defer cancel()
		mi, err := m.loadExternal(fetchCtx, key, rawURL)
		if err == nil {
			m.clearExternalFailure(key)
			m.storeMem(key, mi)
		}
		return mi, err
	})
	select {
	case res := <-ch:
		mi, _ := res.Val.(*MediaImage)
		return mi, res.Err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *MediaManager) loadExternal(ctx context.Context, key, rawURL string) (*MediaImage, error) {
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, key); err == nil && ok && len(data) > 0 {
			if mi, err := decodeExternalMedia(data); err == nil {
				return mi, nil
			}
		}
	}

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		m.markExternalFailed(key)
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent())

	client := m.publicClient
	if client == nil {
		client = m.httpClient
	}
	resp, err := client.Do(req)
	if err != nil {
		m.markExternalFailed(key)
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		m.markExternalFailed(key)
		return nil, fmt.Errorf("external media HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAvatarDownloadBytes+1))
	if err != nil {
		m.markExternalFailed(key)
		return nil, err
	}
	if len(data) == 0 || len(data) > maxAvatarDownloadBytes {
		m.markExternalFailed(key)
		return nil, fmt.Errorf("external media invalid size %d", len(data))
	}

	mi, err := decodeExternalMedia(data)
	if err != nil {
		m.markExternalFailed(key)
		return nil, err
	}

	mimeType := strings.TrimSpace(resp.Header.Get("Content-Type"))
	if i := strings.IndexByte(mimeType, ';'); i >= 0 {
		mimeType = strings.TrimSpace(mimeType[:i])
	}
	if mimeType == "" {
		mimeType = SniffMIME(data)
	}
	if m.cache != nil {
		_ = m.cache.PutMedia(ctx, key, mimeType, data)
	}
	return mi, nil
}

func decodeExternalMedia(data []byte) (*MediaImage, error) {
	if isSVG(data) {
		doc, err := svgSource(data)
		if err != nil {
			return nil, err
		}
		return &MediaImage{SVG: doc}, nil
	}
	if _, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("decode external image: %w", err)
	}
	return &MediaImage{Still: data}, nil
}

func (m *MediaManager) markExternalFailed(key string) {
	m.mu.Lock()
	if m.extAttempts == nil {
		m.extAttempts = make(map[string]int)
	}
	attempts := m.extAttempts[key] + 1
	m.extAttempts[key] = attempts
	m.mu.Unlock()
	m.markFailed(key, externalRetryDelay(attempts))
}

func (m *MediaManager) clearExternalFailure(key string) {
	m.mu.Lock()
	delete(m.failed, key)
	delete(m.extAttempts, key)
	m.mu.Unlock()
}
