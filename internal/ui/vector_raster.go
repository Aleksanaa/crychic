// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"container/list"
	"context"
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/matrix"
)

const (
	// vectorRasterStep rounds raster sizes up so nearby box sizes, and
	// every view of a picture at one size, share one bitmap.
	vectorRasterStep = 64
	// vectorRasterMaxSide bounds a raster's longest side in pixels.
	vectorRasterMaxSide = 2048
	// maxVectorRasterPixels bounds the pixels the raster cache keeps.
	maxVectorRasterPixels = 32 << 20
)

// vectorRasterKey names one bitmap of an SVG picture: the picture, the
// target size in pixels (the box's longest side, rounded up), how it fits
// the box, and the color currentColor paints.
type vectorRasterKey struct {
	media  *matrix.MediaImage
	target int
	cover  bool
	ink    core.Color
}

// vectorRasters keeps SVG pictures drawn to pixels, so the timeline shows
// them as plain images: drawn once off the UI thread per picture and size,
// then shared by every view and remount, instead of replaying the
// document's paths on every draw.
type vectorRasters struct {
	mu      sync.Mutex
	order   list.List
	entries map[vectorRasterKey]*list.Element
	pixels  int
}

type vectorRasterEntry struct {
	key vectorRasterKey
	img *image.RGBA
}

func (v *vectorRasters) peek(k vectorRasterKey) *image.RGBA {
	v.mu.Lock()
	defer v.mu.Unlock()
	el, ok := v.entries[k]
	if !ok {
		return nil
	}
	v.order.MoveToFront(el)
	return el.Value.(*vectorRasterEntry).img
}

func (v *vectorRasters) put(k vectorRasterKey, img *image.RGBA) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.entries == nil {
		v.entries = make(map[vectorRasterKey]*list.Element)
	}
	if _, ok := v.entries[k]; ok {
		return
	}
	v.entries[k] = v.order.PushFront(&vectorRasterEntry{key: k, img: img})
	v.pixels += img.Rect.Dx() * img.Rect.Dy()
	for v.pixels > maxVectorRasterPixels && v.order.Len() > 1 {
		old := v.order.Remove(v.order.Back()).(*vectorRasterEntry)
		delete(v.entries, old.key)
		v.pixels -= old.img.Rect.Dx() * old.img.Rect.Dy()
	}
}

// vectorRasterTarget is the pixel size a box of w × h points asks for at
// ratio pixels a point, rounded up to vectorRasterStep.
func vectorRasterTarget(w, h core.Points, ratio float32) int {
	px := math.Ceil(float64(max(w, h)) * float64(max(ratio, 1)))
	if !(px > 0) {
		return 0
	}
	step := float64(vectorRasterStep)
	return int(min(math.Ceil(px/step)*step, vectorRasterMaxSide))
}

// vectorRasterSize is the bitmap size of doc for k: its aspect ratio kept,
// with its shorter side the target when it covers the box and its longer
// side the target when it fits inside it.
func vectorRasterSize(doc *core.SVG, k vectorRasterKey) (int, int) {
	sw, sh := doc.Size()
	if sw <= 0 || sh <= 0 {
		return k.target, k.target
	}
	w, h := float64(sw), float64(sh)
	scale := float64(k.target) / max(w, h)
	if k.cover {
		scale = float64(k.target) / min(w, h)
	}
	scale = min(scale, vectorRasterMaxSide/max(w, h))
	return max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale)))
}

// rasterize draws doc for k, or returns the bitmap drawn before.
func (v *vectorRasters) rasterize(doc *core.SVG, k vectorRasterKey) (*image.RGBA, error) {
	if img := v.peek(k); img != nil {
		return img, nil
	}
	w, h := vectorRasterSize(doc, k)
	img, err := core.RasterizeSVG(doc, w, h, k.ink)
	if err != nil {
		return nil, err
	}
	v.put(k, img)
	return img, nil
}

// vectorPixelsView shows an SVG picture as pixels drawn for its box: the
// box measures itself, the bitmap is drawn off the UI thread at that size,
// and an image shows it as spec.Fit says. Until the first bitmap is ready
// the box shows empty; when the box grows the last bitmap stays until the
// sharper one replaces it, so nothing flickers or moves.
func (a *App) vectorPixelsView(cx *core.Scope, current func() *matrix.MediaImage, doc func() *core.SVG, spec mediaViewSpec) core.Node {
	box := core.NewSignal(cx, core.Size{})
	backdrop := func() bool { return spec.Backdrop != nil && spec.Backdrop() }
	key := func() (vectorRasterKey, bool) {
		mi, b := current(), box.Get()
		if mi == nil || doc() == nil {
			return vectorRasterKey{}, false
		}
		target := vectorRasterTarget(b.Width, b.Height, cx.Env().PixelRatio())
		if target <= 0 {
			return vectorRasterKey{}, false
		}
		ink := a.palette().Text
		if backdrop() {
			ink = vectorInk
		}
		return vectorRasterKey{media: mi, target: target, cover: spec.Fit == core.Cover, ink: ink}, true
	}
	pixels := core.NewResource(cx, key, func(_ context.Context, k vectorRasterKey, _ core.ResourceInfo) (*image.RGBA, error) {
		d, _ := a.vectors.peek(k.media)
		if d == nil {
			return nil, nil
		}
		return a.rasters.rasterize(d, k)
	})
	source := func() core.ImageSource {
		// A bitmap drawn before shows at once, with no frame of empty box.
		if k, ok := key(); ok {
			if img := a.rasters.peek(k); img != nil {
				return core.ImageSource{Pixels: img, Version: 1, Frozen: true}
			}
		}
		if img, ok := pixels.Get(); ok && img != nil {
			return core.ImageSource{Pixels: img, Version: 1, Frozen: true}
		}
		return core.ImageSource{}
	}
	style := func() core.Style {
		st := spec.Style
		if backdrop() {
			st.Background = vectorBoard
		}
		return st
	}
	return core.View{
		StyleFunc: style,
		OnLayout: func(b core.Bounds) {
			if b.Size != box.GetUntracked() {
				box.Set(b.Size)
			}
		},
		Children: []core.Node{
			core.Image{
				SourceFunc: source,
				ResizeMode: spec.Fit,
				Style:      fillBox,
			},
		},
	}
}
