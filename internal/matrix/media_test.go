// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"testing"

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
	mm.storeMemAnim(mediaMemKey(mxc, 64), raw)

	got := mm.PeekMediaImage(mxc, 64)
	if got == nil || !bytes.Equal(got.Animated, raw) || got.RGBA != nil {
		t.Fatalf("PeekMediaImage = %+v, want animated bytes", got)
	}
}
