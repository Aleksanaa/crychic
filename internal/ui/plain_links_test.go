// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/base/textview"
)

func plainTextLinkURLs(body string) []string {
	var out []string
	for _, b := range plainTextLinksDocument(body).Blocks {
		p, ok := b.(textview.Paragraph)
		if !ok {
			continue
		}
		for _, in := range p.Content {
			if l, ok := in.(textview.Link); ok {
				out = append(out, l.URL)
			}
		}
	}
	return out
}

func TestPlainTextLinksDocumentURLBoundaries(t *testing.T) {
	cases := []struct {
		body string
		want []string
	}{
		{"see https://example.org/docs.", []string{"https://example.org/docs"}},
		{"see https://example.org/a?x=(1)&y=2, ok", []string{"https://example.org/a?x=(1)&y=2"}},
		{"(https://example.org/a_(b))", []string{"https://example.org/a_(b)"}},
		{"mail a@example.org, not a link", nil},
		{"https://example.org/a and http://example.org/b!", []string{"https://example.org/a", "http://example.org/b"}},
	}
	for _, c := range cases {
		got := plainTextLinkURLs(c.body)
		if len(got) != len(c.want) {
			t.Fatalf("plainTextLinkURLs(%q) = %v, want %v", c.body, got, c.want)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Fatalf("plainTextLinkURLs(%q) = %v, want %v", c.body, got, c.want)
			}
		}
	}
}

func TestHTMLBareURLsBecomeLinks(t *testing.T) {
	doc := rewriteDocumentLinks(textview.ParseHTML(
		`<a href="https://matrix.to/#/@bob:example.org">Bob</a> see https://example.org/x, and <code>https://example.org/code</code>`))
	p, ok := doc.Blocks[0].(textview.Paragraph)
	if !ok {
		t.Fatalf("block = %T, want Paragraph", doc.Blocks[0])
	}
	var names, urls []string
	for _, in := range p.Content {
		if c, ok := in.(textview.Custom); ok {
			names = append(names, c.Name)
			if c.Name == "link" {
				urls = append(urls, c.Attributes["url"])
			}
		}
	}
	if want := []string{"mx_mention", "link"}; !slices.Equal(names, want) {
		t.Fatalf("custom inlines = %v, want %v", names, want)
	}
	if want := []string{"https://example.org/x"}; !slices.Equal(urls, want) {
		t.Fatalf("link URLs = %v, want %v", urls, want)
	}
}
