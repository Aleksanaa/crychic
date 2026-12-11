// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"slices"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	testAliceLink = "https://matrix.to/#/@alice:example.org"
	testViewLink  = "https://matrix.to/#/%21source:example.org/$original:example.org?via=example.org"
)

// fallbackOf builds the forward of content from src metadata and returns its
// top-level content with the fallback applied.
func fallbackOf(t *testing.T, evtType, content string, fw *state.Forward, labels forwardLabels) map[string]any {
	t.Helper()
	fwd, err := marshalVerbatim(newForwardObject{Content: json.RawMessage(content)})
	if err != nil {
		t.Fatal(err)
	}
	top, err := topLevel(json.RawMessage(content), fwd)
	if err != nil {
		t.Fatal(err)
	}
	if err := applyForwardFallback(evtType, top, json.RawMessage(content), fw, labels); err != nil {
		t.Fatal(err)
	}
	raw, err := marshalVerbatim(top)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkFallback(t *testing.T, name string, got map[string]any, want map[string]string) {
	t.Helper()
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %s = %q, want %q", name, k, got[k], v)
		}
	}
}

func TestForwardFallbackMSCExamples(t *testing.T) {
	alice := &state.Forward{Sender: "@alice:example.org", RoomID: "!source:example.org", EventID: "$original:example.org"}
	via := forwardLabels{Via: []string{"example.org"}}

	got := fallbackOf(t, event.EventMessage.Type,
		`{"msgtype":"m.text","body":"Meeting starts at noon.","format":"org.matrix.custom.html","formatted_body":"<p>Meeting starts at noon.</p>"}`,
		alice, via)
	checkFallback(t, "text", got, map[string]string{
		"msgtype": "m.text",
		"body":    "Forwarded from @alice:example.org - view original message: " + testViewLink + "\nMeeting starts at noon.",
		"format":  "org.matrix.custom.html",
		"formatted_body": `<strong>Forwarded from <a href="` + testAliceLink + `">@alice:example.org</a> - <a href="` + testViewLink +
			`">view original message</a></strong><br><blockquote><p>Meeting starts at noon.</p></blockquote>`,
	})

	got = fallbackOf(t, event.EventMessage.Type,
		`{"msgtype":"m.text","body":"Meeting starts at noon.","format":"org.matrix.custom.html","formatted_body":"<p>Meeting starts at noon.</p>"}`,
		&state.Forward{}, forwardLabels{})
	checkFallback(t, "content only", got, map[string]string{
		"body":           "Forwarded message\nMeeting starts at noon.",
		"formatted_body": "<strong>Forwarded message</strong><br><blockquote><p>Meeting starts at noon.</p></blockquote>",
	})

	emoteView := "https://matrix.to/#/%21source:example.org/$emote:example.org?via=example.org"
	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.emote","body":"waves"}`,
		&state.Forward{Sender: "@alice:example.org", RoomID: "!source:example.org", EventID: "$emote:example.org"},
		forwardLabels{ActorName: "Alice", Via: []string{"example.org"}})
	checkFallback(t, "emote", got, map[string]string{
		"msgtype": "m.text",
		"body":    "Forwarded from @alice:example.org - view original message: " + emoteView + "\nAlice waves",
		"formatted_body": `<strong>Forwarded from <a href="` + testAliceLink + `">@alice:example.org</a> - <a href="` + emoteView +
			`">view original message</a></strong><br><blockquote><em><strong><a href="` + testAliceLink + `">Alice</a></strong> waves</em></blockquote>`,
	})

	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.emote","body":"waves"}`, &state.Forward{}, forwardLabels{})
	checkFallback(t, "emote without sender", got, map[string]string{
		"msgtype":        "m.text",
		"body":           "Forwarded message\nSender waves",
		"formatted_body": "<strong>Forwarded message</strong><br><blockquote><em><strong>Sender</strong> waves</em></blockquote>",
	})

	fileView := "https://matrix.to/#/%21source:example.org/$file:example.org?via=example.org"
	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.file","body":"agenda.pdf","url":"mxc://example.org/agenda"}`,
		&state.Forward{Sender: "@alice:example.org", RoomID: "!source:example.org", EventID: "$file:example.org"}, via)
	checkFallback(t, "file", got, map[string]string{
		"msgtype":  "m.file",
		"filename": "agenda.pdf",
		"url":      "mxc://example.org/agenda",
		"body":     "Forwarded from @alice:example.org - view original message: " + fileView,
		"formatted_body": `<strong>Forwarded from <a href="` + testAliceLink + `">@alice:example.org</a> - <a href="` + fileView +
			`">view original message</a></strong>`,
	})
}

func TestForwardFallbackHeaderVariants(t *testing.T) {
	for _, tc := range []struct {
		name     string
		fw       state.Forward
		text     string
		htmlText string
	}{
		{"sender without link", state.Forward{Sender: "@alice:example.org", RoomID: "!source:example.org"},
			"Forwarded from @alice:example.org", `Forwarded from <a href="` + testAliceLink + `">@alice:example.org</a>`},
		{"link without sender", state.Forward{RoomID: "!source:example.org", EventID: "$original:example.org"},
			"Forwarded message - view original message: " + testViewLink, `Forwarded message - <a href="` + testViewLink + `">view original message</a>`},
		{"timestamp alone", state.Forward{EventID: "$original:example.org"}, "Forwarded message", "Forwarded message"},
	} {
		text, htmlText := forwardHeader(&tc.fw, []string{"example.org"})
		if text != tc.text || htmlText != tc.htmlText {
			t.Errorf("%s: header = %q, %q, want %q, %q", tc.name, text, htmlText, tc.text, tc.htmlText)
		}
	}
}

func TestForwardFallbackEscapes(t *testing.T) {
	got := fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.text","body":"a < b\n& c"}`, &state.Forward{}, forwardLabels{})
	checkFallback(t, "plain text", got, map[string]string{
		"body":           "Forwarded message\na < b\n& c",
		"formatted_body": "<strong>Forwarded message</strong><br><blockquote>a &lt; b<br>&amp; c</blockquote>",
	})

	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.emote","body":"waves"}`,
		&state.Forward{Sender: "@alice:example.org"}, forwardLabels{ActorName: `<b>"Al"</b>`})
	checkFallback(t, "display name", got, map[string]string{
		"body": "Forwarded from @alice:example.org\n<b>\"Al\"</b> waves",
		"formatted_body": `<strong>Forwarded from <a href="` + testAliceLink + `">@alice:example.org</a></strong><br><blockquote><em><strong>` +
			`<a href="` + testAliceLink + `">&lt;b&gt;&#34;Al&#34;&lt;/b&gt;</a></strong> waves</em></blockquote>`,
	})

	// Without a known display name the emote's actor is the user ID.
	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.emote","body":"waves"}`, &state.Forward{Sender: "@alice:example.org"}, forwardLabels{})
	checkFallback(t, "user ID actor", got, map[string]string{"body": "Forwarded from @alice:example.org\n@alice:example.org waves"})
}

func TestForwardFallbackMediaCaption(t *testing.T) {
	got := fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.image","body":"look *here*","filename":"a.png",`+
		`"format":"org.matrix.custom.html","formatted_body":"look <em>here</em>","url":"mxc://x.org/a"}`, &state.Forward{}, forwardLabels{})
	checkFallback(t, "caption", got, map[string]string{
		"msgtype":        "m.image",
		"filename":       "a.png",
		"body":           "Forwarded message\nlook *here*",
		"formatted_body": "<strong>Forwarded message</strong><br><blockquote>look <em>here</em></blockquote>",
	})

	got = fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.video","body":"a.mp4","filename":"a.mp4","url":"mxc://x.org/a"}`, &state.Forward{}, forwardLabels{})
	checkFallback(t, "filename equal to body", got, map[string]string{
		"filename": "a.mp4",
		"body":     "Forwarded message",
	})
}

func TestForwardFallbackKeepsOtherTypes(t *testing.T) {
	for _, tc := range []struct{ name, evtType, content string }{
		{"sticker", event.EventSticker.Type, `{"body":"cat","info":{},"url":"mxc://x.org/cat"}`},
		{"location", event.EventMessage.Type, `{"msgtype":"m.location","body":"here","geo_uri":"geo:1,2","format":"org.matrix.custom.html","formatted_body":"<b>here</b>"}`},
		{"unknown msgtype", event.EventMessage.Type, `{"msgtype":"org.example.poll","body":"vote"}`},
	} {
		got := fallbackOf(t, tc.evtType, tc.content, &state.Forward{Sender: "@alice:example.org"}, forwardLabels{})
		var want map[string]any
		_ = json.Unmarshal([]byte(tc.content), &want)
		for _, k := range []string{"msgtype", "body", "format", "formatted_body", "filename"} {
			if got[k] != want[k] {
				t.Errorf("%s: %s = %v, want %v", tc.name, k, got[k], want[k])
			}
		}
	}
}

func TestForwardFallbackTextWithoutBody(t *testing.T) {
	got := fallbackOf(t, event.EventMessage.Type, `{"msgtype":"m.notice","body":""}`, &state.Forward{}, forwardLabels{})
	checkFallback(t, "empty notice", got, map[string]string{
		"msgtype":        "m.notice",
		"body":           "Forwarded message",
		"formatted_body": "<strong>Forwarded message</strong>",
	})
}

func TestRoomVia(t *testing.T) {
	member := func(uid string, pl int) state.Member { return state.Member{UserID: id.UserID(uid), PowerLevel: pl} }
	for _, tc := range []struct {
		name    string
		members []state.Member
		want    []string
	}{
		{"no members", nil, []string{"self.org", "a.org"}},
		{"power then count", []state.Member{
			member("@x:big.org", 0), member("@y:big.org", 0), member("@z:big.org", 0),
			member("@mod:mod.org", 50), member("@w:small.org", 0),
		}, []string{"self.org", "mod.org", "big.org"}},
		{"deduped", []state.Member{member("@me:self.org", 100), member("@b:a.org", 0)}, []string{"self.org", "a.org"}},
		{"skips IPs", []state.Member{member("@x:1.2.3.4", 100), member("@y:[::1]:8448", 0), member("@z:z.org:8448", 0)}, []string{"self.org", "z.org:8448", "a.org"}},
	} {
		if got := roomVia("@me:self.org", "@alice:a.org", tc.members); !slices.Equal(got, tc.want) {
			t.Errorf("%s: via = %v, want %v", tc.name, got, tc.want)
		}
	}
}
