// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestRoomDetailsNameAndTopicSaveInPlaceWithoutFooterButton(t *testing.T) {
	const room = id.RoomID("!room:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Account.DisplayName = "Alice"
		s.Account.SyncStatus = "ok"
		s.Rooms[room] = &state.Room{
			ID:    room,
			Name:  "Old Name",
			Abbr:  "ON",
			Topic: "Old Topic",
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	var mu sync.Mutex
	var savedNames []string
	var savedTopics []string
	a.roomSettingsHooks = &roomSettingsTestHooks{
		caps: func(id.RoomID) matrix.RoomSettingsCaps {
			return matrix.RoomSettingsCaps{CanEditName: true, CanEditTopic: true}
		},
		setRoomName: func(_ context.Context, roomID id.RoomID, name string) error {
			mu.Lock()
			savedNames = append(savedNames, name)
			mu.Unlock()
			st.WithLock(func(s *state.Store) {
				s.Rooms[roomID].Name = name
				s.Rooms[roomID].Abbr = state.AbbrFor(name)
			})
			a.NotifyStateChanged()
			return nil
		},
		setRoomTopic: func(_ context.Context, roomID id.RoomID, topic string) error {
			mu.Lock()
			savedTopics = append(savedTopics, topic)
			mu.Unlock()
			st.WithLock(func(s *state.Store) {
				s.Rooms[roomID].Topic = topic
			})
			a.NotifyStateChanged()
			return nil
		},
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)

	a.postToRoot(func(*core.Scope) {
		a.detailsData.Set(&matrix.RoomDetails{
			ID:    room,
			Name:  "Old Name",
			Abbr:  "ON",
			Topic: "Old Topic",
		})
		a.detailsRoom.Set(room)
	})
	app.Settle()

	// No global footer "Save Changes" button text should be present.
	if got := app.Query("role:dialog Details >> text:Save Changes"); len(got) != 0 {
		t.Fatalf("expected no footer Save Changes button, found %d", len(got))
	}
	// Neither inline save button is shown before editing.
	if len(app.Query("id:room-settings-save-name")) != 0 || len(app.Query("id:room-settings-save-topic")) != 0 {
		t.Fatalf("expected inline save buttons hidden before edits")
	}

	// Edit both Name and Topic drafts (Type appends to existing input value).
	app.Type("role:dialog Details >> role:textbox >> nth=0", " 2")
	app.Type("role:dialog Details >> role:textbox >> nth=1", " 2")
	app.Settle()

	if len(app.Query("id:room-settings-save-name")) != 1 || len(app.Query("id:room-settings-save-topic")) != 1 {
		t.Fatalf("expected both inline save buttons visible after edits")
	}

	// Saving Name updates the room name in place without clobbering the unsaved Topic draft.
	app.Press("id:room-settings-save-name")
	waitUntil(t, app, "room name saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedNames) == 1 && len(app.Query("id:room-settings-save-name")) == 0
	})
	if got := app.Query("role:dialog Details >> text:Old Name 2"); len(got) == 0 {
		t.Fatalf("expected dialog hero title updated in place to Old Name 2")
	}
	if len(app.Query("id:room-settings-save-topic")) != 1 {
		t.Fatalf("saving Name unexpectedly cleared Topic inline save button / draft")
	}
	if topicBox := app.Find("role:dialog Details >> role:textbox >> nth=1"); topicBox.Text != "Old Topic 2" {
		t.Fatalf("topic draft after saving name = %q, want %q", topicBox.Text, "Old Topic 2")
	}

	// Now save Topic independently.
	app.Press("id:room-settings-save-topic")
	waitUntil(t, app, "room topic saved", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(savedTopics) == 1 && len(app.Query("id:room-settings-save-topic")) == 0
	})
	mu.Lock()
	defer mu.Unlock()
	if savedNames[0] != "Old Name 2" || savedTopics[0] != "Old Topic 2" {
		t.Fatalf("saved = (%v, %v), want ([Old Name 2], [Old Topic 2])", savedNames, savedTopics)
	}
}
