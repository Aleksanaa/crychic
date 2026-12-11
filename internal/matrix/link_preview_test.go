// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestParseServerCapabilitiesPreviewURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want bool
	}{
		{"absent", `{"capabilities":{}}`, true},
		{"stable disabled", `{"capabilities":{"m.preview_url":{"enabled":false}}}`, false},
		{"unstable disabled", `{"capabilities":{"io.element.msc4452.preview_url":{"enabled":false}}}`, false},
		{"stable wins over unstable", `{"capabilities":{"m.preview_url":{"enabled":true},"io.element.msc4452.preview_url":{"enabled":false}}}`, true},
		{"enabled missing", `{"capabilities":{"m.preview_url":{}}}`, true},
		{"malformed", `{"capabilities":{"m.preview_url":true}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseServerCapabilities(parseCapsJSON(t, tt.raw), nil, nil).PreviewURLEnabled; got != tt.want {
				t.Fatalf("PreviewURLEnabled = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestIsPreviewMiss(t *testing.T) {
	status := func(code int, errcode string) error {
		e := mautrix.HTTPError{Response: &http.Response{StatusCode: code}}
		if errcode != "" {
			e.RespError = &mautrix.RespError{ErrCode: errcode}
		}
		return e
	}
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"forbidden", status(http.StatusForbidden, "M_FORBIDDEN"), true},
		{"unknown page", status(http.StatusNotFound, "M_UNKNOWN"), true},
		{"bare 404", status(http.StatusNotFound, ""), true},
		{"rate limited", status(http.StatusTooManyRequests, "M_LIMIT_EXCEEDED"), false},
		{"server error", status(http.StatusBadGateway, ""), false},
		{"network", errors.New("dial tcp: timeout"), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPreviewMiss(tt.err); got != tt.want {
				t.Fatalf("isPreviewMiss = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseBundledLinkPreview(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want *state.LinkPreview
	}{
		{"absent", `{"body":"hi"}`, nil},
		{
			"first usable wins and string sizes parse",
			`{"com.beeper.linkpreviews":[
				{"matched_url":"javascript:alert(1)","og:title":"Bad"},
				{"matched_url":"https://example.org/a","og:image":"mxc://s/x"},
				{"matched_url":"https://example.org/b","og:url":"https://evil.example","og:title":"Good","og:site_name":"Ex","og:image":"mxc://s/i","og:image:width":"640","og:image:height":480}
			]}`,
			&state.LinkPreview{URL: "https://example.org/b", Title: "Good", SiteName: "Ex", ImageMXC: "mxc://s/i", ImageWidth: 640, ImageHeight: 480},
		},
		{"malformed", `{"com.beeper.linkpreviews":{"og:title":"x"}}`, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := parseBundledLinkPreview([]byte(tt.raw)); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestParseBundledLinkPreviewEncryptedImage(t *testing.T) {
	raw := `{"com.beeper.linkpreviews":[{"matched_url":"https://example.org","og:title":"T","og:image":"mxc://s/plain","beeper:image:encryption":{"url":"mxc://s/enc","v":"v2","key":{"kty":"oct","alg":"A256CTR","ext":true,"k":"a2V5","key_ops":["encrypt","decrypt"]},"iv":"aXY","hashes":{"sha256":"aGFzaA"}}}]}`
	got := parseBundledLinkPreview([]byte(raw))
	if got == nil || got.ImageFile == nil || got.ImageMXC != "mxc://s/enc" {
		t.Fatalf("got %+v", got)
	}
}

func TestURLPreviewsAllowed(t *testing.T) {
	on := ServerCapabilities{PreviewURLEnabled: true}
	tests := []struct {
		name      string
		caps      ServerCapabilities
		prefs     config.Preferences
		encrypted bool
		want      bool
	}{
		{"defaults unencrypted", on, config.Preferences{}, false, true},
		{"defaults encrypted", on, config.Preferences{}, true, false},
		{"encrypted opted in", on, config.Preferences{URLPreviewsInEncrypted: true}, true, true},
		{"turned off", on, config.Preferences{DisableURLPreviews: true, URLPreviewsInEncrypted: true}, true, false},
		{"server disabled", ServerCapabilities{}, config.Preferences{}, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := urlPreviewsAllowed(tt.caps, tt.prefs, tt.encrypted); got != tt.want {
				t.Fatalf("urlPreviewsAllowed = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPreviewCandidateURL(t *testing.T) {
	tests := []struct {
		msgType, body, want string
	}{
		{"m.text", "see https://example.org/a_(b).", "https://example.org/a_(b)"},
		{"m.text", "https://matrix.to/#/@a:b.c then http://example.org", "http://example.org"},
		{"m.notice", "no links here", ""},
		{"m.emote", "shares https://example.org", "https://example.org"},
		{"m.image", "https://example.org/x.png", ""},
	}
	for _, tt := range tests {
		if got := previewCandidateURL(tt.msgType, tt.body); got != tt.want {
			t.Errorf("previewCandidateURL(%q, %q) = %q, want %q", tt.msgType, tt.body, got, tt.want)
		}
	}
}

func TestLinkPreviewFromEvent(t *testing.T) {
	if got := linkPreviewFromEvent(&event.LinkPreview{ImageURL: "mxc://a/b"}, "https://x"); got != nil {
		t.Fatalf("image-only preview = %+v, want nil", got)
	}
	got := linkPreviewFromEvent(&event.LinkPreview{Title: " T ", SiteName: "S", ImageURL: "mxc://a/b", ImageWidth: 640, ImageHeight: 480}, "https://x")
	if got == nil || got.Title != "T" || got.URL != "https://x" || got.ImageWidth != 640 || got.ImageHeight != 480 {
		t.Fatalf("got %+v", got)
	}
}
