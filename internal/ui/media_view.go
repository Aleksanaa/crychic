// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"bytes"
	"container/list"
	"context"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	_ "golang.org/x/image/webp"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// inlineImageMaxEdge bounds timeline pictures. Attachment tiles and the
// lightbox reuse these pixels while their own size loads.
const inlineImageMaxEdge = matrix.InlineImageMaxEdge

// messageMediaRef names the picture an image, sticker or video message
// shows: a video shows its thumbnail.
func messageMediaRef(m *state.Message, size int) matrix.MediaRef {
	if isVideoMessage(m) {
		return videoThumbRef(m, size)
	}
	use := matrix.MediaInline
	if m.IsSticker {
		use = matrix.MediaEmoji
	}
	return matrix.MediaRef{
		MXC: m.MediaMXC, File: m.MediaFile, MIME: m.MediaMime, Animated: m.MediaAnimated, Use: use, Size: size,
		ThumbMXC: m.MediaThumbMXC, ThumbFile: m.MediaThumbFile,
	}
}

// videoThumbRef names the thumbnail a video message carries; its MXC is
// empty when the video has none.
func videoThumbRef(m *state.Message, size int) matrix.MediaRef {
	if !isVideoMessage(m) {
		return matrix.MediaRef{}
	}
	return matrix.MediaRef{MXC: m.MediaThumbMXC, File: m.MediaThumbFile, MIME: m.MediaThumbMime, Use: matrix.MediaInline, Size: size}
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
			if r.MXC == "" || a.matrix == nil || a.vectors.ready(h.cached()) {
				return matrix.MediaRef{}, false
			}
			return r, true
		},
		func(ctx context.Context, r matrix.MediaRef, _ core.ResourceInfo) (fetchedMedia, error) {
			mi, err := a.matrix.Media().Fetch(ctx, r)
			if err == nil && mi != nil && mi.SVG != nil {
				a.vectors.parse(mi)
			}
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
	if mi := h.cached(); h.a.vectors.ready(mi) {
		return mi
	}
	if got, ok := h.res.Get(); ok && got.media != nil && got.ref == h.ref() {
		return got.media
	}
	return nil
}

// Loading reports whether the picture is being fetched.
func (h *mediaHandle) Loading() bool { return h.res.Loading() }

// mediaViewSpec says how a picture is drawn.
type mediaViewSpec struct {
	Fit   core.ResizeMode
	Style core.Style
	// Backdrop, when it reports true, draws an SVG picture on a light board
	// in dark ink: documents are mostly drawn for white paper and vanish on
	// a dark theme. Without it an SVG draws on what is behind it, and
	// currentColor follows the theme's text.
	Backdrop func() bool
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
	return h.a.pictureView(h.Current, spec, empty)
}

// pictureView draws the picture current returns, or empty while there is
// none: an SVG drawn to pixels at its box's size (vectorPixelsView), anything
// else as an image. Only the lightbox draws SVG as vectors, for zooming.
func (a *App) pictureView(current func() *matrix.MediaImage, spec mediaViewSpec, empty func(*core.Scope) core.Node) core.Node {
	vector := func() *core.SVG {
		mi := current()
		if mi == nil || mi.SVG == nil {
			return nil
		}
		doc, _ := a.vectors.peek(mi)
		return doc
	}
	return core.Show{
		When: func() bool {
			mi := current()
			return mi != nil && (mi.SVG == nil || vector() != nil)
		},
		Then: func(*core.Scope) core.Node {
			return core.Show{
				When: func() bool { return vector() != nil },
				Then: func(cx *core.Scope) core.Node { return a.vectorPixelsView(cx, current, vector, spec) },
				Else: func(*core.Scope) core.Node {
					image := func(still bool) func(*core.Scope) core.Node {
						return func(cx *core.Scope) core.Node {
							// Until the picture decodes, its box shows a faint
							// fill in place, as GTK's pictures do while loading.
							loaded := core.NewSignal(cx, false)
							return core.Image{
								SourceFunc: func() core.ImageSource { return mediaImageSource(current()) },
								ResizeMode: spec.Fit,
								StyleFunc: func() core.Style {
									st := spec.Style
									if !loaded.Get() && st.Background == 0 {
										st.Background = a.palette().HoverBG
									}
									return st
								},
								Still:       still,
								OnLoadStart: func() { loaded.Set(false) },
								OnLoad:      func(core.Size) { loaded.Set(true) },
							}
						}
					}
					// A still picture's bytes may hold an animation it does not play.
					return core.Show{
						When: func() bool { mi := current(); return mi != nil && mi.Still != nil },
						Then: image(true),
						Else: image(false),
					}
				},
			}
		},
		Else: empty,
	}
}

// Colors of the board SVG pictures with a backdrop draw on: Catppuccin
// Latte's base and text, whichever theme is shown.
var (
	vectorBoard = core.RGB(0xeff1f5)
	vectorInk   = core.RGB(0x4c4f69)
)

// vectorView draws doc fitted to spec.Style's box: within it for Contain,
// covering it for Cover.
func (a *App) vectorView(doc func() *core.SVG, spec mediaViewSpec) core.Node {
	backdrop := func() bool { return spec.Backdrop != nil && spec.Backdrop() }
	ink := func() core.Color {
		if backdrop() {
			return vectorInk
		}
		return a.palette().Text
	}
	style := func() core.Style {
		st := spec.Style
		st.Color = ink()
		if backdrop() {
			st.Background = vectorBoard
		}
		return st
	}
	if spec.Fit != core.Cover {
		return core.SVGView{SVGFunc: doc, StyleFunc: style}
	}
	return core.Canvas{
		StyleFunc: style,
		Draw: func(d *core.Drawing, size core.Size) {
			svg := doc()
			w, h := float32(size.Width), float32(size.Height)
			x, y, dw, dh := float32(0), float32(0), w, h
			if sw, sh := svg.Size(); sw > 0 && sh > 0 {
				scale := max(w/float32(sw), h/float32(sh))
				dw, dh = float32(sw)*scale, float32(sh)*scale
				x, y = (w-dw)/2, (h-dh)/2
			}
			d.Save().BeginPath().Rect(0, 0, w, h).Clip()
			d.SetFillColor(ink()).DrawSVGIn(svg, x, y, dw, dh)
			d.Restore()
		},
	}
}

func mediaImageSource(mi *matrix.MediaImage) core.ImageSource {
	switch {
	case mi == nil:
		return core.ImageSource{}
	case len(mi.Animated) > 0:
		return core.ImageSource{Data: mi.Animated}
	case len(mi.Still) > 0:
		return core.ImageSource{Data: mi.Still}
	case mi.RGBA != nil:
		return core.ImageSource{Pixels: mi.RGBA, Version: 1, Frozen: true}
	}
	return core.ImageSource{}
}

// fillBox is the style of a picture filling its container.
var fillBox = core.Style{Width: core.Pct(100), Height: core.Pct(100)}

// maxVectorDocs bounds the parsed SVG documents kept for display.
const maxVectorDocs = 128

// mediaState holds what pictures share across views.
type mediaState struct {
	vectors vectorDocs
	rasters vectorRasters
}

// vectorDocs keeps the parsed documents of SVG pictures, keyed by the
// picture holding the source, so each parses once and off the UI thread.
type vectorDocs struct {
	mu    sync.Mutex
	order list.List
	docs  map[*matrix.MediaImage]*list.Element
}

type vectorDoc struct {
	media *matrix.MediaImage
	svg   *core.SVG // nil when the document does not parse
}

// peek returns mi's parsed document and whether mi was parsed at all.
func (v *vectorDocs) peek(mi *matrix.MediaImage) (*core.SVG, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	el, ok := v.docs[mi]
	if !ok {
		return nil, false
	}
	v.order.MoveToFront(el)
	return el.Value.(*vectorDoc).svg, true
}

// ready reports whether mi can be drawn now: a bitmap or animation, or an
// SVG already parsed.
func (v *vectorDocs) ready(mi *matrix.MediaImage) bool {
	if mi == nil {
		return false
	}
	if mi.SVG == nil {
		return true
	}
	_, ok := v.peek(mi)
	return ok
}

// parse returns mi's parsed document, parsing it unless that was done
// before. It blocks, so callers run it off the UI thread.
func (v *vectorDocs) parse(mi *matrix.MediaImage) *core.SVG {
	if doc, ok := v.peek(mi); ok {
		return doc
	}
	doc := parseVector(mi.SVG)
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.docs == nil {
		v.docs = make(map[*matrix.MediaImage]*list.Element)
	}
	if _, ok := v.docs[mi]; !ok {
		v.docs[mi] = v.order.PushFront(&vectorDoc{media: mi, svg: doc})
	}
	for v.order.Len() > maxVectorDocs {
		delete(v.docs, v.order.Remove(v.order.Back()).(*vectorDoc).media)
	}
	return doc
}

// parseVector parses an SVG document from the network. A document the
// parser cannot handle shows as a missing picture rather than taking the
// app down.
func parseVector(src []byte) (doc *core.SVG) {
	defer func() {
		if recover() != nil {
			doc = nil
		}
	}()
	doc, err := core.ParseSVG(src)
	if err != nil {
		return nil
	}
	return doc
}

// copyImageFromMessage copies a timeline image or sticker message to the
// system clipboard, fetching the original bytes from cache or homeserver
// without saving to the user's Downloads folder.
func (a *App) copyImageFromMessage(cx *core.Scope, m *state.Message) {
	if m == nil || m.MediaMXC == "" {
		return
	}
	a.copyImageToClipboard(cx, "", m.MediaMXC, m.MediaFile, m.MediaMime, nil, nil)
}

// copyImageToClipboard puts either a local file or a Matrix MXC image onto
// the system clipboard. PNG/JPEG bytes are copied directly; other raster
// formats (e.g. WebP, GIF) are encoded to PNG for universal clipboard support.
func (a *App) copyImageToClipboard(
	cx *core.Scope,
	localPath string,
	mxc id.ContentURIString,
	encFile *event.EncryptedFileInfo,
	mimeHint string,
	onStart func(),
	onDone func(),
) {
	if localPath == "" && (mxc == "" || a.matrix == nil) {
		return
	}
	if onStart != nil {
		onStart()
	}
	go func() {
		var (
			raw  []byte
			mime string
			err  error
		)
		if localPath != "" {
			raw, err = os.ReadFile(localPath)
			mime = mimeHint
		} else {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			raw, mime, err = a.matrix.Media().FetchOriginalBytes(ctx, mxc, encFile)
			if mime == "" {
				mime = mimeHint
			}
		}

		var (
			imgBytes []byte
			isSVG    bool
		)
		if err == nil {
			imgBytes, isSVG, err = normalizeClipboardImageBytes(raw, mime)
		}

		cx.Post(func() {
			if onDone != nil {
				onDone()
			}
			if err != nil {
				a.showToast(locales.AttachCopyImageFailed(cx, formatMatrixError(locales.For(cx), err)))
				return
			}
			if isSVG {
				cx.WriteClipboardItems([]core.ClipboardItem{{
					Representations: []core.ClipboardRepresentation{
						{Type: "image/svg+xml", Data: imgBytes},
						{Type: "text/plain", Data: imgBytes},
					},
				}})
			} else {
				cx.SetClipboardImage(imgBytes)
			}
			a.showToast(locales.AttachCopiedImage(cx))
		})
	}()
}

func normalizeClipboardImageBytes(raw []byte, mime string) (data []byte, isSVG bool, err error) {
	if len(raw) == 0 {
		return nil, false, os.ErrInvalid
	}
	// PNG and JPEG are supported natively by all desktop clipboards.
	if bytes.HasPrefix(raw, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) ||
		bytes.HasPrefix(raw, []byte{0xff, 0xd8, 0xff}) {
		return raw, false, nil
	}
	trimmed := bytes.TrimSpace(raw)
	if strings.Contains(strings.ToLower(mime), "svg") ||
		bytes.HasPrefix(trimmed, []byte("<svg")) ||
		(bytes.HasPrefix(trimmed, []byte("<?xml")) && bytes.Contains(trimmed, []byte("<svg"))) {
		return raw, true, nil
	}
	img, _, decErr := image.Decode(bytes.NewReader(raw))
	if decErr != nil {
		return nil, false, decErr
	}
	var buf bytes.Buffer
	if encErr := png.Encode(&buf, img); encErr != nil {
		return nil, false, encErr
	}
	return buf.Bytes(), false, nil
}
