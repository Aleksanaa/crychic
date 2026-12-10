// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	ignoreRoom     id.RoomID = "!ignore:example.org"
	ignoreListPath           = "/_matrix/client/v3/user/@me:example.org/account_data/m.ignored_user_list"
)

func TestBuildIgnoredUserList(t *testing.T) {
	existing := []byte(`{"ignored_users":{"@spam:example.org":{"note":"x"}},"extra":1}`)

	content, users, changed, err := buildIgnoredUserList(existing, "@bob:example.org", true)
	if err != nil || !changed {
		t.Fatalf("ignore: changed=%v err=%v", changed, err)
	}
	if !slices.Equal(users, []id.UserID{"@bob:example.org", "@spam:example.org"}) {
		t.Fatalf("users = %v", users)
	}
	encoded, _ := json.Marshal(content)
	var got map[string]any
	_ = json.Unmarshal(encoded, &got)
	if got["extra"] != float64(1) {
		t.Fatalf("unknown key dropped: %s", encoded)
	}
	list := got["ignored_users"].(map[string]any)
	if note := list["@spam:example.org"].(map[string]any)["note"]; note != "x" {
		t.Fatalf("per-user object lost: %s", encoded)
	}

	_, users, changed, err = buildIgnoredUserList(encoded, "@bob:example.org", true)
	if err != nil || changed || len(users) != 2 {
		t.Fatalf("repeat ignore: users=%v changed=%v err=%v", users, changed, err)
	}

	content, users, changed, err = buildIgnoredUserList(encoded, "@bob:example.org", false)
	if err != nil || !changed || !slices.Equal(users, []id.UserID{"@spam:example.org"}) {
		t.Fatalf("unignore: users=%v changed=%v err=%v", users, changed, err)
	}
	if _, ok := content["extra"]; !ok {
		t.Fatal("unknown key dropped on unignore")
	}

	_, users, changed, err = buildIgnoredUserList(nil, "@bob:example.org", false)
	if err != nil || changed || len(users) != 0 {
		t.Fatalf("unignore on empty: users=%v changed=%v err=%v", users, changed, err)
	}

	if _, _, _, err := buildIgnoredUserList([]byte(`{"ignored_users":[]}`), "@bob:example.org", true); err == nil {
		t.Fatal("expected error for malformed ignored_users instead of overwriting it")
	}
}

func TestParseIgnoredUsers(t *testing.T) {
	if got := parseIgnoredUsers([]byte(`{"ignored_users":{"@b:x":{},"@a:x":{}}}`)); !slices.Equal(got, []id.UserID{"@a:x", "@b:x"}) {
		t.Fatalf("parse = %v", got)
	}
	if got := parseIgnoredUsers([]byte(`not json`)); got != nil {
		t.Fatalf("malformed parse = %v", got)
	}
}

type ignoreHomeserver struct {
	mu       sync.Mutex
	list     string
	requests []string
	put      []byte
}

func (h *ignoreHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	h.mu.Lock()
	defer h.mu.Unlock()
	key := r.Method + " " + r.URL.Path
	h.requests = append(h.requests, key)
	w.Header().Set("Content-Type", "application/json")
	switch key {
	case "GET " + ignoreListPath:
		if h.list == "" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"not found"}`))
			return
		}
		_, _ = w.Write([]byte(h.list))
	case "PUT " + ignoreListPath:
		h.put = body
		h.list = string(body)
		_, _ = w.Write([]byte(`{}`))
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

// newIgnoreService loads a room whose local timeline holds a message from
// @carol, a message from @bob, a state event from @bob, and another message
// from @carol.
func newIgnoreService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, ignoreRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	empty := ""
	evts := []*database.Event{
		{ID: "$carolfirst", Sender: "@carol:example.org", Type: "m.room.message", Content: json.RawMessage(`{"msgtype":"m.text","body":"first"}`)},
		{ID: "$bobmsg", Sender: "@bob:example.org", Type: "m.room.message", Content: json.RawMessage(`{"msgtype":"m.text","body":"hi"}`)},
		{ID: "$bobtopic", Sender: "@bob:example.org", Type: "m.room.topic", StateKey: &empty, Content: json.RawMessage(`{"topic":"t"}`)},
		{ID: "$carolmsg", Sender: "@carol:example.org", Type: "m.room.message", Content: json.RawMessage(`{"msgtype":"m.text","body":"yo"}`)},
	}
	var rowIDs []database.EventRowID
	for i, ev := range evts {
		ev.RoomID = ignoreRoom
		ev.Timestamp = jsontime.UM(time.UnixMilli(1700000000000 + int64(i)))
		ev.Unsigned = json.RawMessage(`{}`)
		ev.Reactions = map[string]int{}
		rowID, err := db.Event.Upsert(ctx, ev)
		if err != nil {
			t.Fatalf("store event: %v", err)
		}
		rowIDs = append(rowIDs, rowID)
	}
	if _, err := db.Timeline.Append(ctx, ignoreRoom, rowIDs); err != nil {
		t.Fatalf("append timeline: %v", err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[ignoreRoom] = &state.Room{ID: ignoreRoom}
	})
	resp, err := svc.client.Paginate(ctx, ignoreRoom, 0, 50, false)
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	svc.ingestPagination(ignoreRoom, resp)
	return svc
}

func timelineEventIDs(svc *Service) []id.EventID {
	var out []id.EventID
	svc.store.WithRLock(func(st *state.Store) {
		for _, m := range st.Timelines[ignoreRoom] {
			out = append(out, m.EventID)
		}
	})
	return out
}

func TestIgnoreUserHidesMessagesAndUnignoreRestoresThem(t *testing.T) {
	hs := &ignoreHomeserver{list: `{"ignored_users":{"@spam:example.org":{"k":1}},"extra":true}`}
	svc := newIgnoreService(t, hs)
	all := []id.EventID{"$carolfirst", "$bobmsg", "$bobtopic", "$carolmsg"}
	if got := timelineEventIDs(svc); !slices.Equal(got, all) {
		t.Fatalf("initial timeline = %v", got)
	}

	if err := svc.IgnoreUser(context.Background(), "@bob:example.org"); err != nil {
		t.Fatalf("ignore: %v", err)
	}
	if got := timelineEventIDs(svc); !slices.Equal(got, []id.EventID{"$carolfirst", "$bobtopic", "$carolmsg"}) {
		t.Fatalf("timeline after ignore = %v, want state event and other users kept", got)
	}
	var put map[string]json.RawMessage
	if err := json.Unmarshal(hs.put, &put); err != nil {
		t.Fatalf("bad PUT body %s: %v", hs.put, err)
	}
	if string(put["extra"]) != "true" {
		t.Fatalf("unknown key lost: %s", hs.put)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if !slices.Equal(st.Account.IgnoredUsers, []id.UserID{"@bob:example.org", "@spam:example.org"}) {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
	})

	// New events from an ignored user arriving through pagination stay hidden.
	resp, err := svc.client.Paginate(context.Background(), ignoreRoom, 0, 50, false)
	if err != nil {
		t.Fatalf("paginate: %v", err)
	}
	svc.ingestPagination(ignoreRoom, resp)
	if slices.Contains(timelineEventIDs(svc), "$bobmsg") {
		t.Fatal("ignored message came back through pagination")
	}

	if err := svc.UnignoreUser(context.Background(), "@bob:example.org"); err != nil {
		t.Fatalf("unignore: %v", err)
	}
	if got := timelineEventIDs(svc); !slices.Equal(got, all) {
		t.Fatalf("timeline after unignore = %v, want %v", got, all)
	}
	if got := parseIgnoredUsers([]byte(hs.list)); !slices.Equal(got, []id.UserID{"@spam:example.org"}) {
		t.Fatalf("server list after unignore = %v", got)
	}
}

func TestIgnoreUserRejectsSelf(t *testing.T) {
	hs := &ignoreHomeserver{}
	svc := newIgnoreService(t, hs)
	if err := svc.IgnoreUser(context.Background(), inviteSelf); !errors.Is(err, ErrIgnoreSelf) {
		t.Fatalf("err = %v, want ErrIgnoreSelf", err)
	}
	if len(hs.requests) != 0 {
		t.Fatalf("requests = %v, want none", hs.requests)
	}
}

func TestIgnoredUserListSync(t *testing.T) {
	svc := newIgnoreService(t, &ignoreHomeserver{})
	sync := func(content string) {
		svc.applySyncComplete(&jsoncmd.SyncComplete{
			AccountData: map[event.Type]*database.AccountData{
				event.AccountDataIgnoredUserList: {Content: json.RawMessage(content)},
			},
		})
	}
	sync(`{"ignored_users":{"@bob:example.org":{}}}`)
	if got := timelineEventIDs(svc); slices.Contains(got, "$bobmsg") {
		t.Fatalf("timeline after synced ignore = %v", got)
	}

	sync(`{"ignored_users":{}}`)
	deadline := time.Now().Add(5 * time.Second)
	for !slices.Contains(timelineEventIDs(svc), "$bobmsg") {
		if time.Now().After(deadline) {
			t.Fatal("message not restored after synced unignore")
		}
		time.Sleep(10 * time.Millisecond)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Account.IgnoredUsers) != 0 {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
	})
}

func TestLoadIgnoredUserListFiltersInitialTimeline(t *testing.T) {
	svc := newHicliTestService(t, &ignoreHomeserver{})
	ctx := context.Background()
	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, event.AccountDataIgnoredUserList, json.RawMessage(`{"ignored_users":{"@bob:example.org":{}}}`)); err != nil {
		t.Fatalf("put account data: %v", err)
	}
	svc.loadIgnoredUserList(ctx)
	if !svc.isIgnoredSender("@bob:example.org") || svc.isIgnoredSender("@carol:example.org") {
		t.Fatal("startup load did not apply the ignored list")
	}
	svc.store.WithRLock(func(st *state.Store) {
		if !slices.Equal(st.Account.IgnoredUsers, []id.UserID{"@bob:example.org"}) {
			t.Fatalf("store ignored = %v", st.Account.IgnoredUsers)
		}
	})
}
