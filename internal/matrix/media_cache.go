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
)

type mediaFetchResult struct {
	data     []byte
	mimeType string
	status   int
	noStore  bool
	backoff  time.Duration
}

// fetchMediaURL downloads reqURL into memory. expectedSize and
// onProgress serve the file-download path (Content-Length mostly
// unknown); pass 0 and nil for plain media fetches.
func (m *MediaManager) fetchMediaURL(ctx context.Context, client *http.Client, reqURL, token string, maxBytes, expectedSize int64, onProgress func(downloaded, total int64)) mediaFetchResult {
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

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	var buf bytes.Buffer
	if total > 0 && total <= maxBytes {
		buf.Grow(int(total))
	}
	counter := &progressWriter{w: &buf, total: max(total, 0), onProgress: onProgress}
	if _, err := io.Copy(counter, io.LimitReader(resp.Body, maxBytes)); err != nil || counter.written == 0 {
		return mediaFetchResult{status: resp.StatusCode, backoff: transientBackoff}
	}
	counter.finish()
	data := buf.Bytes()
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
		if d, ok := parseRetryAfter(retryAfterHeader); ok {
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

// parseRetryAfter parses a Retry-After header value, either delay-seconds
// or an HTTP-date, per RFC 9110 section 10.2.3.
func parseRetryAfter(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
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
		return areaScale(toRGBA(img), dstW, dstH), nil
	}
	return toRGBA(img), nil
}

func toRGBA(img image.Image) *image.RGBA {
	if rgba, ok := img.(*image.RGBA); ok {
		return rgba
	}
	b := img.Bounds()
	rgba := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Rect, img, b.Min, draw.Src)
	return rgba
}

// areaScale downsizes by exact area averaging: each output pixel is the
// coverage-weighted mean of the source pixels under it, so fine lines and
// text do not alias at any ratio. xdraw.BiLinear would allocate a float64
// buffer of dstW×srcH×32 bytes, 35 MB per 800×800 JPEG on macOS; this
// keeps one row accumulator. Premultiplied channels average correctly.
func areaScale(src *image.RGBA, dw, dh int) *image.RGBA {
	sw, sh := src.Rect.Dx(), src.Rect.Dy()
	// In units where a source pixel spans dw (dh) and an output pixel spans
	// sw (sh), every overlap is an integer weight and each output sums to sw×sh.
	type tap struct{ src, w int }
	cols := make([][]tap, dw)
	for x := range dw {
		lo, hi := x*sw, (x+1)*sw
		for i := lo / dw; i*dw < hi; i++ {
			cols[x] = append(cols[x], tap{i, min(hi, (i+1)*dw) - max(lo, i*dw)})
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	acc := make([]uint64, 4*dw)
	total := uint64(sw) * uint64(sh)
	for y := range dh {
		clear(acc)
		lo, hi := y*sh, (y+1)*sh
		for j := lo / dh; j*dh < hi; j++ {
			wy := uint64(min(hi, (j+1)*dh) - max(lo, j*dh))
			row := src.Pix[src.PixOffset(src.Rect.Min.X, src.Rect.Min.Y+j):]
			for x, taps := range cols {
				for _, t := range taps {
					w := wy * uint64(t.w)
					p := row[4*t.src : 4*t.src+4]
					acc[4*x] += uint64(p[0]) * w
					acc[4*x+1] += uint64(p[1]) * w
					acc[4*x+2] += uint64(p[2]) * w
					acc[4*x+3] += uint64(p[3]) * w
				}
			}
		}
		out := dst.Pix[y*dst.Stride:]
		for i, v := range acc {
			out[i] = uint8((v + total/2) / total)
		}
	}
	return dst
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
