// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/attachment"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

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
	return decodeMedia(raw, maxEdge, false, true)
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
	mxc, file, err := m.uploadBytes(ctx, t.data, t.mime, encrypt)
	if err != nil {
		return err
	}
	if file != nil {
		info.ThumbnailFile = file
	} else {
		info.ThumbnailURL = mxc
	}
	info.ThumbnailInfo = &event.FileInfo{MimeType: t.mime, Width: t.width, Height: t.height, Size: len(t.data)}
	return nil
}

// uploadBytes uploads data, encrypted when encrypt is true, and returns its
// URI, plus the decryption info when encrypted.
func (m *MediaManager) uploadBytes(ctx context.Context, data []byte, mime string, encrypt bool) (id.ContentURIString, *event.EncryptedFileInfo, error) {
	contentType := mime
	var enc *attachment.EncryptedFile
	if encrypt {
		enc = attachment.NewEncryptedFile()
		data = bytes.Clone(data)
		enc.EncryptInPlace(data)
		contentType = "application/octet-stream"
	}
	resp, err := m.client.UploadMedia(ctx, &mautrix.ReqUploadMedia{
		ContentBytes: data,
		ContentType:  contentType,
	})
	if err != nil {
		return "", nil, err
	}
	mxc := resp.ContentURI.CUString()
	if enc == nil {
		return mxc, nil, nil
	}
	return mxc, &event.EncryptedFileInfo{EncryptedFile: *enc, URL: mxc}, nil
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
	if m == nil || m.client == nil {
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

	resp, err := m.client.UploadMedia(ctx, &mautrix.ReqUploadMedia{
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
		if mi, err := decodeMedia(shown, req.maxEdge, req.animated, req.pixels); err == nil {
			m.storeMem(req.memKey, mi)
		}
	}

	return &UploadedMedia{
		Content: content,
		Extra:   extra,
		MXC:     mxc,
	}, nil
}
