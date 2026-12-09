// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"compress/gzip"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strconv"
	"strings"
)

const svgMIME = "image/svg+xml"

// maxSVGBytes bounds an SVG document after inflating, so a small .svgz
// cannot grow into an unbounded one.
const maxSVGBytes = 16 * 1024 * 1024

// svgSniffBytes is how far into a file the root <svg> element may start.
const svgSniffBytes = 4096

var errSVGTooLarge = errors.New("svg: document too large")

func isGzip(data []byte) bool { return len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b }

// isSVG reports whether data is an SVG document, plain or gzip-compressed.
func isSVG(data []byte) bool {
	if !isGzip(data) {
		return looksLikeSVG(data)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return false
	}
	head := make([]byte, svgSniffBytes)
	n, _ := io.ReadFull(zr, head)
	return looksLikeSVG(head[:n])
}

// looksLikeSVG reports whether the first element of b, past a BOM, the XML
// declaration, processing instructions, comments and a doctype, is <svg>.
func looksLikeSVG(b []byte) bool {
	b = bytes.TrimPrefix(b[:min(len(b), svgSniffBytes)], []byte("\xef\xbb\xbf"))
	for {
		b = bytes.TrimLeft(b, " \t\r\n")
		var end int
		switch {
		case bytes.HasPrefix(b, []byte("<?")):
			end = indexAfter(b, "?>")
		case bytes.HasPrefix(b, []byte("<!--")):
			end = indexAfter(b, "-->")
		case bytes.HasPrefix(b, []byte("<!")):
			end = doctypeEnd(b)
		default:
			return len(b) > 4 && string(b[:4]) == "<svg" && strings.IndexByte(" \t\r\n/>", b[4]) >= 0
		}
		if end < 0 {
			return false
		}
		b = b[end:]
	}
}

func indexAfter(b []byte, sep string) int {
	i := bytes.Index(b, []byte(sep))
	if i < 0 {
		return -1
	}
	return i + len(sep)
}

// doctypeEnd returns where the doctype starting b ends, past an internal
// subset in brackets.
func doctypeEnd(b []byte) int {
	gt := bytes.IndexByte(b, '>')
	if open := bytes.IndexByte(b, '['); open >= 0 && (gt < 0 || open < gt) {
		closeAt := bytes.IndexByte(b[open:], ']')
		if closeAt < 0 {
			return -1
		}
		rest := open + closeAt
		gt = bytes.IndexByte(b[rest:], '>')
		if gt < 0 {
			return -1
		}
		return rest + gt + 1
	}
	if gt < 0 {
		return -1
	}
	return gt + 1
}

// svgSource returns the document an SVG file holds, inflating .svgz.
func svgSource(data []byte) ([]byte, error) {
	if !isGzip(data) {
		if len(data) > maxSVGBytes {
			return nil, errSVGTooLarge
		}
		return data, nil
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("svg: %w", err)
	}
	doc, err := io.ReadAll(io.LimitReader(zr, maxSVGBytes+1))
	if err != nil {
		return nil, fmt.Errorf("svg: %w", err)
	}
	if len(doc) > maxSVGBytes {
		return nil, errSVGTooLarge
	}
	return doc, nil
}

// svgIntrinsicSize returns an SVG document's size in CSS pixels: its width
// and height, one of them and the viewBox's aspect ratio, or the viewBox's
// size. It returns 0, 0 when the document names none.
func svgIntrinsicSize(doc []byte) (int, int) {
	d := xml.NewDecoder(bytes.NewReader(doc))
	d.Strict = false
	for {
		tok, err := d.RawToken()
		if err != nil {
			return 0, 0
		}
		root, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if root.Name.Local != "svg" {
			return 0, 0
		}
		var w, h, boxW, boxH float64
		for _, attr := range root.Attr {
			switch attr.Name.Local {
			case "width":
				w = svgLength(attr.Value)
			case "height":
				h = svgLength(attr.Value)
			case "viewBox":
				boxW, boxH = svgViewBoxSize(attr.Value)
			}
		}
		hasBox := boxW > 0 && boxH > 0
		switch {
		case w > 0 && h > 0:
		case w > 0 && hasBox:
			h = w * boxH / boxW
		case h > 0 && hasBox:
			w = h * boxW / boxH
		case hasBox:
			w, h = boxW, boxH
		default:
			return 0, 0
		}
		return int(math.Round(w)), int(math.Round(h))
	}
}

// svgLength converts an absolute SVG length to CSS pixels. Percentages and
// font-relative units depend on context the document does not give, so they
// return 0.
func svgLength(s string) float64 {
	s = strings.TrimSpace(s)
	units := []struct {
		suffix string
		px     float64
	}{{"px", 1}, {"pt", 96.0 / 72}, {"pc", 16}, {"in", 96}, {"cm", 96 / 2.54}, {"mm", 96 / 25.4}}
	scale := 1.0
	for _, u := range units {
		if strings.HasSuffix(s, u.suffix) {
			s, scale = strings.TrimSuffix(s, u.suffix), u.px
			break
		}
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v <= 0 || math.IsInf(v, 0) {
		return 0
	}
	return v * scale
}

func svgViewBoxSize(s string) (float64, float64) {
	f := strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r' })
	if len(f) != 4 {
		return 0, 0
	}
	w, errW := strconv.ParseFloat(f[2], 64)
	h, errH := strconv.ParseFloat(f[3], 64)
	if errW != nil || errH != nil || w <= 0 || h <= 0 || math.IsInf(w, 0) || math.IsInf(h, 0) {
		return 0, 0
	}
	return w, h
}

// SniffMIME returns the MIME type sample's content shows, without
// parameters. It tells SVG documents apart from other XML.
func SniffMIME(sample []byte) string {
	if isSVG(sample) {
		return svgMIME
	}
	t := http.DetectContentType(sample)
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	return t
}

func vectorMIME(mimeType string) bool {
	return strings.EqualFold(strings.TrimSpace(mimeType), svgMIME)
}
