// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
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

	got := mm.PeekMediaImage(mxc, 64)
	if got == nil || !bytes.Equal(got.Animated, raw) || got.RGBA != nil {
		t.Fatalf("PeekMediaImage = %+v, want animated bytes", got)
	}
}

// newServedMediaManager returns a logged-in MediaManager whose homeserver is
// handler.
func newServedMediaManager(t *testing.T, handler http.HandlerFunc) *MediaManager {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	return NewMediaManager(&hicli.HiClient{Client: cli, Account: &database.Account{}}, nil)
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

	img, err := mm.FetchAvatar(context.Background(), "mxc://example.org/a", 96)
	if err != nil {
		t.Fatal(err)
	}
	if b := img.Bounds(); b.Dx() != 96 || b.Dy() != 48 {
		t.Fatalf("avatar size = %dx%d, want 96x48", b.Dx(), b.Dy())
	}
	want := []string{"/_matrix/client/v1/media/thumbnail/example.org/a", "/_matrix/client/v1/media/download/example.org/a"}
	if strings.Join(paths, ",") != strings.Join(want, ",") {
		t.Fatalf("requests = %v, want %v", paths, want)
	}
	if mm.PeekAvatar("mxc://example.org/a", 96) != img {
		t.Fatal("FetchAvatar did not keep the avatar in L1")
	}
}

func TestFetchMissingMediaBacksOffWithoutDownload(t *testing.T) {
	var requests atomic.Int32
	mm := newServedMediaManager(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusNotFound)
	})
	ctx := context.Background()
	if _, err := mm.FetchImage(ctx, "mxc://example.org/gone", nil, 720); err == nil {
		t.Fatal("FetchImage of missing media succeeded")
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 (no download after a 404 thumbnail)", n)
	}
	if _, err := mm.FetchImage(ctx, "mxc://example.org/gone", nil, 720); !errors.Is(err, errMediaBackoff) {
		t.Fatalf("second FetchImage err = %v, want backoff", err)
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d after backoff, want 1", n)
	}
}

func TestFetchMediaImageKeepsAnimationAndSharesOneDownload(t *testing.T) {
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

	const callers = 4
	results := make(chan *MediaImage, callers)
	for range callers {
		go func() {
			mi, err := mm.FetchMediaImage(context.Background(), "mxc://example.org/anim", nil, 64)
			if err != nil {
				t.Error(err)
			}
			results <- mi
		}()
	}
	close(release)
	for range callers {
		if mi := <-results; mi == nil || !bytes.Equal(mi.Animated, raw) {
			t.Fatalf("FetchMediaImage = %+v, want the animated bytes", mi)
		}
	}
	if n := requests.Load(); n != 1 {
		t.Fatalf("requests = %d, want 1 shared download", n)
	}
	if mm.PeekMediaImage("mxc://example.org/anim", 64) == nil {
		t.Fatal("FetchMediaImage did not keep the result in L1")
	}
}
