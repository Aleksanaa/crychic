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

func TestPictureViewDrawsSVGAsVectors(t *testing.T) {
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
	if v := only("contain"); v.Kind != nsgotest.KindCanvas || v.Style.Background != vectorBoard {
		t.Fatalf("contain SVG = kind %v background %v, want a canvas on the board", v.Kind, v.Style.Background)
	}
	if v := only("cover"); v.Kind != nsgotest.KindCanvas || v.Style.Background == vectorBoard {
		t.Fatalf("cover SVG = kind %v background %v, want a canvas without the board", v.Kind, v.Style.Background)
	}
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
