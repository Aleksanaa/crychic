// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func makeTestGIF(t *testing.T, frames int) []byte {
	t.Helper()
	pal := color.Palette{color.Black, color.White}
	g := &gif.GIF{}
	for i := 0; i < frames; i++ {
		img := image.NewPaletted(image.Rect(0, 0, 2, 2), pal)
		img.SetColorIndex(0, 0, uint8(i%2))
		g.Image = append(g.Image, img)
		g.Delay = append(g.Delay, 10)
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, g); err != nil {
		t.Fatalf("gif.EncodeAll: %v", err)
	}
	return buf.Bytes()
}

func TestIsAnimatedImage(t *testing.T) {
	if !isAnimatedImage(makeTestGIF(t, 2)) {
		t.Fatal("expected 2-frame GIF to be detected as animated")
	}
	if isAnimatedImage(makeTestGIF(t, 1)) {
		t.Fatal("expected 1-frame GIF not to be detected as animated")
	}

	// Minimal WebP VP8X header with animation flag (bit 0x02) set vs unset.
	animWebP := make([]byte, 30)
	copy(animWebP[0:4], "RIFF")
	copy(animWebP[8:12], "WEBP")
	copy(animWebP[12:16], "VP8X")
	animWebP[20] = 0x02
	if !isAnimatedImage(animWebP) {
		t.Fatal("expected VP8X animated WebP to be detected as animated")
	}
	animWebP[20] = 0x00
	if isAnimatedImage(animWebP) {
		t.Fatal("expected VP8X static WebP not to be detected as animated")
	}

	makePNG := func(numFrames uint32, withACTL bool) []byte {
		var buf bytes.Buffer
		buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
		writeChunk := func(typ string, payload []byte) {
			var hdr [8]byte
			binary.BigEndian.PutUint32(hdr[:4], uint32(len(payload)))
			copy(hdr[4:8], typ)
			buf.Write(hdr[:])
			buf.Write(payload)
			buf.Write([]byte{0, 0, 0, 0})
		}
		writeChunk("IHDR", make([]byte, 13))
		if withACTL {
			var actl [8]byte
			binary.BigEndian.PutUint32(actl[0:4], numFrames)
			writeChunk("acTL", actl[:])
		}
		writeChunk("IDAT", []byte{0})
		writeChunk("IEND", nil)
		return buf.Bytes()
	}
	if !isAnimatedImage(makePNG(2, true)) {
		t.Fatal("expected 2-frame APNG to be detected as animated")
	}
	if isAnimatedImage(makePNG(1, true)) {
		t.Fatal("expected 1-frame APNG not to be detected as animated")
	}
	if isAnimatedImage(makePNG(0, false)) {
		t.Fatal("expected static PNG not to be detected as animated")
	}
}

func TestMediaManagerPeekAnimatedAndStatic(t *testing.T) {
	mm := NewMediaManager(nil, nil)
	mxc := id.ContentURIString("mxc://example.org/anim1")
	raw := makeTestGIF(t, 2)
	mm.storeMem(mediaMemKey(mxc, 64), &MediaImage{Animated: raw})

	got := mm.Peek(MediaRef{MXC: mxc, Use: MediaEmoji, Size: 64})
	if got == nil || !bytes.Equal(got.Animated, raw) || got.RGBA != nil {
		t.Fatalf("Peek = %+v, want animated bytes", got)
	}
}

// newServedMediaManager returns a logged-in MediaManager whose homeserver is
// handler.
// fakeMediaSession is a mediaSession backed by a plain mautrix client,
// standing in for the hicli-backed session in media tests.
type fakeMediaSession struct {
	cli *mautrix.Client
}

func (f *fakeMediaSession) Session() (baseURL, token string, ok bool) {
	if f.cli == nil || f.cli.HomeserverURL == nil || f.cli.AccessToken == "" {
		return "", "", false
	}
	return f.cli.HomeserverURL.String(), f.cli.AccessToken, true
}

func (f *fakeMediaSession) UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	return f.cli.UploadMedia(ctx, *req)
}

func newServedMediaManager(t *testing.T, handler http.HandlerFunc) *MediaManager {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return NewMediaManager(&fakeMediaSession{cli: cli}, nil)
}

func TestUploadMediaSerializesIsAnimated(t *testing.T) {
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/u"}`))
	})
	upload := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		up, err := mm.UploadMedia(context.Background(), path, name, "", false, nil)
		if err != nil {
			t.Fatal(err)
		}
		out, err := json.Marshal(&event.Content{Parsed: up.Content, Raw: up.Extra})
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	if out := upload("still.png", encodeTestPNG(t, 4, 4)); !strings.Contains(out, `"is_animated":false`) || !strings.Contains(out, `"mimetype":"image/png"`) {
		t.Fatalf("static image content = %s, want info with is_animated false", out)
	}
	if out := upload("anim.gif", makeTestGIF(t, 2)); !strings.Contains(out, `"is_animated":true`) {
		t.Fatalf("animated image content = %s, want is_animated true", out)
	}
}

func encodeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestFetchFallsBackToDownloadWhenThumbnailUnsupported(t *testing.T) {
	raw := encodeTestPNG(t, 200, 100)
	var paths []string
	var mu sync.Mutex
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if strings.Contains(r.URL.Path, "/thumbnail/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = w.Write(raw)
	})

	avatar := MediaRef{MXC: "mxc://example.org/a", Use: MediaAvatar, Size: 96}
	mi, err := mm.Fetch(context.Background(), avatar)
	if err != nil {
		t.Fatal(err)
	}
	if mi.Still == nil || mi.RGBA != nil {
		t.Fatalf("avatar = %d still bytes, RGBA %v; want still bytes", len(mi.Still), mi.RGBA != nil)
	}
	want := []string{"/_matrix/client/v1/media/thumbnail/example.org/a", "/_matrix/client/v1/media/download/example.org/a"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want %v", paths, want)
	}
	if mm.Peek(avatar) != mi {
		t.Fatal("Fetch did not keep the avatar in L1")
	}
}

func TestFetchMissingMediaDownloadsOnceThenBacksOff(t *testing.T) {
	var requests atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	ctx := context.Background()
	gone := MediaRef{MXC: "mxc://example.org/gone", Use: MediaInline, Size: 720}
	if _, err := mm.Fetch(ctx, gone); err == nil {
		t.Fatal("Fetch of missing media succeeded")
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("requests = %d, want thumbnail and download", n)
	}
	if _, err := mm.Fetch(ctx, gone); !errors.Is(err, errMediaBackoff) {
		t.Fatalf("second Fetch err = %v, want backoff", err)
	}
	if n := requests.Load(); n != 2 {
		t.Fatalf("requests = %d after backoff, want 2", n)
	}
}

func TestFetchUnreachableRemoteSkipsDownload(t *testing.T) {
	var requests atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	if _, err := mm.Fetch(context.Background(), MediaRef{MXC: "mxc://down.example/x", Use: MediaAvatar, Size: 96}); err == nil {
		t.Fatal("Fetch through an unreachable remote succeeded")
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 (no download after a 502 thumbnail)", n)
	}
}

func TestFetchAnimatedInlineImageSharesOneOriginalDownload(t *testing.T) {
	raw := makeTestGIF(t, 2)
	var requests atomic.Int32
	release := make(chan struct{})
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if !strings.Contains(r.URL.Path, "/download/") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		<-release
		_, _ = w.Write(raw)
	})

	anim := MediaRef{MXC: "mxc://example.org/anim", MIME: "image/gif", Use: MediaInline, Size: 64}
	const callers = 4
	results := make(chan *MediaImage, callers)
	for range callers {
		go func() {
			mi, err := mm.Fetch(context.Background(), anim)
			if err != nil {
				t.Error(err)
			}
			results <- mi
		}()
	}
	close(release)
	for range callers {
		if mi := <-results; mi == nil || !bytes.Equal(mi.Animated, raw) {
			t.Fatalf("Fetch = %+v, want the animated bytes", mi)
		}
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 shared download", n)
	}
	if mm.Peek(anim) == nil {
		t.Fatal("Fetch did not keep the result in L1")
	}
}

func TestMediaRefChoosesSourceAndRetention(t *testing.T) {
	const mxc = id.ContentURIString("mxc://example.org/p")
	tests := []struct {
		name     string
		ref      MediaRef
		source   mediaSource
		animated bool
		keep     bool
	}{
		{"static inline", MediaRef{MXC: mxc, MIME: "image/png", Use: MediaInline, Size: 720}, sourceThumbnailScale, false, true},
		{"animated inline", MediaRef{MXC: mxc, MIME: "image/gif", Use: MediaInline, Size: 720}, sourceOriginal, true, true},
		{"static gif per is_animated", MediaRef{MXC: mxc, MIME: "image/gif", Animated: new(false), Use: MediaInline, Size: 720}, sourceThumbnailScale, false, true},
		{"apng per is_animated", MediaRef{MXC: mxc, MIME: "image/png", Animated: new(true), Use: MediaInline, Size: 720}, sourceOriginal, true, true},
		{"encrypted inline", MediaRef{MXC: mxc, File: &event.EncryptedFileInfo{}, Use: MediaInline, Size: 720}, sourceOriginal, false, true},
		{"emoji", MediaRef{MXC: mxc, MIME: "image/png", Use: MediaEmoji, Size: 64}, sourceOriginal, true, true},
		{"avatar", MediaRef{MXC: mxc, Use: MediaAvatar, Size: 96}, sourceThumbnailCrop, false, true},
		{"preview", MediaRef{MXC: mxc, Use: MediaPreview, Size: 1600}, sourceThumbnailScale, false, false},
		{"original", MediaRef{MXC: mxc, Use: MediaOriginal}, sourceOriginal, false, false},
	}
	for _, tc := range tests {
		req := tc.ref.request()
		if req.source != tc.source || req.animated != tc.animated || req.keep != tc.keep {
			t.Errorf("%s: source=%d animated=%v keep=%v, want %d %v %v", tc.name, req.source, req.animated, req.keep, tc.source, tc.animated, tc.keep)
		}
	}

	const thumb = id.ContentURIString("mxc://example.org/t")
	enc := &event.EncryptedFileInfo{}
	withThumb := MediaRef{MXC: mxc, File: enc, MIME: "image/jpeg", Use: MediaInline, Size: 720, ThumbMXC: thumb, ThumbFile: enc}
	if req := withThumb.request(); req.mxc != thumb {
		t.Errorf("encrypted inline with a thumbnail fetches %q, want the thumbnail", req.mxc)
	}
	animated := withThumb
	animated.MIME = "image/gif"
	if req := animated.request(); req.mxc != mxc {
		t.Errorf("animated encrypted inline fetches %q, want the upload, as thumbnails drop animation", req.mxc)
	}
	preview := withThumb
	preview.Use = MediaPreview
	if req := preview.request(); req.mxc != mxc {
		t.Errorf("encrypted preview fetches %q, want the upload", req.mxc)
	}
}

func TestDecodeRefusesPicturesOverTheAreaLimit(t *testing.T) {
	// A PNG header declares its size, so a huge one costs a few bytes.
	huge := encodeTestPNG(t, 1, 1)
	binary.BigEndian.PutUint32(huge[16:], 20000)
	binary.BigEndian.PutUint32(huge[20:], 20000)
	binary.BigEndian.PutUint32(huge[29:], crc32.ChecksumIEEE(huge[12:29]))
	if _, err := decodeAndScaleToRGBA(huge, 720); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("decode of a 20000x20000 header err = %v, want ErrImageTooLarge", err)
	}
	if _, err := decodeAndScaleToRGBA(encodeTestPNG(t, 64, 32), 720); err != nil {
		t.Fatalf("decode of a small picture: %v", err)
	}
}

func TestDecodeScalesDownKeepingColorAndAspect(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	for i := range src.Pix {
		src.Pix[i] = [4]byte{0x20, 0x80, 0xc0, 0xff}[i%4]
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, src); err != nil {
		t.Fatal(err)
	}
	got, err := decodeAndScaleToRGBA(buf.Bytes(), 720)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rect.Dx() != 720 || got.Rect.Dy() != 360 {
		t.Fatalf("scaled to %v, want 720x360", got.Rect)
	}
	if c := got.RGBAAt(400, 200); c != (color.RGBA{0x20, 0x80, 0xc0, 0xff}) {
		t.Fatalf("pixel = %v, want the source color", c)
	}
}

func TestAreaScaleAveragesFineDetail(t *testing.T) {
	// One-pixel black and white columns at a ratio between 1 and 2, where
	// point-sampling scalers alias into stripes.
	src := image.NewRGBA(image.Rect(0, 0, 1401, 3))
	for y := range 3 {
		for x := range 1401 {
			if x%2 == 0 {
				src.SetRGBA(x, y, color.RGBA{0xff, 0xff, 0xff, 0xff})
			} else {
				src.SetRGBA(x, y, color.RGBA{0, 0, 0, 0xff})
			}
		}
	}
	got := areaScale(src, 720, 2)
	for x := range 720 {
		if v := got.RGBAAt(x, 1).R; v < 0x60 || v > 0xa0 {
			t.Fatalf("column %d = %d, want mid gray", x, v)
		}
	}
}

func TestMakeThumbnail(t *testing.T) {
	// Noise, so the PNG is as large as a photo's.
	photo := image.NewRGBA(image.Rect(0, 0, 1600, 1200))
	rng := rand.New(rand.NewPCG(1, 2))
	for i := range photo.Pix {
		photo.Pix[i] = byte(rng.Uint32())
		if i%4 == 3 {
			photo.Pix[i] = 0xff
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, photo); err != nil {
		t.Fatal(err)
	}
	thumb := makeThumbnail(buf.Bytes())
	if thumb == nil || thumb.mime != "image/jpeg" || thumb.width != 800 || thumb.height != 600 {
		t.Fatalf("thumbnail of an opaque 1600x1200 photo = %+v, want an 800x600 JPEG", thumb)
	}
	if cfg, format, err := image.DecodeConfig(bytes.NewReader(thumb.data)); err != nil || format != "jpeg" || cfg.Width != 800 {
		t.Fatalf("thumbnail decodes as %v %q %v", cfg, format, err)
	}
	if makeThumbnail(encodeTestPNG(t, 640, 480)) != nil {
		t.Fatal("thumbnail made for a picture that fits the thumbnail size")
	}
	if makeThumbnail(makeTestGIF(t, 2)) != nil {
		t.Fatal("thumbnail made for an animation")
	}
}

func TestUploadThumbnailPlainAndEncrypted(t *testing.T) {
	var types []string
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		types = append(types, r.Header.Get("Content-Type"))
		_, _ = w.Write([]byte(`{"content_uri":"mxc://example.org/thumb"}`))
	})
	thumb := &pictureThumbnail{data: []byte("jpeg"), mime: "image/jpeg", width: 8, height: 6}
	var plain, encrypted event.FileInfo
	if err := mm.uploadThumbnail(context.Background(), &plain, thumb, false); err != nil {
		t.Fatal(err)
	}
	if plain.ThumbnailURL != "mxc://example.org/thumb" || plain.ThumbnailFile != nil || plain.ThumbnailInfo.Width != 8 {
		t.Errorf("plain thumbnail info = %+v", plain)
	}
	if err := mm.uploadThumbnail(context.Background(), &encrypted, thumb, true); err != nil {
		t.Fatal(err)
	}
	if encrypted.ThumbnailFile == nil || encrypted.ThumbnailFile.URL != "mxc://example.org/thumb" || encrypted.ThumbnailURL != "" {
		t.Errorf("encrypted thumbnail info = %+v", encrypted)
	}
	if len(types) != 2 || types[0] != "image/jpeg" || types[1] != "application/octet-stream" {
		t.Errorf("uploaded content types %v", types)
	}
}
