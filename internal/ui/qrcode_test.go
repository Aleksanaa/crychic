// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/color"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func TestEncodeQRRoundTripsBinary(t *testing.T) {
	// Matrix verification payloads are binary: header, mode, keys and secret.
	data := append([]byte("MATRIX\x02\x02\x00\x24"), make([]byte, 64+16)...)
	for i := range data[10:] {
		data[10+i] = byte(i*37 + 200)
	}
	code, err := encodeQR(data)
	if err != nil {
		t.Fatal(err)
	}

	const scale, quiet = 4, 4
	n := code.GetWidth()
	side := (n + 2*quiet) * scale
	img := image.NewGray(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = 0xff
	}
	for y := range n {
		for x := range n {
			if !code.Get(x, y) {
				continue
			}
			for dy := range scale {
				for dx := range scale {
					img.SetGray((x+quiet)*scale+dx, (y+quiet)*scale+dy, color.Gray{})
				}
			}
		}
	}
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	res, err := qrcode.NewQRCodeReader().Decode(bmp, map[gozxing.DecodeHintType]any{
		gozxing.DecodeHintType_CHARACTER_SET: "ISO-8859-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []byte
	for _, r := range res.GetText() {
		got = append(got, byte(r))
	}
	if !bytes.Equal(got, data) {
		t.Fatalf("decoded %x, want %x", got, data)
	}
}
