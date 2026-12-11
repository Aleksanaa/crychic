// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestExtractEditNewContent(t *testing.T) {
	ev := &database.Event{
		RoomID: id.RoomID("!r:ex"),
		Decrypted: []byte(`{
			"body": "* updated",
			"msgtype": "m.text",
			"m.new_content": {
				"body": "updated **text**",
				"format": "org.matrix.custom.html",
				"formatted_body": "updated <strong>text</strong>",
				"msgtype": "m.text"
			}
		}`),
	}
	ec, ok := extractEditNewContent(ev)
	if !ok {
		t.Fatal("expected extractEditNewContent ok=true")
	}
	if ec.Body != "updated **text**" || ec.FormattedBody != "updated <strong>text</strong>" || ec.MsgType != "m.text" {
		t.Fatalf("unexpected edit content: %+v", ec)
	}
}

func TestEditContentReplacesLinkPreview(t *testing.T) {
	msg := &state.Message{
		MsgType:     "m.text",
		Body:        "https://old.example",
		LinkPreview: &state.LinkPreview{URL: "https://old.example", Title: "Old"},
	}
	ec, _ := extractEditNewContent(&database.Event{Content: []byte(`{"m.new_content":{"msgtype":"m.text","body":"now https://new.example"}}`)})
	ec.applyTo(msg)
	if msg.LinkPreview != nil || msg.PreviewURL != "https://new.example" {
		t.Fatalf("after edit: preview %+v, url %q; want the old preview dropped and the new link a candidate", msg.LinkPreview, msg.PreviewURL)
	}

	ec, _ = extractEditNewContent(&database.Event{Content: []byte(`{"m.new_content":{"msgtype":"m.text","body":"https://b.example","com.beeper.linkpreviews":[{"matched_url":"https://b.example","og:title":"B"}]}}`)})
	ec.applyTo(msg)
	if msg.LinkPreview == nil || msg.LinkPreview.Title != "B" || msg.PreviewURL != "" {
		t.Fatalf("after bundled edit: preview %+v, url %q", msg.LinkPreview, msg.PreviewURL)
	}
}

func TestFormatMessageLink(t *testing.T) {
	got := FormatMessageLink("!abc:example.org", "$evt123")
	want := "https://matrix.to/#/!abc:example.org/$evt123?via=example.org"
	if got != want {
		t.Fatalf("FormatMessageLink = %q, want %q", got, want)
	}
	if pending := FormatMessageLink("!abc:example.org", "~hicli-1"); pending != "" {
		t.Fatalf("expected empty link for pending local echo, got %q", pending)
	}
}
