// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func newMutualRoomsTestService(t *testing.T, handler http.HandlerFunc, spec *mautrix.RespVersions, seed func(*state.Store)) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}
	cli.SpecVersions = spec

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = "@me:example.org"
		if seed != nil {
			seed(s)
		}
	})
	return &Service{
		store:  st,
		client: &hicli.HiClient{Client: cli},
	}
}

func TestGetMutualRoomsPaginationDedupAndResolution(t *testing.T) {
	type reqRecord struct {
		path    string
		userID  string
		hasFrom bool
		from    string
	}
	var reqs []reqRecord

	spec := &mautrix.RespVersions{
		Versions: []mautrix.SpecVersion{mautrix.SpecV119},
	}

	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		reqs = append(reqs, reqRecord{
			path:    r.URL.Path,
			userID:  q.Get("user_id"),
			hasFrom: q.Has("from"),
			from:    q.Get("from"),
		})
		w.Header().Set("Content-Type", "application/json")
		switch q.Get("from") {
		case "":
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined:    []id.RoomID{"!zeta:example.org", "!space:example.org", "!dm:example.org"},
				NextBatch: "batch-1",
				Count:     6,
			})
		case "batch-1":
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined:    []id.RoomID{"!dm:example.org", "!alpha:example.org", ""},
				NextBatch: "batch-2",
				Count:     6,
			})
		case "batch-2":
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined: []id.RoomID{"!unknown:example.org", "!alias:example.org"},
				Count:  6,
			})
		default:
			t.Errorf("unexpected from token %q", q.Get("from"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}, spec, func(s *state.Store) {
		s.Rooms["!space:example.org"] = &state.Room{
			ID:      "!space:example.org",
			Name:    "Community Space",
			IsSpace: true,
		}
		s.Rooms["!dm:example.org"] = &state.Room{
			ID:          "!dm:example.org",
			Name:        "Alice",
			Abbr:        "A",
			AvatarMXC:   "mxc://example.org/alice",
			ColorIndex:  3,
			DMUserID:    "@alice:example.org",
			IsEncrypted: true,
		}
		s.Rooms["!alpha:example.org"] = &state.Room{
			ID:          "!alpha:example.org",
			Name:        "Alpha Lounge",
			Abbr:        "AL",
			AvatarMXC:   "mxc://example.org/alpha",
			ColorIndex:  5,
			IsEncrypted: false,
		}
		s.Rooms["!zeta:example.org"] = &state.Room{
			ID:          "!zeta:example.org",
			Name:        "zeta club",
			ColorIndex:  7,
			IsEncrypted: true,
		}
		s.Rooms["!alias:example.org"] = &state.Room{
			ID:             "!alias:example.org",
			CanonicalAlias: "#named:example.org",
			ColorIndex:     2,
		}
	})

	res, err := svc.GetMutualRooms(context.Background(), "@alice:example.org")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.FromFallback {
		t.Fatal("expected server result, got fallback")
	}
	if len(reqs) != 3 {
		t.Fatalf("request count = %d, want 3", len(reqs))
	}
	if reqs[0].path != "/_matrix/client/v1/mutual_rooms" || reqs[0].hasFrom || reqs[0].userID != "@alice:example.org" {
		t.Fatalf("page 0 request = %+v", reqs[0])
	}
	if !reqs[1].hasFrom || reqs[1].from != "batch-1" {
		t.Fatalf("page 1 request = %+v", reqs[1])
	}
	if !reqs[2].hasFrom || reqs[2].from != "batch-2" {
		t.Fatalf("page 2 request = %+v", reqs[2])
	}

	if res.TotalCount != 5 || len(res.Rooms) != 5 {
		t.Fatalf("got TotalCount=%d len(Rooms)=%d (%+v), want 5", res.TotalCount, len(res.Rooms), res.Rooms)
	}

	wantOrder := []id.RoomID{
		"!alias:example.org",
		"!dm:example.org",
		"!alpha:example.org",
		"!zeta:example.org",
		"!unknown:example.org",
	}
	for i, wantID := range wantOrder {
		if res.Rooms[i].RoomID != wantID {
			t.Fatalf("room[%d].RoomID = %s, want %s (all: %+v)", i, res.Rooms[i].RoomID, wantID, res.Rooms)
		}
	}

	aliasRoom := res.Rooms[0]
	if aliasRoom.Name != "#named:example.org" || aliasRoom.Abbr != "N" {
		t.Errorf("aliasRoom = %+v", aliasRoom)
	}
	dm := res.Rooms[1]
	if dm.Name != "Alice" || dm.Abbr != "A" || dm.AvatarMXC != "mxc://example.org/alice" || dm.ColorIndex != 3 || !dm.IsDM || !dm.IsEncrypted || dm.IsSpace {
		t.Errorf("dm metadata mismatch: %+v", dm)
	}
	alpha := res.Rooms[2]
	if alpha.Name != "Alpha Lounge" || alpha.Abbr != "AL" || alpha.IsDM || alpha.IsEncrypted {
		t.Errorf("alpha metadata mismatch: %+v", alpha)
	}
	zeta := res.Rooms[3]
	if zeta.Name != "zeta club" || zeta.Abbr != "Z" || !zeta.IsEncrypted {
		t.Errorf("zeta metadata mismatch: %+v", zeta)
	}
	unk := res.Rooms[4]
	if unk.Name != "!unknown:example.org" || unk.Abbr != "U" || unk.ColorIndex != state.ColorIndexFor("!unknown:example.org") {
		t.Errorf("unknown room fallback mismatch: %+v", unk)
	}
}

func TestGetMutualRoomsUnstableEndpoint(t *testing.T) {
	var gotPath string
	spec := &mautrix.RespVersions{
		UnstableFeatures: map[string]bool{
			mautrix.FeatureUnstableMutualRooms.UnstableFlag: true,
		},
	}
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
			Joined: []id.RoomID{"!r1:example.org"},
			Count:  1,
		})
	}, spec, func(s *state.Store) {
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "General"}
	})

	res, err := svc.GetMutualRooms(context.Background(), "@bob:example.org")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := "/_matrix/client/unstable/uk.half-shot.msc2666/user/mutual_rooms"; gotPath != want {
		t.Fatalf("path = %q, want %q", gotPath, want)
	}
	if res.TotalCount != 1 || res.Rooms[0].Name != "General" {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestGetMutualRoomsSelfAndEmptyGuards(t *testing.T) {
	var hits atomic.Int32
	svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}, nil, nil)

	for _, uid := range []id.UserID{"", "@me:example.org"} {
		res, err := svc.GetMutualRooms(context.Background(), uid)
		if err != nil {
			t.Fatalf("uid=%q unexpected error: %v", uid, err)
		}
		if res == nil || len(res.Rooms) != 0 || res.TotalCount != 0 {
			t.Fatalf("uid=%q got %+v, want empty result", uid, res)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("expected 0 HTTP requests for empty/self userID, got %d", hits.Load())
	}

	svc.store = nil
	res, err := svc.GetMutualRooms(context.Background(), "@me:example.org")
	if err != nil || len(res.Rooms) != 0 || hits.Load() != 0 {
		t.Fatalf("client-only self guard failed: res=%+v err=%v hits=%d", res, err, hits.Load())
	}
}

func TestGetMutualRoomsPaginationLoopGuards(t *testing.T) {
	t.Run("repeated next_batch stops immediately", func(t *testing.T) {
		var calls atomic.Int32
		svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined:    []id.RoomID{"!r1:example.org"},
				NextBatch: "same-token",
			})
		}, nil, nil)

		res, err := svc.GetMutualRooms(context.Background(), "@alice:example.org")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if calls.Load() != 2 {
			t.Fatalf("calls = %d, want 2 (initial + 1 repeat detected)", calls.Load())
		}
		if res.TotalCount != 1 {
			t.Fatalf("TotalCount = %d, want 1", res.TotalCount)
		}
	})

	t.Run("max page limit caps infinite pagination", func(t *testing.T) {
		var calls atomic.Int32
		svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
			n := calls.Add(1)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined:    []id.RoomID{id.RoomID(fmt.Sprintf("!r%02d:example.org", n))},
				NextBatch: fmt.Sprintf("tok-%d", n),
			})
		}, nil, nil)

		res, err := svc.GetMutualRooms(context.Background(), "@alice:example.org")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if int(calls.Load()) != maxMutualRoomsPages {
			t.Fatalf("calls = %d, want %d", calls.Load(), maxMutualRoomsPages)
		}
		if res.TotalCount != maxMutualRoomsPages {
			t.Fatalf("TotalCount = %d, want %d", res.TotalCount, maxMutualRoomsPages)
		}
	})
}

func TestGetMutualRoomsFallbackWhenUnsupported(t *testing.T) {
	seedLocal := func(s *state.Store) {
		s.Rooms["!space:example.org"] = &state.Room{ID: "!space:example.org", Name: "Space", IsSpace: true}
		s.Rooms["!shared:example.org"] = &state.Room{ID: "!shared:example.org", Name: "Engineering", IsEncrypted: true}
		s.Rooms["!dm:example.org"] = &state.Room{ID: "!dm:example.org", Name: "Alice", DMUserID: "@alice:example.org", IsEncrypted: true}
		s.Rooms["!other:example.org"] = &state.Room{ID: "!other:example.org", Name: "Other Room"}
		s.Members["!space:example.org"] = []state.Member{{UserID: "@alice:example.org"}}
		s.Members["!shared:example.org"] = []state.Member{{UserID: "@alice:example.org"}, {UserID: "@me:example.org"}}
		s.Members["!other:example.org"] = []state.Member{{UserID: "@bob:example.org"}}
	}

	tests := []struct {
		name     string
		spec     *mautrix.RespVersions
		status   int
		body     string
		wantHits int32
	}{
		{
			name:     "SpecVersions lacks feature",
			spec:     &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV111}},
			status:   http.StatusOK,
			body:     "{}",
			wantHits: 0,
		},
		{
			name:     "404 M_UNRECOGNIZED",
			status:   http.StatusNotFound,
			body:     `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`,
			wantHits: 1,
		},
		{
			name:     "405 M_UNRECOGNIZED",
			status:   http.StatusMethodNotAllowed,
			body:     `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`,
			wantHits: 1,
		},
		{
			name:     "bare 404 from proxy",
			status:   http.StatusNotFound,
			body:     "404 page not found",
			wantHits: 1,
		},
		{
			name:     "501 M_UNSUPPORTED",
			status:   http.StatusNotImplemented,
			body:     `{"errcode":"M_UNSUPPORTED","error":"Not supported"}`,
			wantHits: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var hits atomic.Int32
			svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}, tt.spec, seedLocal)

			res, err := svc.GetMutualRooms(context.Background(), "@alice:example.org")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if hits.Load() != tt.wantHits {
				t.Fatalf("hits = %d, want %d", hits.Load(), tt.wantHits)
			}
			if !res.FromFallback {
				t.Fatal("expected FromFallback=true")
			}
			if res.TotalCount != 2 || len(res.Rooms) != 2 {
				t.Fatalf("got %+v, want 2 local mutual rooms (Alice DM + Engineering, excluding Space)", res)
			}
			if res.Rooms[0].RoomID != "!dm:example.org" || !res.Rooms[0].IsDM {
				t.Errorf("rooms[0] = %+v, want Alice DM", res.Rooms[0])
			}
			if res.Rooms[1].RoomID != "!shared:example.org" || res.Rooms[1].Name != "Engineering" {
				t.Errorf("rooms[1] = %+v, want Engineering", res.Rooms[1])
			}
		})
	}
}

func TestGetMutualRoomsPropagatesOtherErrors(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
	}{
		{"404 M_NOT_FOUND", http.StatusNotFound, `{"errcode":"M_NOT_FOUND","error":"Not found"}`},
		{"429 M_LIMIT_EXCEEDED", http.StatusTooManyRequests, `{"errcode":"M_LIMIT_EXCEEDED","error":"Too many requests"}`},
		{"500 internal error", http.StatusInternalServerError, `{"errcode":"M_UNKNOWN","error":"boom"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, tt.body)
			}, nil, nil)

			res, err := svc.GetMutualRooms(context.Background(), "@alice:example.org")
			if err == nil {
				t.Fatalf("expected error, got res=%+v", res)
			}
		})
	}

	svc := &Service{store: state.NewStore()}
	if _, err := svc.GetMutualRooms(context.Background(), "@alice:example.org"); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("nil client err = %v, want ErrClientUnavailable", err)
	}
}

func TestGetMutualRoomsDBFallbackAndMetadata(t *testing.T) {
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)

	// !a:example.org has Alice joined in CurrentState (not loaded in st.Members).
	// !b:example.org has Alice left in CurrentState (even though DMUserID was set).
	// !dbonly:example.org exists only in DB.Room (not in st.Rooms) with name + encryption.
	// !dbspace:example.org exists only in DB.Room as an m.space.
	for _, rid := range []id.RoomID{"!dbonly:example.org", "!dbspace:example.org"} {
		if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, rid); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sqlDB.Exec(
		`UPDATE room SET name = ?, encryption_event = ? WHERE room_id = ?`,
		"DB Resolved Room", `{"algorithm":"m.megolm.v1.aes-sha2"}`, "!dbonly:example.org",
	); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.Exec(
		`UPDATE room SET name = ?, creation_content = ? WHERE room_id = ?`,
		"DB Space", `{"type":"m.space"}`, "!dbspace:example.org",
	); err != nil {
		t.Fatal(err)
	}

	insertMember := func(rid id.RoomID, evtID id.EventID, membership event.Membership) {
		stateKey := "@alice:example.org"
		content, _ := json.Marshal(event.MemberEventContent{Membership: membership})
		rowID, err := db.Event.Upsert(ctx, &database.Event{
			RoomID:    rid,
			ID:        evtID,
			Sender:    "@alice:example.org",
			Type:      event.StateMember.Type,
			StateKey:  &stateKey,
			Timestamp: jsontime.UnixMilliNow(),
			Content:   content,
			Unsigned:  json.RawMessage("{}"),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.CurrentState.Set(ctx, rid, event.StateMember, stateKey, rowID, membership); err != nil {
			t.Fatal(err)
		}
	}
	insertMember("!a:example.org", "$m1:example.org", event.MembershipJoin)
	insertMember("!b:example.org", "$m2:example.org", event.MembershipLeave)

	t.Run("fallback reads CurrentState.GetMany", func(t *testing.T) {
		spec := &mautrix.RespVersions{Versions: []mautrix.SpecVersion{mautrix.SpecV111}}
		svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
			t.Fatal("unexpected HTTP call when SpecVersions lacks mutual rooms")
		}, spec, func(s *state.Store) {
			s.Rooms["!a:example.org"] = &state.Room{ID: "!a:example.org", Name: "Joined via DB"}
			s.Rooms["!b:example.org"] = &state.Room{ID: "!b:example.org", Name: "Left DM", DMUserID: "@alice:example.org"}
		})
		svc.client.DB = db

		res, err := svc.GetMutualRooms(ctx, "@alice:example.org")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !res.FromFallback || res.TotalCount != 1 || res.Rooms[0].RoomID != "!a:example.org" {
			t.Fatalf("got %+v, want only !a:example.org from DB fallback", res)
		}
	})

	t.Run("server IDs resolve metadata and exclude spaces via DB.Room", func(t *testing.T) {
		svc := newMutualRoomsTestService(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(mautrix.RespMutualRooms{
				Joined: []id.RoomID{"!dbonly:example.org", "!dbspace:example.org"},
				Count:  2,
			})
		}, nil, nil)
		svc.client.DB = db

		res, err := svc.GetMutualRooms(ctx, "@alice:example.org")
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if res.TotalCount != 1 || len(res.Rooms) != 1 {
			t.Fatalf("got %+v, want 1 non-space room", res)
		}
		r := res.Rooms[0]
		if r.RoomID != "!dbonly:example.org" || r.Name != "DB Resolved Room" || !r.IsEncrypted || r.IsSpace {
			t.Fatalf("resolved DB room mismatch: %+v", r)
		}
	})
}
