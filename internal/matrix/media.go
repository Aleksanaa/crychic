// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"image"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	_ "golang.org/x/image/webp"

	"crychic/internal/cache"
)

const (
	maxAvatarDownloadBytes     = 4 * 1024 * 1024  // 4 MiB safety cap per avatar download
	maxImageDownloadBytes      = 16 * 1024 * 1024 // 16 MiB safety cap per inline image download
	maxAnimatedImageBytes      = 4 * 1024 * 1024  // 4 MiB cap for in-memory animated GIF/WebP playback
	maxAttachmentDownloadBytes = 64 * 1024 * 1024 // 64 MiB safety cap per file attachment download
	maxAttachmentCacheBytes    = 16 * 1024 * 1024 // Only cache attachments <= 16 MiB in cache.db
	maxMemorySmallItems        = 512              // L1 avatar, emoji and sticker entry cap
	maxMemorySmallBytes        = 20 * 1024 * 1024 // L1 small-pool pixel cap (20 MiB)
	maxMemoryLargeItems        = 512              // L1 timeline picture entry cap
	maxMemoryLargeBytes        = 32 * 1024 * 1024 // L1 large-pool pixel cap (32 MiB)
	maxFailedEntries           = 1024             // Bounded negative cache cap
	maxConcurrentFetches       = 8
	// maxDecodePixels bounds a picture's area before it decodes, as
	// Telegram's kReadMaxArea does: decoding one this large to RGBA takes
	// 434 MB.
	maxDecodePixels = 12032 * 9024
	// largeDecodePixels is the area from which decodes take turns, so a
	// few large pictures cannot hold several such buffers at once.
	largeDecodePixels = 4096 * 4096

	transientBackoff = 2 * time.Minute
	permanentBackoff = 15 * time.Minute
)

// MediaImage is decoded media ready to show: the bytes of an animated GIF,
// WebP or APNG for native playback, the source of an SVG document for the
// UI to draw as vectors, or a static RGBA bitmap.
type MediaImage struct {
	Animated []byte
	SVG      []byte
	RGBA     *image.RGBA
}

// memBytes is what mi holds in memory, counted against the L1 byte budget.
func (mi *MediaImage) memBytes() int64 {
	switch {
	case mi == nil:
		return 0
	case mi.RGBA != nil:
		return int64(len(mi.RGBA.Pix))
	case mi.SVG != nil:
		return int64(len(mi.SVG))
	default:
		return int64(len(mi.Animated))
	}
}

type inflightFetch struct {
	done  chan struct{}
	media *MediaImage
	err   error
}

func (c *inflightFetch) wait(ctx context.Context) (*MediaImage, error) {
	select {
	case <-c.done:
		return c.media, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type failedFetch struct {
	retryAfter time.Time
}

// MediaManager fetches and caches MXC avatars and inline images as premultiplied
// *image.RGBA pixels in a strictly bounded O(1) LRU (L1 memory), backed by
// compressed bytes in the local disk cache (L2) and Matrix homeserver media (L3),
// with single-flight deduplication, E2EE decryption, HTTP Cache-Control awareness,
// and bounded negative caching.
type MediaManager struct {
	client      mediaSession
	cache       *cache.Store
	httpClient  *http.Client
	imageClient *http.Client
	// fileClient downloads files of any length, bounded by the caller's
	// context rather than a total timeout.
	fileClient *http.Client
	sem        chan struct{}
	decodeSem  chan struct{}
	// largeDecodeSem admits one decode of largeDecodePixels or more.
	largeDecodeSem chan struct{}

	mu sync.Mutex
	// smallMem and largeMem split L1 by entry size (smallMemEntryBytes).
	smallMem memPool
	largeMem memPool
	inFlight map[string]*inflightFetch

	uploadSizeLimit atomic.Int64
	// rangeSupport holds, per homeserver URL, whether it answers byte
	// range requests (servesRanges).
	rangeSupport sync.Map
	failed       map[string]failedFetch
}

// NewMediaManager creates a MediaManager with bounded L1/L2 caches.
func NewMediaManager(client mediaSession, cacheStore *cache.Store) *MediaManager {
	return &MediaManager{
		client: client,
		cache:  cacheStore,
		httpClient: &http.Client{
			Timeout: 6 * time.Second,
		},
		imageClient: &http.Client{
			Timeout: 20 * time.Second,
		},
		fileClient:     newFileClient(),
		sem:            make(chan struct{}, maxConcurrentFetches),
		decodeSem:      make(chan struct{}, 4),
		largeDecodeSem: make(chan struct{}, 1),
		smallMem:       newMemPool(maxMemorySmallItems, maxMemorySmallBytes),
		largeMem:       newMemPool(maxMemoryLargeItems, maxMemoryLargeBytes),
		inFlight:       make(map[string]*inflightFetch),
		failed:         make(map[string]failedFetch),
	}
}
