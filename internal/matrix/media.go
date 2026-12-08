// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"container/list"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"

	"crychic/internal/cache"
)

const (
	maxAvatarDownloadBytes     = 4 * 1024 * 1024  // 4 MiB safety cap per avatar download
	maxImageDownloadBytes      = 16 * 1024 * 1024 // 16 MiB safety cap per inline image download
	maxAnimatedImageBytes      = 4 * 1024 * 1024  // 4 MiB cap for in-memory animated GIF/WebP playback
	maxAttachmentDownloadBytes = 64 * 1024 * 1024 // 64 MiB safety cap per file attachment download
	maxAttachmentCacheBytes    = 16 * 1024 * 1024 // Only cache attachments <= 16 MiB in cache.db
	maxMemoryAvatars           = 512              // L1 decoded image/avatar entry cap
	maxMemoryAvatarBytes       = 32 * 1024 * 1024 // L1 decoded RGBA pixel cap (32 MiB)
	maxFailedEntries           = 1024             // Bounded negative cache cap
	maxConcurrentFetches       = 8

	transientBackoff = 2 * time.Minute
	permanentBackoff = 15 * time.Minute
)

// MediaImage holds either raw animated image bytes (animated GIF or WebP) for
// native playback, or a decoded static RGBA bitmap.
type MediaImage struct {
	Animated []byte
	RGBA     *image.RGBA
}

type inflightFetch struct {
	done chan struct{}
	img  *image.RGBA
	anim []byte
	err  error
}

type memAvatarEntry struct {
	key   string
	img   *image.RGBA
	anim  []byte
	bytes int64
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
	client      *hicli.HiClient
	cache       *cache.Store
	httpClient  *http.Client
	imageClient *http.Client
	sem         chan struct{}
	decodeSem   chan struct{}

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
		imageClient: &http.Client{
			Timeout: 20 * time.Second,
		},
		sem:       make(chan struct{}, maxConcurrentFetches),
		decodeSem: make(chan struct{}, 4),
		lru:       list.New(),
		mem:       make(map[string]*list.Element),
		inFlight:  make(map[string]*inflightFetch),
		failed:    make(map[string]failedFetch),
		maxItems:  maxMemoryAvatars,
		maxBytes:  maxMemoryAvatarBytes,
	}
}

func avatarCacheKey(mxc id.ContentURIString, size int) string {
	if size <= 0 {
		size = 96
	}
	return fmt.Sprintf("avatar:%d:%s", size, mxc)
}

func imageMemKey(mxc id.ContentURIString, maxEdge int) string {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("img:%d:%s", maxEdge, mxc)
}

func imageDiskKey(mxc id.ContentURIString, encrypted bool, maxEdge int) string {
	if encrypted {
		return "img:enc:" + string(mxc)
	}
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("img:%d:%s", maxEdge, mxc)
}

func mediaMemKey(mxc id.ContentURIString, maxEdge int) string {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return fmt.Sprintf("media:%d:%s", maxEdge, mxc)
}

func mediaOrigDiskKey(mxc id.ContentURIString, encrypted bool) string {
	if encrypted {
		return "img:enc:" + string(mxc)
	}
	return "img:orig:" + string(mxc)
}

// isAnimatedImage reports whether data is a multi-frame GIF, animated WebP, or APNG.
func isAnimatedImage(data []byte) bool {
	if len(data) >= 30 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP" {
		if string(data[12:16]) == "VP8X" && data[20]&0x02 != 0 {
			return true
		}
		return false
	}
	if len(data) >= 14 && (string(data[0:6]) == "GIF87a" || string(data[0:6]) == "GIF89a") {
		g, err := gif.DecodeAll(bytes.NewReader(data))
		return err == nil && len(g.Image) > 1
	}
	if len(data) >= 8 && bytes.Equal(data[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		b := data[8:]
		for len(b) >= 12 {
			n := binary.BigEndian.Uint32(b[:4])
			if uint64(n)+12 > uint64(len(b)) {
				break
			}
			typ := string(b[4:8])
			if typ == "acTL" && n >= 8 {
				return binary.BigEndian.Uint32(b[8:12]) > 1
			}
			if typ == "IDAT" || typ == "IEND" {
				break
			}
			b = b[12+n:]
		}
	}
	return false
}

// PeekMediaImage returns an already-cached animated or static MediaImage from
// L1 memory without I/O.
func (m *MediaManager) PeekMediaImage(mxc id.ContentURIString, maxEdge int) *MediaImage {
	if m == nil || mxc == "" {
		return nil
	}
	key := mediaMemKey(mxc, maxEdge)
	m.mu.Lock()
	el, ok := m.mem[key]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	m.lru.MoveToFront(el)
	entry := el.Value.(*memAvatarEntry)
	out := &MediaImage{Animated: entry.anim, RGBA: entry.img}
	m.mu.Unlock()
	if len(out.Animated) == 0 && out.RGBA == nil {
		return nil
	}
	return out
}

// FetchMediaImage downloads original media (preserving GIF/WebP animation) and
// returns either raw animated bytes for native playback or a bounded RGBA bitmap.
func (m *MediaManager) FetchMediaImage(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int) (*MediaImage, error) {
	if m == nil || mxc == "" {
		return nil, errors.New("empty media URI")
	}
	if maxEdge <= 0 {
		maxEdge = 720
	}
	memKey := mediaMemKey(mxc, maxEdge)

	m.mu.Lock()
	if el, ok := m.mem[memKey]; ok {
		m.lru.MoveToFront(el)
		entry := el.Value.(*memAvatarEntry)
		out := &MediaImage{Animated: entry.anim, RGBA: entry.img}
		m.mu.Unlock()
		return out, nil
	}
	if f, ok := m.failed[memKey]; ok && time.Now().Before(f.retryAfter) {
		m.mu.Unlock()
		return nil, errors.New("media fetch recently failed")
	}
	if call, ok := m.inFlight[memKey]; ok {
		m.mu.Unlock()
		return waitMediaImageFetch(ctx, call)
	}
	call := &inflightFetch{done: make(chan struct{})}
	m.inFlight[memKey] = call
	m.mu.Unlock()

	go m.runMediaImageFetch(memKey, mxc, encFile, maxEdge, call)
	return waitMediaImageFetch(ctx, call)
}

func waitMediaImageFetch(ctx context.Context, call *inflightFetch) (*MediaImage, error) {
	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return &MediaImage{Animated: call.anim, RGBA: call.img}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (m *MediaManager) runMediaImageFetch(memKey string, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int, call *inflightFetch) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, memKey)
		m.mu.Unlock()
		close(call.done)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	diskKey := mediaOrigDiskKey(mxc, encFile != nil)

	// 1. Check local disk cache for original bytes.
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(data) > 0 {
			if len(data) <= maxAnimatedImageBytes && isAnimatedImage(data) {
				m.storeMemAnim(memKey, data)
				call.anim = data
				return
			}
			if rgba, err := m.decodeImageBounded(ctx, data, maxEdge); err == nil {
				m.storeMem(memKey, rgba)
				call.img = rgba
				return
			}
		}
	}

	// 2. Download original media (not /thumbnail/, which strips animation).
	if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		call.err = errors.New("client not logged in")
		return
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(memKey, permanentBackoff)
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

	res := m.downloadFullMedia(ctx, parsed, maxImageDownloadBytes)
	if len(res.data) == 0 {
		m.markFailed(memKey, res.backoff)
		call.err = errors.New("empty image response")
		return
	}

	if encFile != nil {
		if err := encFile.DecryptInPlace(res.data); err != nil {
			m.markFailed(memKey, permanentBackoff)
			call.err = fmt.Errorf("decrypt image: %w", err)
			return
		}
	}

	if len(res.data) <= maxAnimatedImageBytes && isAnimatedImage(res.data) {
		if m.cache != nil && !res.noStore {
			_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
		}
		m.storeMemAnim(memKey, res.data)
		call.anim = res.data
		return
	}

	rgba, err := m.decodeImageBounded(ctx, res.data, maxEdge)
	if err != nil {
		m.markFailed(memKey, permanentBackoff)
		call.err = err
		return
	}

	if m.cache != nil && !res.noStore {
		_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
	}
	m.storeMem(memKey, rgba)
	call.img = rgba
}

// PeekImage returns already-decoded inline image RGBA pixels from L1 memory without I/O.
func (m *MediaManager) PeekImage(mxc id.ContentURIString, maxEdge int) *image.RGBA {
	if m == nil || mxc == "" {
		return nil
	}
	key := imageMemKey(mxc, maxEdge)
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

// FetchOriginalImage downloads (or loads from disk cache) the full unscaled
// original image without thumbnailing or downscaling. Like LoadImage, it
// leaves the pixels out of L1 memory.
func (m *MediaManager) FetchOriginalImage(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo) (*image.RGBA, error) {
	if m == nil || mxc == "" {
		return nil, nil
	}
	memKey := "img:orig:" + string(mxc)

	m.mu.Lock()
	if fail, ok := m.failed[memKey]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, errors.New("image fetch in backoff")
		}
		delete(m.failed, memKey)
	}
	if existing := m.inFlight[memKey]; existing != nil {
		m.mu.Unlock()
		return waitFetch(ctx, existing)
	}
	call := &inflightFetch{done: make(chan struct{})}
	m.inFlight[memKey] = call
	m.mu.Unlock()

	go m.runOriginalImageFetch(memKey, mxc, encFile, call)
	return waitFetch(ctx, call)
}

func (m *MediaManager) runOriginalImageFetch(memKey string, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, call *inflightFetch) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, memKey)
		m.mu.Unlock()
		close(call.done)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	diskKey := "img:orig:" + string(mxc)
	if encFile != nil {
		diskKey = "img:enc:" + string(mxc)
	}

	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(data) > 0 {
			if rgba, err := decodeAndScaleToRGBA(data, 0); err == nil {
				call.img = rgba
				return
			}
		}
	}

	if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		call.err = errors.New("client not logged in")
		return
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(memKey, permanentBackoff)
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

	res := m.downloadFullMedia(ctx, parsed, maxAttachmentDownloadBytes)
	if len(res.data) == 0 {
		m.markFailed(memKey, res.backoff)
		call.err = errors.New("empty image response")
		return
	}

	if encFile != nil {
		if err := encFile.DecryptInPlace(res.data); err != nil {
			m.markFailed(memKey, permanentBackoff)
			call.err = fmt.Errorf("decrypt image: %w", err)
			return
		}
	}

	rgba, err := decodeAndScaleToRGBA(res.data, 0)
	if err != nil {
		m.markFailed(memKey, permanentBackoff)
		call.err = err
		return
	}

	if m.cache != nil && !res.noStore && int64(len(res.data)) <= maxAttachmentCacheBytes {
		_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
	}
	call.img = rgba
}

// FetchImage resolves a Matrix image or sticker (unencrypted MXC or E2EE EncryptedFileInfo),
// caching compressed bytes in cache.db and downscaled RGBA pixels in L1 RAM.
func (m *MediaManager) FetchImage(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int) (*image.RGBA, error) {
	return m.fetchImage(ctx, mxc, encFile, maxEdge, true)
}

// LoadImage is FetchImage for pixels shown one at a time, such as in the
// lightbox: it keeps the compressed bytes in cache.db but not the pixels in
// L1 memory, so a large image does not evict the timeline's thumbnails and
// avatars. The caller holds the pixels for as long as it shows them.
func (m *MediaManager) LoadImage(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int) (*image.RGBA, error) {
	return m.fetchImage(ctx, mxc, encFile, maxEdge, false)
}

func (m *MediaManager) fetchImage(ctx context.Context, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int, keep bool) (*image.RGBA, error) {
	if m == nil || mxc == "" {
		return nil, nil
	}
	if maxEdge <= 0 {
		maxEdge = 720
	}
	memKey := imageMemKey(mxc, maxEdge)

	m.mu.Lock()
	if el, ok := m.mem[memKey]; ok {
		m.lru.MoveToFront(el)
		img := el.Value.(*memAvatarEntry).img
		m.mu.Unlock()
		return img, nil
	}
	if fail, ok := m.failed[memKey]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, errors.New("image fetch in backoff")
		}
		delete(m.failed, memKey)
	}
	if existing := m.inFlight[memKey]; existing != nil {
		m.mu.Unlock()
		return waitFetch(ctx, existing)
	}
	call := &inflightFetch{done: make(chan struct{})}
	m.inFlight[memKey] = call
	m.mu.Unlock()

	go m.runImageFetch(memKey, mxc, encFile, maxEdge, keep, call)
	return waitFetch(ctx, call)
}

func (m *MediaManager) runImageFetch(memKey string, mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int, keep bool, call *inflightFetch) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, memKey)
		m.mu.Unlock()
		close(call.done)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	diskKey := imageDiskKey(mxc, encFile != nil, maxEdge)

	// 1. Check local disk cache (bounded decode concurrency so opening large
	// sticker/emoji packs never saturates all CPU cores).
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(data) > 0 {
			if rgba, err := m.decodeImageBounded(ctx, data, maxEdge); err == nil {
				if keep {
					m.storeMem(memKey, rgba)
				}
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
		m.markFailed(memKey, permanentBackoff)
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

	var res mediaFetchResult
	if encFile != nil {
		res = m.downloadFullMedia(ctx, parsed, maxImageDownloadBytes)
	} else {
		res = m.downloadScaledOrFull(ctx, parsed, maxEdge, maxImageDownloadBytes)
	}
	if len(res.data) == 0 {
		m.markFailed(memKey, res.backoff)
		call.err = errors.New("empty image response")
		return
	}

	if encFile != nil {
		if err := encFile.DecryptInPlace(res.data); err != nil {
			m.markFailed(memKey, permanentBackoff)
			call.err = fmt.Errorf("decrypt image: %w", err)
			return
		}
	}

	rgba, err := m.decodeImageBounded(ctx, res.data, maxEdge)
	if err != nil {
		m.markFailed(memKey, permanentBackoff)
		call.err = err
		return
	}

	if m.cache != nil && !res.noStore {
		_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
	}
	if keep {
		m.storeMem(memKey, rgba)
	}
	call.img = rgba
}

func (m *MediaManager) decodeImageBounded(ctx context.Context, data []byte, maxEdge int) (*image.RGBA, error) {
	if m.decodeSem != nil {
		select {
		case m.decodeSem <- struct{}{}:
			defer func() { <-m.decodeSem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return decodeAndScaleToRGBA(data, maxEdge)
}

func (m *MediaManager) downloadScaledOrFull(ctx context.Context, parsed id.ContentURI, maxEdge int, maxBytes int64) mediaFetchResult {
	cli := m.client.Client
	if cli == nil || cli.HomeserverURL == nil || cli.AccessToken == "" {
		return mediaFetchResult{backoff: transientBackoff}
	}
	baseURL := strings.TrimRight(cli.HomeserverURL.String(), "/")
	server := url.PathEscape(parsed.Homeserver)
	fileID := url.PathEscape(parsed.FileID)

	thumbURL := fmt.Sprintf("%s/_matrix/client/v1/media/thumbnail/%s/%s?width=%d&height=%d&method=scale",
		baseURL, server, fileID, maxEdge, maxEdge)
	res := m.fetchMediaURLWithClient(ctx, m.imageClient, thumbURL, cli.AccessToken, maxBytes)
	if len(res.data) > 0 {
		return res
	}
	if res.status >= 500 || res.status == http.StatusNotFound || res.status == http.StatusGone ||
		res.status == http.StatusForbidden || res.status == http.StatusTooManyRequests {
		return res
	}
	return m.downloadFullMedia(ctx, parsed, maxBytes)
}

func (m *MediaManager) downloadFullMedia(ctx context.Context, parsed id.ContentURI, maxBytes int64) mediaFetchResult {
	cli := m.client.Client
	if cli == nil || cli.HomeserverURL == nil || cli.AccessToken == "" {
		return mediaFetchResult{backoff: transientBackoff}
	}
	baseURL := strings.TrimRight(cli.HomeserverURL.String(), "/")
	server := url.PathEscape(parsed.Homeserver)
	fileID := url.PathEscape(parsed.FileID)
	dlURL := fmt.Sprintf("%s/_matrix/client/v1/media/download/%s/%s", baseURL, server, fileID)
	return m.fetchMediaURLWithClient(ctx, m.imageClient, dlURL, cli.AccessToken, maxBytes)
}

// DownloadAttachment fetches (and decrypts if E2EE) a Matrix file/audio/video
// attachment with throttled progress updates, caches smaller files in cache.db,
// and saves it to destDir under a sanitized unique filename.
func (m *MediaManager) DownloadAttachment(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	filename, destDir string,
	expectedSize int64,
	onProgress func(downloaded, total int64),
) (string, error) {
	if m == nil || mxc == "" {
		return "", errors.New("missing attachment media URI")
	}
	diskKey := "file:" + string(mxc)
	var data []byte
	var mimeType string
	var noStore bool

	if m.cache != nil {
		if cached, mime, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(cached) > 0 {
			data = cached
			mimeType = mime
			if onProgress != nil {
				n := int64(len(data))
				onProgress(n, n)
			}
		}
	}

	if len(data) == 0 {
		if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
			return "", errors.New("not logged in")
		}
		parsed, err := mxc.Parse()
		if err != nil || parsed.IsEmpty() {
			return "", fmt.Errorf("invalid media URI: %w", err)
		}
		res := m.downloadFullMediaWithProgress(ctx, parsed, maxAttachmentDownloadBytes, expectedSize, onProgress)
		if len(res.data) == 0 {
			if res.status > 0 {
				return "", fmt.Errorf("download failed (HTTP %d)", res.status)
			}
			return "", errors.New("download failed")
		}
		if encFile != nil {
			if err := encFile.DecryptInPlace(res.data); err != nil {
				return "", fmt.Errorf("decrypt attachment: %w", err)
			}
		}
		data = res.data
		mimeType = res.mimeType
		noStore = res.noStore
		if m.cache != nil && !noStore && int64(len(data)) <= maxAttachmentCacheBytes {
			_ = m.cache.PutMedia(ctx, diskKey, mimeType, data)
		}
	}

	if destDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			destDir = filepath.Join(home, "Downloads")
		} else {
			destDir = os.TempDir()
		}
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", fmt.Errorf("create downloads directory: %w", err)
	}

	cleanName := sanitizeFilename(filename)
	target := uniqueFilePath(destDir, cleanName)
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return "", fmt.Errorf("save attachment: %w", err)
	}
	return target, nil
}

func (m *MediaManager) downloadFullMediaWithProgress(
	ctx context.Context,
	parsed id.ContentURI,
	maxBytes, expectedSize int64,
	onProgress func(downloaded, total int64),
) mediaFetchResult {
	cli := m.client.Client
	if cli == nil || cli.HomeserverURL == nil || cli.AccessToken == "" {
		return mediaFetchResult{backoff: transientBackoff}
	}
	baseURL := strings.TrimRight(cli.HomeserverURL.String(), "/")
	server := url.PathEscape(parsed.Homeserver)
	fileID := url.PathEscape(parsed.FileID)
	dlURL := fmt.Sprintf("%s/_matrix/client/v1/media/download/%s/%s", baseURL, server, fileID)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return mediaFetchResult{backoff: transientBackoff}
	}
	req.Header.Set("Authorization", "Bearer "+cli.AccessToken)

	resp, err := m.imageClient.Do(req)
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

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	var buf bytes.Buffer
	if total > 0 && total <= maxBytes {
		buf.Grow(int(total))
	}
	reader := io.LimitReader(resp.Body, maxBytes)
	chunk := make([]byte, 32*1024)
	var downloaded int64
	lastEmit := time.Time{}

	for {
		n, readErr := reader.Read(chunk)
		if n > 0 {
			buf.Write(chunk[:n])
			downloaded += int64(n)
			if onProgress != nil && (lastEmit.IsZero() || time.Since(lastEmit) >= 50*time.Millisecond) {
				lastEmit = time.Now()
				onProgress(downloaded, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return mediaFetchResult{status: resp.StatusCode, backoff: transientBackoff}
		}
	}

	data := buf.Bytes()
	if len(data) == 0 {
		return mediaFetchResult{status: resp.StatusCode, backoff: transientBackoff}
	}
	if onProgress != nil {
		finalTotal := total
		if finalTotal < downloaded {
			finalTotal = downloaded
		}
		onProgress(downloaded, finalTotal)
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

func sanitizeFilename(name string) string {
	name = strings.TrimSpace(name)
	// Strip any path separators or traversal components.
	name = strings.ReplaceAll(name, "\\", "/")
	name = filepath.Base(name)
	name = strings.Trim(name, ". ")
	if name == "" || name == "." || name == "/" {
		return "attachment"
	}
	return name
}

func uniqueFilePath(dir, name string) string {
	candidate := filepath.Join(dir, name)
	if _, err := os.Stat(candidate); errors.Is(err, os.ErrNotExist) {
		return candidate
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 1; i < 1000; i++ {
		next := filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, i, ext))
		if _, err := os.Stat(next); errors.Is(err, os.ErrNotExist) {
			return next
		}
	}
	return filepath.Join(dir, fmt.Sprintf("%s-%d%s", stem, time.Now().Unix(), ext))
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
				if rgba, err := decodeAndScaleToRGBA(data, size); err == nil {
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
			if rgba, err := decodeAndScaleToRGBA(data, size); err == nil {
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

	// The server may answer with a larger thumbnail or, failing that, the
	// original upload; keep only the requested size.
	rgba, err := decodeAndScaleToRGBA(res.data, size)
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
	return m.fetchMediaURLWithClient(ctx, m.httpClient, reqURL, token, maxAvatarDownloadBytes)
}

func (m *MediaManager) fetchMediaURLWithClient(ctx context.Context, client *http.Client, reqURL, token string, maxBytes int64) mediaFetchResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return mediaFetchResult{backoff: transientBackoff}
	}
	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := client.Do(req)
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
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes))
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

func decodeAndScaleToRGBA(data []byte, maxEdge int) (*image.RGBA, error) {
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, errors.New("empty image bounds")
	}
	if maxEdge > 0 && (w > maxEdge || h > maxEdge) {
		var dstW, dstH int
		if w >= h {
			dstW = maxEdge
			dstH = max(1, h*maxEdge/w)
		} else {
			dstH = maxEdge
			dstW = max(1, w*maxEdge/h)
		}
		dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
		xdraw.BiLinear.Scale(dst, dst.Bounds(), img, b, xdraw.Over, nil)
		return dst, nil
	}
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba, nil
	}
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))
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
		entry.anim = nil
		entry.bytes = sizeBytes
		m.memBytes += sizeBytes
		m.lru.MoveToFront(el)
	} else {
		entry := &memAvatarEntry{key: key, img: img, bytes: sizeBytes}
		el := m.lru.PushFront(entry)
		m.mem[key] = el
		m.memBytes += sizeBytes
	}

	m.evictMemLocked()
}

func (m *MediaManager) storeMemAnim(key string, data []byte) {
	if len(data) == 0 {
		return
	}
	sizeBytes := int64(len(data))

	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.failed, key)

	if el, ok := m.mem[key]; ok {
		entry := el.Value.(*memAvatarEntry)
		m.memBytes -= entry.bytes
		entry.img = nil
		entry.anim = data
		entry.bytes = sizeBytes
		m.memBytes += sizeBytes
		m.lru.MoveToFront(el)
	} else {
		entry := &memAvatarEntry{key: key, anim: data, bytes: sizeBytes}
		el := m.lru.PushFront(entry)
		m.mem[key] = el
		m.memBytes += sizeBytes
	}

	m.evictMemLocked()
}

func (m *MediaManager) evictMemLocked() {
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

const maxUploadBytes = 100 * 1024 * 1024 // 100 MiB safety cap per upload

// UploadedMedia holds the Matrix event content produced by uploading a local file.
type UploadedMedia struct {
	Content *event.MessageEventContent
	MXC     id.ContentURIString
}

// DecodeLocalThumbnail decodes a local image file and downscales it to fit
// within maxEdge for composer previews. Returns nil if the file is not a
// decodable raster image.
func DecodeLocalThumbnail(path string, maxEdge int) (*image.RGBA, int, int) {
	if path == "" || maxEdge <= 0 {
		return nil, 0, 0
	}
	st, err := os.Stat(path)
	if err != nil || st.Size() <= 0 || st.Size() > maxImageDownloadBytes {
		return nil, 0, 0
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0
	}
	rgba, err := decodeAndScaleToRGBA(raw, maxEdge)
	if err != nil {
		return nil, 0, 0
	}
	return rgba, cfg.Width, cfg.Height
}

type progressReadSeekCloser struct {
	r          io.ReadSeekCloser
	read       int64
	total      int64
	lastReport time.Time
	cb         func(sent, total int64)
}

func (p *progressReadSeekCloser) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.read += int64(n)
		if p.cb != nil {
			now := time.Now()
			if err == io.EOF || p.read >= p.total || now.Sub(p.lastReport) >= 60*time.Millisecond {
				p.lastReport = now
				p.cb(p.read, p.total)
			}
		}
	}
	return n, err
}

func (p *progressReadSeekCloser) Seek(offset int64, whence int) (int64, error) {
	pos, err := p.r.Seek(offset, whence)
	if err == nil {
		p.read = pos
		if p.cb != nil {
			p.cb(p.read, p.total)
		}
	}
	return pos, err
}

func (p *progressReadSeekCloser) Close() error {
	return p.r.Close()
}

// detectUploadMIME determines the best MIME type for a local file using
// content sniffing with extension fallback.
func detectUploadMIME(f *os.File, filename, hint string) string {
	var sniff [512]byte
	n, _ := f.ReadAt(sniff[:], 0)
	detected := ""
	if n > 0 {
		detected = http.DetectContentType(sniff[:n])
		if i := strings.IndexByte(detected, ';'); i >= 0 {
			detected = strings.TrimSpace(detected[:i])
		}
	}
	extType := ""
	if ext := filepath.Ext(filename); ext != "" {
		if t := mime.TypeByExtension(ext); t != "" {
			if i := strings.IndexByte(t, ';'); i >= 0 {
				t = strings.TrimSpace(t[:i])
			}
			extType = t
		}
	}
	// Prefer sniffed image/video/audio types (accurate even if extension is wrong).
	if strings.HasPrefix(detected, "image/") || strings.HasPrefix(detected, "video/") || strings.HasPrefix(detected, "audio/") {
		return detected
	}
	if hint != "" && hint != "application/octet-stream" {
		return hint
	}
	if extType != "" {
		return extType
	}
	if detected != "" {
		return detected
	}
	return "application/octet-stream"
}

// UploadMedia uploads a local file to the Matrix homeserver (encrypting it
// when encrypt is true), reporting byte progress via onProgress, and returns
// the ready-to-send MessageEventContent.
func (m *MediaManager) UploadMedia(
	ctx context.Context,
	filePath string,
	filename string,
	mimeHint string,
	encrypt bool,
	onProgress func(sent, total int64),
) (*UploadedMedia, error) {
	if m == nil || m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		return nil, errors.New("client not logged in")
	}
	if filePath == "" {
		return nil, errors.New("missing file path")
	}
	f, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("open file: %w", err)
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat file: %w", err)
	}
	if st.IsDir() {
		return nil, errors.New("cannot upload a directory")
	}
	fileSize := st.Size()
	if fileSize <= 0 {
		return nil, errors.New("file is empty")
	}
	if fileSize > maxUploadBytes {
		return nil, fmt.Errorf("file exceeds %d MB limit", maxUploadBytes/(1024*1024))
	}

	if filename == "" {
		filename = filepath.Base(filePath)
	}
	mimeType := detectUploadMIME(f, filename, mimeHint)

	msgType := event.MsgFile
	info := &event.FileInfo{
		MimeType: mimeType,
		Size:     int(fileSize),
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		msgType = event.MsgImage
		if cfg, _, err := image.DecodeConfig(f); err == nil {
			info.Width = cfg.Width
			info.Height = cfg.Height
		}
		_, _ = f.Seek(0, io.SeekStart)
	case strings.HasPrefix(mimeType, "video/"):
		msgType = event.MsgVideo
	case strings.HasPrefix(mimeType, "audio/"):
		msgType = event.MsgAudio
	}

	var reader io.ReadSeekCloser = f
	var encFile *attachment.EncryptedFile
	uploadMIME := mimeType
	uploadName := filename
	if encrypt {
		encFile = attachment.NewEncryptedFile()
		reader = encFile.EncryptStream(f)
		uploadMIME = "application/octet-stream"
		uploadName = ""
	}
	if onProgress != nil {
		onProgress(0, fileSize)
		reader = &progressReadSeekCloser{
			r:     reader,
			total: fileSize,
			cb:    onProgress,
		}
	}

	resp, err := m.client.Client.UploadMedia(ctx, mautrix.ReqUploadMedia{
		Content:       reader,
		ContentLength: fileSize,
		ContentType:   uploadMIME,
		FileName:      uploadName,
	})
	closeErr := reader.Close()
	if err != nil {
		return nil, err
	}
	if closeErr != nil {
		return nil, fmt.Errorf("finalize upload: %w", closeErr)
	}
	if onProgress != nil {
		onProgress(fileSize, fileSize)
	}

	mxc := resp.ContentURI.CUString()
	content := &event.MessageEventContent{
		MsgType:  msgType,
		Body:     filename,
		FileName: filename,
		Info:     info,
	}
	if encFile != nil {
		content.File = &event.EncryptedFileInfo{
			EncryptedFile: *encFile,
			URL:           mxc,
		}
	} else {
		content.URL = mxc
	}

	// Pre-populate local image cache so the sent image renders immediately.
	if msgType == event.MsgImage && fileSize <= maxImageDownloadBytes {
		if raw, err := os.ReadFile(filePath); err == nil && len(raw) > 0 {
			if m.cache != nil && int64(len(raw)) <= maxAttachmentCacheBytes {
				_ = m.cache.PutMedia(context.Background(), imageDiskKey(mxc, encrypt, 720), mimeType, raw)
			}
			if rgba, err := decodeAndScaleToRGBA(raw, 720); err == nil {
				m.storeMem(imageMemKey(mxc, 720), rgba)
			}
		}
	}

	return &UploadedMedia{
		Content: content,
		MXC:     mxc,
	}, nil
}
