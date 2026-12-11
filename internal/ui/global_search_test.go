// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"maunium.net/go/mautrix/id"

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

	got := keys(globalSearchRows("", joined, public, false))
	want := []string{"header-joined", "joined:!a:x.org", "header-public", "public:!b:x.org"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}

	got = keys(globalSearchRows("", nil, public, true))
	want = []string{"header-public", "public:!a:x.org", "public:!b:x.org", "status"}
	if !slices.Equal(got, want) {
		t.Fatalf("loading rows = %v, want %v", got, want)
	}

	got = keys(globalSearchRows("", joined, public[:1], false))
	want = []string{"header-joined", "joined:!a:x.org", "header-public", "status"}
	if !slices.Equal(got, want) {
		t.Fatalf("rows without other public rooms = %v, want %v", got, want)
	}

	got = keys(globalSearchRows("#new:x.org", joined, nil, false))
	want = []string{"address:#new:x.org", "header-joined", "joined:!a:x.org", "header-public", "status"}
	if !slices.Equal(got, want) {
		t.Fatalf("address rows = %v, want %v", got, want)
	}
	aliased := []state.Room{{ID: "!a:x.org", CanonicalAlias: "#a:x.org"}}
	if got := keys(globalSearchRows("#A:x.org", aliased, nil, false)); got[0] != "header-joined" {
		t.Fatalf("a joined room's address must not be offered to join: %v", got)
	}
}

func TestJoinedRoomsMatching(t *testing.T) {
	var rooms []state.Room
	for _, name := range []string{"Lobby", "Lounge", "Dev", "L1", "L2", "L3", "L4", "L5", "L6", "L7"} {
		rooms = append(rooms, state.Room{ID: id.RoomID("!" + name + ":x.org"), Name: name})
	}
	if got := joinedRoomsMatching(rooms, "  "); len(got) != 0 {
		t.Fatalf("an empty query must list no joined room, got %d", len(got))
	}
	if got := joinedRoomsMatching(rooms, "l"); len(got) != globalSearchJoinedLimit {
		t.Fatalf("matches = %d, want the cap %d", len(got), globalSearchJoinedLimit)
	}
	if got := joinedRoomsMatching(rooms, "dev"); len(got) != 1 || got[0].Name != "Dev" {
		t.Fatalf("matches = %+v, want Dev", got)
	}
}

func TestNetworkMenuEntries(t *testing.T) {
	got := networkMenuEntries([]matrix.DirectoryNetwork{
		{Protocol: "gitter", InstanceID: "g"},
		{Protocol: "irc", InstanceID: "libera"},
		{Protocol: "irc", InstanceID: "oftc"},
	})
	var keys []string
	for _, e := range got {
		keys = append(keys, e.key())
	}
	want := []string{"heading:gitter", "network:g", "heading:irc", "network:libera", "network:oftc"}
	if !slices.Equal(keys, want) {
		t.Fatalf("entries = %v, want %v", keys, want)
	}
}

func TestServerNameList(t *testing.T) {
	if got := normalizeServerName(" https://Matrix.org/ "); got != "Matrix.org" {
		t.Errorf("normalized = %q", got)
	}
	list := addServerName(nil, "a.org")
	list = addServerName(list, "b.org")
	list = addServerName(list, "A.org")
	if !slices.Equal(list, []string{"a.org", "b.org"}) {
		t.Fatalf("added = %v", list)
	}
	if got := removeServerName(list, "A.ORG"); !slices.Equal(got, []string{"b.org"}) || len(list) != 2 {
		t.Fatalf("removed = %v, original = %v", got, list)
	}
}

func TestRoomAddress(t *testing.T) {
	for q, want := range map[string]string{
		" #room:x.org ": "#room:x.org",
		"!abc:x.org":    "!abc:x.org",
		"!abc":          "!abc",
		"#room":         "",
		"!":             "",
		"#a b:x.org":    "",
		"room":          "",
	} {
		if got := roomAddress(q); got != want {
			t.Errorf("roomAddress(%q) = %q, want %q", q, got, want)
		}
	}
}

func searchRowKeys(rows []globalSearchRow) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r.key())
	}
	return out
}

func TestGlobalSearchPeopleRows(t *testing.T) {
	alice := matrix.DirectoryUser{UserID: "@alice:x.org", DisplayName: "Alice"}
	bob := matrix.DirectoryUser{UserID: "@bob:x.org"}

	rows := globalSearchPeopleRows("@bob:x.org", []matrix.DirectoryUser{alice}, []matrix.DirectoryUser{alice, bob}, false)
	if got, want := searchRowKeys(rows), []string{"user:@bob:x.org", "user:@alice:x.org"}; !slices.Equal(got, want) {
		t.Fatalf("typed user ID rows = %v, want %v", got, want)
	}

	rows = globalSearchPeopleRows("@new:y.org", nil, nil, true)
	if got, want := searchRowKeys(rows), []string{"user:@new:y.org", "status"}; !slices.Equal(got, want) {
		t.Fatalf("unknown user ID rows = %v, want %v", got, want)
	}

	if rows := globalSearchPeopleRows("nobody", nil, nil, false); !slices.Equal(searchRowKeys(rows), []string{"status"}) {
		t.Fatalf("no match rows = %v", searchRowKeys(rows))
	}
	if rows := globalSearchPeopleRows("", nil, nil, false); len(rows) != 0 {
		t.Fatalf("empty query rows = %v", searchRowKeys(rows))
	}
}

func TestLocalPeopleMatching(t *testing.T) {
	st := state.NewStore()
	st.Account.UserID = "@me:x.org"
	st.Members["!a:x.org"] = []state.Member{
		{UserID: "@me:x.org", DisplayName: "Ali Me"},
		{UserID: "@zed:x.org", DisplayName: "Zed Ali"},
		{UserID: "@alice:x.org", DisplayName: "Alice"},
	}
	st.Members["!b:x.org"] = []state.Member{{UserID: "@alice:x.org", DisplayName: "Alice"}, {UserID: "@carol:x.org"}}

	got := localPeopleMatching(st, " ali ", 10)
	want := []id.UserID{"@alice:x.org", "@zed:x.org"}
	var ids []id.UserID
	for _, u := range got {
		ids = append(ids, u.UserID)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("matches = %v, want %v", ids, want)
	}
	if got := localPeopleMatching(st, "ali", 1); len(got) != 1 {
		t.Fatalf("limit not applied: %v", got)
	}
}
