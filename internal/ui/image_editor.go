// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"os"

	_ "golang.org/x/image/webp"
)

type editorTool uint8

const (
	editorToolNone editorTool = iota
	editorToolDraw
	editorToolCrop
)

type editorColorSwatch struct {
	Name string
	Hex  uint32
	RGBA color.RGBA
}

var editorColorSwatches = []editorColorSwatch{
	{Name: "Red", Hex: 0xf38ba8, RGBA: color.RGBA{R: 0xf3, G: 0x8b, B: 0xa8, A: 0xff}},
	{Name: "Yellow", Hex: 0xf9e2af, RGBA: color.RGBA{R: 0xf9, G: 0xe2, B: 0xaf, A: 0xff}},
	{Name: "Green", Hex: 0xa6e3a1, RGBA: color.RGBA{R: 0xa6, G: 0xe3, B: 0xa1, A: 0xff}},
	{Name: "Blue", Hex: 0x89b4fa, RGBA: color.RGBA{R: 0x89, G: 0xb4, B: 0xfa, A: 0xff}},
	{Name: "White", Hex: 0xffffff, RGBA: color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}},
	{Name: "Black", Hex: 0x11111b, RGBA: color.RGBA{R: 0x11, G: 0x11, B: 0x1b, A: 0xff}},
}

func decodeLocalImageRGBA(path string) (*image.RGBA, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst, nil
}

func encodeRGBAPNG(img *image.RGBA) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func cloneRGBA(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	if b.Min.X == 0 && b.Min.Y == 0 && len(dst.Pix) == len(src.Pix) && dst.Stride == src.Stride {
		copy(dst.Pix, src.Pix)
		return dst
	}
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func rotateRGBA90CW(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := dst.PixOffset(h-1-y, x)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func rotateRGBA90CCW(src *image.RGBA) *image.RGBA {
	if src == nil {
		return nil
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, h, w))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := dst.PixOffset(y, w-1-x)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func cropRGBA(src *image.RGBA, r image.Rectangle) *image.RGBA {
	if src == nil {
		return nil
	}
	clamped := r.Canon().Intersect(src.Bounds())
	if clamped.Dx() < 2 || clamped.Dy() < 2 {
		return cloneRGBA(src)
	}
	dst := image.NewRGBA(image.Rect(0, 0, clamped.Dx(), clamped.Dy()))
	draw.Draw(dst, dst.Bounds(), src, clamped.Min, draw.Src)
	return dst
}

func stampDisc(img *image.RGBA, cx, cy int, col color.RGBA, radius int) {
	if radius < 1 {
		radius = 1
	}
	b := img.Bounds()
	r2 := radius * radius
	minX := max(b.Min.X, cx-radius)
	maxX := min(b.Max.X-1, cx+radius)
	minY := max(b.Min.Y, cy-radius)
	maxY := min(b.Max.Y-1, cy+radius)
	for y := minY; y <= maxY; y++ {
		dy := y - cy
		for x := minX; x <= maxX; x++ {
			dx := x - cx
			if dx*dx+dy*dy <= r2 {
				o := img.PixOffset(x, y)
				img.Pix[o] = col.R
				img.Pix[o+1] = col.G
				img.Pix[o+2] = col.B
				img.Pix[o+3] = col.A
			}
		}
	}
}

func drawBrushSegment(img *image.RGBA, x0, y0, x1, y1 int, col color.RGBA, radius int) {
	if img == nil {
		return
	}
	if radius < 1 {
		radius = 1
	}
	dx := float64(x1 - x0)
	dy := float64(y1 - y0)
	dist := math.Hypot(dx, dy)
	step := math.Max(1, float64(radius)*0.45)
	steps := int(math.Ceil(dist / step))
	if steps < 1 {
		stampDisc(img, x0, y0, col, radius)
		return
	}
	for i := 0; i <= steps; i++ {
		t := float64(i) / float64(steps)
		px := int(math.Round(float64(x0) + dx*t))
		py := int(math.Round(float64(y0) + dy*t))
		stampDisc(img, px, py, col, radius)
	}
}

// fitImageRect computes the exact rendered rectangle (x, y, w, h) of an image
// drawn with core.Contain inside a stage of size (stageW, stageH) with pad.
func fitImageRect(stageW, stageH float32, imgW, imgH int, pad float32) (rx, ry, rw, rh float32) {
	availW := stageW - pad*2
	availH := stageH - pad*2
	if availW <= 0 || availH <= 0 || imgW <= 0 || imgH <= 0 {
		return pad, pad, 0, 0
	}
	scaleX := availW / float32(imgW)
	scaleY := availH / float32(imgH)
	scale := scaleX
	if scaleY < scale {
		scale = scaleY
	}
	rw = float32(imgW) * scale
	rh = float32(imgH) * scale
	rx = pad + (availW-rw)/2
	ry = pad + (availH-rh)/2
	return rx, ry, rw, rh
}

func stagePointToImagePixel(px, py, rx, ry, rw, rh float32, imgW, imgH int) (int, int) {
	if rw <= 0 || rh <= 0 || imgW <= 0 || imgH <= 0 {
		return 0, 0
	}
	fx := (px - rx) / rw
	fy := (py - ry) / rh
	if fx < 0 {
		fx = 0
	} else if fx > 1 {
		fx = 1
	}
	if fy < 0 {
		fy = 0
	} else if fy > 1 {
		fy = 1
	}
	ix := int(math.Round(float64(fx) * float64(imgW-1)))
	iy := int(math.Round(float64(fy) * float64(imgH-1)))
	return ix, iy
}

// unzoomStagePoint maps a stage-local pointer coordinate (sx, sy) back into
// unzoomed stage coordinates by inverting the center-anchored (scale, tx, ty)
// transform applied to the image container.
func unzoomStagePoint(sx, sy, stageW, stageH, scale, tx, ty float32) (ux, uy float32) {
	if scale <= 0 {
		scale = 1
	}
	cx := stageW / 2
	cy := stageH / 2
	ux = cx + (sx-cx-tx)/scale
	uy = cy + (sy-cy-ty)/scale
	return ux, uy
}
