// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image/gif"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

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
	// pixels decodes a still picture to RGBA, for a use that needs its
	// pixels rather than showing it as an image.
	pixels bool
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
	return m.memGetLocked(key)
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
		req := imageRequest(ref.MXC, ref.File, ref.Size, false)
		req.pixels = true
		return req
	case MediaOriginal:
		req := originalRequest(ref.MXC, ref.File)
		req.pixels = true
		return req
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
