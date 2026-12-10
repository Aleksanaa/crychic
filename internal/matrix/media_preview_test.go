// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseMediaPreviewConfig(t *testing.T) {
	tests := []struct {
		raw  string
		want state.MediaPreviewConfig
	}{
		{"", state.MediaPreviewConfig{}},
		{"not json", state.MediaPreviewConfig{}},
		{`{}`, state.MediaPreviewConfig{}},
		{`{"media_previews":"private","invite_avatars":"off"}`, state.MediaPreviewConfig{MediaPreviews: state.MediaPreviewPrivate, InviteAvatars: state.MediaPreviewOff}},
		{`{"media_previews":"on","invite_avatars":"on"}`, state.MediaPreviewConfig{MediaPreviews: state.MediaPreviewOn, InviteAvatars: state.MediaPreviewOn}},
		{`{"media_previews":"sometimes"}`, state.MediaPreviewConfig{MediaPreviews: state.MediaPreviewOff}},
		{`{"media_previews":true,"invite_avatars":null}`, state.MediaPreviewConfig{MediaPreviews: state.MediaPreviewOff, InviteAvatars: state.MediaPreviewOff}},
		{`{"invite_avatars":"private"}`, state.MediaPreviewConfig{InviteAvatars: state.MediaPreviewOff}},
	}
	for _, tt := range tests {
		if got := parseMediaPreviewConfig([]byte(tt.raw)); got != tt.want {
			t.Errorf("parseMediaPreviewConfig(%q) = %+v, want %+v", tt.raw, got, tt.want)
		}
	}
}

func TestShouldShowMediaPreviewResolution(t *testing.T) {
	const room = id.RoomID("!r:example.org")
	tests := []struct {
		name   string
		global state.MediaPreviewValue
		room   state.MediaPreviewValue
		rule   event.JoinRule
		want   bool
	}{
		{"defaults to on", "", "", event.JoinRulePublic, true},
		{"global off", state.MediaPreviewOff, "", event.JoinRuleInvite, false},
		{"room on overrides global off", state.MediaPreviewOff, state.MediaPreviewOn, event.JoinRulePublic, true},
		{"room off overrides global on", state.MediaPreviewOn, state.MediaPreviewOff, event.JoinRuleInvite, false},
		{"private in invite room", state.MediaPreviewPrivate, "", event.JoinRuleInvite, true},
		{"private in knock room", state.MediaPreviewPrivate, "", event.JoinRuleKnock, true},
		{"private in restricted room", state.MediaPreviewPrivate, "", event.JoinRuleRestricted, true},
		{"private in knock_restricted room", state.MediaPreviewPrivate, "", event.JoinRuleKnockRestricted, true},
		{"private in public room", state.MediaPreviewPrivate, "", event.JoinRulePublic, false},
		{"private without join rule", state.MediaPreviewPrivate, "", "", false},
		{"private with unknown join rule", state.MediaPreviewPrivate, "", "custom", false},
		{"room private in public room", state.MediaPreviewOn, state.MediaPreviewPrivate, event.JoinRulePublic, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &Service{
				store:            state.NewStore(),
				roomJoinRules:    map[id.RoomID]event.JoinRule{room: tt.rule},
				roomMediaPreview: map[id.RoomID]state.MediaPreviewConfig{room: {MediaPreviews: tt.room}},
			}
			svc.store.WithLock(func(st *state.Store) { st.Account.MediaPreview.MediaPreviews = tt.global })
			if got := svc.ShouldShowMediaPreview(room); got != tt.want {
				t.Fatalf("ShouldShowMediaPreview = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestShouldShowMediaPreviewPrefersPendingJoinRule(t *testing.T) {
	const room = id.RoomID("!r:example.org")
	svc := &Service{
		store:            state.NewStore(),
		joinRules:        map[id.RoomID]event.JoinRule{room: event.JoinRuleInvite},
		roomJoinRules:    map[id.RoomID]event.JoinRule{room: event.JoinRulePublic},
		roomMediaPreview: map[id.RoomID]state.MediaPreviewConfig{room: {}},
	}
	svc.store.WithLock(func(st *state.Store) { st.Account.MediaPreview.MediaPreviews = state.MediaPreviewPrivate })
	if !svc.ShouldShowMediaPreview(room) {
		t.Fatal("pending invite join rule should make the room private")
	}
}

func TestShouldShowInviteAvatars(t *testing.T) {
	for v, want := range map[state.MediaPreviewValue]bool{
		state.MediaPreviewUnset: true,
		state.MediaPreviewOn:    true,
		state.MediaPreviewOff:   false,
	} {
		svc := &Service{store: state.NewStore()}
		svc.store.WithLock(func(st *state.Store) { st.Account.MediaPreview.InviteAvatars = v })
		if got := svc.ShouldShowInviteAvatars(); got != want {
			t.Errorf("invite_avatars %q: got %v, want %v", v, got, want)
		}
	}
}

func TestBuildMediaPreviewConfigPreservesUnknownKeys(t *testing.T) {
	got := buildMediaPreviewConfig([]byte(`{"invite_avatars":"off","future":{"a":1}}`), mediaPreviewsKey, state.MediaPreviewPrivate)
	if string(got["media_previews"]) != `"private"` || string(got["invite_avatars"]) != `"off"` || string(got["future"]) != `{"a":1}` {
		t.Fatalf("set: %v", got)
	}
	got = buildMediaPreviewConfig([]byte(`{"media_previews":"on","future":1}`), mediaPreviewsKey, state.MediaPreviewUnset)
	if _, ok := got["media_previews"]; ok || string(got["future"]) != "1" {
		t.Fatalf("unset: %v", got)
	}
	if got := buildMediaPreviewConfig([]byte("garbage"), inviteAvatarsKey, state.MediaPreviewOff); len(got) != 1 {
		t.Fatalf("invalid existing: %v", got)
	}
}

func TestMediaPreviewWritesPreserveUnknownKeys(t *testing.T) {
	const room = id.RoomID("!r:example.org")
	var mu sync.Mutex
	stored := map[string]string{}
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/account_data/m.media_preview_config") {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		key := r.URL.Path
		switch r.Method {
		case http.MethodGet:
			body, ok := stored[key]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"not found"}`)
				return
			}
			_, _ = io.WriteString(w, body)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			stored[key] = string(body)
			_, _ = io.WriteString(w, "{}")
		}
	}))
	ctx := context.Background()
	globalPath := "/_matrix/client/v3/user/" + string(inviteSelf) + "/account_data/m.media_preview_config"
	roomPath := "/_matrix/client/v3/user/" + string(inviteSelf) + "/rooms/" + string(room) + "/account_data/m.media_preview_config"
	stored[globalPath] = `{"invite_avatars":"off","future":true}`

	if err := svc.SetMediaPreviews(ctx, state.MediaPreviewPrivate); err != nil {
		t.Fatal(err)
	}
	var global map[string]any
	_ = json.Unmarshal([]byte(stored[globalPath]), &global)
	if global["media_previews"] != "private" || global["invite_avatars"] != "off" || global["future"] != true {
		t.Fatalf("global = %s", stored[globalPath])
	}
	if cfg := svc.globalMediaPreview(); cfg.MediaPreviews != state.MediaPreviewPrivate {
		t.Fatalf("store not updated: %+v", cfg)
	}

	if err := svc.SetRoomMediaPreviews(ctx, room, state.MediaPreviewOn); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stored[roomPath], `"media_previews":"on"`) {
		t.Fatalf("room = %v", stored)
	}
	if got := svc.RoomMediaPreview(room).MediaPreviews; got != state.MediaPreviewOn {
		t.Fatalf("room override = %q", got)
	}
	if err := svc.SetRoomMediaPreviews(ctx, room, state.MediaPreviewUnset); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(stored[roomPath]) != "{}" {
		t.Fatalf("cleared room = %s", stored[roomPath])
	}
	if got := svc.RoomMediaPreview(room).MediaPreviews; got != state.MediaPreviewUnset {
		t.Fatalf("cleared room override = %q", got)
	}
}

func TestMediaPreviewSyncAndLocalDB(t *testing.T) {
	const room = id.RoomID("!r:example.org")
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()

	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, accountDataMediaPreviewConfig, json.RawMessage(`{"media_previews":"off","invite_avatars":"off"}`)); err != nil {
		t.Fatal(err)
	}
	svc.loadMediaPreviewConfig(ctx)
	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			room: {AccountData: map[event.Type]*database.AccountData{
				accountDataMediaPreviewConfig: {Content: json.RawMessage(`{"media_previews":"on"}`)},
			}},
		},
	})
	if svc.ShouldShowInviteAvatars() {
		t.Fatal("global invite_avatars off should hide invite avatars")
	}
	if !svc.ShouldShowMediaPreview(room) {
		t.Fatal("room override from sync should show media")
	}
	if svc.ShouldShowMediaPreview("!other:example.org") {
		t.Fatal("room without override should follow global off")
	}

	svc.applySyncComplete(&jsoncmd.SyncComplete{
		Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			room: {AccountData: map[event.Type]*database.AccountData{
				accountDataMediaPreviewConfig: {Content: json.RawMessage(`{}`)},
			}},
		},
		AccountData: map[event.Type]*database.AccountData{
			accountDataMediaPreviewConfig: {Content: json.RawMessage(`{"media_previews":"on"}`)},
		},
	})
	if !svc.ShouldShowInviteAvatars() {
		t.Fatal("sync removing invite_avatars should fall back to on")
	}
	if !svc.ShouldShowMediaPreview(room) {
		t.Fatal("room without override should follow global on")
	}
}

func TestRevealMediaPersists(t *testing.T) {
	const room = id.RoomID("!r:example.org")
	const evID = id.EventID("$img")
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	svc.store.WithLock(func(st *state.Store) { st.Account.MediaPreview.MediaPreviews = state.MediaPreviewOff })
	if svc.ShouldShowMedia(room, evID) {
		t.Fatal("media should start hidden")
	}
	svc.RevealMedia(room, evID)
	if !svc.ShouldShowMedia(room, evID) {
		t.Fatal("revealed media should show")
	}
	if svc.ShouldShowMedia(room, "$other") {
		t.Fatal("reveal must only apply to one event")
	}
	ctx := context.Background()
	if err := saveRevealedMediaDB(ctx, svc.sqlDB, room, evID); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	svc.revealedMedia = nil
	svc.mu.Unlock()
	svc.loadRevealedMedia(ctx)
	if !svc.ShouldShowMedia(room, evID) {
		t.Fatal("reveal should survive a reload from the database")
	}
}
