// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import "testing"

func TestRoomFavouriteAndLowPriorityExclude(t *testing.T) {
	r := &Room{IsLowPriority: true}
	r.SetFavourite(true)
	if !r.IsFavourite || r.IsLowPriority {
		t.Fatalf("SetFavourite(true): fav=%v low=%v", r.IsFavourite, r.IsLowPriority)
	}
	r.SetLowPriority(true)
	if r.IsFavourite || !r.IsLowPriority {
		t.Fatalf("SetLowPriority(true): fav=%v low=%v", r.IsFavourite, r.IsLowPriority)
	}
	r.SetFavourite(false)
	if !r.IsLowPriority {
		t.Fatalf("SetFavourite(false) must not clear low priority")
	}
}

func TestRoomMarkedUnread(t *testing.T) {
	r := &Room{UnreadMessages: 2, UnreadNotifs: 1, UnreadHighlights: 1}
	if !r.IsUnread() {
		t.Fatal("room with unread counts should be unread")
	}
	r.SetMarkedUnread(false)
	if r.IsUnread() || r.UnreadHighlights != 0 {
		t.Fatalf("SetMarkedUnread(false) left %+v", r)
	}
	r.SetMarkedUnread(true)
	if !r.IsUnread() {
		t.Fatal("SetMarkedUnread(true) should make the room unread")
	}
}
