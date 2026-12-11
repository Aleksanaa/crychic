// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestSearchRoomDirectory(t *testing.T) {
	var gotServer string
	var gotBody map[string]any
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/publicRooms" || r.Method != http.MethodPost {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		gotServer = r.URL.Query().Get("server")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"chunk":[
			{"room_id":"!a:example.org","name":"Alpha","canonical_alias":"#alpha:example.org","num_joined_members":12,"join_rule":"public","world_readable":true,"guest_can_join":false},
			{"room_id":"!s:example.org","name":"Space","room_type":"m.space","num_joined_members":3,"world_readable":false,"guest_can_join":false},
			{"room_id":"","num_joined_members":0,"world_readable":false,"guest_can_join":false}
		],"next_batch":"n1","total_room_count_estimate":40}`)
	}, nil, func(s *state.Store) {
		s.Rooms["!a:example.org"] = &state.Room{ID: "!a:example.org"}
	})

	page, err := svc.SearchRoomDirectory(context.Background(), " alpha ", "https://matrix.org/", DirectoryNetworkFilter{All: true, InstanceID: "irc"}, "s0")
	if err != nil {
		t.Fatal(err)
	}
	if gotServer != "matrix.org" {
		t.Errorf("server = %q", gotServer)
	}
	if gotBody["since"] != "s0" || gotBody["filter"].(map[string]any)["generic_search_term"] != "alpha" ||
		gotBody["third_party_instance_id"] != "irc" || gotBody["include_all_networks"] != nil {
		t.Errorf("body = %v", gotBody)
	}
	if page.NextBatch != "n1" || page.Total != 40 || len(page.Rooms) != 2 {
		t.Fatalf("page = %+v", page)
	}
	a, sp := page.Rooms[0], page.Rooms[1]
	if a.Name != "Alpha" || a.Alias != "#alpha:example.org" || a.Members != 12 || !a.Joined || !a.WorldReadable || a.IsSpace {
		t.Errorf("alpha = %+v", a)
	}
	if !sp.IsSpace || sp.Joined {
		t.Errorf("space = %+v", sp)
	}
}

func TestSearchRoomDirectoryOwnServerAndRepeatedToken(t *testing.T) {
	var rawQuery string
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"chunk":[],"next_batch":"same","total_room_count_estimate":0}`)
	}, nil, nil)

	page, err := svc.SearchRoomDirectory(context.Background(), "", "Example.org", DirectoryNetworkFilter{All: true}, "same")
	if err != nil {
		t.Fatal(err)
	}
	if rawQuery != "include_all_networks=true&limit=30&since=same" {
		t.Errorf("query = %q, want no server for the own homeserver", rawQuery)
	}
	if page.NextBatch != "" {
		t.Errorf("NextBatch = %q, want empty for a repeated token", page.NextBatch)
	}
}

func TestSearchRoomDirectoryPassesServerErrors(t *testing.T) {
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, `{"errcode":"M_FORBIDDEN","error":"Directory is private"}`)
	}, nil, nil)
	_, err := svc.SearchRoomDirectory(context.Background(), "x", "other.org", DirectoryNetworkFilter{}, "")
	if !errors.Is(err, mautrix.MForbidden) {
		t.Fatalf("err = %v, want M_FORBIDDEN", err)
	}
}

func TestSearchRoomDirectoryTimeout(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := svc.SearchRoomDirectory(ctx, "", "slow.example", DirectoryNetworkFilter{}, ""); !errors.Is(err, ErrDirectoryTimeout) {
		t.Fatalf("err = %v, want ErrDirectoryTimeout", err)
	}
}

func TestSearchUserDirectory(t *testing.T) {
	var gotBody map[string]any
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/user_directory/search" {
			t.Errorf("path = %s", r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"limited":true,"results":[
			{"user_id":"@me:example.org","display_name":"Me"},
			{"user_id":"@alice:example.org","displayname":"Alice","avatar_url":"mxc://example.org/a"},
			{"user_id":""}
		]}`)
	}, nil, nil)

	res, err := svc.SearchUserDirectory(context.Background(), " ali ")
	if err != nil {
		t.Fatal(err)
	}
	if gotBody["search_term"] != "ali" || gotBody["limit"] != float64(userDirectoryLimit) {
		t.Errorf("body = %v", gotBody)
	}
	want := DirectoryUser{UserID: id.UserID("@alice:example.org"), DisplayName: "Alice", AvatarMXC: "mxc://example.org/a"}
	if !res.Limited || len(res.Users) != 1 || res.Users[0] != want {
		t.Fatalf("res = %+v", res)
	}
}

func TestSearchUserDirectoryEmptyQuerySkipsRequest(t *testing.T) {
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected request")
	}, nil, nil)
	res, err := svc.SearchUserDirectory(context.Background(), "  ")
	if err != nil || len(res.Users) != 0 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
}
