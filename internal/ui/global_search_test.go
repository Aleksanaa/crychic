// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestGlobalSearchRows(t *testing.T) {
	keys := func(rows []globalSearchRow) []string {
		var out []string
		for _, r := range rows {
			out = append(out, r.key())
		}
		return out
	}
	joined := []state.Room{{ID: "!a:x.org"}}
	public := []matrix.DirectoryRoom{{RoomID: "!a:x.org", Joined: true}, {RoomID: "!b:x.org"}}

	got := keys(globalSearchRows(joined, public, false))
	want := []string{"header-joined", "joined:!a:x.org", "header-public", "public:!b:x.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}

	got = keys(globalSearchRows(nil, public, true))
	want = []string{"header-public", "public:!a:x.org", "public:!b:x.org", "status"}
	if !slices.Equal(got, want) {
		t.Fatalf("loading rows = %v, want %v", got, want)
	}

	got = keys(globalSearchRows(joined, public[:1], false))
	want = []string{"header-joined", "joined:!a:x.org", "header-public", "status"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows without other public rooms = %v, want %v", got, want)
	}
}
