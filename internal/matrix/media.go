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
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"github.com/nsgo-dev/nsgo/core"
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

type memEntry struct {
	key   string
	media *MediaImage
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
	// fileClient downloads files of any length, bounded by the caller's
	// context rather than a total timeout.
	fileClient *http.Client
	sem        chan struct{}
	decodeSem  chan struct{}
	// largeDecodeSem admits one decode of largeDecodePixels or more.
	largeDecodeSem chan struct{}

	mu       sync.Mutex
	lru      *list.List
	mem      map[string]*list.Element
	memBytes int64
	inFlight map[string]*inflightFetch

	uploadSizeLimit atomic.Int64
	// rangeSupport holds, per homeserver URL, whether it answers byte
	// range requests (servesRanges).
	rangeSupport sync.Map
	failed       map[string]failedFetch
	maxItems     int
	maxBytes     int64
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
		fileClient:     newFileClient(),
		sem:            make(chan struct{}, maxConcurrentFetches),
		decodeSem:      make(chan struct{}, 4),
		largeDecodeSem: make(chan struct{}, 1),
		lru:            list.New(),
		mem:            make(map[string]*list.Element),
		inFlight:       make(map[string]*inflightFetch),
		failed:         make(map[string]failedFetch),
		maxItems:       maxMemoryAvatars,
		maxBytes:       maxMemoryAvatarBytes,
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

var (
	errNoMedia      = errors.New("missing media URI")
	errMediaBackoff = errors.New("media fetch in backoff")
	errNoMediaCache = errors.New("media cache unavailable")
)

// mediaSource is the homeserver endpoint a fetch downloads from.
type mediaSource uint8

const (
	// sourceThumbnailCrop and sourceThumbnailScale ask /thumbnail for a
	// server-side thumbnail and fall back to /download when the server cannot
	// thumbnail the file.
	sourceThumbnailCrop mediaSource = iota
	sourceThumbnailScale
	// sourceOriginal downloads the uploaded file itself.
	sourceOriginal
)

// mediaRequest is one fetch through the shared pipeline: L1 memory, then the
// disk cache, then the homeserver.
type mediaRequest struct {
	mxc     id.ContentURIString
	encFile *event.EncryptedFileInfo
	// memKey names the result in L1, the in-flight table and the negative cache.
	memKey  string
	diskKey string
	source  mediaSource
	// maxEdge bounds the decoded bitmap and the thumbnail asked for; 0 keeps
	// the full size.
	maxEdge int
	// animated keeps animated images as bytes for native playback.
	animated bool
	// keep stores the result in L1.
	keep bool
	// small sends the download through the short-timeout avatar client.
	small    bool
	maxBytes int64
	// maxDiskBytes skips the disk cache for larger files; 0 stores any size.
	maxDiskBytes int64
	timeout      time.Duration
}

func avatarRequest(mxc id.ContentURIString, size int) mediaRequest {
	if size <= 0 {
		size = 96
	}
	key := avatarCacheKey(mxc, size)
	return mediaRequest{
		mxc: mxc, memKey: key, diskKey: key, source: sourceThumbnailCrop, maxEdge: size,
		keep: true, small: true, maxBytes: maxAvatarDownloadBytes, timeout: 20 * time.Second,
	}
}

// InlineImageMaxEdge bounds timeline pictures, which uploads prefill.
const InlineImageMaxEdge = 720

func imageRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int, keep bool) mediaRequest {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	source := sourceThumbnailScale
	if encFile != nil {
		// The homeserver cannot thumbnail ciphertext.
		source = sourceOriginal
	}
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: imageMemKey(mxc, maxEdge), diskKey: imageDiskKey(mxc, encFile != nil, maxEdge),
		source: source, maxEdge: maxEdge, keep: keep, maxBytes: maxImageDownloadBytes, timeout: 30 * time.Second,
	}
}

// uploadRequest fetches the uploaded file itself, since thumbnails drop
// animation and vector shapes.
func uploadRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo, maxEdge int) mediaRequest {
	if maxEdge <= 0 {
		maxEdge = 720
	}
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: mediaMemKey(mxc, maxEdge), diskKey: mediaOrigDiskKey(mxc, encFile != nil),
		source: sourceOriginal, maxEdge: maxEdge, animated: true, keep: true, maxBytes: maxImageDownloadBytes, timeout: 30 * time.Second,
	}
}

// maxOriginalEdge bounds an original picture's bitmap, as Telegram's
// viewer bounds what it shows (kMaxDisplayImageSize): one 4096 pixels a side
// takes 64 MB, a 48 MP photo at full size 192 MB.
const maxOriginalEdge = 4096

func originalRequest(mxc id.ContentURIString, encFile *event.EncryptedFileInfo) mediaRequest {
	return mediaRequest{
		mxc: mxc, encFile: encFile, memKey: "img:orig:" + string(mxc), diskKey: mediaOrigDiskKey(mxc, encFile != nil),
		source: sourceOriginal, maxEdge: maxOriginalEdge, maxBytes: maxAttachmentDownloadBytes, maxDiskBytes: maxAttachmentCacheBytes, timeout: 45 * time.Second,
	}
}

// peek returns the L1 entry under key without I/O and promotes it.
func (m *MediaManager) peek(key string) *MediaImage {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.mem[key]
	if !ok {
		return nil
	}
	m.lru.MoveToFront(el)
	return el.Value.(*memEntry).media
}

// MediaUse is what a picture is shown as. It decides where the picture is
// fetched from and whether it stays in memory.
type MediaUse uint8

const (
	// MediaInline is a picture in the timeline, a tile or a pack icon,
	// bounded by Size and kept in memory. Animated formats play.
	MediaInline MediaUse = iota
	// MediaAvatar is a square avatar cropped to Size pixels.
	MediaAvatar
	// MediaEmoji is a custom emoji or sticker: the original upload, which
	// plays when animated whatever its MIME type says.
	MediaEmoji
	// MediaPreview is a large picture shown one at a time, bounded by Size
	// and not kept in memory, so it does not evict the timeline's pictures.
	MediaPreview
	// MediaOriginal is the upload itself, at most 4096 pixels a side, not
	// kept in memory.
	MediaOriginal
)

// MediaRef names a picture and how it is shown.
type MediaRef struct {
	MXC  id.ContentURIString
	File *event.EncryptedFileInfo
	// MIME is the event's info.mimetype, when known.
	MIME string
	// Animated is the event's info.is_animated, when set.
	Animated *bool
	Use      MediaUse
	// Size bounds the picture's longer side in pixels.
	Size int
	// ThumbMXC and ThumbFile name the thumbnail an encrypted picture's
	// event carries, which MediaInline shows instead of downloading and
	// decrypting the whole upload: the homeserver cannot thumbnail
	// ciphertext.
	ThumbMXC  id.ContentURIString
	ThumbFile *event.EncryptedFileInfo
}

func animatableMIME(mimeType string) bool {
	switch strings.ToLower(strings.TrimSpace(mimeType)) {
	case "image/gif", "image/webp", "image/apng":
		return true
	}
	return false
}

func (ref MediaRef) request() mediaRequest {
	switch ref.Use {
	case MediaAvatar:
		return avatarRequest(ref.MXC, ref.Size)
	case MediaEmoji:
		return uploadRequest(ref.MXC, ref.File, ref.Size)
	case MediaPreview:
		if vectorMIME(ref.MIME) {
			return originalRequest(ref.MXC, ref.File)
		}
		return imageRequest(ref.MXC, ref.File, ref.Size, false)
	case MediaOriginal:
		return originalRequest(ref.MXC, ref.File)
	}
	animated := animatableMIME(ref.MIME)
	if ref.Animated != nil {
		// is_animated beats the MIME guess: a static GIF or WebP gets a
		// thumbnail, an APNG sent as image/png still plays. decodeMedia
		// re-checks the bytes, so a wrong true only costs the full download.
		animated = *ref.Animated
	}
	if animated || vectorMIME(ref.MIME) {
		return uploadRequest(ref.MXC, ref.File, ref.Size)
	}
	if ref.File != nil && ref.ThumbMXC != "" {
		return imageRequest(ref.ThumbMXC, ref.ThumbFile, ref.Size, true)
	}
	return imageRequest(ref.MXC, ref.File, ref.Size, true)
}

// Peek returns the picture ref names when it is already in memory, without
// I/O.
func (m *MediaManager) Peek(ref MediaRef) *MediaImage {
	if ref.MXC == "" {
		return nil
	}
	return m.peek(ref.request().memKey)
}

// Fetch resolves the picture ref names from memory, the disk cache or the
// homeserver. Concurrent callers for the same picture share one fetch.
func (m *MediaManager) Fetch(ctx context.Context, ref MediaRef) (*MediaImage, error) {
	return m.fetch(ctx, ref.request())
}

// fetch resolves req, sharing one in-flight fetch among concurrent callers
// and refusing keys in negative-cache backoff.
func (m *MediaManager) fetch(ctx context.Context, req mediaRequest) (*MediaImage, error) {
	if m == nil || req.mxc == "" {
		return nil, errNoMedia
	}
	m.mu.Lock()
	if el, ok := m.mem[req.memKey]; ok {
		m.lru.MoveToFront(el)
		mi := el.Value.(*memEntry).media
		m.mu.Unlock()
		return mi, nil
	}
	if fail, ok := m.failed[req.memKey]; ok {
		if time.Now().Before(fail.retryAfter) {
			m.mu.Unlock()
			return nil, errMediaBackoff
		}
		delete(m.failed, req.memKey)
	}
	if call := m.inFlight[req.memKey]; call != nil {
		m.mu.Unlock()
		return call.wait(ctx)
	}
	call := &inflightFetch{done: make(chan struct{})}
	m.inFlight[req.memKey] = call
	m.mu.Unlock()

	go m.runFetch(req, call)
	return call.wait(ctx)
}

func (m *MediaManager) runFetch(req mediaRequest, call *inflightFetch) {
	defer func() {
		m.mu.Lock()
		delete(m.inFlight, req.memKey)
		m.mu.Unlock()
		close(call.done)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), req.timeout)
	defer cancel()
	call.media, call.err = m.load(ctx, req)
	if call.err == nil && req.keep {
		m.storeMem(req.memKey, call.media)
	}
}

// load resolves req from the disk cache, else from the homeserver, and
// caches downloaded bytes on disk.
func (m *MediaManager) load(ctx context.Context, req mediaRequest) (*MediaImage, error) {
	if m.cache != nil {
		if data, _, ok, err := m.cache.GetMedia(ctx, req.diskKey); err == nil && ok && len(data) > 0 {
			if mi, err := m.decodeBounded(ctx, data, req); err == nil {
				return mi, nil
			}
		}
	}

	baseURL, token, ok := m.session()
	if !ok {
		return nil, ErrNotLoggedIn
	}
	parsed, err := req.mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		m.markFailed(req.memKey, permanentBackoff)
		return nil, fmt.Errorf("invalid media URI %q", req.mxc)
	}

	select {
	case m.sem <- struct{}{}:
		defer func() { <-m.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	res := m.download(ctx, baseURL, token, parsed, req)
	if len(res.data) == 0 {
		m.markFailed(req.memKey, res.backoff)
		return nil, fmt.Errorf("empty media response (HTTP %d)", res.status)
	}
	if req.encFile != nil {
		if err := req.encFile.DecryptInPlace(res.data); err != nil {
			m.markFailed(req.memKey, permanentBackoff)
			return nil, fmt.Errorf("decrypt media: %w", err)
		}
	}
	mi, err := m.decodeBounded(ctx, res.data, req)
	if err != nil {
		if ctx.Err() == nil {
			m.markFailed(req.memKey, permanentBackoff)
		}
		return nil, err
	}
	if m.cache != nil && !res.noStore && (req.maxDiskBytes == 0 || int64(len(res.data)) <= req.maxDiskBytes) {
		_ = m.cache.PutMedia(ctx, req.diskKey, res.mimeType, res.data)
	}
	return mi, nil
}

// decodeBounded decodes in one of decodeSem's slots, so opening large
// sticker or emoji packs never saturates every CPU core, and a large
// picture also waits for largeDecodeSem's.
func (m *MediaManager) decodeBounded(ctx context.Context, data []byte, req mediaRequest) (*MediaImage, error) {
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && int64(cfg.Width)*int64(cfg.Height) >= largeDecodePixels {
		select {
		case m.largeDecodeSem <- struct{}{}:
			defer func() { <-m.largeDecodeSem }()
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case m.decodeSem <- struct{}{}:
		defer func() { <-m.decodeSem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return decodeMedia(data, req.maxEdge, req.animated)
}

// decodeMedia turns fetched bytes into a MediaImage. An SVG stays a
// document. With animated set, an animated image stays as bytes for native
// playback; anything else decodes to a bitmap within maxEdge (0 keeps the
// full size).
func decodeMedia(data []byte, maxEdge int, animated bool) (*MediaImage, error) {
	if isSVG(data) {
		doc, err := svgSource(data)
		if err != nil {
			return nil, err
		}
		return &MediaImage{SVG: doc}, nil
	}
	if animated && len(data) <= maxAnimatedImageBytes && isAnimatedImage(data) {
		return &MediaImage{Animated: data}, nil
	}
	rgba, err := decodeAndScaleToRGBA(data, maxEdge)
	if err != nil {
		return nil, err
	}
	return &MediaImage{RGBA: rgba}, nil
}

// session returns the homeserver base URL and access token media requests
// authenticate with.
func (m *MediaManager) session() (baseURL, token string, ok bool) {
	if m.client == nil || m.client.Client == nil || !m.client.IsLoggedIn() {
		return "", "", false
	}
	cli := m.client.Client
	if cli.HomeserverURL == nil || cli.AccessToken == "" {
		return "", "", false
	}
	return strings.TrimRight(cli.HomeserverURL.String(), "/"), cli.AccessToken, true
}

func mediaEndpoint(baseURL, endpoint string, parsed id.ContentURI) string {
	return fmt.Sprintf("%s/_matrix/client/v1/media/%s/%s/%s", baseURL, endpoint,
		url.PathEscape(parsed.Homeserver), url.PathEscape(parsed.FileID))
}

func (m *MediaManager) download(ctx context.Context, baseURL, token string, parsed id.ContentURI, req mediaRequest) mediaFetchResult {
	client := m.imageClient
	if req.small {
		client = m.httpClient
	}
	dlURL := mediaEndpoint(baseURL, "download", parsed)
	if req.source == sourceOriginal {
		return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes)
	}
	method := "scale"
	if req.source == sourceThumbnailCrop {
		method = "crop"
	}
	thumbURL := fmt.Sprintf("%s?width=%d&height=%d&method=%s", mediaEndpoint(baseURL, "thumbnail", parsed), req.maxEdge, req.maxEdge, method)
	res := m.fetchMediaURL(ctx, client, thumbURL, token, req.maxBytes)
	if len(res.data) > 0 {
		return res
	}
	if !downloadAfterThumbnail(res.status) {
		return res
	}
	return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes)
}

// downloadAfterThumbnail reports whether a failed thumbnail request leaves
// the file worth downloading. Servers answer 400, 404 or 500 for files they
// cannot thumbnail, such as SVG; a refusal, a rate limit, gone media or an
// unreachable remote server fails the download too.
func downloadAfterThumbnail(status int) bool {
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusGone, http.StatusTooManyRequests,
		http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return false
	}
	return true
}

// FetchOriginalBytes returns the full-resolution decrypted bytes of a Matrix
// media item from the disk cache, fetching from the homeserver if not yet
// cached (without saving to the user's Downloads folder).
func (m *MediaManager) FetchOriginalBytes(
	ctx context.Context,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
) ([]byte, string, error) {
	if m == nil || mxc == "" {
		return nil, "", errNoMedia
	}
	diskKey := mediaOrigDiskKey(mxc, encFile != nil)
	if m.cache != nil {
		if data, mime, ok, err := m.cache.GetMedia(ctx, diskKey); err == nil && ok && len(data) > 0 {
			return data, mime, nil
		}
		if data, mime, ok, err := m.cache.GetMedia(ctx, "file:"+string(mxc)); err == nil && ok && len(data) > 0 {
			return data, mime, nil
		}
	}
	baseURL, token, ok := m.session()
	if !ok {
		return nil, "", ErrNotLoggedIn
	}
	parsed, err := mxc.Parse()
	if err != nil || parsed.IsEmpty() {
		return nil, "", fmt.Errorf("invalid media URI %q", mxc)
	}
	res := m.downloadFullMediaWithProgress(ctx, mediaEndpoint(baseURL, "download", parsed), token, maxImageDownloadBytes, 0, nil)
	if len(res.data) == 0 {
		if res.status > 0 {
			return nil, "", fmt.Errorf("download failed (HTTP %d)", res.status)
		}
		return nil, "", errors.New("download failed")
	}
	if encFile != nil {
		if err := encFile.DecryptInPlace(res.data); err != nil {
			return nil, "", fmt.Errorf("decrypt media: %w", err)
		}
	}
	if m.cache != nil && !res.noStore && int64(len(res.data)) <= maxAttachmentCacheBytes {
		_ = m.cache.PutMedia(ctx, diskKey, res.mimeType, res.data)
	}
	return res.data, res.mimeType, nil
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
	if m.cache != nil {
		// A video played earlier is already a file.
		if src, ok, err := m.cache.MediaFile(ctx, mediaFileKey(mxc)); err == nil && ok {
			target, err := attachmentTarget(destDir, filename)
			if err != nil {
				return "", err
			}
			n, err := copyFile(src, target)
			if err != nil {
				return "", fmt.Errorf("save attachment: %w", err)
			}
			if onProgress != nil {
				onProgress(n, n)
			}
			return target, nil
		}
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
		baseURL, token, ok := m.session()
		if !ok {
			return "", ErrNotLoggedIn
		}
		parsed, err := mxc.Parse()
		if err != nil || parsed.IsEmpty() {
			return "", fmt.Errorf("invalid media URI %q", mxc)
		}
		res := m.downloadFullMediaWithProgress(ctx, mediaEndpoint(baseURL, "download", parsed), token, maxAttachmentDownloadBytes, expectedSize, onProgress)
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

	target, err := attachmentTarget(destDir, filename)
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(target, data, 0o600); err != nil {
		return "", fmt.Errorf("save attachment: %w", err)
	}
	return target, nil
}

// attachmentTarget returns an unused path for filename in destDir, by
// default the user's Downloads folder, creating the folder.
func attachmentTarget(destDir, filename string) (string, error) {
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
	return uniqueFilePath(destDir, sanitizeFilename(filename)), nil
}

// copyFile copies src to a new file at dst and returns the bytes copied.
func copyFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst)
	}
	return n, err
}

func newFileClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.ResponseHeaderTimeout = 20 * time.Second
	return &http.Client{Transport: transport}
}

// mediaFileKey names an upload kept as a file in the media cache.
func mediaFileKey(mxc id.ContentURIString) string {
	return "file:" + string(mxc)
}

// FileRef names an upload to keep as a file.
type FileRef struct {
	MXC  id.ContentURIString
	File *event.EncryptedFileInfo
	// Name and MIME are the event's file name and info.mimetype, which
	// give the file its extension.
	Name string
	MIME string
	// Size is the event's info.size, or 0 when unknown.
	Size int64
}

// fileExt is the extension ref's file goes by: players tell formats apart
// by it.
func (ref FileRef) fileExt() string {
	if ext := filepath.Ext(ref.Name); ext != "" {
		return ext
	}
	mediaType, _, _ := mime.ParseMediaType(ref.MIME)
	switch mediaType {
	case "video/mp4":
		return ".mp4"
	case "video/quicktime":
		return ".mov"
	case "video/webm":
		return ".webm"
	case "video/x-matroska":
		return ".mkv"
	case "video/ogg":
		return ".ogv"
	}
	if exts, _ := mime.ExtensionsByType(mediaType); len(exts) > 0 {
		return exts[0]
	}
	return ""
}

// CachedMediaFile returns the path of the local copy of the upload mxc
// names, when the media cache holds one.
func (m *MediaManager) CachedMediaFile(ctx context.Context, mxc id.ContentURIString) (string, bool) {
	if m == nil || m.cache == nil || mxc == "" {
		return "", false
	}
	path, ok, err := m.cache.MediaFile(ctx, mediaFileKey(mxc))
	return path, ok && err == nil
}

// StreamSource returns the URL and request headers a player streams the
// upload ref names from. An encrypted upload has none: its hash covers the
// whole file, so nothing may play before all of it is checked. Neither has
// a homeserver that does not serve byte ranges.
func (m *MediaManager) StreamSource(ctx context.Context, ref FileRef) (string, map[string]string, bool) {
	if m == nil || ref.MXC == "" || ref.File != nil {
		return "", nil, false
	}
	baseURL, token, ok := m.session()
	if !ok {
		return "", nil, false
	}
	parsed, err := ref.MXC.Parse()
	if err != nil || parsed.IsEmpty() {
		return "", nil, false
	}
	download := mediaEndpoint(baseURL, "download", parsed)
	if !m.servesRanges(ctx, baseURL, download, token) {
		return "", nil, false
	}
	return download, map[string]string{"Authorization": "Bearer " + token}, true
}

// servesRanges reports whether the homeserver at baseURL answers byte range
// requests, which players need to seek and to read an MP4 whose index comes
// last. Synapse answers them with the whole file (synapse#4780), which
// GStreamer fails on and AVFoundation waits on forever. It asks once per
// homeserver, with download, and asks again after a failed request.
func (m *MediaManager) servesRanges(ctx context.Context, baseURL, download, token string) bool {
	if known, ok := m.rangeSupport.Load(baseURL); ok {
		return known.(bool)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, download, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Range", "bytes=0-0")
	resp, err := m.httpClient.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusPartialContent:
		m.rangeSupport.Store(baseURL, true)
		return true
	case http.StatusOK:
		m.rangeSupport.Store(baseURL, false)
	}
	return false
}

// MediaFile returns the path of a local copy of the upload ref names,
// downloading it into the media cache once. An encrypted upload is
// decrypted, and refused unless the whole file matches its hash.
// onProgress, when set, receives the bytes received so far and the total,
// or 0 when unknown.
func (m *MediaManager) MediaFile(ctx context.Context, ref FileRef, onProgress func(downloaded, total int64)) (string, error) {
	if m == nil || ref.MXC == "" {
		return "", errNoMedia
	}
	if m.cache == nil {
		return "", errNoMediaCache
	}
	key := mediaFileKey(ref.MXC)
	if path, ok, err := m.cache.MediaFile(ctx, key); err == nil && ok {
		return path, nil
	}
	baseURL, token, ok := m.session()
	if !ok {
		return "", ErrNotLoggedIn
	}
	parsed, err := ref.MXC.Parse()
	if err != nil || parsed.IsEmpty() {
		return "", fmt.Errorf("invalid media URI %q", ref.MXC)
	}
	limit := m.cache.MaxBytes()
	if ref.Size > limit {
		return "", ErrMediaTooLarge
	}
	f, err := m.cache.CreateMediaFile()
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer func() {
		_ = f.Close()
		if tmp != "" {
			_ = os.Remove(tmp)
		}
	}()
	if err := m.downloadToFile(ctx, mediaEndpoint(baseURL, "download", parsed), token, ref.File, f, limit, ref.Size, onProgress); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	path, err := m.cache.PutMediaFile(ctx, key, ref.fileExt(), tmp)
	if err != nil {
		return "", err
	}
	tmp = ""
	return path, nil
}

// downloadToFile streams dlURL into dst, decrypting it with encFile when set,
// and fails once the file passes limit bytes.
func (m *MediaManager) downloadToFile(
	ctx context.Context,
	dlURL, token string,
	encFile *event.EncryptedFileInfo,
	dst io.Writer,
	limit, expectedSize int64,
	onProgress func(downloaded, total int64),
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := m.fileClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download failed (HTTP %d)", resp.StatusCode)
	}
	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	if total > limit {
		return ErrMediaTooLarge
	}

	var body io.Reader = resp.Body
	var decrypted io.Closer
	if encFile != nil {
		if err := encFile.PrepareForDecryption(); err != nil {
			return fmt.Errorf("decrypt media: %w", err)
		}
		stream := encFile.DecryptStream(resp.Body)
		body, decrypted = stream, stream
	}
	counter := &progressWriter{w: dst, total: max(total, 0), onProgress: onProgress}
	n, err := io.Copy(counter, io.LimitReader(body, limit+1))
	if err != nil {
		return err
	}
	if n > limit {
		return ErrMediaTooLarge
	}
	if decrypted != nil {
		// Close checks the hash of everything read.
		if err := decrypted.Close(); err != nil {
			return fmt.Errorf("decrypt media: %w", err)
		}
	}
	counter.finish()
	return nil
}

// progressWriter reports the bytes written through it at most every
// progressInterval.
type progressWriter struct {
	w          io.Writer
	written    int64
	total      int64
	onProgress func(downloaded, total int64)
	lastEmit   time.Time
}

const progressInterval = 50 * time.Millisecond

func (p *progressWriter) Write(b []byte) (int, error) {
	n, err := p.w.Write(b)
	p.written += int64(n)
	if p.onProgress != nil && time.Since(p.lastEmit) >= progressInterval {
		p.lastEmit = time.Now()
		p.onProgress(p.written, p.total)
	}
	return n, err
}

func (p *progressWriter) finish() {
	if p.onProgress != nil {
		p.onProgress(p.written, max(p.total, p.written))
	}
}

func (m *MediaManager) downloadFullMediaWithProgress(
	ctx context.Context,
	dlURL, token string,
	maxBytes, expectedSize int64,
	onProgress func(downloaded, total int64),
) mediaFetchResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, dlURL, nil)
	if err != nil {
		return mediaFetchResult{backoff: transientBackoff}
	}
	req.Header.Set("Authorization", "Bearer "+token)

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
		if m.Peek(MediaRef{MXC: u, Use: MediaAvatar, Size: size}) != nil {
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
		key := avatarRequest(uri, size).diskKey
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if data, _, ok, err := m.cache.GetMedia(ctx, key); err == nil && ok && len(data) > 0 {
				if mi, err := decodeMedia(data, size, false); err == nil {
					m.storeMem(key, mi)
				}
			}
		}()
	}
	wg.Wait()
}

type mediaFetchResult struct {
	data     []byte
	mimeType string
	status   int
	noStore  bool
	backoff  time.Duration
}

func (m *MediaManager) fetchMediaURL(ctx context.Context, client *http.Client, reqURL, token string, maxBytes int64) mediaFetchResult {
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
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxDecodePixels {
		return nil, ErrImageTooLarge
	}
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

func (m *MediaManager) storeMem(key string, mi *MediaImage) {
	size := mi.memBytes()
	if size <= 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	delete(m.failed, key)

	if el, ok := m.mem[key]; ok {
		entry := el.Value.(*memEntry)
		m.memBytes -= entry.bytes
		entry.media = mi
		entry.bytes = size
		m.memBytes += size
		m.lru.MoveToFront(el)
	} else {
		el := m.lru.PushFront(&memEntry{key: key, media: mi, bytes: size})
		m.mem[key] = el
		m.memBytes += size
	}

	m.evictMemLocked()
}

func (m *MediaManager) evictMemLocked() {
	for (m.lru.Len() > m.maxItems || m.memBytes > m.maxBytes) && m.lru.Len() > 1 {
		tail := m.lru.Back()
		if tail == nil {
			break
		}
		evicted := tail.Value.(*memEntry)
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
	// Extra is merged into Content when sending, for fields FileInfo
	// cannot carry: it omits is_animated when false.
	Extra map[string]any
	MXC   id.ContentURIString
}

// DecodeLocalMedia decodes a local picture for previews: an SVG stays a
// document, anything else decodes to a still bitmap within maxEdge (0 keeps
// the full size).
func DecodeLocalMedia(path string, maxEdge int) (*MediaImage, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.Size() <= 0 || st.Size() > maxImageDownloadBytes {
		return nil, fmt.Errorf("picture size %d out of range", st.Size())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeMedia(raw, maxEdge, false)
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
	var sniff [svgSniffBytes]byte
	n, _ := f.ReadAt(sniff[:], 0)
	detected := ""
	if n > 0 {
		detected = SniffMIME(sniff[:n])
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

// imageDimensions returns the size of the image f holds, in pixels, or 0, 0
// when it cannot tell.
func imageDimensions(f *os.File, mimeType string) (int, int) {
	if vectorMIME(mimeType) {
		raw, err := io.ReadAll(io.LimitReader(f, maxSVGBytes+1))
		if err != nil {
			return 0, 0
		}
		doc, err := svgSource(raw)
		if err != nil {
			return 0, 0
		}
		return svgIntrinsicSize(doc)
	}
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

func (m *MediaManager) setUploadSizeLimit(limit int64) {
	if m != nil {
		m.uploadSizeLimit.Store(limit)
	}
}

func (m *MediaManager) uploadLimit() int64 {
	if srv := m.uploadSizeLimit.Load(); srv > 0 && srv < maxUploadBytes {
		return srv
	}
	return maxUploadBytes
}

// uploadThumbnailEdge bounds the thumbnails uploads carry, within
// Element's 800×600.
const uploadThumbnailEdge = 800

// pictureThumbnail is an encoded thumbnail to upload with a picture.
type pictureThumbnail struct {
	data          []byte
	mime          string
	width, height int
}

// makeThumbnail returns a thumbnail of the picture in raw, or nil when the
// picture is small enough to show itself, animated or a vector document,
// which a bitmap thumbnail would not show as it is.
func makeThumbnail(raw []byte) *pictureThumbnail {
	if isSVG(raw) || isAnimatedImage(raw) {
		return nil
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || max(cfg.Width, cfg.Height) <= uploadThumbnailEdge {
		return nil
	}
	rgba, err := decodeAndScaleToRGBA(raw, uploadThumbnailEdge)
	if err != nil {
		return nil
	}
	var buf bytes.Buffer
	t := &pictureThumbnail{mime: "image/jpeg", width: rgba.Bounds().Dx(), height: rgba.Bounds().Dy()}
	if rgba.Opaque() {
		err = jpeg.Encode(&buf, rgba, &jpeg.Options{Quality: 85})
	} else {
		t.mime = "image/png"
		err = png.Encode(&buf, rgba)
	}
	if err != nil || buf.Len() >= len(raw) {
		return nil
	}
	t.data = buf.Bytes()
	return t
}

// videoThumbnail reads the video at path's size and length into info and
// returns its first frame as a JPEG thumbnail, nil where the platform cannot
// decode it.
func videoThumbnail(ctx context.Context, path string, info *event.FileInfo) *pictureThumbnail {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	frame, err := core.ExtractVideoFrame(ctx, path, core.VideoFrameOptions{MaxEdge: uploadThumbnailEdge})
	if err != nil {
		return nil
	}
	info.Width, info.Height = frame.Width, frame.Height
	info.Duration = int(frame.Duration.Milliseconds())
	var buf bytes.Buffer
	if jpeg.Encode(&buf, frame.Image, &jpeg.Options{Quality: 85}) != nil {
		return nil
	}
	b := frame.Image.Bounds()
	return &pictureThumbnail{data: buf.Bytes(), mime: "image/jpeg", width: b.Dx(), height: b.Dy()}
}

// uploadThumbnail uploads t, encrypted when encrypt is true, and records it
// in info.
func (m *MediaManager) uploadThumbnail(ctx context.Context, info *event.FileInfo, t *pictureThumbnail, encrypt bool) error {
	data, contentType := t.data, t.mime
	var enc *attachment.EncryptedFile
	if encrypt {
		enc = attachment.NewEncryptedFile()
		data = bytes.Clone(t.data)
		enc.EncryptInPlace(data)
		contentType = "application/octet-stream"
	}
	resp, err := m.client.Client.UploadMedia(ctx, mautrix.ReqUploadMedia{
		ContentBytes: data,
		ContentType:  contentType,
	})
	if err != nil {
		return err
	}
	if enc != nil {
		info.ThumbnailFile = &event.EncryptedFileInfo{EncryptedFile: *enc, URL: resp.ContentURI.CUString()}
	} else {
		info.ThumbnailURL = resp.ContentURI.CUString()
	}
	info.ThumbnailInfo = &event.FileInfo{MimeType: t.mime, Width: t.width, Height: t.height, Size: len(t.data)}
	return nil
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
		return nil, ErrNotLoggedIn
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
	if limit := m.uploadLimit(); fileSize > limit {
		return nil, &UploadTooLargeError{Size: fileSize, Limit: limit}
	}

	if filename == "" {
		filename = filepath.Base(filePath)
	}
	mimeType := detectUploadMIME(f, filename, mimeHint)

	msgType := event.MsgFile
	var raw []byte
	var videoThumb *pictureThumbnail
	var extra map[string]any
	info := &event.FileInfo{
		MimeType: mimeType,
		Size:     int(fileSize),
	}
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		msgType = event.MsgImage
		info.Width, info.Height = imageDimensions(f, mimeType)
		_, _ = f.Seek(0, io.SeekStart)
		// Larger images stay without is_animated, which the spec reserves
		// for when the sender cannot tell.
		if fileSize <= maxImageDownloadBytes {
			if b, err := os.ReadFile(filePath); err == nil {
				raw = b
				info.IsAnimated = isAnimatedImage(raw)
				if !info.IsAnimated {
					extra = map[string]any{"info": map[string]any{"is_animated": false}}
				}
			}
		}
	case strings.HasPrefix(mimeType, "video/"):
		msgType = event.MsgVideo
		videoThumb = videoThumbnail(ctx, filePath, info)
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

	var thumb *pictureThumbnail
	switch {
	case videoThumb != nil:
		// No homeserver thumbnails video, so without one every client shows
		// a blank box until it downloads the whole file.
		_ = m.uploadThumbnail(ctx, info, videoThumb, encFile != nil)
	case encFile != nil && len(raw) > 0:
		// The homeserver cannot thumbnail ciphertext, so without one every
		// client downloads the whole picture to show it in the timeline.
		if t := makeThumbnail(raw); t != nil && m.uploadThumbnail(ctx, info, t, true) == nil {
			thumb = t
		}
	}

	// Pre-populate the cache the timeline reads, so the sent image renders
	// immediately.
	if len(raw) > 0 {
		ref := MediaRef{MXC: mxc, File: content.File, MIME: mimeType, Animated: &info.IsAnimated, Use: MediaInline, Size: InlineImageMaxEdge}
		shown, shownMIME := raw, mimeType
		if thumb != nil {
			ref.ThumbMXC, ref.ThumbFile = info.ThumbnailFile.URL, info.ThumbnailFile
			shown, shownMIME = thumb.data, thumb.mime
		}
		req := ref.request()
		if m.cache != nil && int64(len(shown)) <= maxAttachmentCacheBytes {
			_ = m.cache.PutMedia(context.Background(), req.diskKey, shownMIME, shown)
		}
		if mi, err := decodeMedia(shown, req.maxEdge, req.animated); err == nil {
			m.storeMem(req.memKey, mi)
		}
	}

	return &UploadedMedia{
		Content: content,
		Extra:   extra,
		MXC:     mxc,
	}, nil
}
