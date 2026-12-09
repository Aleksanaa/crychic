// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"github.com/tidwall/gjson"

	"crychic/internal/state"
)

func TestParseGeoURI(t *testing.T) {
	cases := []struct {
		uri      string
		lat, lon float64
		ok       bool
	}{
		{"geo:51.5008,0.1247", 51.5008, 0.1247, true},
		{"GEO:-33.86,151.21,12;u=35", -33.86, 151.21, true},
		{"geo:48.2,16.37;crs=wgs84;u=10", 48.2, 16.37, true},
		{"geo:1,2;crs=Moon-2011", 0, 0, false},
		{"geo:91,0", 0, 0, false},
		{"geo:0,181", 0, 0, false},
		{"geo:NaN,0", 0, 0, false},
		{"geo:0,Inf", 0, 0, false},
		{"geo:1", 0, 0, false},
		{"geo:a,b", 0, 0, false},
		{"https://example.org", 0, 0, false},
		{"", 0, 0, false},
	}
	for _, c := range cases {
		lat, lon, ok := parseGeoURI(c.uri)
		if ok != c.ok || lat != c.lat || lon != c.lon {
			t.Errorf("parseGeoURI(%q) = %v, %v, %v; want %v, %v, %v", c.uri, lat, lon, ok, c.lat, c.lon, c.ok)
		}
	}
}

func TestParseLocation(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		body string
		want *state.Location
	}{
		{
			name: "spec",
			raw:  `{"msgtype":"m.location","body":"Big Ben, London, UK","geo_uri":"geo:51.5008,0.1247"}`,
			body: "Big Ben, London, UK",
			want: &state.Location{Latitude: 51.5008, Longitude: 0.1247, Description: "Big Ben, London, UK", Self: true},
		},
		{
			name: "msc3488 description wins",
			raw:  `{"msgtype":"m.location","body":"Location geo:1,2 at 2022","geo_uri":"geo:1,2","org.matrix.msc3488.location":{"uri":"geo:1,2","description":"Office"},"org.matrix.msc3488.asset":{"type":"m.pin"}}`,
			body: "Location geo:1,2 at 2022",
			want: &state.Location{Latitude: 1, Longitude: 2, Description: "Office"},
		},
		{
			name: "fallback body with geo uri is no description",
			raw:  `{"msgtype":"m.location","body":"User Location geo:1,2 at 2022","geo_uri":"geo:1,2","m.asset":{"type":"m.self"}}`,
			body: "User Location geo:1,2 at 2022",
			want: &state.Location{Latitude: 1, Longitude: 2, Self: true},
		},
		{
			name: "thumbnail",
			raw:  `{"msgtype":"m.location","body":"Park","geo_uri":"geo:5,6","info":{"thumbnail_url":"mxc://a/b","thumbnail_info":{"w":800,"h":600,"mimetype":"image/png"}}}`,
			body: "Park",
			want: &state.Location{Latitude: 5, Longitude: 6, Description: "Park", Self: true, ThumbMXC: "mxc://a/b", ThumbMime: "image/png", ThumbWidth: 800, ThumbHeight: 600},
		},
		{
			name: "msc3488 uri fallback",
			raw:  `{"msgtype":"m.location","body":"Here","m.location":{"uri":"geo:3,4"}}`,
			body: "Here",
			want: &state.Location{Latitude: 3, Longitude: 4, Description: "Here", Self: true},
		},
		{
			name: "invalid uri",
			raw:  `{"msgtype":"m.location","body":"x","geo_uri":"geo:nope"}`,
			body: "x",
		},
		{
			name: "not location",
			raw:  `{"msgtype":"m.text","body":"x","geo_uri":"geo:1,2"}`,
			body: "x",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := parseLocation([]byte(c.raw), gjson.Get(c.raw, "msgtype").Str, c.body)
			if (got == nil) != (c.want == nil) || (got != nil && *got != *c.want) {
				t.Fatalf("parseLocation = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestParseLocationEncryptedThumbnail(t *testing.T) {
	raw := `{"msgtype":"m.location","body":"x","geo_uri":"geo:1,2","info":{"thumbnail_file":{"url":"mxc://a/enc","v":"v2","key":{"k":"abc"},"iv":"iv","hashes":{"sha256":"h"}}}}`
	loc := parseLocation([]byte(raw), "m.location", "x")
	if loc == nil || loc.ThumbFile == nil || loc.ThumbMXC != "mxc://a/enc" {
		t.Fatalf("parseLocation = %+v, want encrypted thumbnail", loc)
	}
}

func TestBuildMessagePreviewLocation(t *testing.T) {
	msg := &state.Message{MsgType: "m.location", Body: "geo:1,2", Location: &state.Location{Description: "Office"}}
	p := BuildMessagePreview(msg, "", true)
	if p.Kind != state.PreviewLocation || p.Text != "Office" {
		t.Fatalf("preview = %+v, want location Office", p)
	}
}
