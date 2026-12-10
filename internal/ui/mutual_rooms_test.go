// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func newMutualRoomsUITestApp(t *testing.T, locale string) (*App, *nsgotest.App) {
	t.Helper()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@me:example.org",
			DisplayName: "Me",
		}
		s.Rooms["!r1:example.org"] = &state.Room{ID: "!r1:example.org", Name: "Alpha"}
		s.Rooms["!r2:example.org"] = &state.Room{ID: "!r2:example.org", Name: "Beta"}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom("!r1:example.org")
	var opts []nsgotest.Option
	opts = append(opts, nsgotest.Size(1024, 720))
	if locale != "" {
		opts = append(opts, nsgotest.Environment(core.Environment{Locale: locale}))
	}
	app := nsgotest.Start(t, a.Root, opts...)
	app.Advance(0)
	return a, app
}

func openTestUserDetails(a *App, app *nsgotest.App, d *matrix.UserDetails) {
	a.userDetailsData.Set(d)
	a.userDetailsID.Set(d.UserID)
	app.Advance(0)
}

func TestUserDetailsMutualRoomsLoadAndNavigate(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")

	gate := make(chan struct{})
	a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
		if uid != "@alice:example.org" {
			t.Errorf("unexpected userID %q", uid)
		}
		<-gate
		return &matrix.MutualRoomsResult{
			TotalCount: 2,
			Rooms: []matrix.MutualRoom{
				{RoomID: "!r1:example.org", Name: "Alpha", Abbr: "A", ColorIndex: 1},
				{RoomID: "!r2:example.org", Name: "Beta", Abbr: "B", ColorIndex: 2},
			},
		}, nil
	}

	openTestUserDetails(a, app, &matrix.UserDetails{
		UserID:      "@alice:example.org",
		DisplayName: "Alice",
		Abbr:        "A",
	})

	// Loading state is visible while request is in flight.
	app.Find("text:Mutual Rooms")
	app.Find("text:Loading mutual rooms...")

	close(gate)
	waitUntil(t, app, "mutual rooms loaded", func() bool {
		return slices.Contains(app.Texts(), "Mutual Rooms (2)")
	})

	app.Find("id:mutual-room-row-!r1:example.org")
	app.Find("id:mutual-room-row-!r2:example.org")

	// Clicking a mutual room switches to it and closes the user details dialog.
	app.Press("id:mutual-room-row-!r2:example.org")
	app.Advance(0)

	if got := a.selectedRoom.Get(); got != "!r2:example.org" {
		t.Fatalf("selectedRoom = %q, want !r2:example.org", got)
	}
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("userDetailsID = %q, want empty (dialog closed)", got)
	}
}

func TestUserDetailsMutualRoomsCollapseExpand(t *testing.T) {
	a, app := newMutualRoomsUITestApp(t, "en-US")

	rooms := make([]matrix.MutualRoom, 7)
	for i := range rooms {
		rooms[i] = matrix.MutualRoom{
			RoomID:     id.RoomID(fmt.Sprintf("!room%d:example.org", i+1)),
			Name:       fmt.Sprintf("Room %d", i+1),
			Abbr:       fmt.Sprintf("R%d", i+1),
			ColorIndex: i,
		}
	}
	a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
		return &matrix.MutualRoomsResult{Rooms: rooms, TotalCount: len(rooms)}, nil
	}

	openTestUserDetails(a, app, &matrix.UserDetails{
		UserID:      "@bob:example.org",
		DisplayName: "Bob",
		Abbr:        "B",
	})

	waitUntil(t, app, "collapsed mutual rooms", func() bool {
		return slices.Contains(app.Texts(), "Mutual Rooms (7)")
	})

	app.Find("id:mutual-room-row-!room5:example.org")
	if len(app.Query("id:mutual-room-row-!room6:example.org")) != 0 {
		t.Fatal("room 6 should be hidden before expanding")
	}
	app.Find("text:Show all (7)")

	// Expand all rooms.
	app.Press("id:mutual-rooms-toggle")
	app.Advance(0)
	app.Find("id:mutual-room-row-!room6:example.org")
	app.Find("id:mutual-room-row-!room7:example.org")
	app.Find("text:Show fewer")

	// Collapse back to 5.
	app.Press("id:mutual-rooms-toggle")
	app.Advance(0)
	if len(app.Query("id:mutual-room-row-!room6:example.org")) != 0 {
		t.Fatal("room 6 should be hidden after collapsing")
	}
	app.Find("text:Show all (7)")
}

func TestUserDetailsMutualRoomsEmptyErrorAndSelf(t *testing.T) {
	t.Run("empty state", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "en-US")
		a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
			return &matrix.MutualRoomsResult{}, nil
		}
		openTestUserDetails(a, app, &matrix.UserDetails{
			UserID:      "@carol:example.org",
			DisplayName: "Carol",
			Abbr:        "C",
		})
		waitUntil(t, app, "empty mutual rooms", func() bool {
			return slices.Contains(app.Texts(), "No mutual rooms")
		})
		app.Find("text:Mutual Rooms")
		if len(app.Query("id:mutual-rooms-toggle")) != 0 {
			t.Fatal("empty state should not show expand toggle")
		}
	})

	t.Run("error state", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "en-US")
		a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
			return nil, errors.New("boom")
		}
		openTestUserDetails(a, app, &matrix.UserDetails{
			UserID:      "@dave:example.org",
			DisplayName: "Dave",
			Abbr:        "D",
		})
		waitUntil(t, app, "error state", func() bool {
			return slices.Contains(app.Texts(), "Could not load mutual rooms")
		})
		app.Find("text:Mutual Rooms")
	})

	t.Run("self user hides section and skips fetch", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "en-US")
		var calls atomic.Int32
		a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
			calls.Add(1)
			return &matrix.MutualRoomsResult{}, nil
		}
		openTestUserDetails(a, app, &matrix.UserDetails{
			UserID:      "@me:example.org",
			DisplayName: "Me",
			Abbr:        "M",
			IsSelf:      true,
		})
		app.Advance(0)
		if calls.Load() != 0 {
			t.Fatalf("expected 0 mutual room fetches for self user, got %d", calls.Load())
		}
		if slices.Contains(app.Texts(), "Mutual Rooms") {
			t.Fatalf("self user details should not show Mutual Rooms: %v", app.Texts())
		}
	})
}

func TestUserDetailsMutualRoomsLocalizedAndPseudoLocale(t *testing.T) {
	t.Run("zh-Hans", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "zh-Hans")
		rooms := make([]matrix.MutualRoom, 6)
		for i := range rooms {
			rooms[i] = matrix.MutualRoom{
				RoomID: id.RoomID(fmt.Sprintf("!z%d:example.org", i+1)),
				Name:   fmt.Sprintf("Room %d", i+1),
				Abbr:   "R",
			}
		}
		a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
			return &matrix.MutualRoomsResult{Rooms: rooms, TotalCount: len(rooms)}, nil
		}
		openTestUserDetails(a, app, &matrix.UserDetails{
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			Abbr:        "A",
		})
		waitUntil(t, app, "zh-Hans mutual rooms", func() bool {
			return slices.Contains(app.Texts(), "共同房间（6）")
		})
		app.Find("text:显示全部（6）")
		app.Press("id:mutual-rooms-toggle")
		app.Advance(0)
		app.Find("text:收起")
	})

	t.Run("en-XA pseudolocale", func(t *testing.T) {
		a, app := newMutualRoomsUITestApp(t, "en-XA")
		a.mutualRoomsFn = func(ctx context.Context, uid id.UserID) (*matrix.MutualRoomsResult, error) {
			return &matrix.MutualRoomsResult{}, nil
		}
		openTestUserDetails(a, app, &matrix.UserDetails{
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
			Abbr:        "A",
		})
		pseudo := locales.In("en-XA")
		waitUntil(t, app, "en-XA empty state", func() bool {
			return slices.Contains(app.Texts(), pseudo.DetailsMutualRoomsEmpty())
		})
		fixture := map[string]bool{
			"Alpha": true, "Beta": true, "Alice": true, "Me": true,
			"A": true, "B": true, "M": true, "#": true,
		}
		for _, s := range app.Texts() {
			s = strings.TrimSpace(s)
			if s == "" || fixture[s] || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "@") || strings.HasPrefix(s, "!") {
				continue
			}
			if strings.IndexFunc(s, func(r rune) bool { return r < 0x80 && (r|0x20) >= 'a' && (r|0x20) <= 'z' }) < 0 {
				continue
			}
			t.Errorf("user details mutual rooms: text %q is not from the catalog", s)
		}
	})
}
