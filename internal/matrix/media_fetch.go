// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"net/http"
	"net/url"
	"time"

	"maunium.net/go/mautrix/id"
)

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
	if mi := m.memGetLocked(req.memKey); mi != nil {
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
	m.mu.Unlock()

	ch := m.group.DoChan(req.memKey, func() (any, error) {
		// Another fetch may have landed between the checks above and this
		// call becoming the leader; re-check under the lock.
		m.mu.Lock()
		if mi := m.memGetLocked(req.memKey); mi != nil {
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
		m.mu.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), req.timeout)
		defer cancel()
		mi, err := m.load(ctx, req)
		if err == nil && req.keep {
			m.storeMem(req.memKey, mi)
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
// picture also waits for largeDecodeSem's. A still picture whose pixels
// the request does not need stays bytes, for the UI to decode at the size
// it shows it.
func (m *MediaManager) decodeBounded(ctx context.Context, data []byte, req mediaRequest) (*MediaImage, error) {
	if !req.pixels {
		return decodeMedia(data, req.maxEdge, req.animated, false)
	}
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
	return decodeMedia(data, req.maxEdge, req.animated, true)
}

// decodeMedia turns fetched bytes into a MediaImage. An SVG stays a
// document. With animated set, an animated image stays as bytes for native
// playback. A still picture stays bytes too, unless pixels is set: then it
// decodes to a bitmap within maxEdge (0 keeps the full size).
func decodeMedia(data []byte, maxEdge int, animated, pixels bool) (*MediaImage, error) {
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
	if !pixels {
		return &MediaImage{Still: data}, nil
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
	if m.client == nil {
		return "", "", false
	}
	return m.client.Session()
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
		return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes, 0, nil)
	}
	method := "scale"
	if req.source == sourceThumbnailCrop {
		method = "crop"
	}
	thumbURL := fmt.Sprintf("%s?width=%d&height=%d&method=%s", mediaEndpoint(baseURL, "thumbnail", parsed), req.maxEdge, req.maxEdge, method)
	res := m.fetchMediaURL(ctx, client, thumbURL, token, req.maxBytes, 0, nil)
	if len(res.data) > 0 {
		return res
	}
	if !downloadAfterThumbnail(res.status) {
		return res
	}
	return m.fetchMediaURL(ctx, client, dlURL, token, req.maxBytes, 0, nil)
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
