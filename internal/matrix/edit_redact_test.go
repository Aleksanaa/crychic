// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"
)

func TestFormatRedactedBody(t *testing.T) {
	if got := FormatRedactedBody("@alice:ex", "Alice", "@alice:ex", "Alice", ""); got != "Alice deleted a message" {
		t.Fatalf("own delete = %q", got)
	}
	if got := FormatRedactedBody("@alice:ex", "Alice", "@bob:ex", "Bob", ""); got != "Bob deleted Alice's message" {
		t.Fatalf("mod delete = %q", got)
	}
	if got := FormatRedactedBody("@alice:ex", "Alice", "@bob:ex", "Bob", "off-topic"); got != "Bob deleted Alice's message (off-topic)" {
		t.Fatalf("mod delete with reason = %q", got)
	}
	if got := FormatRedactedBody("@alice:ex", "Alice", "", "", "mistake"); got != "Alice deleted a message (mistake)" {
		t.Fatalf("fallback sender delete = %q", got)
	}
}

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
	body, fmtBody, msgType, ok := extractEditNewContent(ev)
	if !ok {
		t.Fatal("expected extractEditNewContent ok=true")
	}
	if body != "updated **text**" || fmtBody != "updated <strong>text</strong>" || msgType != "m.text" {
		t.Fatalf("unexpected edit content: body=%q fmt=%q type=%q", body, fmtBody, msgType)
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
