// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"crychic/internal/config"
	"crychic/internal/matrix"
)

const testVectorSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="40" height="20"><rect width="40" height="20"/><text x="2" y="15">Hi</text></svg>`

func TestPictureViewDrawsSVGAsPixels(t *testing.T) {
	a := &App{}
	doc := &matrix.MediaImage{SVG: []byte(testVectorSVG)}
	if a.vectors.parse(doc) == nil {
		t.Fatal("parse of a valid SVG failed")
	}
	bitmap := &matrix.MediaImage{RGBA: image.NewRGBA(image.Rect(0, 0, 4, 4))}
	broken := &matrix.MediaImage{SVG: []byte("<svg><path d=")}
	a.vectors.parse(broken)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.initThemeSignals(cx, config.Preferences{Appearance: config.AppearanceDark, ColorScheme: config.SchemeCatppuccin})
		slot := func(label string, mi *matrix.MediaImage, fit core.ResizeMode, backdrop bool) core.Node {
			spec := mediaViewSpec{
				Fit:      fit,
				Style:    core.Style{Width: core.Pt(80), Height: core.Pt(40)},
				Backdrop: func() bool { return backdrop },
			}
			placeholder := func(*core.Scope) core.Node { return core.Text{Content: "missing " + label} }
			return core.View{Label: label, Children: []core.Node{
				a.pictureView(func() *matrix.MediaImage { return mi }, spec, placeholder),
			}}
		}
		return core.View{Children: []core.Node{
			slot("contain", doc, core.Contain, true),
			slot("cover", doc, core.Cover, false),
			slot("bitmap", bitmap, core.Contain, true),
			slot("broken", broken, core.Contain, true),
		}}
	}, nsgotest.Size(400, 300))

	only := func(label string) *nsgotest.View {
		v := app.Find("label:" + label)
		if len(v.Children) != 1 {
			t.Fatalf("%s has %d children, want 1", label, len(v.Children))
		}
		return v.Children[0]
	}
	// An SVG shows as pixels drawn for its box: an image in a box that
	// carries the board when the picture has a backdrop, never a canvas.
	svgImage := func(label string, board bool) {
		t.Helper()
		v := only(label)
		if v.Kind == nsgotest.KindCanvas || (v.Style.Background == vectorBoard) != board {
			t.Fatalf("%s SVG = kind %v background %v, want a box (board %v)", label, v.Kind, v.Style.Background, board)
		}
		if len(v.Children) != 1 || v.Children[0].Kind != nsgotest.KindImage {
			t.Fatalf("%s SVG box should hold one image", label)
		}
	}
	svgImage("contain", true)
	svgImage("cover", false)
	if v := only("bitmap"); v.Kind != nsgotest.KindImage {
		t.Fatalf("bitmap = kind %v, want an image", v.Kind)
	}
	if len(app.Query("text:missing broken")) != 1 {
		t.Fatal("an SVG that does not parse did not show the placeholder")
	}
}

func TestVectorDocsParseOnceAndStayBounded(t *testing.T) {
	var v vectorDocs
	broken := &matrix.MediaImage{SVG: []byte("not svg")}
	if v.ready(broken) {
		t.Fatal("unparsed SVG reported ready")
	}
	if v.parse(broken) != nil || !v.ready(broken) {
		t.Fatal("a document that does not parse should be remembered as missing")
	}
	first := &matrix.MediaImage{SVG: []byte(testVectorSVG)}
	v.parse(first)
	for range maxVectorDocs {
		v.parse(&matrix.MediaImage{SVG: []byte(testVectorSVG)})
	}
	if _, ok := v.peek(first); ok {
		t.Fatal("the least recently used document was not evicted")
	}
	if !v.ready(&matrix.MediaImage{RGBA: image.NewRGBA(image.Rect(0, 0, 1, 1))}) {
		t.Fatal("a bitmap is always ready")
	}
}

func TestVectorRasterSizes(t *testing.T) {
	if got := vectorRasterTarget(54, 54, 1.5); got != 128 {
		t.Errorf("54pt box at 1.5x = %d px, want 128 (81 rounded up to 64s)", got)
	}
	if got := vectorRasterTarget(5000, 10, 2); got != vectorRasterMaxSide {
		t.Errorf("huge box = %d px, want the %d cap", got, vectorRasterMaxSide)
	}
	if got := vectorRasterTarget(0, 0, 2); got != 0 {
		t.Errorf("empty box = %d px, want 0", got)
	}
	doc := core.MustParseSVG([]byte(testVectorSVG)) // 40 × 20
	if w, h := vectorRasterSize(doc, vectorRasterKey{target: 128}); w != 128 || h != 64 {
		t.Errorf("contain = %d×%d, want 128×64", w, h)
	}
	if w, h := vectorRasterSize(doc, vectorRasterKey{target: 128, cover: true}); w != 256 || h != 128 {
		t.Errorf("cover = %d×%d, want 256×128", w, h)
	}

	var r vectorRasters
	k := vectorRasterKey{media: &matrix.MediaImage{}, target: 64}
	img, err := r.rasterize(doc, k)
	if err != nil || img.Rect.Dx() != 64 || img.Rect.Dy() != 32 {
		t.Fatalf("rasterize = %v, %v; want a 64×32 bitmap", img, err)
	}
	if again, _ := r.rasterize(doc, k); again != img {
		t.Fatal("the same picture and size should reuse its bitmap")
	}
}
