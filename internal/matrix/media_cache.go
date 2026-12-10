// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	xdraw "golang.org/x/image/draw"
)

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
