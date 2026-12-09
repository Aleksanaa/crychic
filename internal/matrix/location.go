// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// parseLocation reads an m.location message. geo_uri is the spec field;
// MSC3488 senders also carry m.location and m.asset (or their unstable
// prefixes).
func parseLocation(raw []byte, msgType, body string) *state.Location {
	if msgType != string(event.MsgLocation) {
		return nil
	}
	ext := extensibleField(raw, "m\\.location", "org\\.matrix\\.msc3488\\.location")
	uri := gjson.GetBytes(raw, "geo_uri").Str
	if uri == "" {
		uri = ext.Get("uri").Str
	}
	lat, lon, ok := parseGeoURI(uri)
	if !ok {
		return nil
	}
	loc := &state.Location{
		Latitude:  lat,
		Longitude: lon,
		// MSC3488: a missing asset type means the sender's own location.
		Self:        extensibleField(raw, "m\\.asset", "org\\.matrix\\.msc3488\\.asset").Get("type").Str != "m.pin",
		Description: strings.TrimSpace(ext.Get("description").Str),
		ThumbMXC:    id.ContentURIString(gjson.GetBytes(raw, "info.thumbnail_url").Str),
		ThumbMime:   gjson.GetBytes(raw, "info.thumbnail_info.mimetype").Str,
		ThumbWidth:  int(gjson.GetBytes(raw, "info.thumbnail_info.w").Int()),
		ThumbHeight: int(gjson.GetBytes(raw, "info.thumbnail_info.h").Int()),
	}
	// Element's fallback body embeds the geo URI and a timestamp, so it is
	// no description.
	if body = strings.TrimSpace(body); loc.Description == "" && !strings.Contains(strings.ToLower(body), "geo:") {
		loc.Description = body
	}
	if f := gjson.GetBytes(raw, "info.thumbnail_file"); f.IsObject() {
		var enc event.EncryptedFileInfo
		if err := json.Unmarshal([]byte(f.Raw), &enc); err == nil && enc.URL != "" {
			loc.ThumbFile = &enc
			loc.ThumbMXC = enc.URL
		}
	}
	return loc
}

func extensibleField(raw []byte, stable, unstable string) gjson.Result {
	if r := gjson.GetBytes(raw, stable); r.Exists() {
		return r
	}
	return gjson.GetBytes(raw, unstable)
}

// parseGeoURI extracts WGS-84 latitude and longitude from an RFC 5870 geo URI.
func parseGeoURI(uri string) (lat, lon float64, ok bool) {
	if len(uri) < 4 || !strings.EqualFold(uri[:4], "geo:") {
		return 0, 0, false
	}
	coords, params, _ := strings.Cut(uri[4:], ";")
	for p := range strings.SplitSeq(params, ";") {
		k, v, _ := strings.Cut(p, "=")
		if strings.EqualFold(k, "crs") && !strings.EqualFold(v, "wgs84") {
			return 0, 0, false
		}
	}
	parts := strings.Split(coords, ",")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, 0, false
	}
	lat, err1 := strconv.ParseFloat(parts[0], 64)
	lon, err2 := strconv.ParseFloat(parts[1], 64)
	if err1 != nil || err2 != nil || !(lat >= -90 && lat <= 90) || !(lon >= -180 && lon <= 180) {
		return 0, 0, false
	}
	return lat, lon, true
}
