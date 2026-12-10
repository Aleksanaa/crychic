// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
)

const inviteSelf = id.UserID("@me:example.org")

func invitedRoom(t *testing.T, roomID id.RoomID, stateJSON string) *database.InvitedRoom {
	t.Helper()
	var evts []*event.Event
	if err := json.Unmarshal([]byte(stateJSON), &evts); err != nil {
		t.Fatalf("bad invite state: %v", err)
	}
	return &database.InvitedRoom{
		ID:          roomID,
		CreatedAt:   jsontime.UM(time.UnixMilli(1700000000000)),
		InviteState: evts,
	}
}

func TestConvertInviteReadsStrippedState(t *testing.T) {
	ir := invitedRoom(t, "!space:example.org", `[
		{"type":"m.room.create","state_key":"","sender":"@bob:example.org","content":{"type":"m.space"}},
		{"type":"m.room.name","state_key":"","sender":"@bob:example.org","content":{"name":"Book Club"}},
		{"type":"m.room.canonical_alias","state_key":"","sender":"@bob:example.org","content":{"alias":"#books:example.org"}},
		{"type":"m.room.topic","state_key":"","sender":"@bob:example.org","content":{"topic":"Weekly reads"}},
		{"type":"m.room.avatar","state_key":"","sender":"@bob:example.org","content":{"url":"mxc://example.org/room"}},
		{"type":"m.room.encryption","state_key":"","sender":"@bob:example.org","content":{"algorithm":"m.megolm.v1.aes-sha2"}},
		{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob","avatar_url":"mxc://example.org/bob"}},
		{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","reason":"Join us"}}
	]`)

	got := convertInvite(ir, inviteSelf)
	want := state.Invite{
		RoomID:           "!space:example.org",
		Name:             "Book Club",
		Abbr:             "B",
		CanonicalAlias:   "#books:example.org",
		Topic:            "Weekly reads",
		AvatarMXC:        "mxc://example.org/room",
		ColorIndex:       state.ColorIndexFor("!space:example.org"),
		IsSpace:          true,
		IsEncrypted:      true,
		Inviter:          "@bob:example.org",
		InviterName:      "Bob",
		InviterAvatarMXC: "mxc://example.org/bob",
		Reason:           "Join us",
		ReceivedAt:       time.UnixMilli(1700000000000),
	}
	if !got.ReceivedAt.Equal(want.ReceivedAt) {
		t.Fatalf("ReceivedAt = %v, want %v", got.ReceivedAt, want.ReceivedAt)
	}
	got.ReceivedAt = want.ReceivedAt
	if got != want {
		t.Fatalf("convertInvite:\n got %+v\nwant %+v", got, want)
	}
}

func TestConvertInviteNameFallbacks(t *testing.T) {
	tests := []struct {
		name      string
		state     string
		wantName  string
		wantDM    bool
		wantInvBy string
	}{
		{
			name: "alias",
			state: `[
				{"type":"m.room.canonical_alias","state_key":"","sender":"@bob:example.org","content":{"alias":"#a:example.org"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
			]`,
			wantName:  "#a:example.org",
			wantInvBy: "@bob:example.org",
		},
		{
			name: "direct chat uses inviter display name",
			state: `[
				{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
			]`,
			wantName:  "Bob",
			wantDM:    true,
			wantInvBy: "Bob",
		},
		{
			name: "direct chat without inviter profile uses inviter ID",
			state: `[
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite","is_direct":true}}
			]`,
			wantName:  "@bob:example.org",
			wantDM:    true,
			wantInvBy: "@bob:example.org",
		},
		{
			name: "unnamed group falls back to room ID",
			state: `[
				{"type":"m.room.member","state_key":"@bob:example.org","sender":"@bob:example.org","content":{"membership":"join","displayname":"Bob"}},
				{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}
			]`,
			wantName:  "!r:example.org",
			wantInvBy: "Bob",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := convertInvite(invitedRoom(t, "!r:example.org", tt.state), inviteSelf)
			if got.Name != tt.wantName || got.IsDirect != tt.wantDM || got.InviterName != tt.wantInvBy {
				t.Fatalf("got Name=%q IsDirect=%v InviterName=%q", got.Name, got.IsDirect, got.InviterName)
			}
		})
	}
}

func TestApplyInvitesLockedLifecycle(t *testing.T) {
	const member = `[{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}]`
	st := state.NewStore()
	st.Account.UserID = inviteSelf

	applyInvitesLocked(st, &jsoncmd.SyncComplete{InvitedRooms: []*database.InvitedRoom{
		invitedRoom(t, "!join:example.org", member),
		invitedRoom(t, "!reject:example.org", member),
		invitedRoom(t, "!keep:example.org", member),
	}})
	if len(st.Invites) != 3 || st.Invites["!keep:example.org"].Inviter != "@bob:example.org" {
		t.Fatalf("invites after add: %+v", st.Invites)
	}

	applyInvitesLocked(st, &jsoncmd.SyncComplete{
		Rooms:     map[id.RoomID]*jsoncmd.SyncRoom{"!join:example.org": {}},
		LeftRooms: []id.RoomID{"!reject:example.org"},
	})
	if _, ok := st.Invites["!join:example.org"]; ok {
		t.Fatal("joined room is still an invite")
	}
	if _, ok := st.Invites["!reject:example.org"]; ok {
		t.Fatal("left room is still an invite")
	}
	if _, ok := st.Invites["!keep:example.org"]; !ok {
		t.Fatal("untouched invite was dropped")
	}

	st.Clear()
	if len(st.Invites) != 0 {
		t.Fatalf("Clear kept invites: %+v", st.Invites)
	}
}

func TestApplySyncCompleteStoresInvites(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.store.WithLock(func(st *state.Store) { st.Account.UserID = inviteSelf })
	s.applySyncComplete(&jsoncmd.SyncComplete{InvitedRooms: []*database.InvitedRoom{
		invitedRoom(t, "!r:example.org", `[{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}]`),
	}})
	s.store.WithRLock(func(st *state.Store) {
		if _, ok := st.Invites["!r:example.org"]; !ok {
			t.Fatalf("invite not stored: %+v", st.Invites)
		}
	})
}

// fakeHomeserver answers the client-server endpoints the invite actions use
// and records every request as "METHOD path" plus the request body.
type fakeHomeserver struct {
	mu        sync.Mutex
	requests  []string
	bodies    map[string][]byte
	ignored   string
	leaveCode int
	// leaveErr is the errcode sent with leaveCode; empty means M_FORBIDDEN.
	leaveErr string
}

func (f *fakeHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	key := r.Method + " " + r.URL.Path
	f.mu.Lock()
	f.requests = append(f.requests, key)
	f.bodies[key] = body
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "GET /_matrix/client/v3/user/@me:example.org/account_data/m.ignored_user_list":
		if f.ignored == "" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"not found"}`))
			return
		}
		_, _ = w.Write([]byte(f.ignored))
	case "PUT /_matrix/client/v3/user/@me:example.org/account_data/m.ignored_user_list":
		_, _ = w.Write([]byte(`{}`))
	case "POST /_matrix/client/v3/rooms/!r:example.org/leave":
		if f.leaveCode != 0 {
			errCode := f.leaveErr
			if errCode == "" {
				errCode = "M_FORBIDDEN"
			}
			w.WriteHeader(f.leaveCode)
			_, _ = w.Write([]byte(`{"errcode":"` + errCode + `","error":"refused"}`))
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case "POST /_matrix/client/v3/join/!r:example.org":
		_, _ = w.Write([]byte(`{"room_id":"!r:example.org"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

func (f *fakeHomeserver) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.requests...)
}

// newInviteService opens a real hicli database, stores one pending invite from
// @bob:example.org to !r:example.org, and points the client at hs.
func newInviteService(t *testing.T, hs *fakeHomeserver) *Service {
	t.Helper()
	hs.bodies = make(map[string][]byte)
	svc := newHicliTestService(t, hs)

	ctx := context.Background()
	ir := invitedRoom(t, "!r:example.org", `[{"type":"m.room.member","state_key":"@me:example.org","sender":"@bob:example.org","content":{"membership":"invite"}}]`)
	if err := svc.client.DB.InvitedRoom.Upsert(ctx, ir); err != nil {
		t.Fatalf("store invite: %v", err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		applyInvitesLocked(st, &jsoncmd.SyncComplete{InvitedRooms: []*database.InvitedRoom{ir}})
	})
	return svc
}

// newHicliTestService opens a real hicli database logged in as inviteSelf and
// points the client at hs.
func newHicliTestService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	tmp := t.TempDir()
	dirs := config.Dirs{
		Config: filepath.Join(tmp, "config"),
		Data:   filepath.Join(tmp, "data"),
		Cache:  filepath.Join(tmp, "cache"),
	}
	for _, d := range []string{dirs.Config, dirs.Data, dirs.Cache} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}
	cacheStore, err := cache.Open(filepath.Join(dirs.Cache, "cache.db"), 8*1024*1024)
	if err != nil {
		t.Fatalf("open cache: %v", err)
	}
	t.Cleanup(func() { _ = cacheStore.Close() })

	ctx := context.Background()
	svc, err := NewService(dirs, zerolog.Nop(), state.NewStore(), cacheStore, func() {})
	if err != nil {
		t.Fatalf("new service: %v", err)
	}
	t.Cleanup(svc.Stop)
	if err := svc.LoadLocal(ctx); err != nil {
		t.Fatalf("load local: %v", err)
	}

	srv := httptest.NewServer(hs)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, inviteSelf, "token")
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	svc.client.Client = cli
	svc.client.Account = &database.Account{UserID: inviteSelf}
	return svc
}

func assertInviteGone(t *testing.T, svc *Service) {
	t.Helper()
	svc.store.WithRLock(func(st *state.Store) {
		if _, ok := st.Invites["!r:example.org"]; ok {
			t.Fatal("invite still in store")
		}
	})
	ir, err := svc.client.DB.InvitedRoom.Get(context.Background(), "!r:example.org")
	if err != nil || ir != nil {
		t.Fatalf("invite still in database: %+v, %v", ir, err)
	}
}

func TestAcceptInviteJoinsRoom(t *testing.T) {
	hs := &fakeHomeserver{}
	svc := newInviteService(t, hs)
	if err := svc.AcceptInvite(context.Background(), "!r:example.org"); err != nil {
		t.Fatalf("accept: %v", err)
	}
	if got := hs.seen(); len(got) != 1 || got[0] != "POST /_matrix/client/v3/join/!r:example.org" {
		t.Fatalf("requests = %v", got)
	}
}

func TestRejectInvite(t *testing.T) {
	for _, tt := range []struct {
		name      string
		leaveCode int
	}{
		{name: "leave succeeds"},
		{name: "invite already revoked", leaveCode: http.StatusForbidden},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hs := &fakeHomeserver{leaveCode: tt.leaveCode}
			svc := newInviteService(t, hs)
			if err := svc.RejectInvite(context.Background(), "!r:example.org"); err != nil {
				t.Fatalf("reject: %v", err)
			}
			if got := hs.seen(); len(got) != 1 || got[0] != "POST /_matrix/client/v3/rooms/!r:example.org/leave" {
				t.Fatalf("requests = %v", got)
			}
			assertInviteGone(t, svc)
		})
	}
}

func TestRejectInviteAndIgnoreInviter(t *testing.T) {
	const listPath = "/_matrix/client/v3/user/@me:example.org/account_data/m.ignored_user_list"
	for _, tt := range []struct {
		name     string
		existing string
		want     []id.UserID
	}{
		{name: "no list yet", want: []id.UserID{"@bob:example.org"}},
		{
			name:     "keeps existing entries",
			existing: `{"ignored_users":{"@spam:example.org":{}}}`,
			want:     []id.UserID{"@bob:example.org", "@spam:example.org"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			hs := &fakeHomeserver{ignored: tt.existing}
			svc := newInviteService(t, hs)
			if err := svc.RejectInviteAndIgnoreInviter(context.Background(), "!r:example.org"); err != nil {
				t.Fatalf("reject and ignore: %v", err)
			}
			want := []string{"GET " + listPath, "PUT " + listPath, "POST /_matrix/client/v3/rooms/!r:example.org/leave"}
			if got := hs.seen(); !slices.Equal(got, want) {
				t.Fatalf("requests = %v, want %v", got, want)
			}
			var put event.IgnoredUserListEventContent
			if err := json.Unmarshal(hs.bodies["PUT "+listPath], &put); err != nil {
				t.Fatalf("bad ignore list body: %v", err)
			}
			if len(put.IgnoredUsers) != len(tt.want) {
				t.Fatalf("ignored users = %v, want %v", put.IgnoredUsers, tt.want)
			}
			for _, uid := range tt.want {
				if _, ok := put.IgnoredUsers[uid]; !ok {
					t.Fatalf("ignored users = %v, missing %s", put.IgnoredUsers, uid)
				}
			}
			assertInviteGone(t, svc)
		})
	}
}

func TestRejectInviteAndIgnoreInviterKeepsInviteOnIgnoreFailure(t *testing.T) {
	hs := &fakeHomeserver{ignored: `not json`}
	svc := newInviteService(t, hs)
	if err := svc.RejectInviteAndIgnoreInviter(context.Background(), "!r:example.org"); err == nil {
		t.Fatal("expected error")
	}
	for _, req := range hs.seen() {
		if req == "POST /_matrix/client/v3/rooms/!r:example.org/leave" {
			t.Fatal("left the room although ignoring failed")
		}
	}
	svc.store.WithRLock(func(st *state.Store) {
		if _, ok := st.Invites["!r:example.org"]; !ok {
			t.Fatal("invite dropped although ignoring failed")
		}
	})
}
