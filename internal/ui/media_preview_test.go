// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

type fakeMediaPreview struct {
	mu            sync.Mutex
	show          bool
	inviteAvatars bool
	revealed      map[id.EventID]bool
	room          map[id.RoomID]state.MediaPreviewValue
	setGlobal     []state.MediaPreviewValue
	setAvatars    []state.MediaPreviewValue
	setRoom       []state.MediaPreviewValue
	notify        func()
}

func (f *fakeMediaPreview) ShouldShowMedia(_ id.RoomID, eventID id.EventID) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.show || f.revealed[eventID]
}

func (f *fakeMediaPreview) ShouldShowInviteAvatars() bool { return f.inviteAvatars }

func (f *fakeMediaPreview) RevealMedia(_ id.RoomID, eventID id.EventID) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revealed == nil {
		f.revealed = map[id.EventID]bool{}
	}
	f.revealed[eventID] = true
	if f.notify != nil {
		go f.notify()
	}
}

func (f *fakeMediaPreview) RoomMediaPreview(roomID id.RoomID) state.MediaPreviewConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return state.MediaPreviewConfig{MediaPreviews: f.room[roomID]}
}

func (f *fakeMediaPreview) SetMediaPreviews(_ context.Context, v state.MediaPreviewValue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setGlobal = append(f.setGlobal, v)
	return nil
}

func (f *fakeMediaPreview) SetInviteAvatars(_ context.Context, v state.MediaPreviewValue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.setAvatars = append(f.setAvatars, v)
	return nil
}

func (f *fakeMediaPreview) SetRoomMediaPreviews(_ context.Context, roomID id.RoomID, v state.MediaPreviewValue) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.room == nil {
		f.room = map[id.RoomID]state.MediaPreviewValue{}
	}
	f.room[roomID] = v
	f.setRoom = append(f.setRoom, v)
	return nil
}

func TestHiddenImageRevealsInPlaceWithoutLayoutShift(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	img := &state.Message{EventID: "$img", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", MsgType: "m.image", MediaMXC: "mxc://ex/1", MediaWidth: 800, MediaHeight: 600, Body: "photo.png"}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.Timelines[rid] = []*state.Message{img}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	fake := &fakeMediaPreview{notify: a.NotifyStateChanged}
	a.mediaPreviewHook = fake
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	app.Settle()

	wantW, wantH := inlineImageBoxSize(img.MediaWidth, img.MediaHeight, false)
	hidden := app.Find("label:Show media")
	if hidden.Frame.Size.Width != wantW || hidden.Frame.Size.Height != wantH {
		t.Fatalf("hidden box = %+v, want %vx%v", hidden.Frame.Size, wantW, wantH)
	}
	origin := hidden.Frame.Origin

	app.Press("label:Show media")
	waitUntil(t, app, "media revealed", func() bool { return len(app.QueryMounted("label:View image")) > 0 })
	if a.lightbox.Get() != nil {
		t.Fatal("revealing must not open the viewer")
	}
	if !fake.revealed["$img"] {
		t.Fatal("press did not reveal the media")
	}
	shown := app.Find("label:View image")
	if shown.Frame.Size != hidden.Frame.Size || shown.Frame.Origin != origin {
		t.Fatalf("revealed box moved: %+v -> %+v", hidden.Frame, shown.Frame)
	}

	app.Press("label:View image")
	app.Settle()
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$img" {
		t.Fatalf("second press should open the viewer, got %+v", cur)
	}
}

func TestPrivacyMediaPreviewControls(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{Initialized: true, LoggedIn: true, Verified: true, UserID: "@alice:example.org", SyncStatus: "ok"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	fake := &fakeMediaPreview{show: true, inviteAvatars: true}
	a.mediaPreviewHook = fake
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	app.Advance(0)
	a.openSettingsTab("privacy")
	app.Settle()

	if !slices.Contains(app.Texts(), "Show Media Previews") {
		t.Fatalf("media preview row missing: %v", app.Texts())
	}
	app.Press("text:Private Rooms")
	waitUntil(t, app, "media previews saved", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.setGlobal) == 1
	})
	if fake.setGlobal[0] != state.MediaPreviewPrivate {
		t.Fatalf("setGlobal = %v", fake.setGlobal)
	}

	app.Press("label:Show invite avatars")
	waitUntil(t, app, "invite avatars saved", func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.setAvatars) == 1
	})
	if fake.setAvatars[0] != state.MediaPreviewOff {
		t.Fatalf("setAvatars = %v", fake.setAvatars)
	}
}

func TestInviteAvatarHiddenByPolicy(t *testing.T) {
	a, _, _ := newInviteTestApp(t, 1000, 700, nil)
	fake := &fakeMediaPreview{inviteAvatars: true}
	a.mediaPreviewHook = fake
	dm := state.Invite{IsDirect: true, InviterAvatarMXC: "mxc://ex/inviter"}
	room := state.Invite{AvatarMXC: "mxc://ex/room"}
	if a.inviteAvatarMXC(dm) != "mxc://ex/inviter" || a.inviteAvatarMXC(room) != "mxc://ex/room" {
		t.Fatal("avatars should show when allowed")
	}
	fake.inviteAvatars = false
	if a.inviteAvatarMXC(dm) != "" || a.inviteAvatarMXC(room) != "" {
		t.Fatal("avatars must not load when invite avatars are off")
	}
}
