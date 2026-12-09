// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"

	"github.com/nsgo-dev/nsgo/core"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

// inlineImageMaxEdge bounds timeline pictures. Attachment tiles and the
// lightbox reuse these pixels while their own size loads.
const inlineImageMaxEdge = matrix.InlineImageMaxEdge

// messageMediaRef names the picture an image or sticker message shows.
func messageMediaRef(m *state.Message, size int) matrix.MediaRef {
	use := matrix.MediaInline
	if m.IsSticker {
		use = matrix.MediaEmoji
	}
	return matrix.MediaRef{MXC: m.MediaMXC, File: m.MediaFile, MIME: m.MediaMime, Use: use, Size: size}
}

// fetchedMedia is a fetched picture with the ref it answers, since a
// resource keeps its last value after its source changes.
type fetchedMedia struct {
	ref   matrix.MediaRef
	media *matrix.MediaImage
}

// mediaHandle tracks one picture through the shared media cache: the cached
// picture at once on the first frame, else a fetch.
type mediaHandle struct {
	a        *App
	ref      func() matrix.MediaRef
	fallback func() matrix.MediaRef
	res      *core.Resource[fetchedMedia]
}

// trackMedia tracks the picture ref names. fallback, when set, names an
// already-cached picture good enough to show instead, so ref is not fetched
// while it is cached.
func (a *App) trackMedia(cx *core.Scope, ref, fallback func() matrix.MediaRef) *mediaHandle {
	h := &mediaHandle{a: a, ref: ref, fallback: fallback}
	h.res = core.NewResource(
		cx,
		func() (matrix.MediaRef, bool) {
			r := ref()
			if r.MXC == "" || a.matrix == nil || h.cached() != nil {
				return matrix.MediaRef{}, false
			}
			return r, true
		},
		func(ctx context.Context, r matrix.MediaRef, _ core.ResourceInfo) (fetchedMedia, error) {
			mi, err := a.matrix.Media().Fetch(ctx, r)
			return fetchedMedia{ref: r, media: mi}, err
		},
	)
	return h
}

func (h *mediaHandle) cached() *matrix.MediaImage {
	if h.a.matrix == nil {
		return nil
	}
	media := h.a.matrix.Media()
	if mi := media.Peek(h.ref()); mi != nil {
		return mi
	}
	if h.fallback != nil {
		return media.Peek(h.fallback())
	}
	return nil
}

// Current returns the picture to show, or nil while there is none.
func (h *mediaHandle) Current() *matrix.MediaImage {
	if mi := h.cached(); mi != nil {
		return mi
	}
	if got, ok := h.res.Get(); ok && got.media != nil && got.ref == h.ref() {
		return got.media
	}
	return nil
}

// Loading reports whether the picture is being fetched.
func (h *mediaHandle) Loading() bool { return h.res.Loading() }

// mediaViewSpec says how a tracked picture is drawn.
type mediaViewSpec struct {
	Fit   core.ResizeMode
	Style core.Style
	// Loading shows while the picture is fetched; Placeholder shows when
	// there is no picture and, without Loading, while it is fetched.
	Loading     func(*core.Scope) core.Node
	Placeholder func(*core.Scope) core.Node
}

// View draws the tracked picture as spec says.
func (h *mediaHandle) View(spec mediaViewSpec) core.Node {
	empty := spec.Placeholder
	if spec.Loading != nil {
		empty = func(*core.Scope) core.Node {
			return core.Show{When: h.Loading, Then: spec.Loading, Else: spec.Placeholder}
		}
	}
	return core.Show{
		When: func() bool { return h.Current() != nil },
		Then: func(*core.Scope) core.Node {
			return core.Image{
				SourceFunc: func() core.ImageSource { return mediaImageSource(h.Current()) },
				ResizeMode: spec.Fit,
				Style:      spec.Style,
			}
		},
		Else: empty,
	}
}

func mediaImageSource(mi *matrix.MediaImage) core.ImageSource {
	switch {
	case mi == nil:
		return core.ImageSource{}
	case len(mi.Animated) > 0:
		return core.ImageSource{Data: mi.Animated}
	case mi.RGBA != nil:
		return core.ImageSource{Pixels: mi.RGBA, Version: 1}
	}
	return core.ImageSource{}
}

// fillBox is the style of a picture filling its container.
var fillBox = core.Style{Width: core.Pct(100), Height: core.Pct(100)}
