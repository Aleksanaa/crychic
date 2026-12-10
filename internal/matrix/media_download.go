// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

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
