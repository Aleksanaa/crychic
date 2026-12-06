// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestComposerLayout(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 30; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID("$ev" + string(rune('a'+i))),
				RoomID:     rid,
				Sender:     "@test:example.org",
				SenderName: "User",
				Body:       "Hello world message",
			})
		}
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 900
	prefs.WindowHeight = 600
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Type("text:Message Test Room", "line1\n")
	hAfterNewline := app.Find("text:line1\n").Frame.Size.Height
	app.Type("text:line1\n", "line2")
	hAfterSecondLine := app.Find("text:line1\nline2").Frame.Size.Height
	if hAfterNewline != hAfterSecondLine {
		t.Fatalf("trailing newline height %v != two-line height %v", hAfterNewline, hAfterSecondLine)
	}
	app.Type("text:line1\nline2", "\nline3")

	a.ulMu.Lock()
	a.ulNextID++
	a.uploads = append(a.uploads, &pendingUpload{
		ID:       a.ulNextID,
		RoomID:   rid,
		Filename: "photo.png",
		Size:     12345,
		Status:   uploadDone,
	})
	a.ulMu.Unlock()
	a.bumpUploadRev(nil)
	app.Advance(0)

	uploadBtn := app.Find("label:Upload")
	sendBtn := app.Find("label:Send message")
	chipText := app.Find("text:photo.png")

	if chipText.Frame.Size.Height <= 0 {
		t.Fatalf("upload chip collapsed: frame=%+v", chipText.Frame)
	}
	if uploadBtn.Frame.Origin.Y != sendBtn.Frame.Origin.Y {
		t.Fatalf("upload (%v) and send (%v) not aligned at bottom", uploadBtn.Frame.Origin.Y, sendBtn.Frame.Origin.Y)
	}
	// Both Upload and Send must sit at the bottom of the 72pt expanded input row
	// (offset 40 inside the row, height 32) and stay within the 600pt window.
	if sendBtn.Frame.Origin.Y < 30 {
		t.Fatalf("send button did not stay anchored at bottom of expanded input row: frame=%+v", sendBtn.Frame)
	}
	if sendBtn.Frame.Origin.Y+sendBtn.Frame.Size.Height > 600 {
		t.Fatalf("send button overflowed window bottom: frame=%+v", sendBtn.Frame)
	}
}

func TestLightboxPrevNextButtons(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	m1 := &state.Message{EventID: "$1", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/1", Body: "first.png", SenderName: "Alice"}
	m2 := &state.Message{EventID: "$2", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/2", Body: "second.png", SenderName: "Bob"}
	m3 := &state.Message{EventID: "$3", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/3", Body: "third.png", SenderName: "Carol"}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		s.Timelines[rid] = []*state.Message{m1, m2, m3}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	a.lightbox.Set(lightboxTargetFromMessage(m2))
	app.Advance(0)

	prevBtn := app.Find("label:Previous image")
	nextBtn := app.Find("label:Next image")
	if prevBtn.Frame.Size.Width != 36 || nextBtn.Frame.Size.Width != 36 {
		t.Fatalf("unexpected nav button sizes: prev=%+v next=%+v", prevBtn.Frame, nextBtn.Frame)
	}
	app.Press("label:Previous image")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$1" {
		t.Fatalf("after prev: got %+v, want $1", cur)
	}
	app.Press("label:Next image")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$2" {
		t.Fatalf("after next: got %+v, want $2", cur)
	}
}

func TestSidebarResizeHandles(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 1200
	prefs.WindowHeight = 700
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 700))
	lh := app.Find("label:Resize room sidebar")
	rh := app.Find("label:Resize right sidebar")
	// Left handle straddles x = 60 + 256 = 316
	if lh.Frame.Origin.X < 310 || lh.Frame.Origin.X > 320 || lh.Frame.Size.Width < 5 {
		t.Fatalf("left resize handle misplaced: %+v", lh.Frame)
	}
	// Right handle sits at left edge of the 318pt right sidebar
	if rh.Frame.Size.Width < 5 || rh.Frame.Size.Height < 600 {
		t.Fatalf("right resize handle invalid size: %+v", rh.Frame)
	}
}

func TestFormatRoomSubtitle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \n\t\r\n ", ""},
		{"single line", "General discussion", "General discussion"},
		{"single line trimmed", "  General discussion  ", "General discussion"},
		{"unix newlines", "Welcome\nRules: be nice\nhttps://example.org", "Welcome | Rules: be nice | https://example.org"},
		{"crlf newlines", "Line 1\r\nLine 2", "Line 1 | Line 2"},
		{"blank lines skipped", "\nLine 1\n\n  \nLine 2\n", "Line 1 | Line 2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatRoomSubtitle(tc.in); got != tc.want {
				t.Fatalf("formatRoomSubtitle(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestReplyClickableJumpsToMessage(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Minute)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 20; i++ {
			msg := &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$ev%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Message %d", i),
			}
			if i == 19 {
				msg.ReplyTo = &state.ReplyRef{
					EventID:    "$ev0",
					Sender:     "@alice:example.org",
					SenderName: "Alice",
					Snippet:    "Message 0",
					Resolved:   true,
				}
			}
			s.Timelines[rid] = append(s.Timelines[rid], msg)
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Press("label:Jump to replied message")
	app.Advance(0)

	if got := a.highlightedEvent.Get(); got != "$ev0" {
		t.Fatalf("highlightedEvent = %q, want $ev0", got)
	}
}

func TestLightboxMessageClickableJumpsToMessage(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	imgMsg := &state.Message{
		EventID:    "$img1",
		RoomID:     rid,
		MsgType:    "m.image",
		MediaMXC:   "mxc://ex/1",
		Body:       "Sunset photo",
		Sender:     "@alice:example.org",
		SenderName: "Alice",
		Timestamp:  time.Now(),
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		s.Timelines[rid] = []*state.Message{imgMsg}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 700))
	a.lightbox.Set(lightboxTargetFromMessage(imgMsg))
	app.Advance(0)

	app.Press("label:Jump to message")
	app.Advance(0)

	if a.lightbox.Get() != nil {
		t.Fatalf("expected lightbox to close after clicking message")
	}
	if got := a.highlightedEvent.Get(); got != "$img1" {
		t.Fatalf("highlightedEvent = %q, want $img1", got)
	}
}

func TestNewMessagesPillButton(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 30; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Line %d", i),
			})
		}
		// Mark message #15 as the last read position -> 14 new messages (#16..#29).
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m15",
			Timestamp: base.Add(15 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	// Trigger initial restore effect.
	app.Advance(0)

	pill := app.Find("label:Jump to new messages")
	if pill.Frame.Size.Width <= 0 || pill.Frame.Size.Height <= 0 {
		t.Fatalf("expected new messages pill to be visible, got frame=%+v", pill.Frame)
	}
	if txt := app.Find("text:14 new messages"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected '14 new messages' label inside pill, got frame=%+v", txt.Frame)
	}

	app.Press("label:Jump to new messages")
	app.Advance(0)

	var lastRead id.EventID
	var remaining int
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
		remaining, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if lastRead != "$m29" || remaining != 0 {
		t.Fatalf("after clicking pill: lastRead=%q remaining=%d, want $m29 and 0", lastRead, remaining)
	}
}

func TestAutoFollowWhenFewNewMessages(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 30; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Line %d", i),
			})
		}
		// Only 4 new messages (< 8) since last visit -> should auto-follow to bottom.
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m25",
			Timestamp: base.Add(25 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	var lastRead id.EventID
	var remaining int
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
		remaining, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if lastRead != "$m29" || remaining != 0 {
		t.Fatalf("expected auto-follow for <8 new messages: lastRead=%q remaining=%d, want $m29 and 0", lastRead, remaining)
	}
}

func TestScrolledUpDoesNotAutoFollow(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 20; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Line %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m19",
			Timestamp: base.Add(19 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Simulate user scrolled up reading history.
	a.chatScroll.mu.Lock()
	a.chatScroll.phase = phaseScrolledUp
	a.chatScroll.mu.Unlock()

	// Two new messages arrive while scrolled up.
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m20",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  base.Add(20 * time.Second),
			Body:       "New 1",
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m21",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  base.Add(21 * time.Second),
			Body:       "New 2",
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)

	var lastRead id.EventID
	var remaining int
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
		remaining, _ = s.UnreadCountAfterReadLocked(rid)
	})
	if lastRead != "$m19" || remaining != 2 {
		t.Fatalf("expected no auto-follow while scrolled up: lastRead=%q remaining=%d, want $m19 and 2", lastRead, remaining)
	}
	if txt := app.Find("text:2 new messages"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected '2 new messages' pill while scrolled up, got frame=%+v", txt.Frame)
	}
}

func TestRecentUnreadSenders(t *testing.T) {
	msgs := make([]*state.Message, 0, 12)
	// Index 0..1 are read; index 2..11 are unread from 8 distinct users (with duplicates).
	senders := []id.UserID{
		"@read1:ex", "@read2:ex",
		"@u1:ex", "@u2:ex", "@u3:ex", "@u4:ex", "@u5:ex", "@u6:ex", "@u7:ex", "@u8:ex", "@u7:ex", "@u3:ex",
	}
	for i, s := range senders {
		msgs = append(msgs, &state.Message{
			EventID:    id.EventID(fmt.Sprintf("$e%d", i)),
			Sender:     s,
			SenderName: string(s),
		})
	}
	got := recentUnreadSenders(msgs, 1, "@self:ex", maxNewMsgAvatars)
	if len(got) != maxNewMsgAvatars {
		t.Fatalf("len(got) = %d, want %d", len(got), maxNewMsgAvatars)
	}
	want := []id.UserID{"@u3:ex", "@u7:ex", "@u8:ex", "@u6:ex", "@u5:ex", "@u4:ex"}
	for i, w := range want {
		if got[i].UserID != w {
			t.Fatalf("got[%d] = %q, want %q", i, got[i].UserID, w)
		}
	}
}

func TestUserScrollYieldsAutoTransitions(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.SelectedRoom = rid
		for i := 0; i < 20; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Line %d", i),
			})
		}
		// 3 unread messages (< 8) would normally auto-follow on restore.
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m16",
			Timestamp: base.Add(16 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	// User begins scrolling before restore runs -> restore must not override user.
	a.chatScroll.OnDragStart(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	var lastRead id.EventID
	st.WithRLock(func(s *state.Store) {
		lastRead = s.ReadPositions[rid].EventID
	})
	if lastRead != "$m16" {
		t.Fatalf("restore overrode active user scroll: lastRead=%q, want $m16", lastRead)
	}
}

func TestUpwardWheelScrollCancelsAutoFollow(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	a.chatScroll.mu.Lock()
	a.chatScroll.roomID = rid
	a.chatScroll.roomGen = 1
	a.chatScroll.phase = phaseFollowBottom
	a.chatScroll.mu.Unlock()

	// Start at bottom of a 2000pt list in a 600pt viewport (maxOffset = 1400).
	a.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 1400},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})
	a.chatScroll.mu.Lock()
	phaseAtBottom := a.chatScroll.phase
	a.chatScroll.mu.Unlock()
	if phaseAtBottom != phaseFollowBottom {
		t.Fatalf("phase = %v, want phaseFollowBottom at y=1400", phaseAtBottom)
	}

	// Single upward wheel tick (even a small 20pt move) must immediately switch
	// to phaseScrolledUp and engage the upward-scroll grace window.
	a.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 1380},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})
	a.chatScroll.mu.Lock()
	phaseAfterUp := a.chatScroll.phase
	active := a.chatScroll.isUserActiveLocked()
	a.chatScroll.mu.Unlock()
	if phaseAfterUp != phaseScrolledUp {
		t.Fatalf("phase = %v, want phaseScrolledUp immediately after upward wheel scroll", phaseAfterUp)
	}
	if !active {
		t.Fatal("expected isUserActiveLocked=true during upward wheel scroll grace window")
	}
}

func TestMeasurementShrinkDoesNotTriggerScrolledUp(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!measure:example.org")
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	a.chatScroll.mu.Lock()
	a.chatScroll.roomID = rid
	a.chatScroll.roomGen = 1
	a.chatScroll.phase = phaseFollowBottom
	a.chatScroll.mu.Unlock()

	// Start at bottom: contentH=2000, viewportH=600, offsetY=1400 (distFromBottom=0).
	a.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 1400},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})

	// A row above the viewport measures 36pt shorter than EstimatedSize:
	// nsgo shifts BOTH contentH and offsetY down by 36pt (distFromBottom stays 0).
	a.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 1364},
		ContentSize: core.Size{Width: 600, Height: 1964},
		Size:        core.Size{Width: 600, Height: 600},
	})

	a.chatScroll.mu.Lock()
	phase := a.chatScroll.phase
	active := a.chatScroll.isUserActiveLocked()
	a.chatScroll.mu.Unlock()
	if phase != phaseFollowBottom {
		t.Fatalf("row measurement shrink falsely flipped phase to %v, want phaseFollowBottom", phase)
	}
	if active {
		t.Fatal("row measurement shrink falsely triggered user upward grace window")
	}
}

func TestScrollAnchorRestoredAcrossRoomSwitch(t *testing.T) {
	st := state.NewStore()
	roomA := id.RoomID("!a:example.org")
	roomB := id.RoomID("!b:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A"}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B"}
		s.SelectedRoom = roomA
		for i := 0; i < 30; i++ {
			s.Timelines[roomA] = append(s.Timelines[roomA], &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$a%d", i)),
				RoomID:     roomA,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("A %d", i),
			})
		}
		s.Timelines[roomB] = []*state.Message{{
			EventID:    "$b0",
			RoomID:     roomB,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Timestamp:  base,
			Body:       "Hello B",
		}}
		// User had read all of Room A, then scrolled up to $a10.
		s.ReadPositions[roomA] = state.ReadPosition{
			EventID:        "$a29",
			Timestamp:      base.Add(29 * time.Second),
			ScrollAnchorID: "$a10",
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Room A must restore in phaseScrolledUp at $a10 (not jump to bottom).
	a.chatScroll.mu.Lock()
	phaseA := a.chatScroll.phase
	a.chatScroll.mu.Unlock()
	if phaseA != phaseScrolledUp {
		t.Fatalf("room A phase = %v, want phaseScrolledUp for saved ScrollAnchorID", phaseA)
	}

	// Switch to Room B and back to Room A -> ScrollAnchorID $a10 must persist.
	a.selectRoom(roomB)
	app.Advance(0)
	a.selectRoom(roomA)
	app.Advance(0)

	var anchor id.EventID
	st.WithRLock(func(s *state.Store) {
		anchor = s.ReadPositions[roomA].ScrollAnchorID
	})
	if anchor != "$a10" {
		t.Fatalf("room A ScrollAnchorID = %q, want $a10", anchor)
	}
}

func TestHydrationWaitsForSavedAnchor(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!hyd:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Hydrate Room"}
		s.SelectedRoom = rid
		// Initial sync stub: only the latest message is loaded so far.
		s.Timelines[rid] = []*state.Message{{
			EventID:    "$m29",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  base.Add(29 * time.Second),
			Body:       "Latest",
		}}
		// Saved read position is $m15 (14 unread messages once full history loads).
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m15",
			Timestamp: base.Add(15 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Controller must wait for hydration instead of prematurely leaving phasePendingRestore on 1-msg stub.
	a.chatScroll.mu.Lock()
	phaseBefore := a.chatScroll.phase
	a.chatScroll.mu.Unlock()
	if phaseBefore != phasePendingRestore {
		t.Fatalf("expected controller to stay in phasePendingRestore during hydration, got %v", phaseBefore)
	}

	// Simulate EnsureRoomLoaded hydrating the 29 earlier messages.
	st.WithLock(func(s *state.Store) {
		for i := 0; i < 29; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Msg %d", i),
			})
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)

	a.chatScroll.mu.Lock()
	phaseAfter := a.chatScroll.phase
	a.chatScroll.mu.Unlock()
	if phaseAfter != phaseScrolledUp {
		t.Fatalf("after hydration: phase=%v, want phaseScrolledUp", phaseAfter)
	}
	if txt := app.Find("text:14 new messages"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected '14 new messages' pill after hydration, got frame=%+v", txt.Frame)
	}
}

func TestPaginateOlderKeepsVisibleMessageAnchored(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!pag:example.org")
	base := time.Now().Add(-2 * time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Pag Room"}
		s.SelectedRoom = rid
		// Initial 30 messages: indices 0..29 (IDs $m40..$m69).
		for i := 40; i < 70; i++ {
			s.Timelines[rid] = append(s.Timelines[rid], &state.Message{
				EventID:       id.EventID(fmt.Sprintf("$m%d", i)),
				TimelineRowID: database.TimelineRowID(i - 50), // -10 .. +19
				RoomID:        rid,
				Sender:        "@alice:example.org",
				SenderName:    "Alice",
				Timestamp:     base.Add(time.Duration(i) * time.Second),
				Body:          fmt.Sprintf("Message %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m69",
			Timestamp: base.Add(69 * time.Second),
		}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)
	app.Advance(0) // let initial room restore settle

	// Scroll up to message $m45 (index 5).
	a.chatScroll.OnDragStart(rid)
	a.chatScroll.ref.ScrollToIndexAt(5, 0, 0, false)
	app.Advance(0)
	a.chatScroll.OnScrollEnd()

	posBefore, ok := a.chatScroll.ref.ListPosition()
	if !ok {
		t.Fatal("expected valid ListPosition before pagination")
	}
	var keyBefore id.EventID
	st.WithRLock(func(s *state.Store) {
		keyBefore = s.Timelines[rid][posBefore.Index].EventID
	})

	// Prepend 40 older messages ($m0..$m39, TimelineRowID -50..-11).
	st.WithLock(func(s *state.Store) {
		for i := 0; i < 40; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:       id.EventID(fmt.Sprintf("$m%d", i)),
				TimelineRowID: database.TimelineRowID(i - 50),
				RoomID:        rid,
				Sender:        "@alice:example.org",
				SenderName:    "Alice",
				Timestamp:     base.Add(time.Duration(i) * time.Second),
				Body:          fmt.Sprintf("Message %d", i),
			})
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)

	posAfter, ok := a.chatScroll.ref.ListPosition()
	if !ok {
		t.Fatal("expected valid ListPosition after pagination")
	}
	var keyAfter id.EventID
	st.WithRLock(func(s *state.Store) {
		keyAfter = s.Timelines[rid][posAfter.Index].EventID
	})
	if keyAfter != keyBefore {
		t.Fatalf("pagination jumped viewport: before=%s (idx %d) after=%s (idx %d)", keyBefore, posBefore.Index, keyAfter, posAfter.Index)
	}

	// Simulate 3 subsequent history loads while scrolling up with varied row heights.
	for page := 1; page <= 3; page++ {
		// Scroll up near the top of the currently loaded list.
		a.chatScroll.ref.ScrollToIndexAt(4, 0, 0, false)
		app.Advance(0)

		pb, ok := a.chatScroll.ref.ListPosition()
		if !ok {
			t.Fatalf("page %d: expected valid ListPosition before", page)
		}
		var kb id.EventID
		st.WithRLock(func(s *state.Store) {
			kb = s.Timelines[rid][pb.Index].EventID
		})

		baseIdx := -page * 40
		st.WithLock(func(s *state.Store) {
			for i := 0; i < 40; i++ {
				rowID := baseIdx + i - 50
				msg := &state.Message{
					EventID:       id.EventID(fmt.Sprintf("$p%d_%d", page, i)),
					TimelineRowID: database.TimelineRowID(rowID),
					RoomID:        rid,
					Sender:        "@alice:example.org",
					SenderName:    "Alice",
					Timestamp:     base.Add(time.Duration(rowID) * time.Second),
					Body:          fmt.Sprintf("Older page %d msg %d", page, i),
				}
				if i%3 == 0 {
					msg.MsgType = "m.image"
					msg.MediaMXC = "mxc://ex/img"
					msg.MediaWidth = 800
					msg.MediaHeight = 600
				}
				s.UpsertMessageLocked(rid, msg)
			}
		})
		a.NotifyStateChanged()
		app.Advance(0)

		pa, ok := a.chatScroll.ref.ListPosition()
		if !ok {
			t.Fatalf("page %d: expected valid ListPosition after", page)
		}
		var ka id.EventID
		st.WithRLock(func(s *state.Store) {
			ka = s.Timelines[rid][pa.Index].EventID
		})
		if ka != kb {
			t.Fatalf("page %d: pagination jumped viewport: before=%s (idx %d) after=%s (idx %d)", page, kb, pb.Index, ka, pa.Index)
		}
	}
}

func TestWaitForMomentumEnd(t *testing.T) {
	st := state.NewStore()
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	// Idle: returns immediately.
	start := time.Now()
	a.chatScroll.WaitForMomentumEnd(context.Background())
	if time.Since(start) > 50*time.Millisecond {
		t.Fatalf("WaitForMomentumEnd blocked when not in momentum")
	}

	// Active momentum glide: blocks until OnMomentumEnd fires.
	a.chatScroll.OnMomentumStart()
	done := make(chan struct{})
	go func() {
		a.chatScroll.WaitForMomentumEnd(context.Background())
		close(done)
	}()
	select {
	case <-done:
		t.Fatal("WaitForMomentumEnd returned while momentum was still active")
	case <-time.After(20 * time.Millisecond):
	}
	a.chatScroll.OnMomentumEnd()
	select {
	case <-done:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("WaitForMomentumEnd did not unblock after OnMomentumEnd")
	}
}

func TestFlushSyncPreservesCachedAnchorAfterRefTeardown(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!exit:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Exit Room"}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m29",
			Timestamp: base.Add(29 * time.Second),
		}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

	// Simulate scrolled-up state with a cached top-visible anchor while the UI
	// Tree has already been torn down (a.chatScroll.ref is zero / unmounted).
	a.chatScroll.mu.Lock()
	a.chatScroll.roomID = rid
	a.chatScroll.roomGen = 1
	a.chatScroll.phase = phaseScrolledUp
	a.chatScroll.lastAnchorID = "$m12"
	a.chatScroll.lastAnchorOffset = 17.5
	a.chatScroll.mu.Unlock()

	a.FlushReadPositions()

	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) {
		pos = s.ReadPositions[rid]
	})
	if pos.ScrollAnchorID != "$m12" || pos.ScrollAnchorOffset != 17.5 {
		t.Fatalf("after FlushSync: anchor=(%q, %.1f), want ($m12, 17.5)", pos.ScrollAnchorID, pos.ScrollAnchorOffset)
	}
}

func TestPositionPreservedAcrossAppRestart(t *testing.T) {
	rid := id.RoomID("!restart:example.org")
	base := time.Now().Add(-time.Hour)
	makeMsgs := func() []*state.Message {
		out := make([]*state.Message, 0, 40)
		for i := 0; i < 40; i++ {
			body := fmt.Sprintf("Message %d", i)
			if i%3 == 0 {
				body += "\nSecond line of text\nThird line of text"
			}
			out = append(out, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       body,
			})
		}
		return out
	}

	// --- Launch 1: open room, scroll up to $m12, close app ---
	st1 := state.NewStore()
	st1.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Restart Room"}
		s.SelectedRoom = rid
		s.Timelines[rid] = makeMsgs()
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m39",
			Timestamp: base.Add(39 * time.Second),
		}
	})
	a1 := NewApp(config.Dirs{}, config.DefaultPreferences(), st1, nil)
	app1 := nsgotest.Start(t, a1.Root, nsgotest.Size(1000, 640))
	app1.Advance(0)

	// User scrolls up via mouse wheel / touchpad (no OnDragStart!) to message $m12.
	a1.chatScroll.mu.Lock()
	a1.chatScroll.clearRestoreGuardLocked()
	a1.chatScroll.mu.Unlock()
	a1.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 2200},
		ContentSize: core.Size{Width: 600, Height: 2800},
		Size:        core.Size{Width: 600, Height: 600},
	})
	a1.chatScroll.ref.ScrollToIndexAt(12, 0, -14, false)
	app1.Advance(0)
	a1.chatScroll.OnScroll(rid, core.ScrollEvent{
		Offset:      core.Point{Y: 900},
		ContentSize: core.Size{Width: 600, Height: 2800},
		Size:        core.Size{Width: 600, Height: 600},
	})
	a1.chatScroll.OnScrollEnd()
	app1.Advance(0)

	lp1, ok := a1.chatScroll.ref.ListPosition()
	if !ok {
		t.Fatal("launch 1: ListPosition() returned ok=false")
	}
	if lp1.Index != 12 {
		t.Fatalf("launch 1: expected scrolled-up top index 12, got %+v", lp1)
	}

	// Simulate app shutdown flush.
	a1.FlushReadPositions()

	var persisted state.ReadPosition
	st1.WithRLock(func(s *state.Store) {
		persisted = s.ReadPositions[rid]
	})
	if persisted.ScrollAnchorID != "$m12" {
		t.Fatalf("launch 1 persisted ScrollAnchorID = %q, want $m12 (pos=%+v)", persisted.ScrollAnchorID, persisted)
	}

	// --- Launch 2: brand new Store & App with persisted ReadPosition ---
	st2 := state.NewStore()
	st2.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Restart Room"}
		s.SelectedRoom = rid
		// Initial sync stub (1 message), followed by EnsureRoomLoaded hydrating all 40.
		all := makeMsgs()
		s.Timelines[rid] = []*state.Message{all[len(all)-1]}
		s.ReadPositions[rid] = persisted
	})
	a2 := NewApp(config.Dirs{}, config.DefaultPreferences(), st2, nil)
	app2 := nsgotest.Start(t, a2.Root, nsgotest.Size(1000, 640))
	app2.Advance(0)

	// Simulate EnsureRoomLoaded hydrating the local DB messages.
	st2.WithLock(func(s *state.Store) {
		for _, m := range makeMsgs() {
			s.UpsertMessageLocked(rid, m)
		}
	})
	a2.NotifyStateChanged()
	app2.Advance(0)
	app2.Advance(50 * time.Millisecond)

	lp2, ok := a2.chatScroll.ref.ListPosition()
	if !ok {
		t.Fatal("launch 2: ListPosition() returned ok=false")
	}
	if lp2.Index != 12 {
		t.Fatalf("launch 2: restored top index = %d (offset %.1f), want 12 (persisted=%+v)", lp2.Index, lp2.Offset, persisted)
	}
}
