// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"sync"
	"time"

	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"

	"crychic/internal/cache"
)

// MediaManager provides async MXC image/avatar loading backed by
// an in-memory decoded image cache and a persistent local disk cache.
type MediaManager struct {
	client   *hicli.HiClient
	cache    *cache.Store
	onChange func()

	mu       sync.RWMutex
	decoded  map[id.ContentURIString]image.Image
	inFlight map[id.ContentURIString]bool
	failed   map[id.ContentURIString]time.Time
}

// NewMediaManager creates a MediaManager.
func NewMediaManager(client *hicli.HiClient, cacheStore *cache.Store, onChange func()) *MediaManager {
	return &MediaManager{
		client:   client,
		cache:    cacheStore,
		onChange: onChange,
		decoded:  make(map[id.ContentURIString]image.Image),
		inFlight: make(map[id.ContentURIString]bool),
		failed:   make(map[id.ContentURIString]time.Time),
	}
}

// Image returns a decoded image if already in memory, or kicks off an async
// load (local cache -> Matrix media download) without blocking the UI.
func (m *MediaManager) Image(mxc id.ContentURIString) image.Image {
	if m == nil || mxc == "" {
		return nil
	}

	m.mu.RLock()
	if img, ok := m.decoded[mxc]; ok {
		m.mu.RUnlock()
		return img
	}
	if m.inFlight[mxc] {
		m.mu.RUnlock()
		return nil
	}
	if failedAt, ok := m.failed[mxc]; ok && time.Since(failedAt) < 2*time.Minute {
		m.mu.RUnlock()
		return nil
	}
	m.mu.RUnlock()

	m.mu.Lock()
	if m.inFlight[mxc] {
		m.mu.Unlock()
		return nil
	}
	m.inFlight[mxc] = true
	m.mu.Unlock()

	go m.fetch(mxc)
	return nil
}

func (m *MediaManager) fetch(mxc id.ContentURIString) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, mxc)
		m.mu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// 1. Check local disk cache first.
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, string(mxc)); err == nil && ok && len(data) > 0 {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				m.storeDecoded(mxc, img)
				return
			}
		}
	}

	// 2. Download from Matrix homeserver.
	if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		return
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(mxc)
		return
	}

	data, err := m.client.Client.DownloadBytes(ctx, parsed)
	if err != nil || len(data) == 0 {
		m.markFailed(mxc)
		return
	}

	if m.cache != nil {
		_ = m.cache.PutMedia(ctx, string(mxc), "image/*", data)
	}

	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		m.markFailed(mxc)
		return
	}
	m.storeDecoded(mxc, img)
}

func (m *MediaManager) storeDecoded(mxc id.ContentURIString, img image.Image) {
	m.mu.Lock()
	// Keep memory bounded at ~256 decoded images; disk cache backs everything else.
	if len(m.decoded) > 256 {
		clear(m.decoded)
	}
	m.decoded[mxc] = img
	delete(m.failed, mxc)
	m.mu.Unlock()

	if m.onChange != nil {
		m.onChange()
	}
}

func (m *MediaManager) markFailed(mxc id.ContentURIString) {
	m.mu.Lock()
	m.failed[mxc] = time.Now()
	m.mu.Unlock()
}
