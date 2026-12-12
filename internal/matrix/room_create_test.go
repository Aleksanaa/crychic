// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"

	"crychic/internal/state"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func TestCreateRoomRequest(t *testing.T) {
	for _, public := range []bool{false, true} {
		for _, encrypted := range []bool{false, true} {
			t.Run(map[bool]string{false: "invite", true: "public"}[public]+map[bool]string{false: "-plain", true: "-encrypted"}[encrypted], func(t *testing.T) {
				var request map[string]json.RawMessage
				service := newHicliTestService(t, http.HandlerFunc(func(writer http.ResponseWriter, requestHTTP *http.Request) {
					if requestHTTP.Method != http.MethodPost || requestHTTP.URL.Path != "/_matrix/client/v3/createRoom" {
						t.Errorf("unexpected request %s %s", requestHTTP.Method, requestHTTP.URL.Path)
					}
					if err := json.NewDecoder(requestHTTP.Body).Decode(&request); err != nil {
						t.Error(err)
					}
					writer.Header().Set("Content-Type", "application/json")
					io.WriteString(writer, `{"room_id":"!created:example.org"}`)
				}))
				roomID, err := service.CreateRoom(context.Background(), CreateRoomOptions{Name: "  General  ", Topic: "  Discussion  ", Public: public, Encrypted: encrypted})
				if err != nil || roomID != "!created:example.org" {
					t.Fatalf("CreateRoom = %q, %v", roomID, err)
				}
				service.store.WithRLock(func(store *state.Store) {
					if store.Rooms[roomID] != nil {
						t.Fatal("room inserted before sync")
					}
				})
				roomName := "General"
				service.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
					roomID: {Meta: &database.Room{ID: roomID, Name: &roomName}},
				}})
				service.store.WithRLock(func(store *state.Store) {
					if store.Rooms[roomID] == nil || store.Rooms[roomID].Name != "General" {
						t.Fatal("created room missing after sync")
					}
				})
				preset := `"private_chat"`
				if public {
					preset = `"public_chat"`
				}
				for key, expected := range map[string]string{"name": `"General"`, "topic": `"Discussion"`, "preset": preset, "visibility": `"private"`} {
					if string(request[key]) != expected {
						t.Errorf("%s = %s, want %s", key, request[key], expected)
					}
				}
				if string(request["is_direct"]) == "true" || len(request["power_level_content_override"]) > 0 {
					t.Fatalf("unexpected direct or privilege override: %v", request)
				}
				var initial []struct {
					Type     string  `json:"type"`
					StateKey *string `json:"state_key"`
					Content  struct {
						Algorithm string `json:"algorithm"`
					} `json:"content"`
				}
				if raw := request["initial_state"]; raw != nil {
					if err := json.Unmarshal(raw, &initial); err != nil {
						t.Fatal(err)
					}
				}
				if encrypted {
					if len(initial) != 1 || initial[0].Type != "m.room.encryption" || initial[0].StateKey == nil || *initial[0].StateKey != "" || initial[0].Content.Algorithm != "m.megolm.v1.aes-sha2" {
						t.Fatalf("encryption initial state = %+v", initial)
					}
				} else if len(initial) != 0 {
					t.Fatalf("plain room initial state = %+v", initial)
				}
			})
		}
	}
}

func TestCreateRoomErrorOutcomes(t *testing.T) {
	for _, test := range []struct {
		name      string
		status    int
		body      string
		uncertain bool
	}{
		{"forbidden", 403, `{"errcode":"M_FORBIDDEN","error":"Room creation disabled"}`, false},
		{"rate-limited", 429, `{"errcode":"M_LIMIT_EXCEEDED","error":"Slow down"}`, false},
		{"server-error", 500, `{"errcode":"M_UNKNOWN","error":"Failure"}`, true},
		{"timeout", 408, `{"errcode":"M_UNKNOWN","error":"Timeout"}`, true},
		{"missing-id", 200, `{}`, true},
		{"invalid-response", 200, `broken`, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var requests atomic.Int32
			service := newHicliTestService(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				requests.Add(1)
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(test.status)
				io.WriteString(writer, test.body)
			}))
			_, err := service.CreateRoom(context.Background(), CreateRoomOptions{Name: "General", Encrypted: true})
			if err == nil || errors.Is(err, ErrRoomCreationUncertain) != test.uncertain {
				t.Fatalf("error = %v, want uncertain=%v", err, test.uncertain)
			}
			if test.status == 403 && !errors.Is(err, mautrix.MForbidden) {
				t.Fatalf("server error lost: %v", err)
			}
			if requests.Load() != 1 {
				t.Fatalf("requests=%d, want 1", requests.Load())
			}
		})
	}
}

func TestCreateRoomValidation(t *testing.T) {
	var service *Service
	if _, err := service.CreateRoom(context.Background(), CreateRoomOptions{Name: "  "}); !errors.Is(err, ErrRoomNameRequired) {
		t.Fatalf("empty name error=%v", err)
	}
	if _, err := service.CreateRoom(context.Background(), CreateRoomOptions{Name: "General"}); !errors.Is(err, ErrClientUnavailable) {
		t.Fatalf("unavailable error=%v", err)
	}
}
