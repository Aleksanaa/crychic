// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestCreateRoomWaitsForSyncAndExplicitNavigation(t *testing.T) {
	for _, width := range []int{390, 1100} {
		t.Run(map[int]string{390: "compact", 1100: "desktop"}[width], func(t *testing.T) {
			app, store, driver := newInviteTestApp(t, width, 740, func(store *state.Store) {
				store.Rooms["!old:example.org"] = &state.Room{ID: "!old:example.org", Name: "Existing"}
			})
			requests := make(chan matrix.CreateRoomOptions, 2)
			release := make(chan struct{})
			var count atomic.Int32
			app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
				count.Add(1)
				requests <- options
				<-release
				return "!new:example.org", nil
			}
			driver.Settle()
			driver.Press("label:New Room")
			driver.Press("id:create-room-submit")
			if len(driver.Query("text:Enter a room name.")) != 1 {
				t.Fatal("missing name validation")
			}
			driver.Type("role:dialog New Room >> role:textbox >> nth=0", "General")
			driver.Type("role:dialog New Room >> role:textbox >> nth=1", "Discussion")

			const submitButton = "id:create-room-submit"
			buttonBounds := driver.Find(submitButton).Bounds()
			assertLabelCentered := func() {
				t.Helper()
				labelBounds := driver.Find(submitButton + " >> text:Create Room").Bounds()
				buttonCenter := buttonBounds.Origin.X + buttonBounds.Size.Width/2
				labelCenter := labelBounds.Origin.X + labelBounds.Size.Width/2
				if offset := labelCenter - buttonCenter; offset < -1 || offset > 1 {
					t.Fatalf("submit label is offset by %v pt", offset)
				}
			}
			assertLabelCentered()
			if len(driver.Query(submitButton+" >> role:progressbar")) != 0 {
				t.Fatal("spinner visible before submission")
			}
			driver.Press(submitButton)
			waitUntil(t, driver, "create request", func() bool { return len(requests) == 1 })
			options := <-requests
			if options != (matrix.CreateRoomOptions{Name: "General", Topic: "Discussion", Encrypted: true}) {
				t.Fatalf("options=%+v", options)
			}
			if driver.Enabled(submitButton) {
				t.Fatal("submit remains enabled during request")
			}
			if got := driver.Find(submitButton).Bounds(); got != buttonBounds {
				t.Fatalf("submit button moved during request: %v → %v", buttonBounds, got)
			}
			assertLabelCentered()
			spinnerBounds := driver.Find(submitButton + " >> role:progressbar").Bounds()
			labelBounds := driver.Find(submitButton + " >> text:Create Room").Bounds()
			if spinnerBounds.Origin.X+spinnerBounds.Size.Width > labelBounds.Origin.X {
				t.Fatal("spinner overlaps submit label")
			}
			driver.Press("role:dialog New Room >> text:Close")
			close(release)
			waitUntil(t, driver, "create response", func() bool { return !app.createRoomOpen.Get() && count.Load() == 1 })
			driver.Press("label:New Room")
			waitUntil(t, driver, "sync wait", func() bool { return len(driver.Query("text:Room created. Waiting for it to sync…")) == 1 })
			if driver.Enabled("id:create-room-submit") {
				t.Fatal("open remains enabled before sync")
			}
			if app.selectedRoom.Get() != "!old:example.org" {
				t.Fatal("navigated before sync")
			}
			store.WithLock(func(store *state.Store) {
				store.Rooms["!new:example.org"] = &state.Room{ID: "!new:example.org", Name: "General"}
				store.RebuildSpacesLocked()
			})
			app.NotifyStateChanged()
			driver.Settle()
			if app.selectedRoom.Get() != "!old:example.org" {
				t.Fatal("sync changed selected room")
			}
			driver.Press("id:create-room-submit")
			driver.Settle()
			if app.selectedRoom.Get() != "!new:example.org" || app.createRoomOpen.Get() {
				t.Fatal("open room did not navigate and close")
			}
			if count.Load() != 1 {
				t.Fatalf("requests=%d", count.Load())
			}
			app.postToRoot(func(*core.Scope) { app.createRoomOpen.Set(true) })
			driver.Settle()
			if len(driver.Query("role:dialog New Room >> role:textbox")) != 2 {
				t.Fatal("next creation form missing")
			}
		})
	}
}

func TestCreateRoomUncertainResultKeepsDraft(t *testing.T) {
	app, _, driver := newInviteTestApp(t, 1100, 740, nil)
	app.createRoomHook = func(context.Context, matrix.CreateRoomOptions) (id.RoomID, error) {
		return "", matrix.ErrRoomCreationUncertain
	}
	driver.Settle()
	driver.Press("label:New Room")
	driver.Type("role:dialog New Room >> role:textbox >> nth=0", "General")
	driver.Press("role:dialog New Room >> role:switch >> nth=0")
	driver.Press("role:dialog New Room >> role:switch >> nth=1")
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "uncertain result", func() bool {
		return len(driver.Query("text:The creation result is unknown. Check your room list before trying again to avoid creating a duplicate.")) == 1
	})
	driver.Press("role:dialog New Room >> text:Close")
	driver.Press("label:New Room")
	requests := make(chan matrix.CreateRoomOptions, 1)
	app.createRoomHook = func(_ context.Context, options matrix.CreateRoomOptions) (id.RoomID, error) {
		requests <- options
		return "!created:example.org", nil
	}
	driver.Press("id:create-room-submit")
	waitUntil(t, driver, "retry", func() bool { return len(requests) == 1 })
	if options := <-requests; options.Name != "General" || !options.Public || options.Encrypted {
		t.Fatalf("draft lost: %+v", options)
	}
	app.postToRoot(func(cx *core.Scope) { app.createRoomOpen.Set(false) })
	driver.Settle()
}
