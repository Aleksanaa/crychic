// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestThreadUploadsStayInTheirThread(t *testing.T) {
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), state.NewStore())
	rid := id.RoomID("!r:example.org")
	a.uploads = []*pendingUpload{
		{ID: 1, RoomID: rid, Status: uploadDone},
		{ID: 2, RoomID: rid, Thread: "$root", Status: uploadActive},
	}
	if total, active, _ := a.roomUploadReadiness(composerTarget{Room: rid}); total != 1 || active != 0 {
		t.Fatalf("main uploads = %d total, %d active; want 1, 0", total, active)
	}
	if total, active, _ := a.roomUploadReadiness(composerTarget{Room: rid, Thread: "$root"}); total != 1 || active != 1 {
		t.Fatalf("thread uploads = %d total, %d active; want 1, 1", total, active)
	}
}

func TestLastEditableMessageInThread(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!r:example.org")
	me := id.UserID("@me:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.UserID = me
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$main", RoomID: rid, Sender: me, Body: "main"})
		s.OpenThreadLocked(rid, "$root")
		s.UpsertMessageLocked(rid, &state.Message{EventID: "$reply", RoomID: rid, Sender: me, ThreadRoot: "$root", Body: "reply"})
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	if m := a.lastEditableMessage(rid, ""); m == nil || m.EventID != "$main" {
		t.Fatalf("main composer edits %v, want $main", m)
	}
	if m := a.lastEditableMessage(rid, "$root"); m == nil || m.EventID != "$reply" {
		t.Fatalf("thread composer edits %v, want $reply", m)
	}
}
