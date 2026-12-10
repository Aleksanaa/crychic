// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
		s.Timelines[rid] = []*state.Message{m1, m2, m3}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	a.lightbox.Set(lightboxTargetFromMessage(m2))
	app.Advance(0)

	prevBtn := app.Find("label:Previous")
	nextBtn := app.Find("label:Next")
	if prevBtn.Frame.Size.Width != 36 || nextBtn.Frame.Size.Width != 36 {
		t.Fatalf("unexpected nav button sizes: prev=%+v next=%+v", prevBtn.Frame, nextBtn.Frame)
	}
	app.Press("label:Previous")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$1" {
		t.Fatalf("after prev: got %+v, want $1", cur)
	}
	app.Press("label:Next")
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
	})
	prefs := config.DefaultPreferences()
	prefs.WindowWidth = 1200
	prefs.WindowHeight = 700
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
		s.Timelines[rid] = []*state.Message{imgMsg}
	})
	prefs := config.DefaultPreferences()
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Simulate user scrolled up reading history.
	a.chatView.mu.Lock()
	a.chatView.mode = chatModeFreeScroll
	a.chatView.pin = chatPinTarget{}
	a.chatView.mu.Unlock()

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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	// User begins scrolling before restore runs -> restore must not override user.
	a.chatView.OnDragStart(rid)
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
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)

	a.chatView.mu.Lock()
	a.chatView.roomID = rid
	a.chatView.roomGen = 1
	a.chatView.restored = true
	a.chatView.mode = chatModeFollowBottom
	a.chatView.mu.Unlock()

	// Start at bottom of a 2000pt list in a 600pt viewport (maxOffset = 1400).
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1400},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})
	if !a.chatView.IsFollowingBottom() {
		t.Fatal("expected followBottom=true at y=1400")
	}

	// Single upward wheel tick (even a small 20pt move) must immediately disable followBottom.
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1380},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})
	if a.chatView.IsFollowingBottom() {
		t.Fatal("expected followBottom=false immediately after upward wheel scroll")
	}
}

func TestMeasurementShrinkDoesNotTriggerScrolledUp(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!measure:example.org")
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)

	a.chatView.mu.Lock()
	a.chatView.roomID = rid
	a.chatView.roomGen = 1
	a.chatView.restored = true
	a.chatView.mode = chatModeFollowBottom
	a.chatView.mu.Unlock()

	// Start at bottom: contentH=2000, viewportH=600, offsetY=1400 (distFromBottom=0).
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1400},
		ContentSize: core.Size{Width: 600, Height: 2000},
		Size:        core.Size{Width: 600, Height: 600},
	})

	// A row above the viewport measures 36pt shorter than estimate:
	// both contentH and offsetY shift down by 36pt (distFromBottom stays 0).
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1364},
		ContentSize: core.Size{Width: 600, Height: 1964},
		Size:        core.Size{Width: 600, Height: 600},
	})

	follow := a.chatView.IsFollowingBottom()
	if !follow {
		t.Fatal("row measurement shrink falsely flipped followBottom to false")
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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(roomA)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Room A must restore scrolled up at $a10 (not jump to bottom).
	restoredA := a.chatView.IsRestored()
	followA := a.chatView.IsFollowingBottom()
	if !restoredA || followA {
		t.Fatalf("room A restored=%v followBottom=%v, want true and false for saved ScrollAnchorID", restoredA, followA)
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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Controller must wait for hydration instead of prematurely restoring on 1-msg stub.
	restoredBefore := a.chatView.IsRestored()
	if restoredBefore {
		t.Fatal("expected controller to stay unrestored during hydration")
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

	restoredAfter := a.chatView.IsRestored()
	followAfter := a.chatView.IsFollowingBottom()
	if !restoredAfter || followAfter {
		t.Fatalf("after hydration: restored=%v followBottom=%v, want true and false", restoredAfter, followAfter)
	}
	if txt := app.Find("text:14 new messages"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected '14 new messages' pill after hydration, got frame=%+v", txt.Frame)
	}
}

func TestDragHoldsOlderHistoryUntilRelease(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!draghold:example.org")
	base := time.Now().Add(-2 * time.Hour)
	older := func(from, to int) []*state.Message {
		var msgs []*state.Message
		for i := from; i < to; i++ {
			msgs = append(msgs, &state.Message{
				EventID:       id.EventID(fmt.Sprintf("$m%d", i)),
				TimelineRowID: database.TimelineRowID(i - 50),
				RoomID:        rid,
				Sender:        "@alice:example.org",
				SenderName:    "Alice",
				Timestamp:     base.Add(time.Duration(i) * time.Second),
				Body:          fmt.Sprintf("Message %d", i),
			})
		}
		return msgs
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Drag Room"}
		s.Timelines[rid] = older(40, 70)
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m69", Timestamp: base.Add(69 * time.Second)}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)
	app.Advance(0)

	a.chatView.OnDragStart(rid)
	a.chatView.ScrollToIndexAt(5, 0, 0, false, false)
	app.Advance(0)
	_, keyBefore, _, ok := a.chatView.TopPosition()
	if !ok {
		t.Fatal("expected valid TopPosition before pagination")
	}
	_, contentBefore, _ := a.chatView.Metrics()

	st.WithLock(func(s *state.Store) {
		for _, m := range older(0, 40) {
			s.UpsertMessageLocked(rid, m)
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)

	a.chatView.mu.Lock()
	heldLen := a.chatView.model.Len()
	a.chatView.mu.Unlock()
	if heldLen != 30 {
		t.Fatalf("older history installed while the drag holds the view: rows=%d, want 30", heldLen)
	}
	if _, contentHeld, _ := a.chatView.Metrics(); contentHeld != contentBefore {
		t.Fatalf("content height changed while the drag holds the view: %.1f -> %.1f", contentBefore, contentHeld)
	}

	a.chatView.OnDragEnd(rid, core.ScrollEvent{})
	app.Advance(0)

	a.chatView.mu.Lock()
	releasedLen := a.chatView.model.Len()
	a.chatView.mu.Unlock()
	if releasedLen != 70 {
		t.Fatalf("older history not installed after release: rows=%d, want 70", releasedLen)
	}
	if _, keyAfter, _, ok := a.chatView.TopPosition(); !ok || keyAfter != keyBefore {
		t.Fatalf("release moved the viewport: before=%s after=%s ok=%v", keyBefore, keyAfter, ok)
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
	a := NewApp(config.Dirs{}, prefs, st)
	a.SetInitialRoom(rid)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)
	app.Advance(0) // let initial room restore settle

	// Scroll up to message $m45 (index 5).
	a.chatView.OnDragStart(rid)
	a.chatView.ScrollToIndexAt(5, 0, 0, false, false)
	app.Advance(0)
	a.chatView.OnScrollEnd()

	idxBefore, keyBefore, _, ok := a.chatView.TopPosition()
	if !ok {
		t.Fatal("expected valid TopPosition before pagination")
	}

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

	idxAfter, keyAfter, _, ok := a.chatView.TopPosition()
	if !ok {
		t.Fatal("expected valid TopPosition after pagination")
	}
	if keyAfter != keyBefore {
		t.Fatalf("pagination jumped viewport: before=%s (idx %d) after=%s (idx %d)", keyBefore, idxBefore, keyAfter, idxAfter)
	}

	// Simulate 3 subsequent history loads while scrolling up with varied row heights.
	for page := 1; page <= 3; page++ {
		// Scroll up near the top of the currently loaded list.
		a.chatView.ScrollToIndexAt(4, 0, 0, false, false)
		app.Advance(0)

		pbIdx, kb, _, ok := a.chatView.TopPosition()
		if !ok {
			t.Fatalf("page %d: expected valid TopPosition before", page)
		}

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

		paIdx, ka, _, ok := a.chatView.TopPosition()
		if !ok {
			t.Fatalf("page %d: expected valid TopPosition after", page)
		}
		if ka != kb {
			t.Fatalf("page %d: pagination jumped viewport: before=%s (idx %d) after=%s (idx %d)", page, kb, pbIdx, ka, paIdx)
		}
	}
}

func TestFlushSyncPreservesAnchorAfterRefTeardown(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!exit:example.org")
	base := time.Now().Add(-time.Hour)
	msgs := make([]*state.Message, 30)
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Exit Room"}
		for i := range msgs {
			msgs[i] = &state.Message{
				EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:    rid,
				Sender:    "@alice:example.org",
				Timestamp: base.Add(time.Duration(i) * time.Second),
				Body:      fmt.Sprintf("Msg %d", i),
			}
			s.UpsertMessageLocked(rid, msgs[i])
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m29",
			Timestamp: base.Add(29 * time.Second),
		}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)

	// Populate chatView while UI Tree is unmounted (a.chatView.ref is zero).
	a.chatView.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	a.chatView.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)
	a.chatView.ScrollToIndexAt(12, 0, -17.5, false, false)
	a.chatView.mu.Lock()
	a.chatView.roomID = rid
	a.chatView.roomGen = 1
	a.chatView.restored = true
	a.chatView.mode = chatModeFreeScroll
	a.chatView.pin = chatPinTarget{}
	a.chatView.mu.Unlock()

	a.SnapshotActiveAnchor()

	var pos state.ReadPosition
	st.WithRLock(func(s *state.Store) {
		pos = s.ReadPositions[rid]
	})
	if pos.ScrollAnchorID != "$m12" || pos.ScrollAnchorOffset < 17 || pos.ScrollAnchorOffset > 18 {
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
		s.Timelines[rid] = makeMsgs()
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m39",
			Timestamp: base.Add(39 * time.Second),
		}
	})
	a1 := NewApp(config.Dirs{}, config.DefaultPreferences(), st1)
	a1.SetInitialRoom(rid)
	app1 := nsgotest.Start(t, a1.Root, nsgotest.Size(1000, 640))
	app1.Advance(0)

	// User scrolls up via mouse wheel / touchpad (no OnDragStart!) to message $m12.
	_, contentH1, vpH1 := a1.chatView.Metrics()
	a1.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: contentH1 - vpH1},
		ContentSize: core.Size{Width: 600, Height: contentH1},
		Size:        core.Size{Width: 600, Height: vpH1},
	})
	a1.chatView.ScrollToIndexAt(12, 0, -14, false, false)
	app1.Advance(0)
	y1, contentH1, vpH1 := a1.chatView.Metrics()
	a1.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: y1},
		ContentSize: core.Size{Width: 600, Height: contentH1},
		Size:        core.Size{Width: 600, Height: vpH1},
	})
	a1.chatView.OnScrollEnd()
	app1.Advance(0)

	idx1, ev1, _, ok := a1.chatView.TopPosition()
	if !ok {
		t.Fatal("launch 1: TopPosition() returned ok=false")
	}
	if idx1 != 12 || ev1 != "$m12" {
		t.Fatalf("launch 1: expected scrolled-up top (12, $m12), got (%d, %q)", idx1, ev1)
	}

	// Simulate app shutdown flush.
	a1.SnapshotActiveAnchor()

	var persisted state.ReadPosition
	st1.WithRLock(func(s *state.Store) {
		persisted = s.ReadPositions[rid]
	})
	if persisted.ScrollAnchorID != "$m12" {
		t.Fatalf("launch 1 persisted ScrollAnchorID = %q, want $m12 (pos=%+v)", persisted.ScrollAnchorID, persisted)
	}

	// --- Launches 2..5: repeated enter -> exit cycles must NOT drift ---
	curPersisted := persisted
	for launch := 2; launch <= 5; launch++ {
		stN := state.NewStore()
		stN.WithLock(func(s *state.Store) {
			s.Account.LoggedIn = true
			s.Account.Verified = true
			s.Account.UserID = "@me:example.org"
			s.Rooms[rid] = &state.Room{ID: rid, Name: "Restart Room"}
			// Initial sync stub (1 message), followed by EnsureRoomLoaded hydrating all 40.
			all := makeMsgs()
			s.Timelines[rid] = []*state.Message{all[len(all)-1]}
			s.ReadPositions[rid] = curPersisted
		})
		aN := NewApp(config.Dirs{}, config.DefaultPreferences(), stN)
		aN.SetInitialRoom(rid)
		appN := nsgotest.Start(t, aN.Root, nsgotest.Size(1000, 640))
		appN.Advance(0)

		// Simulate EnsureRoomLoaded hydrating the local DB messages.
		stN.WithLock(func(s *state.Store) {
			for _, m := range makeMsgs() {
				s.UpsertMessageLocked(rid, m)
			}
		})
		aN.NotifyStateChanged()
		appN.Advance(0)
		appN.Advance(50 * time.Millisecond)

		idxN, evN, offN, ok := aN.chatView.TopPosition()
		if !ok {
			t.Fatalf("launch %d: TopPosition() returned ok=false", launch)
		}
		if idxN != 12 || evN != "$m12" {
			t.Fatalf("launch %d: drifted to (%d, %q, offset %.1f), want (12, $m12) (persisted=%+v)", launch, idxN, evN, offN, curPersisted)
		}
		if diff := float32(offN) - persisted.ScrollAnchorOffset; diff < -1.0 || diff > 1.0 {
			t.Fatalf("launch %d: sub-row offset drifted to %.1f, want %.1f", launch, offN, persisted.ScrollAnchorOffset)
		}

		// Close and persist for the next launch.
		aN.SnapshotActiveAnchor()
		stN.WithRLock(func(s *state.Store) {
			curPersisted = s.ReadPositions[rid]
		})
	}
}

func TestStraddlingRowMeasurementCausesZeroJump(t *testing.T) {
	rid := id.RoomID("!straddle:example.org")
	msgs := make([]*state.Message, 30)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID: id.EventID(fmt.Sprintf("$s%d", i)),
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Body:    fmt.Sprintf("Message %d", i),
		}
	}

	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 500}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)

	// Position viewport so row 10 straddles the top edge (20pt scrolled into row 10).
	v.ScrollToIndexAt(10, 0, -20, false, false)
	v.ClearPin()

	// Record screen Y of row 11 (first fully visible row below the straddling row).
	v.mu.Lock()
	screenYBefore := v.layout.OffsetAt(11) - v.scrollY
	v.mu.Unlock()

	// Row 10 (straddling the top edge!) now measures much taller (180pt).
	v.OnRowMeasured("$s10", 0, 180)

	v.mu.Lock()
	screenYAfter := v.layout.OffsetAt(11) - v.scrollY
	v.mu.Unlock()

	if diff := screenYAfter - screenYBefore; diff < -0.5 || diff > 0.5 {
		t.Fatalf("straddling row measurement jumped visible row 11: before=%.1f after=%.1f (diff=%.1f)", screenYBefore, screenYAfter, diff)
	}
}

func TestRestorePinSurvivesConcurrentTimelineUpdates(t *testing.T) {
	rid := id.RoomID("!pin:example.org")
	base := time.Now().Add(-time.Hour)
	msgs := make([]*state.Message, 30)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i+20)),
			RoomID:    rid,
			Timestamp: base.Add(time.Duration(i+20) * time.Second),
			Body:      fmt.Sprintf("Msg %d", i+20),
		}
	}

	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 500}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)

	// Restore pin to $m30 (index 10) with 12pt sub-row offset.
	v.ScrollToIndexAt(10, 0, -12, false, false)

	// Concurrent older history prepend (20 messages) arrives while pin is active.
	older := make([]*state.Message, 20)
	for i := range older {
		older[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Timestamp: base.Add(time.Duration(i) * time.Second),
			Body:      fmt.Sprintf("Older %d", i),
		}
	}
	combined := append(older, msgs...)
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: combined}), false)

	// Pin must have tracked $m30 to its new index (30) and preserved its offset!
	idx, evID, off, ok := v.TopPosition()
	if !ok || idx != 30 || evID != "$m30" {
		t.Fatalf("after concurrent prepend: TopPosition = (%d, %q, %.1f, %v), want (30, $m30, 12.0, true)", idx, evID, off, ok)
	}
}

func TestStartupShowsMessagesAtBottomNotBlankTopSpacer(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!startup:example.org")
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Startup Room"}
		// 1-message initial-sync stub (caught up at bottom).
		s.Timelines[rid] = []*state.Message{{
			EventID:    "$m49",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  base.Add(49 * time.Second),
			Body:       "Message 49",
		}}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m49",
			Timestamp: base.Add(49 * time.Second),
		}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Simulate EnsureRoomLoaded hydrating 49 older messages.
	st.WithLock(func(s *state.Store) {
		for i := 0; i < 49; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Message %d", i),
			})
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Advance(20 * time.Millisecond)

	cb, ok := a.chatView.ref.ContentBounds()
	if !ok {
		t.Fatal("expected valid ContentBounds on chat scroll view")
	}
	vb, ok := a.chatView.ref.Bounds()
	if !ok {
		t.Fatal("expected valid Bounds on chat scroll view")
	}
	scrollOffsetY := vb.Origin.Y - cb.Origin.Y
	topSpacer := a.chatView.topSpacerSig.Get()
	if scrollOffsetY < topSpacer {
		t.Fatalf("platform scroll offset Y=%.1f is inside blank topSpacer (%.1f)!", scrollOffsetY, topSpacer)
	}
	if txt := app.Find("text:Message 49"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected latest message 'Message 49' to be visible on startup, got frame=%+v", txt.Frame)
	}
}

func TestTopHistoryStatusHeader(t *testing.T) {
	rid := id.RoomID("!historyhdr:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "History"}
		for i := 0; i < 5; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$h%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Msg %d", i),
			})
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	if loading := app.Find("text:Loading earlier messages…"); loading.Frame.Size.Width <= 0 {
		t.Fatalf("expected 'Loading earlier messages…' header when HistoryStart=HistoryUnknown, got %+v", loading.Frame)
	}

	st.WithLock(func(s *state.Store) {
		s.Rooms[rid].HistoryStart = state.HistoryMore
	})
	a.NotifyStateChanged()
	app.Advance(0)

	if loading := app.Find("text:Loading earlier messages…"); loading.Frame.Size.Width <= 0 {
		t.Fatalf("expected 'Loading earlier messages…' header when HistoryStart=HistoryMore, got %+v", loading.Frame)
	}

	st.WithLock(func(s *state.Store) {
		s.Rooms[rid].HistoryStart = state.HistoryReached
		s.Rooms[rid].LoadingOlder = false
	})
	a.NotifyStateChanged()
	app.Advance(0)

	if done := app.Find("text:No earlier messages"); done.Frame.Size.Width <= 0 {
		t.Fatalf("expected 'No earlier messages' header when HistoryStart=HistoryReached, got %+v", done.Frame)
	}
}

func TestPublishWindowDoesNotSubscribeTimelineEffect(t *testing.T) {
	rid := id.RoomID("!nosub:example.org")
	var v *chatView
	effectRuns := 0

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		v = newChatView(nil)
		v.BindSignals(cx)
		v.OnLayout(cx, core.Bounds{Size: core.Size{Width: 600, Height: 500}})

		msgs := make([]*state.Message, 40)
		for i := range msgs {
			msgs[i] = &state.Message{
				EventID: id.EventID(fmt.Sprintf("$n%d", i)),
				RoomID:  rid,
				Body:    fmt.Sprintf("Row %d", i),
			}
		}
		m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs})

		cx.Effect(func() {
			effectRuns++
			v.installModel(m, false)
		})
		return core.View{}
	}, nsgotest.Size(600, 500))
	app.Advance(0)

	if effectRuns != 1 {
		t.Fatalf("expected effect to run once initially, got %d", effectRuns)
	}

	// Scrolling changes topSpacerSig, totalHSig, and groupsSig.
	// The effect MUST NOT re-run!
	_, totalH, _ := v.Metrics()
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1200},
		ContentSize: core.Size{Width: 600, Height: totalH},
		Size:        core.Size{Width: 600, Height: 500},
	})
	app.Advance(0)

	if effectRuns != 1 {
		t.Fatalf("publishWindow subscribed effect to its own output signals: effectRuns=%d, want 1", effectRuns)
	}
}

func TestPaginateOlderAtExactZeroDoesNotBlankViewport(t *testing.T) {
	rid := id.RoomID("!topzero:example.org")
	st := state.NewStore()
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "TopZero"}
		for i := 36; i < 80; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$z%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("ZeroMsg %d", i),
			})
		}
		// Start anchored at the very first message ($z36) at offset 0.
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$z79",
			ScrollAnchorID:     "$z36",
			ScrollAnchorOffset: 0,
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)
	app.Advance(20 * time.Millisecond)

	// Confirm topSpacer is 0 at scrollY=0 so AnchorContent anchors on row 0, not topSpacer.
	if ts := a.chatView.topSpacerSig.GetUntracked(); ts != 0 {
		t.Fatalf("expected topSpacer=0 when at first message, got %.1f", ts)
	}

	// Prepend 36 older messages while resting at exact offset Y=0.
	st.WithLock(func(s *state.Store) {
		for i := 0; i < 36; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$z%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("ZeroMsg %d", i),
			})
		}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Advance(20 * time.Millisecond)

	cb, ok := a.chatView.ref.ContentBounds()
	if !ok {
		t.Fatal("expected valid ContentBounds")
	}
	vb, ok := a.chatView.ref.Bounds()
	if !ok {
		t.Fatal("expected valid Bounds")
	}
	scrollOffsetY := vb.Origin.Y - cb.Origin.Y
	topSpacer := a.chatView.topSpacerSig.GetUntracked()
	if scrollOffsetY < topSpacer {
		t.Fatalf("paginating at Y=0 left platform scroll offset Y=%.1f inside blank topSpacer (%.1f)!", scrollOffsetY, topSpacer)
	}
	if txt := app.Find("text:ZeroMsg 36"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("expected anchored message 'ZeroMsg 36' to remain visible, got frame=%+v", txt.Frame)
	}
}

func TestClickingSameRoomTwiceKeepsChatVisible(t *testing.T) {
	rid := id.RoomID("!same:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SameRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Timestamp:  time.Now(),
			Body:       "Still visible after double click",
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)

	// Re-selecting the already active room must not wipe vlist.
	a.selectRoom(rid)
	app.Advance(0)

	if txt := app.Find("text:Still visible after double click"); txt.Frame.Size.Width <= 0 {
		t.Fatalf("clicking active room twice blanked the chat view: frame=%+v", txt.Frame)
	}
}

func TestFastScrollbarDragDownDoesNotChaseBottomSpacer(t *testing.T) {
	rid := id.RoomID("!fastdrag:example.org")
	st := state.NewStore()
	base := time.Now().Add(-time.Hour)
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "FastDrag"}
		for i := 0; i < 200; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$fd%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("DragMsg %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$fd199",
			ScrollAnchorID:     "$fd0",
			ScrollAnchorOffset: 0,
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	app.Advance(0)
	app.Advance(20 * time.Millisecond)

	// Jump 5,000px downward in a single scrollbar drag step (far past the
	// currently mounted overscan rows!). Without bottomSpacer, AnchorContent
	// must NOT push the viewport past the newly mounted rows into blank space.
	_, contentH, _ := a.chatView.Metrics()
	jumpY := core.Points(5000)
	if jumpY > contentH-700 {
		jumpY = contentH - 700
	}
	a.chatView.ref.ScrollTo(core.Point{Y: jumpY}, false)
	app.Advance(0)
	app.Advance(20 * time.Millisecond)

	cb, ok := a.chatView.ref.ContentBounds()
	if !ok {
		t.Fatal("expected valid ContentBounds")
	}
	vb, ok := a.chatView.ref.Bounds()
	if !ok {
		t.Fatal("expected valid Bounds")
	}
	actualY := vb.Origin.Y - cb.Origin.Y
	if diff := actualY - jumpY; diff < -100 || diff > 100 {
		t.Fatalf("fast scrollbar drag chased spacer: landed at Y=%.1f, want ~%.1f", actualY, jumpY)
	}
	topSpacer := a.chatView.topSpacerSig.GetUntracked()
	if actualY < topSpacer {
		t.Fatalf("fast scrollbar drag left viewport inside blank topSpacer: actualY=%.1f topSpacer=%.1f", actualY, topSpacer)
	}
}

func TestPrependAtTopZeroOffsetIssuesScrollTo(t *testing.T) {
	rid := id.RoomID("!prepend0:example.org")
	v := newChatView(nil)
	makeMsgs := func(prefix string, start, count int) []*state.Message {
		out := make([]*state.Message, count)
		for i := 0; i < count; i++ {
			out[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$%s%d", prefix, start+i)), RoomID: rid, Body: "msg"}
		}
		return out
	}

	initial := makeMsgs("m", 100, 50)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: initial}), false)

	// User drags to Y = 0 (top edge, topSpacer = 0).
	_, totalH, _ := v.Metrics()
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalH},
	})

	// Prepending older messages at Y = 0 relies on AnchorContent rather than ScrollTo.
	prepended := append(makeMsgs("old", 0, 35), initial...)
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: prepended}), false)
	v.mu.Lock()
	gotSyncAtZero := v.needsSync
	gotScrollAtZero := v.scrollY
	v.mu.Unlock()
	if gotSyncAtZero {
		t.Fatalf("prepend at Y=0 should rely on AnchorContent rather than ScrollTo: needsSync=%v", gotSyncAtZero)
	}
	if gotScrollAtZero <= 0 {
		t.Fatalf("prepend at Y=0 should advance internal scrollY to match anchor shift, got %.1f", gotScrollAtZero)
	}

	// Mid-list prepends also rely on AnchorContent (with NoScrollAnchor on the
	// top header and topSpacer) so active glides and drags are never interrupted.
	_, totalH, _ = v.Metrics()
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 2000},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalH},
	})
	moreOld := append(makeMsgs("older", 0, 20), prepended...)
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: moreOld}), false)
	v.mu.Lock()
	gotSyncMid := v.needsSync
	gotScrollMid := v.scrollY
	v.mu.Unlock()
	if gotSyncMid {
		t.Fatalf("mid-list prepend should rely on AnchorContent rather than ScrollTo: needsSync=%v", gotSyncMid)
	}
	if gotScrollMid <= 2000 {
		t.Fatalf("mid-list prepend should advance internal scrollY beyond 2000, got %.1f", gotScrollMid)
	}
}

func TestStaleScrollEventPreservesAnchorAndWindow(t *testing.T) {
	rid := id.RoomID("!stale:example.org")
	st := state.NewStore()
	makeMsgs := func(prefix string, start, count int) []*state.Message {
		out := make([]*state.Message, count)
		for i := 0; i < count; i++ {
			out[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$%s%d", prefix, start+i)), RoomID: rid, Body: "msg"}
		}
		return out
	}
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	c := a.chatView

	initial := makeMsgs("m", 100, 60)
	c.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
	c.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: initial}), false)
	c.mu.Lock()
	c.roomID, c.restored, c.mode = rid, true, chatModeFreeScroll
	c.mu.Unlock()

	// Scroll to Y = 800, then prepend 40 older messages (topSpacer grows > 0, no pin).
	_, totalBefore, _ := c.Metrics()
	c.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 800},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalBefore},
	})
	prepended := append(makeMsgs("old", 0, 40), initial...)
	c.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: prepended}), false)
	shiftedY, totalAfter, _ := c.Metrics()
	c.mu.Lock()
	shiftedSpacer := c.targetTopSpacer
	c.mu.Unlock()
	if shiftedSpacer <= 0 {
		t.Fatalf("expected non-zero targetTopSpacer after prepend, got %v", shiftedSpacer)
	}

	// Simulate an in-flight pre-ItemScrollBy platform scroll event (ev.Stale == true)
	// arriving with the old pre-shift offset before AnchorContent's ItemScrollBy lands.
	c.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 760},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalAfter},
		Stale:       true,
	})

	scrollY, _, _ := c.Metrics()
	c.mu.Lock()
	curSpacer := c.targetTopSpacer
	c.mu.Unlock()
	if scrollY != shiftedY || curSpacer != shiftedSpacer {
		t.Fatalf("stale pre-ItemScrollBy event corrupted window: scrollY=%.1f (want %.1f) targetTopSpacer=%.1f (want %.1f)",
			scrollY, shiftedY, curSpacer, shiftedSpacer)
	}

	// Once the settled (Stale: false) scroll event arrives, chatView updates normally.
	c.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalAfter},
		Stale:       false,
	})
	settledY, _, _ := c.Metrics()
	c.mu.Lock()
	settledSpacer := c.targetTopSpacer
	c.mu.Unlock()
	if settledY != 0 || settledSpacer != 0 {
		t.Fatalf("settled scroll event did not update window: scrollY=%.1f targetTopSpacer=%.1f", settledY, settledSpacer)
	}
}

func TestStaleScrollDoesNotTriggerLoadMoreAtTop(t *testing.T) {
	rid := id.RoomID("!staleload:example.org")
	v := newChatView(nil)
	loadCount := 0
	v.SetOnLoadMoreAtStart(func(id.RoomID) { loadCount++ })
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})

	msgs := make([]*state.Message, 40)
	for i := range msgs {
		msgs[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$sl%d", i)), RoomID: rid, Body: "msg"}
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), true)

	// Mark userMoved via a real user scroll far from top.
	_, totalH, vpH := v.Metrics()
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: max(core.Points(0), totalH-vpH) - 10},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalH},
	})
	if loadCount != 0 {
		t.Fatalf("unexpected loadMore at bottom: %d", loadCount)
	}

	// A stale scroll event near the top must not trigger a duplicate PaginateOlder call.
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 100},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalH},
		Stale:       true,
	})
	if loadCount != 0 {
		t.Fatalf("stale scroll event triggered loadMoreAtTop (%d times), want 0", loadCount)
	}
}

// A timeline shorter than the viewport cannot be scrolled toward the top, so
// it must load older history on its own until it fills the viewport.
func TestLoadMoreAtTopWhenRowsFitViewport(t *testing.T) {
	rid := id.RoomID("!fitload:example.org")
	v := newChatView(nil)
	var loads []id.RoomID
	v.SetOnLoadMoreAtStart(func(r id.RoomID) { loads = append(loads, r) })
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})

	msgs := []*state.Message{
		{EventID: "$fit1", RoomID: rid, Body: "msg"},
		{EventID: "$fit2", RoomID: rid, Body: "msg"},
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), true)
	if len(loads) != 1 || loads[0] != rid {
		t.Fatalf("loads = %v, want one load for %s", loads, rid)
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), true)
	if len(loads) != 1 {
		t.Fatalf("same earliest row loaded again: %d loads", len(loads))
	}

	older := append([]*state.Message{{EventID: "$fit0", RoomID: rid, Body: "msg"}}, msgs...)
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: older}), true)
	if len(loads) != 2 {
		t.Fatalf("new earliest row of a short timeline did not load: %d loads, want 2", len(loads))
	}

	full := make([]*state.Message, 40)
	for i := range full {
		full[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$full%d", i)), RoomID: rid, Body: "msg"}
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: full}), true)
	if len(loads) != 2 {
		t.Fatalf("timeline filling the viewport loaded without a scroll: %d loads, want 2", len(loads))
	}
}

func TestRearmLoadMoreAtStartRetriesOnNextScroll(t *testing.T) {
	rid := id.RoomID("!rearm:example.org")
	v := newChatView(nil)
	loadCount := 0
	v.SetOnLoadMoreAtStart(func(id.RoomID) { loadCount++ })
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})

	msgs := make([]*state.Message, 40)
	for i := range msgs {
		msgs[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$ra%d", i)), RoomID: rid, Body: "msg"}
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), true)
	_, totalH, _ := v.Metrics()
	scrollTo := func(y core.Points) {
		v.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: y},
			Size:        core.Size{Width: 800, Height: 600},
			ContentSize: core.Size{Width: 800, Height: totalH},
		})
	}
	scrollTo(100)
	scrollTo(50)
	if loadCount != 1 {
		t.Fatalf("loadCount = %d after two scrolls near the top, want 1", loadCount)
	}

	v.RearmLoadMoreAtStart("!other:example.org")
	scrollTo(40)
	if loadCount != 1 {
		t.Fatalf("rearming another room retried this one: loadCount = %d", loadCount)
	}

	v.RearmLoadMoreAtStart(rid)
	scrollTo(30)
	if loadCount != 2 {
		t.Fatalf("loadCount = %d after rearm and scroll, want 2", loadCount)
	}
}

func TestWindowHysteresisAvoidsScrollChurn(t *testing.T) {
	rid := id.RoomID("!hysteresis:example.org")
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 600}})

	msgs := make([]*state.Message, 200)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID: id.EventID(fmt.Sprintf("$hy%d", i)),
			RoomID:  rid,
			Body:    fmt.Sprintf("Message %d", i),
		}
	}
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)

	// Start in the middle of a 200-message room.
	_, totalH, _ := v.Metrics()
	startY := core.Points(5000)
	v.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY},
		Size:        core.Size{Width: 800, Height: 600},
		ContentSize: core.Size{Width: 800, Height: totalH},
	})
	v.mu.Lock()
	w0 := v.layout.ComputeWindow(v.scrollY)
	v.mu.Unlock()

	// Scroll 300px down and 300px back up in 30px steps (well within the overscan band).
	// Window hysteresis must keep topSpacer and mounted rows identical across every step.
	for _, dy := range []core.Points{30, 60, 120, 200, 300, 150, 0, -150, -300, 0} {
		v.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: startY + dy},
			Size:        core.Size{Width: 800, Height: 600},
			ContentSize: core.Size{Width: 800, Height: totalH},
		})
		v.mu.Lock()
		w := v.layout.ComputeWindow(v.scrollY)
		v.mu.Unlock()
		if w.TopSpacer != w0.TopSpacer || w.First != w0.First || w.Last != w0.Last {
			t.Fatalf("scroll by dy=%.0f churned window: topSpacer %.1f->%.1f, range [%d..%d]->[%d..%d]", dy, w0.TopSpacer, w.TopSpacer, w0.First, w0.Last, w.First, w.Last)
		}
	}
}

func TestCompactMessageGrouping(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	alice := id.UserID("@alice:example.org")
	bob := id.UserID("@bob:example.org")
	rid := id.RoomID("!group:example.org")

	msgs := []*state.Message{
		// Group 1 (Alice, starts at t0)
		{EventID: "$m0", RoomID: rid, Sender: alice, Timestamp: t0, Body: "a0"},
		{EventID: "$m1", RoomID: rid, Sender: alice, Timestamp: t0.Add(45 * time.Second), Body: "a1"},
		{EventID: "$m2", RoomID: rid, Sender: alice, Timestamp: t0.Add(2 * time.Minute), Body: "a2"},
		// > 2 minutes from first message (t0) even though only 10s after $m2 -> starts Group 2
		{EventID: "$m3", RoomID: rid, Sender: alice, Timestamp: t0.Add(2*time.Minute + 10*time.Second), Body: "a3"},
		{EventID: "$m4", RoomID: rid, Sender: alice, Timestamp: t0.Add(3 * time.Minute), Body: "a4"},
		// Reply breaks the group so the curved reply spine anchors to an avatar;
		// the next message within 2m of the reply collapses under it.
		{EventID: "$m5", RoomID: rid, Sender: alice, Timestamp: t0.Add(3*time.Minute + 20*time.Second), Body: "a5", ReplyTo: &state.ReplyRef{EventID: "$m0", SenderName: "Alice", Snippet: "a0"}},
		{EventID: "$m6", RoomID: rid, Sender: alice, Timestamp: t0.Add(3*time.Minute + 40*time.Second), Body: "a6"},
		// Different sender breaks the group
		{EventID: "$m7", RoomID: rid, Sender: bob, Timestamp: t0.Add(3*time.Minute + 50*time.Second), Body: "b0"},
		{EventID: "$m8", RoomID: rid, Sender: bob, Timestamp: t0.Add(4*time.Minute + 10*time.Second), Body: "b1"},
	}

	want := []bool{false, true, true, false, true, false, true, false, true}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs})
	l := newChatLayout()
	l.SetViewport(800, 600)
	l.SetModel(m, true)
	for i, w := range want {
		if got := m.Rows[i].Compact; got != w {
			t.Errorf("model.Rows[%d].Compact = %v, want %v", i, got, w)
		}
	}
	if l.RowHeight(1) >= l.RowHeight(0) {
		t.Errorf("expected compact row estimated height (%.1f) < head row height (%.1f)", l.RowHeight(1), l.RowHeight(0))
	}
}

func TestStickyAvatarSkipsStatusRows(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 11, 0, 0, 0, time.UTC)
	rid := id.RoomID("!stickystatus:example.org")
	alice, bob := id.UserID("@alice:example.org"), id.UserID("@bob:example.org")
	msgs := []*state.Message{
		{EventID: "$m0", RoomID: rid, Sender: alice, Timestamp: t0, Body: "a0"},
		{EventID: "$s0", RoomID: rid, Sender: bob, SenderName: "Bob", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
		{EventID: "$m1", RoomID: rid, Sender: bob, Timestamp: t0.Add(2 * time.Second), Body: "b0"},
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs})
	l := newChatLayout()
	l.SetViewport(800, 600)
	l.SetModel(m, true)
	win := l.ComputeWindow(0)
	var avatarKeys []string
	for _, g := range win.Groups {
		if g.HeadIdx >= 0 {
			avatarKeys = append(avatarKeys, g.Key)
		}
	}
	if want := []string{"$m0", "$m1"}; len(win.Groups) != 3 || !slices.Equal(avatarKeys, want) {
		t.Fatalf("groups = %+v, want 3 with avatars %v", win.Groups, want)
	}
}

func TestStickyAvatarFollowsGroupThenLeavesWithIt(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!sticky:example.org")
	const groupLen = 30
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Sticky"}
		add := func(evID id.EventID, sender id.UserID, name, abbr string, at time.Time) {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID: evID, RoomID: rid, Sender: sender, SenderName: name, SenderAbbr: abbr,
				Body: string(evID), Timestamp: at,
			})
		}
		add("$b0", "@bob:example.org", "Bob", "B", t0)
		for i := 0; i < groupLen; i++ {
			add(id.EventID(fmt.Sprintf("$a%d", i)), "@alice:example.org", "Alice", "A", t0.Add(time.Minute+time.Duration(i)*3*time.Second))
		}
		for i := 0; i < 20; i++ {
			add(id.EventID(fmt.Sprintf("$c%d", i)), "@carol:example.org", "Carol", "C", t0.Add(time.Hour+time.Duration(i)*5*time.Minute))
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$c19", Timestamp: t0.Add(time.Hour + 95*time.Minute)}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	settle := func() {
		for i := 0; i < 4; i++ {
			app.Advance(0)
		}
	}
	settle()

	v := a.chatView
	scrollTo := func(y core.Points) {
		app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: y})
		settle()
	}
	viewportTop := app.Find("id:chat-timeline-scroll").WindowFrame().Origin.Y
	// groupSpan is where the head row shows the avatar, beside the sender
	// name, and the group's last text edge, in scroll content coordinates.
	groupSpan := func() (top, bottom core.Points) {
		scrollY, _, _ := v.Metrics()
		name := app.FindMounted("text:Alice").WindowFrame()
		last := app.FindMounted(fmt.Sprintf("text:$a%d", groupLen-1)).WindowFrame()
		return name.Origin.Y - viewportTop + scrollY + messageAvatarMarginTop,
			last.Origin.Y + last.Size.Height - viewportTop + scrollY
	}
	// WindowFrame leaves out the sticky shift the platform applies on scroll.
	avatarY := func() core.Points {
		avatar := app.Find("id:sticky-avatar:$a0")
		return avatar.WindowFrame().Origin.Y + app.Find("id:chat-timeline-scroll").StickyShift(avatar.ID)
	}

	// Head row in view: the avatar sits at its natural place in the row.
	scrollTo(0)
	top, _ := groupSpan()
	if got, want := avatarY(), viewportTop+top; math.Abs(float64(got-want)) > 3 {
		t.Fatalf("avatar with head row in view at y=%.1f, want about %.1f", got, want)
	}

	// Head row scrolled out while the group still fills the viewport: the
	// avatar pins to the viewport top.
	scrollTo(top + 200)
	if got, want := avatarY(), viewportTop+chatAvatarStickyInset; math.Abs(float64(got-want)) > 3 {
		t.Fatalf("avatar after head row left at y=%.1f, want pinned near %.1f", got, want)
	}

	// Only the group's last 20pt remain: the group's bottom pushes the
	// avatar up instead of letting it cover the next group.
	_, bottom := groupSpan()
	scrollTo(bottom - 20)
	if got, want := avatarY(), viewportTop+20-messageAvatarSize; math.Abs(float64(got-want)) > 3 {
		t.Fatalf("avatar at group end at y=%.1f, want pushed up to about %.1f", got, want)
	}
}

// History prepended to a group joins the group's box instead of making a new
// one, so the rows already shown are not remounted.
func TestMessageGroupKeepsBoxWhenHistoryIsPrepended(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	rid := id.RoomID("!groupkey:example.org")
	alice := id.UserID("@alice:example.org")
	msg := func(evID id.EventID, at time.Duration) *state.Message {
		return &state.Message{EventID: evID, RoomID: rid, Sender: alice, Timestamp: t0.Add(at), Body: string(evID)}
	}
	l := newChatLayout()
	l.SetViewport(800, 600)

	l.SetModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: []*state.Message{msg("$a0", time.Minute), msg("$a1", time.Minute+time.Second)}}), true)
	if g := l.ComputeWindow(0).Groups; len(g) != 1 || g[0].Key != "$a0" {
		t.Fatalf("groups = %+v, want one keyed $a0", g)
	}

	l.SetModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: []*state.Message{msg("$p0", 0), msg("$a0", time.Minute), msg("$a1", time.Minute+time.Second)}}), false)
	g := l.ComputeWindow(0).Groups
	if len(g) != 1 || g[0].Key != "$a0" || g[0].HeadIdx != 0 || len(g[0].RowIndices) != 3 {
		t.Fatalf("groups after prepend = %+v, want box $a0 headed by row 0 with 3 rows", g)
	}
}

// Opening the Members pane narrows the timeline. Rows short enough not to
// rewrap keep their frames, so they report no new layout (issue #62): each
// avatar still sits beside its group's sender name, and the list still places
// rows where they are laid out.
func TestTimelineStaysAlignedWhenMembersPaneNarrowsIt(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC)
	rid := id.RoomID("!stickynarrow:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Narrow"}
		add := func(evID id.EventID, sender id.UserID, name, body string, at time.Time) {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID: evID, RoomID: rid, Sender: sender, SenderName: name, SenderAbbr: name[:1],
				Body: body, Timestamp: at,
			})
		}
		for i := 0; i < 30; i++ {
			add(id.EventID(fmt.Sprintf("$z%d", i)), "@zed:example.org", "Zed", fmt.Sprintf("zed %d", i), t0.Add(time.Duration(i)*time.Second))
		}
		add("$h0", "@huig:example.org", "Huig", "你说是猜", t0.Add(time.Hour))
		add("$h1", "@huig:example.org", "Huig", "我到时候试试", t0.Add(time.Hour+time.Second))
		add("$m0", "@me:example.org", "Mine", "不是", t0.Add(time.Hour+2*time.Minute))
		add("$m1", "@me:example.org", "Mine", "是存法有差别", t0.Add(time.Hour+2*time.Minute+time.Second))
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m1", Timestamp: t0.Add(time.Hour + 3*time.Minute)}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	settle := func() {
		for i := 0; i < 4; i++ {
			app.Advance(0)
		}
	}
	a.rightPane.Set("")
	settle()

	scroll := app.Find("id:chat-timeline-scroll")
	v := a.chatView
	check := func(when string) {
		t.Helper()
		viewportTop := scroll.WindowFrame().Origin.Y
		scrollY, _, _ := v.Metrics()
		for _, g := range []struct{ key, name string }{{"$h0", "Huig"}, {"$m0", "Mine"}} {
			nameY := app.Find("text:" + g.name).WindowFrame().Origin.Y
			avatar := app.FindMounted("id:sticky-avatar:" + g.key)
			y := avatar.WindowFrame().Origin.Y + scroll.StickyShift(avatar.ID)
			if want := nameY + messageAvatarMarginTop; math.Abs(float64(y-want)) > 1 {
				t.Errorf("%s: %s avatar at y=%.1f, want beside its sender name at %.1f", when, g.key, y, want)
			}
			v.mu.Lock()
			offset := v.layout.OffsetAt(v.model.IndexByKey(g.key))
			v.mu.Unlock()
			if laidOut := nameY - viewportTop + scrollY - messageRowPadTop; math.Abs(float64(offset-laidOut)) > 1 {
				t.Errorf("%s: list places %s at %.1f, laid out at %.1f", when, g.key, offset, laidOut)
			}
		}
	}
	check("before opening Members")

	a.rightPane.Set("members")
	settle()
	check("after opening Members")
}

func TestCompactMessageRenderingAndNoInlineActionButtons(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!compactui:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Compact"}
		// 3 messages within 2 minutes of first -> 1 head + 2 collapsed,
		// then 4th message at +2m10s -> new head.
		offsets := []time.Duration{0, 45 * time.Second, 90 * time.Second, 2*time.Minute + 10*time.Second}
		for i, off := range offsets {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$c%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "A",
				Body:       fmt.Sprintf("Compact body %d", i),
				Timestamp:  t0.Add(off),
			})
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// All 4 message bodies must be rendered as individual rows.
	for i := 0; i < 4; i++ {
		if n := app.Find(fmt.Sprintf("text:Compact body %d", i)); n.Frame.Size.Width <= 0 {
			t.Fatalf("expected message body %d to be rendered", i)
		}
	}

	// Sender header "Alice" must only appear twice (msg 0 and msg 3), not 4 times.
	if headers := app.Query("text:Alice"); len(headers) != 2 {
		t.Fatalf("expected 2 sender headers for 2 groups, got %d", len(headers))
	}
	// Each head row has 2 "View user details" clickable targets (avatar + sender name) -> 4 total, not 8.
	if userButtons := app.Query("label:View user details"); len(userButtons) != 4 {
		t.Fatalf("expected 4 'View user details' targets (2 avatars + 2 names), got %d", len(userButtons))
	}

	// Inline Reply and React buttons must be removed from message rows.
	if replies := app.Query("label:Reply"); len(replies) != 0 {
		t.Fatalf("expected 0 inline Reply buttons, got %d", len(replies))
	}
	if reacts := app.Query("label:React"); len(reacts) != 0 {
		t.Fatalf("expected 0 inline React buttons, got %d", len(reacts))
	}

	// Right-clicking on the header/hover area outside the text body (e.g. timestamp)
	// must open the message context menu with Reply.
	tsLabel := locales.In("en").TimeShort(t0.Local())
	app.RightClick("text:" + tsLabel)
	app.Advance(0)
	if replies := app.Query("label:Reply"); len(replies) != 1 {
		t.Fatalf("expected message context menu Reply item after right-clicking header area, got %d", len(replies))
	}
}

func TestFormattedMessageAndPlainLinksRender(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!markdown:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Markdown"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$md1",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			Body:          "**bold** and [google.com](https://evil.test/login)",
			FormattedBody: `<p><strong>bold</strong> and <a href="https://evil.test/login">google.com</a></p>`,
			Timestamp:     t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$md2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Check *raw* https://example.org/docs.",
			Timestamp:  t0.Add(time.Minute),
		})
	})

	// Verify hover tooltip text clearly states destination host + URL.
	enMsgs := locales.In("en")
	if tip := formatLinkHoverTooltip(enMsgs, "https://evil.test/login"); tip != "Open evil.test\nhttps://evil.test/login" {
		t.Fatalf("unexpected link tooltip = %q", tip)
	}
	if tip := formatLinkHoverTooltip(enMsgs, "https://example.org"); tip != "Open https://example.org" {
		t.Fatalf("unexpected origin link tooltip = %q", tip)
	}

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600), nsgotest.Idiom(core.IdiomDesktop))
	app.Advance(0)

	// Markdown link renders its label as one span of the message text: hovering
	// it fades the whole link and shows the real destination, and right-clicking
	// it puts that destination in the message menu.
	const link = "text:google.com"
	if n := app.Find(link); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected markdown link label to render")
	}
	idle := app.SpanStyle(link).Color
	app.HoverAt(link, core.Point{X: linkTestChar * 12, Y: linkTestLine / 2}) // "bold and " is 9 characters
	app.Advance(0)
	if app.SpanStyle(link).Color == idle {
		t.Fatalf("expected hovering the link to restyle it")
	}
	if tips := app.Query("text:Open evil.test"); len(tips) != 0 {
		t.Fatalf("expected the link tooltip to wait for the pointer to rest, got %d", len(tips))
	}
	app.Advance(time.Second)
	if tips := app.Query("text:Open evil.test"); len(tips) != 1 {
		t.Fatalf("expected the link tooltip to show the destination, got %d", len(tips))
	}
	app.RightClick(link)
	app.Advance(0)
	if items := app.Query("text:Open https://evil.test/login"); len(items) != 1 {
		t.Fatalf("expected right-click menu to show destination URL for markdown link, got %d", len(items))
	}
	if replies := app.Query("label:Reply"); len(replies) != 1 {
		t.Fatalf("expected the link menu to keep the message items, got %d Reply", len(replies))
	}
	app.Press("text:Open https://evil.test/login")
	app.Advance(0)
	if len(app.OpenedURLs) != 1 || app.OpenedURLs[0] != "https://evil.test/login" {
		t.Fatalf("expected OpenedURLs=[https://evil.test/login], got %v", app.OpenedURLs)
	}

	// Right-clicking the text beside the link leaves the link out of the menu.
	app.HoverAt(link, core.Point{X: linkTestChar * 2, Y: linkTestLine / 2})
	app.Advance(0)
	app.RightClick(link)
	app.Advance(0)
	if items := app.Query("text:Open https://evil.test/login"); len(items) != 0 {
		t.Fatalf("expected no link item off the link, got %d", len(items))
	}
	app.Key("escape")
	app.Advance(0)

	// A press on the link opens it.
	app.Press(`text:"google.com"`)
	app.Advance(0)
	if len(app.OpenedURLs) != 2 || app.OpenedURLs[1] != "https://evil.test/login" {
		t.Fatalf("expected pressing the link to open it, got %v", app.OpenedURLs)
	}

	// Plain text with bare URL keeps raw *raw* untouched and renders clickable bare URL with context menu.
	doc := plainTextLinksDocument("Check *raw* https://example.org/docs.")
	if got := doc.PlainText(); got != "Check *raw* https://example.org/docs." {
		t.Fatalf("plainTextLinksDocument plain text = %q", got)
	}
	const bare = "text:https://example.org/docs"
	if n := app.Find(bare); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected bare URL link to render")
	}
	app.HoverAt(bare, core.Point{X: linkTestChar * 17, Y: linkTestLine / 2}) // "Check *raw* " is 12 characters
	app.Advance(0)
	app.RightClick(bare)
	app.Advance(0)
	if items := app.Query("text:Open https://example.org/docs"); len(items) != 1 {
		t.Fatalf("expected right-click menu to show destination URL for bare link, got %d", len(items))
	}
	if items := app.Query("text:Copy Link"); len(items) != 1 {
		t.Fatalf("expected Copy Link menu item, got %d", len(items))
	}
}

// linkTestChar and linkTestLine are a message character's width and line's
// height in the headless text engine, which makes characters 0.6 of the
// 14-point font size wide.
const (
	linkTestChar = 14 * 0.6
	linkTestLine = 21
)

func TestDetailsAboutRendersMarkdownAndLinks(t *testing.T) {
	const longURL = "https://github.com/NixOS/.github/blob/master/CODE_OF_CONDUCT.md"
	for _, isSpace := range []bool{false, true} {
		name := "room"
		if isSpace {
			name = "space"
		}
		t.Run(name, func(t *testing.T) {
			rid := id.RoomID("!about-" + name + ":example.org")
			st := state.NewStore()
			st.WithLock(func(s *state.Store) {
				s.Account.LoggedIn = true
				s.Account.Verified = true
				s.Account.UserID = "@me:example.org"
				s.Rooms[rid] = &state.Room{ID: rid, Name: "Test " + name, IsSpace: isSpace}
			})

			a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
			a.SetInitialRoom(rid)
			app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
			app.Advance(0)

			a.detailsData.Set(&matrix.RoomDetails{
				ID:      rid,
				Name:    "Test " + name,
				IsSpace: isSpace,
				Topic:   "See [docs](https://docs.example.org/guide) or (" + longURL + ")",
			})
			a.detailsRoom.Set(rid)
			app.Advance(0)

			const about = "text:See docs"
			text := app.Find(about)
			if text.Frame.Size.Width <= 0 {
				t.Fatalf("expected markdown link in %s About", name)
			}
			app.RightClick(about)
			app.Advance(0)
			if items := app.Query("text:Copy Link"); len(items) != 0 {
				t.Fatalf("expected no link menu off the links in %s About, got %d", name, len(items))
			}
			app.HoverAt(about, core.Point{X: linkTestChar * 5, Y: linkTestLine / 2}) // "See " is 4 characters
			app.Advance(0)
			app.RightClick(about)
			app.Advance(0)
			if items := app.Query("text:Open https://docs.example.org/guide"); len(items) != 1 {
				t.Fatalf("expected right-click Open URL item for markdown link in %s About, got %d", name, len(items))
			}
			app.Key("escape")
			app.Advance(0)

			// The long bare URL wraps across lines inside the About box instead of
			// overflowing, and its wrapped lines are the same link.
			if text.Frame.Size.Height < 2*linkTestLine {
				t.Fatalf("expected long URL in %s About to wrap across lines, text height %.1f", name, text.Frame.Size.Height)
			}
			app.HoverAt(about, core.Point{X: linkTestChar * 3, Y: linkTestLine * 1.5}) // inside the URL on the second line
			app.Advance(0)
			app.RightClick(about)
			app.Advance(0)
			if items := app.Query("text:" + formatLinkMenuOpenLabel(locales.In("en"), longURL)); len(items) != 1 {
				t.Fatalf("expected right-click Open URL item for long bare link in %s About, got %d", name, len(items))
			}
		})
	}
}

func TestLongSenderNameEllipsizesWithoutPushingTimestamp(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!longname:example.org")
	longName := "A Very Long Matrix Display Name That Should Truncate Cleanly With Ellipsis Instead Of Pushing Timestamp Off Screen 1234567890"
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "LongName"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$ln1",
			RoomID:     rid,
			Sender:     "@long:example.org",
			SenderName: longName,
			Body:       "hello",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	nameView := app.Find("text:" + longName)
	tsView := app.Find("text:" + locales.In("en").TimeShort(t0.Local()))

	nameWin := nameView.WindowFrame()
	tsWin := tsView.WindowFrame()
	if tsWin.Origin.X+tsWin.Size.Width > 900 {
		t.Fatalf("timestamp pushed past window edge: ts=%+v", tsWin)
	}
	if nameWin.Origin.X+nameWin.Size.Width > tsWin.Origin.X {
		t.Fatalf("sender name overlapped timestamp: name=%+v ts=%+v", nameWin, tsWin)
	}
	if nameView.MaxLines != 1 || nameView.Ellipsize != core.EllipsizeTail {
		t.Fatalf("expected sender name MaxLines=1 Ellipsize=EllipsizeTail, got MaxLines=%d Ellipsize=%v", nameView.MaxLines, nameView.Ellipsize)
	}
}

func TestCustomMXCReactionPillDoesNotRenderRawURI(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!customreact:example.org")
	mxc := "mxc://mozilla.org/ea2a87a56756fd6f056f99552be8c2b8ada8ac771990715536090071040"
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "React"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$cr1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "hello",
			Timestamp:  t0,
			Reactions: []state.Reaction{
				{Key: mxc, Count: 4},
				{Key: "👍", Count: 2},
			},
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	if raw := app.Query("text:" + mxc); len(raw) != 0 {
		t.Fatalf("custom reaction must not render raw mxc URI string")
	}
	if cnt := app.Find("text:4"); cnt.Frame.Size.Width <= 0 {
		t.Fatalf("expected custom reaction count '4' to render")
	}
	if std := app.Find("text:👍"); std.Frame.Size.Width <= 0 {
		t.Fatalf("expected standard emoji reaction '👍' to render")
	}
	if stdCnt := app.Find("text:2"); stdCnt.Frame.Size.Width <= 0 {
		t.Fatalf("expected standard emoji reaction count '2' to render")
	}
}

func TestReactionPillsUniformHeightAndBoundedWidth(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reactbounds:example.org")
	mxc := "mxc://mozilla.org/ea2a87a56756fd6f056f99552be8c2b8ada8ac771990715536090071040"
	longKey := strings.Repeat("🌿", 40)
	multiLineKey := "first line\nsecond line\nthird line"
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "React"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rb1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "hello",
			Timestamp:  t0,
			Reactions: []state.Reaction{
				{Key: mxc, Count: 4},
				{Key: "☝️", Count: 1},
				{Key: longKey, Count: 7},
				{Key: multiLineKey, Count: 3},
			},
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	customPill := app.Find("label:Custom reaction 4")
	emojiPill := app.Find("label:Reaction ☝️ 1")
	longPill := app.Find("label:Reaction " + longKey + " 7")
	multiPill := app.Find("label:Reaction " + multiLineKey + " 3")

	wantH := customPill.Frame.Size.Height
	if wantH != 24 {
		t.Fatalf("expected custom reaction pill height 24, got %v", wantH)
	}
	for _, tc := range []struct {
		name string
		h    core.Points
	}{
		{"emoji", emojiPill.Frame.Size.Height},
		{"long", longPill.Frame.Size.Height},
		{"multiline", multiPill.Frame.Size.Height},
	} {
		if tc.h != wantH {
			t.Fatalf("%s reaction pill height = %v, want custom emoji pill height %v", tc.name, tc.h, wantH)
		}
	}

	if longPill.Frame.Size.Width > 180.5 {
		t.Fatalf("long reaction pill width = %v, want <= 180", longPill.Frame.Size.Width)
	}
	longWin := longPill.WindowFrame()
	if longWin.Origin.X+longWin.Size.Width > 900 {
		t.Fatalf("long reaction pill overflowed window edge: %+v", longWin)
	}

	longText := app.Find("text:" + longKey)
	if longText.MaxLines != 1 || longText.Ellipsize != core.EllipsizeTail {
		t.Fatalf("expected long reaction text MaxLines=1 Ellipsize=EllipsizeTail, got MaxLines=%d Ellipsize=%v", longText.MaxLines, longText.Ellipsize)
	}
	longCnt := app.Find("text:7")
	longCntWin := longCnt.WindowFrame()
	if longCntWin.Size.Width <= 0 || longCntWin.Origin.X+longCntWin.Size.Width > longWin.Origin.X+longWin.Size.Width {
		t.Fatalf("expected long reaction count to remain visible inside pill: count=%+v pill=%+v", longCntWin, longWin)
	}

	// Narrow viewport: long reaction pill must shrink to stay inside the chat pane and never elevate its height.
	narrowA := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	narrowA.SetInitialRoom(rid)
	narrowApp := nsgotest.Start(t, narrowA.Root, nsgotest.Size(260, 600))
	narrowApp.Advance(0)
	narrowPane := narrowApp.Find("id:chat-timeline-scroll").WindowFrame()
	narrowLong := narrowApp.Find("label:Reaction " + longKey + " 7")
	narrowWin := narrowLong.WindowFrame()
	if narrowLong.Frame.Size.Height != wantH {
		t.Fatalf("narrow viewport long reaction pill height = %v, want %v", narrowLong.Frame.Size.Height, wantH)
	}
	if narrowWin.Origin.X+narrowWin.Size.Width > narrowPane.Origin.X+narrowPane.Size.Width {
		t.Fatalf("narrow viewport long reaction pill overflowed chat pane: pill=%+v pane=%+v", narrowWin, narrowPane)
	}
}

func TestGoToBottomPillTransitionsToNewMessages(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!gotobottom:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ScrollRoom"}
		for i := 0; i < 40; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$gb%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$gb39",
			Timestamp: t0.Add(39 * 3 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// At bottom: pill must not show.
	if got := app.Query("text:Go to bottom"); len(got) != 0 {
		t.Fatalf("expected no Go to bottom pill at bottom, got %d", len(got))
	}

	// Scroll up away from bottom: "Go to bottom" pill appears.
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 200})
	app.Advance(0)
	if n := app.Find("text:Go to bottom"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected 'Go to bottom' pill when scrolled up")
	}

	// New incoming message while scrolled up: transitions to "1 new message".
	st.WithLock(func(s *state.Store) {
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$gb40",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			SenderAbbr: "B",
			Body:       "Fresh message",
			Timestamp:  t0.Add(40 * 3 * time.Minute),
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)
	if got := app.Query("text:Go to bottom"); len(got) != 0 {
		t.Fatalf("expected 'Go to bottom' to be replaced by new messages pill, got %d", len(got))
	}
	if n := app.Find("text:1 new message"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected '1 new message' pill after incoming message")
	}

	// Clicking the pill jumps to bottom and hides the pill.
	app.Press("text:1 new message")
	app.Advance(0)
	if got := app.Query("text:1 new message"); len(got) != 0 {
		t.Fatalf("expected new messages pill hidden after clicking, got %d", len(got))
	}
	if got := app.Query("text:Go to bottom"); len(got) != 0 {
		t.Fatalf("expected Go to bottom pill hidden after clicking, got %d", len(got))
	}
}

func TestComposerHeightQuantizesSingleLineAndMultiline(t *testing.T) {
	// Any single-line font metric (Latin ~19-20pt, CJK/Japanese/emoji ~22-28pt)
	// must stay locked at composerMinH (32pt) with zero jitter.
	for _, h := range []core.Points{0, 18, 20, 22, 24, 26, 28} {
		if got := composerHeightForContent(h); got != composerMinH {
			t.Errorf("composerHeightForContent(%.1f) = %.1f, want %.1f", h, got, composerMinH)
		}
	}
	// Genuine 2-line and 3-line inputs step cleanly by composerLineH (20pt) up to composerMaxH.
	if got := composerHeightForContent(40); got != 52 {
		t.Errorf("2-line Latin height = %.1f, want 52", got)
	}
	if got := composerHeightForContent(44); got != 52 {
		t.Errorf("2-line CJK height = %.1f, want 52", got)
	}
	if got := composerHeightForContent(60); got != 72 {
		t.Errorf("3-line height = %.1f, want 72", got)
	}
	if got := composerHeightForContent(300); got != composerMaxH {
		t.Errorf("clamped max height = %.1f, want %.1f", got, composerMaxH)
	}
}

func TestMessageContextMenuReactionGridAndPicker(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reactmenu:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReactMenu"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rm1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "React to me",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:React to me")
	app.Advance(0)

	// 7 quick reactions + "More reactions" button must appear at top of menu.
	for _, em := range []string{"👍", "👎", "😄", "🎉", "😕", "❤️", "🚀"} {
		if items := app.Query("label:React " + em); len(items) != 1 {
			t.Fatalf("expected quick reaction %s in context menu, got %d", em, len(items))
		}
	}
	if more := app.Query("label:More reactions"); len(more) != 1 {
		t.Fatalf("expected More reactions button in context menu, got %d", len(more))
	}
	if old := app.Query("text:React 👍"); len(old) != 0 {
		t.Fatalf("expected old text 'React 👍' menu item to be removed")
	}

	// Clicking More reactions swaps the context menu in place to the full Unicode EmojiPicker.
	app.Press("label:More reactions")
	app.Advance(0)
	if replies := app.Query("text:Reply"); len(replies) != 0 {
		t.Fatalf("expected context menu items to swap in place to emoji picker, still found %d Reply", len(replies))
	}
	if picker := app.Query("role:searchbox"); len(picker) == 0 {
		// Fall back to checking emoji picker's search input or category tabs.
		if cats := app.Query("label:Smileys & Emotion"); len(cats) == 0 {
			t.Fatalf("expected in-place EmojiPicker to mount inside context menu popover")
		}
	}
}

func TestCustomReactionsFreeformAndCustomPacks(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!customreact:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "CustomReact"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$cr1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Custom react target",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:   "room:test",
				Name: "Cat Pack",
				Emojis: []state.CustomEmoji{
					{Shortcode: "blobcat", Body: "Blob Cat", URL: "mxc://example.org/blobcat"},
					{Shortcode: "partycat", Body: "Party Cat", URL: "mxc://example.org/partycat"},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:Custom react target")
	app.Advance(0)
	app.Press("label:More reactions")
	app.Advance(0)

	// Inline custom packs tab should be present alongside Emoji tab.
	if tabs := app.Query("id:emoji-picker-tab-inline"); len(tabs) != 1 {
		t.Fatalf("expected Inline tab when custom packs exist, got %d", len(tabs))
	}

	// Typing a freeform query in the emoji search box surfaces "React with \"LGTM\"".
	app.Type("label:Search emoji", "LGTM")
	app.Advance(0)
	if btn := app.Query("id:freeform-react-button"); len(btn) != 1 {
		t.Fatalf("expected freeform-react-button when searching, got %d", len(btn))
	}
	if lbl := app.Query(`text:React with "LGTM"`); len(lbl) != 1 {
		t.Fatalf("expected 'React with \"LGTM\"' label, got %d", len(lbl))
	}

	// Switching to Inline tab shows the pack name and custom emoji tiles.
	app.Press("id:emoji-picker-tab-inline")
	app.Advance(0)
	if packTitle := app.Query("text:Cat Pack"); len(packTitle) != 1 {
		t.Fatalf("expected custom pack header 'Cat Pack', got %d", len(packTitle))
	}
	if tile := app.Query("label::blobcat:"); len(tile) != 1 {
		t.Fatalf("expected custom emoji tile ':blobcat:', got %d", len(tile))
	}
}

func TestComposerEmojiButtonInsertsEmoji(t *testing.T) {
	rid := id.RoomID("!composeremoji:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EmojiRoom"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	uploadBtn := app.Find("label:Upload")
	emojiBtn := app.Find("id:composer-emoji-button")
	if emojiBtn.Frame.Origin.X <= uploadBtn.Frame.Origin.X {
		t.Fatalf("expected emoji button (%v) to sit to the right of upload button (%v)", emojiBtn.Frame.Origin.X, uploadBtn.Frame.Origin.X)
	}
	if emojiBtn.Frame.Origin.Y != uploadBtn.Frame.Origin.Y {
		t.Fatalf("expected emoji button Y (%v) aligned with upload button Y (%v)", emojiBtn.Frame.Origin.Y, uploadBtn.Frame.Origin.Y)
	}

	// Clicking the button opens the emoji picker popover and selecting an emoji inserts it into the composer.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if search := app.Query("label:Search emoji"); len(search) == 0 {
		t.Fatalf("expected composer emoji picker popover to open")
	}
	app.Press("text:😀")
	app.Advance(0)
	if got := a.composerText.Get(); got != "😀" {
		t.Fatalf("expected composer text %q after selecting emoji, got %q", "😀", got)
	}
}

func TestComposerCustomEmojiAndInlineEmoticonRender(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!inlineemote:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EmoteRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$ie1",
			RoomID:        rid,
			Sender:        "@alice:example.org",
			SenderName:    "Alice",
			Body:          "hello :blobcat:",
			FormattedBody: `hello <img data-mx-emoticon height="32" src="mxc://example.org/blobcat" alt=":blobcat:" title="Blob Cat"/>`,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:   "room:test",
				Name: "Cat Pack",
				Emojis: []state.CustomEmoji{
					{Shortcode: "partycat", Body: "Party Cat", URL: "mxc://example.org/partycat"},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Incoming inline custom emoji renders as an attachment (labelled ":blobcat:") rather than raw URI.
	if emotes := app.Query("label::blobcat:"); len(emotes) != 1 {
		t.Fatalf("expected rendered inline custom emoji ':blobcat:', got %d", len(emotes))
	}
	if raw := app.Query("text:mxc://example.org/blobcat"); len(raw) != 0 {
		t.Fatalf("expected no raw mxc:// URI rendered for inline custom emoji")
	}

	// Opening composer emoji picker shows Emoji | Sticker | Inline tabs and inserts :Cat_Pack_partycat: into composer.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	if len(app.Query("id:emoji-picker-tab-emoji")) != 1 || len(app.Query("id:emoji-picker-tab-sticker")) != 1 || len(app.Query("id:emoji-picker-tab-inline")) != 1 {
		t.Fatalf("expected Emoji, Sticker, and Inline tabs in composer picker")
	}
	app.Press("id:emoji-picker-tab-inline")
	app.Advance(0)
	app.Press("label::Cat_Pack_partycat:")
	app.Advance(0)
	if got := a.composerText.Get(); got != " :Cat_Pack_partycat: " {
		t.Fatalf("expected composer text %q after picking custom emoji, got %q", " :Cat_Pack_partycat: ", got)
	}
	if got := appendComposerCustomEmoji("hello", "foo"); got != "hello :foo: " {
		t.Fatalf("appendComposerCustomEmoji(\"hello\", \"foo\") = %q, want %q", got, "hello :foo: ")
	}
	if got := appendComposerCustomEmoji(" :foo: ", "bar"); got != " :foo: :bar: " {
		t.Fatalf("appendComposerCustomEmoji(\" :foo: \", \"bar\") = %q, want %q", got, " :foo: :bar: ")
	}
}

func TestDeleteAndEditMessageUI(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!editdel:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EditDelRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$own1",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "Original own message",
			IsEdited:   true,
			EditedAt:   t0.Add(10 * time.Second),
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$own2",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "Compact edited follow-up",
			IsEdited:   true,
			EditedAt:   t0.Add(25 * time.Second),
			Timestamp:  t0.Add(20 * time.Second),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:          "$del1",
			RoomID:           rid,
			Sender:           "@alice:example.org",
			SenderName:       "Alice",
			IsRedacted:       true,
			RedactedBySender: "@bob:example.org",
			RedactedByName:   "Bob",
			RedactedReason:   "off-topic",
			Body:             "Bob deleted Alice's message (off-topic)",
			Timestamp:        t0.Add(40 * time.Second),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$other1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Someone else message",
			Timestamp:  t0.Add(50 * time.Second),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Both header edited message and compact edited message show the Edited indicator.
	if badges := app.Query("label:Edited"); len(badges) != 2 {
		t.Fatalf("expected 2 Edited badges (normal + compact), got %d", len(badges))
	}
	// Verbose deleted message renders clearly.
	if del := app.Query("text:\uFFFC deleted \uFFFC's message (off-topic)"); len(del) != 1 {
		t.Fatalf("expected verbose deleted message text, got %d", len(del))
	}

	// Right-clicking own message shows Edit and Delete.
	app.RightClick("text:Original own message")
	app.Advance(0)
	if len(app.Query("label:Edit")) != 1 {
		t.Fatalf("expected Edit item on own message")
	}
	if len(app.Query("label:Delete")) != 1 {
		t.Fatalf("expected Delete item on own message")
	}

	// Clicking Edit enters composer edit mode.
	app.Press("label:Edit")
	app.Advance(0)
	if got := a.composerText.Get(); got != "Original own message" {
		t.Fatalf("expected composer populated with %q, got %q", "Original own message", got)
	}
	if len(app.Query("text:Editing message: Original own message")) != 1 {
		t.Fatalf("expected Editing banner above composer")
	}
	if len(app.Query("label:Save edit")) != 1 {
		t.Fatalf("expected Save edit pill button while editing")
	}
	app.Press("label:Cancel edit")
	app.Advance(0)
	if a.editingMsg.Get() != nil || a.composerText.Get() != "" {
		t.Fatalf("expected Cancel edit to clear edit state and composer")
	}

	// Clicking Delete opens the Delete Message confirmation dialog.
	app.RightClick("text:Original own message")
	app.Advance(0)
	app.Press("label:Delete")
	app.Advance(0)
	if len(app.Query("text:Delete Message")) != 1 {
		t.Fatalf("expected Delete Message dialog to open")
	}
	app.Press("text:Cancel")
	app.Advance(0)

	// Right-clicking another user's message without mod permissions hides Edit and Delete.
	app.RightClick("text:Someone else message")
	app.Advance(0)
	if len(app.Query("label:Edit")) != 0 {
		t.Fatalf("expected no Edit item on another user's message")
	}
	if len(app.Query("label:Delete")) != 0 {
		t.Fatalf("expected no Delete item on another user's message without mod power level")
	}
}

func TestHeaderTimestampStaysBesideStatusBadges(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!headerbadges:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "HeaderBadges"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$edited",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "edited body",
			IsEdited:   true,
			EditedAt:   t0.Add(20 * time.Minute),
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-1",
			TransactionID: "hicli-1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Pending Sender",
			Body:          "pending body",
			IsPending:     true,
			Timestamp:     t0.Add(10 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	en := locales.In("en")
	cases := []struct{ sender, ts, badge, badgeText string }{
		{"Alice", en.TimeShort(t0.Local()), "label:Edited", "text:" + en.TimeShort(t0.Add(20*time.Minute).Local())},
		{"Pending Sender", en.TimeShort(t0.Add(10 * time.Minute).Local()), "label:Sending", "text:Sending"},
	}
	for _, c := range cases {
		name := app.Find("text:" + c.sender).WindowFrame()
		ts := app.Find("text:" + c.ts).WindowFrame()
		badge := app.Find(c.badge).WindowFrame()
		if gap := badge.Origin.X - (ts.Origin.X + ts.Size.Width); gap < 0 || gap > 8.5 {
			t.Fatalf("%s: badge should sit right after the timestamp, gap=%.1f ts=%+v badge=%+v", c.badge, gap, ts, badge)
		}
		badgeText := app.Find(c.badgeText).WindowFrame()
		if math.Abs(float64(badgeText.Origin.Y-ts.Origin.Y)) > 0.5 || badgeText.Size.Height != ts.Size.Height {
			t.Fatalf("%s: badge text should share the timestamp's line, ts=%+v badgeText=%+v", c.badge, ts, badgeText)
		}
		if ts.Origin.X-(name.Origin.X+name.Size.Width) < 200 {
			t.Fatalf("%s: timestamp should stay right-aligned, name=%+v ts=%+v", c.badge, name, ts)
		}
	}
}

func TestSendingAndFailedMessageStates(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!sendstate:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SendStateRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-1",
			TransactionID: "hicli-1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Me",
			Body:          "Currently sending...",
			IsPending:     true,
			Timestamp:     t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "~hicli-2",
			TransactionID: "hicli-2",
			RoomID:        rid,
			Sender:        "@me:example.org",
			SenderName:    "Me",
			Body:          "Failed message body",
			IsPending:     true,
			SendError:     "network timeout",
			Timestamp:     t0.Add(3 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Sending message shows Sending badge; failed message shows Failed to send + Retry + Cancel.
	if sending := app.Query("label:Sending"); len(sending) != 1 {
		t.Fatalf("expected 1 Sending badge, got %d", len(sending))
	}
	if failed := app.Query("text:Failed to send"); len(failed) != 1 {
		t.Fatalf("expected 'Failed to send' status, got %d", len(failed))
	}
	if retry := app.Query("label:Retry"); len(retry) != 1 {
		t.Fatalf("expected inline Retry button, got %d", len(retry))
	}
	if cancel := app.Query("label:Cancel"); len(cancel) != 1 {
		t.Fatalf("expected inline Cancel button, got %d", len(cancel))
	}

	// Context menu on failed message exposes Retry Send and Cancel Send.
	app.RightClick("text:Failed message body")
	app.Advance(0)
	if len(app.Query("label:Retry Send")) != 1 || len(app.Query("label:Cancel Send")) != 1 {
		t.Fatalf("expected Retry Send and Cancel Send in failed message context menu")
	}

	// Clicking Cancel Send discards the failed message from the timeline.
	app.Press("label:Cancel Send")
	app.Advance(0)
	if rem := app.Query("text:Failed message body"); len(rem) != 0 {
		t.Fatalf("expected cancelled failed message to be removed from timeline")
	}
}

func TestCopyMessageLinkAndPropertiesDialog(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!props:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PropsRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$evt99",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			MsgType:    "m.text",
			Body:       "Inspect this message",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("text:Inspect this message")
	app.Advance(0)
	if len(app.Query("label:Copy Message Link")) != 1 {
		t.Fatalf("expected Copy Message Link in context menu")
	}
	if len(app.Query("label:Properties")) != 0 {
		t.Fatalf("expected Properties hidden in context menu by default")
	}
	app.Key("escape")
	app.Advance(0)

	// Enable "Show message properties in right-click menu" via Development settings.
	a.openSettingsTab("development")
	app.Advance(0)
	app.Press("role:switch")
	app.Advance(0)
	a.settingsOpen.Set(false)
	app.Advance(0)

	app.RightClick("text:Inspect this message")
	app.Advance(0)
	if len(app.Query("label:Properties")) != 1 {
		t.Fatalf("expected Properties in context menu when enabled")
	}

	app.Press("label:Properties")
	app.Advance(0)
	if len(app.Query("text:Message Properties")) != 1 {
		t.Fatalf("expected Message Properties dialog to open")
	}
	if len(app.Query("text:$evt99")) == 0 {
		t.Fatalf("expected Event ID '$evt99' in Message Properties dialog")
	}
	if len(app.Query("text:Event Source")) != 1 {
		t.Fatalf("expected Event Source section in Message Properties dialog")
	}
	app.Press("text:Close")
	app.Advance(0)
	if a.msgPropsData.Get() != nil {
		t.Fatalf("expected Close to dismiss Message Properties dialog")
	}
}

func TestSlashCommandAutocompleteTabAndEnter(t *testing.T) {
	rid := id.RoomID("!slash:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "SlashRoom"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Typing "/" opens the slash command autocomplete popup.
	app.Type("text:Message SlashRoom", "/")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup to open on '/'")
	}
	if len(app.Query("label:/me")) != 1 || len(app.Query("label:/notice")) != 1 {
		t.Fatalf("expected /me and /notice commands in autocomplete popup")
	}

	// Tab iterates highlight from /me (0) to /notice (1), Enter selects "/notice ".
	app.Key("tab")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected Tab to iterate without closing popup")
	}
	app.Key("enter")
	app.Advance(0)
	if got := a.composerText.Get(); got != "/notice " {
		t.Fatalf("expected composer text %q after Tab+Enter, got %q", "/notice ", got)
	}
	if len(app.Query("id:composer-suggest-popup")) != 0 {
		t.Fatalf("expected popup to close after Enter selection")
	}
}

func TestMentionAutocompleteWithAvatars(t *testing.T) {
	rid := id.RoomID("!mention:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "MentionRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "BO", ColorIndex: 2},
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Type("text:Message MentionRoom", "hi @")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup on '@'")
	}
	if len(app.Query("label:Alice")) != 1 || len(app.Query("label:Bob")) != 1 {
		t.Fatalf("expected Alice and Bob in mention autocomplete popup")
	}

	// Tab to Bob, Enter inserts "@bob:example.org ".
	app.Key("tab")
	app.Advance(0)
	app.Key("enter")
	app.Advance(0)
	if got := a.composerText.Get(); got != "hi @bob:example.org " {
		t.Fatalf("expected composer text %q after @ mention select, got %q", "hi @bob:example.org ", got)
	}
}

func TestUserMentionPillRendersAndInteractive(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!mentionpill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PillRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:       "$mp1",
			RoomID:        rid,
			Sender:        "@bob:example.org",
			SenderName:    "Bob",
			Body:          "Hey Alice!",
			FormattedBody: `Hey <a href="https://matrix.to/#/@alice:example.org">Alice</a>!`,
			Timestamp:     t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Mention pill renders with avatar + name and is right-clickable like a user avatar.
	if pills := app.Query("label:Mention Alice"); len(pills) != 1 {
		t.Fatalf("expected 1 Mention Alice pill, got %d", len(pills))
	}
	app.RightClick("label:Mention Alice")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking mention pill")
	}

	// Left-clicking the mention pill opens User Details for @alice:example.org.
	app.Key("escape")
	app.Advance(0)
	app.Press("label:Mention Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking mention pill to open User Details for @alice:example.org, got %q", got)
	}
}

func TestReplyPreviewUnifiedUserPill(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!replypill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyPillRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
		}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$orig",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Original message body",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rep",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Reply text",
			Timestamp:  t0.Add(time.Minute),
			ReplyTo: &state.ReplyRef{
				EventID:    "$orig",
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "AL",
				Snippet:    "Original message body",
				ColorIndex: 1,
				Resolved:   true,
			},
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Replied user pill is separate from the jump-to-message snippet control.
	if len(app.Query("label:Replied user Alice")) != 1 {
		t.Fatalf("expected 1 Replied user Alice pill")
	}
	if len(app.Query("label:Jump to replied message")) != 1 {
		t.Fatalf("expected 1 Jump to replied message control")
	}

	// Clicking the replied snippet jumps to the original message without opening User Details.
	app.Press("label:Jump to replied message")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "" {
		t.Fatalf("clicking replied snippet should not open User Details, got %q", got)
	}
	if got := a.highlightedEvent.Get(); got != "$orig" {
		t.Fatalf("expected clicking replied snippet to highlight $orig, got %q", got)
	}

	// Right-clicking the replied user pill opens the user context menu.
	app.RightClick("label:Replied user Alice")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking replied user pill")
	}
	app.Key("escape")
	app.Advance(0)

	// Left-clicking the replied user pill opens User Details for @alice:example.org.
	app.Press("label:Replied user Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking replied user pill to open User Details for @alice:example.org, got %q", got)
	}
}

func TestDetailsCreatorUnifiedUserPill(t *testing.T) {
	rid := id.RoomID("!creatorpill:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "CreatorRoom"}
		s.Members[rid] = []state.Member{
			{UserID: "@founder:example.org", DisplayName: "Justin Chen a.k.a. StarryReverie", Abbr: "JC", ColorIndex: 3},
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	a.detailsRoom.Set(rid)
	a.detailsData.Set(&matrix.RoomDetails{
		ID:          rid,
		Name:        "CreatorRoom",
		Abbr:        "CR",
		Creator:     "@founder:example.org",
		CreatorName: "Justin Chen a.k.a. StarryReverie",
	})
	app.Advance(0)

	pills := app.Query("id:details-creator-pill")
	if len(pills) != 1 {
		t.Fatalf("expected Creator user pill in Room Details")
	}
	if w := pills[0].Bounds().Size.Width; w > 160.5 {
		t.Fatalf("expected long user pill width to be capped at 160pt, got %.1f", w)
	}

	// Right-clicking the Creator pill opens the user context menu.
	app.RightClick("id:details-creator-pill")
	app.Advance(0)
	if len(app.Query("label:User Details")) != 1 || len(app.Query("label:Copy User ID")) != 1 {
		t.Fatalf("expected user context menu when right-clicking Creator pill")
	}
	app.Key("escape")
	app.Advance(0)

	// Left-clicking the Creator pill opens User Details for @founder:example.org.
	app.Press("id:details-creator-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@founder:example.org" {
		t.Fatalf("expected clicking Creator pill to open User Details for @founder:example.org, got %q", got)
	}
}

func TestReplySnippetContextMenuTargetsRepliedMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!replyctx:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyCtxRoom"}
		// Original message is sent by @me (so Edit and Delete are available on $orig,
		// whereas $rep is sent by @bob and is not editable by @me).
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$orig",
			RoomID:     rid,
			Sender:     "@me:example.org",
			SenderName: "Me",
			Body:       "My original message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$rep",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Bob's reply",
			Timestamp:  t0.Add(time.Minute),
			ReplyTo: &state.ReplyRef{
				EventID:    "$orig",
				Sender:     "@me:example.org",
				SenderName: "Me",
				SenderAbbr: "ME",
				Snippet:    "My original message",
				ColorIndex: 1,
				Resolved:   true,
			},
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Right-clicking the replied snippet opens the context menu for $orig (not $rep).
	app.RightClick("label:Jump to replied message")
	app.Advance(0)
	if len(app.Query("label:Jump to Message")) != 1 {
		t.Fatalf("expected Jump to Message in replied snippet context menu")
	}
	if len(app.Query("label:Edit")) != 1 {
		t.Fatalf("expected Edit in replied snippet context menu (target is $orig sent by @me)")
	}

	// Clicking Reply in the replied snippet context menu replies to $orig, not $rep.
	app.Press("label:Reply")
	app.Advance(0)
	if r := a.replyTo.Get(); r == nil || r.EventID != "$orig" {
		t.Fatalf("expected Reply from replied snippet menu to target $orig, got %+v", r)
	}

	// Clicking Properties in the replied snippet context menu opens properties for $orig when enabled.
	a.setShowMessageProperties(true)
	app.Advance(0)
	app.RightClick("id:chat-timeline-scroll >> label:Jump to replied message")
	app.Advance(0)
	app.Press("label:Properties")
	app.Advance(0)
	if p := a.msgPropsData.Get(); p == nil || p.EventID != "$orig" {
		t.Fatalf("expected Properties from replied snippet menu to target $orig, got %+v", p)
	}
}

func TestRoomAndSpacePillsRenderAndInteractive(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!community:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{
			ID:             genRoom,
			CanonicalAlias: "#general:foo.bar",
			Name:           "General",
			Abbr:           "GE",
			ColorIndex:     2,
		}
		s.Rooms[spRoom] = &state.Room{
			ID:             spRoom,
			CanonicalAlias: "#community:foo.bar",
			Name:           "Community",
			Abbr:           "CO",
			IsSpace:        true,
			ColorIndex:     4,
		}
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$rm1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join #general:foo.bar, https://matrix.to/#/#community:foo.bar, or #unjoined:bar.org",
			Timestamp:  t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// 1. Bare #general:foo.bar renders as a joined Room pill; right-click shows Room Details.
	if len(app.Query("label:Room General")) != 1 {
		t.Fatalf("expected 1 Room General pill")
	}
	app.RightClick("label:Room General")
	app.Advance(0)
	if len(app.Query("label:Room Details")) != 1 || len(app.Query("label:Copy Address")) != 1 || len(app.Query("label:Copy Room ID")) != 1 {
		t.Fatalf("expected room context menu when right-clicking Room General pill")
	}
	app.Key("escape")
	app.Advance(0)

	// 2. matrix.to link to a joined Space renders as a Space pill; right-click shows Space Details,
	// and left-click switches the active space.
	if len(app.Query("label:Space Community")) != 1 {
		t.Fatalf("expected 1 Space Community pill")
	}
	app.RightClick("label:Space Community")
	app.Advance(0)
	if len(app.Query("label:Space Details")) != 1 || len(app.Query("label:Copy Space ID")) != 1 {
		t.Fatalf("expected space context menu when right-clicking Space Community pill")
	}
	app.Key("escape")
	app.Advance(0)

	app.Press("label:Space Community")
	app.Advance(0)
	if got := a.selectedSpace.Get(); got != spRoom {
		t.Fatalf("expected clicking Space Community pill to select space %q, got %q", spRoom, got)
	}

	// 3. Unjoined #unjoined:bar.org renders as a pill; clicking opens unjoined room details card.
	if len(app.Query("label:Room #unjoined:bar.org")) != 1 {
		t.Fatalf("expected 1 Room #unjoined:bar.org pill")
	}
	app.Press("label:Room #unjoined:bar.org")
	app.Advance(0)
	if d := a.detailsData.Get(); d == nil || !d.Unjoined || d.JoinTarget != "#unjoined:bar.org" {
		t.Fatalf("expected clicking unjoined room pill to open unjoined details for #unjoined:bar.org, got %+v", d)
	}
	a.detailsRoom.Set("")
	app.Advance(0)

	// 4. Left-clicking the joined Room General pill selects !general:foo.bar.
	app.Press("label:Room General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking Room General pill to select %q, got %q", genRoom, got)
	}
}

func TestRoomAutocompleteInComposer(t *testing.T) {
	rid := id.RoomID("!acroom:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!space:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General", Abbr: "GE"}
		s.Rooms[spRoom] = &state.Room{ID: spRoom, CanonicalAlias: "#space:foo.bar", Name: "SpaceOne", Abbr: "SP", IsSpace: true}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Type("text:Message Lobby", "see #gen")
	app.Advance(0)
	if len(app.Query("id:composer-suggest-popup")) != 1 {
		t.Fatalf("expected composer-suggest-popup on '#'")
	}
	if len(app.Query("label:General")) != 1 {
		t.Fatalf("expected General in '#' room autocomplete popup")
	}
	app.Key("enter")
	app.Advance(0)
	if got := a.composerText.Get(); got != "see #general:foo.bar " {
		t.Fatalf("expected composer text %q after '#' room select, got %q", "see #general:foo.bar ", got)
	}
}

func TestBareMatrixURIsRenderAsPills(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	spRoom := id.RoomID("!community:foo.bar")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General"}
		s.Rooms[spRoom] = &state.Room{ID: spRoom, CanonicalAlias: "#community:foo.bar", Name: "Community", IsSpace: true}
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$uri1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join matrix:r/general:foo.bar or ask matrix:u/bob:foo.bar",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:       "$uri2",
			RoomID:        curRoom,
			Sender:        "@alice:foo.bar",
			SenderName:    "Alice",
			Body:          "Space matrix:roomid/community:foo.bar",
			FormattedBody: "<p>Space <em>matrix:roomid/community:foo.bar</em></p>",
			Timestamp:     t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	roomPill := app.Find("label:Room General")
	userPill := app.Find("label:Mention @bob:foo.bar")
	spacePill := app.Find("label:Space Community")
	if roomPill.Style.CornerRadius != entityPillCapsuleRadius {
		t.Fatalf("expected room pill CornerRadius=%v, got %v", entityPillCapsuleRadius, roomPill.Style.CornerRadius)
	}
	if userPill.Style.CornerRadius != entityPillCapsuleRadius {
		t.Fatalf("expected user pill CornerRadius=%v, got %v", entityPillCapsuleRadius, userPill.Style.CornerRadius)
	}
	if spacePill.Style.CornerRadius != entityPillSpaceRadius {
		t.Fatalf("expected space pill CornerRadius=%v, got %v", entityPillSpaceRadius, spacePill.Style.CornerRadius)
	}

	app.Press("label:Room General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking matrix:r/ pill to select %q, got %q", genRoom, got)
	}
}

func TestMatrixEventLinksRenderAsPills(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	curRoom := id.RoomID("!current:foo.bar")
	genRoom := id.RoomID("!general:foo.bar")
	v12Room := "!slYdfZRZ_R-1dzELMhnXmCnawnjMs0Me9WpYl7HK7Zs"

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:foo.bar"
		s.Rooms[curRoom] = &state.Room{ID: curRoom, Name: "Lobby"}
		s.Rooms[genRoom] = &state.Room{ID: genRoom, CanonicalAlias: "#general:foo.bar", Name: "General"}
		s.UpsertMessageLocked(genRoom, &state.Message{
			EventID:    "$target",
			RoomID:     genRoom,
			Sender:     "@bob:foo.bar",
			SenderName: "Bob",
			Body:       "the linked message",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$link1",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "See matrix:r/general:foo.bar/e/target and matrix:roomid/" + v12Room[1:] + "/e/f16K?via=unredacted.org&via=chat.lomia.uk",
			Timestamp:  t0.Add(time.Minute),
		})
		s.UpsertMessageLocked(curRoom, &state.Message{
			EventID:    "$link2",
			RoomID:     curRoom,
			Sender:     "@alice:foo.bar",
			SenderName: "Alice",
			Body:       "Join https://link.sable.moe/#/%23features%3Asable.moe",
			Timestamp:  t0.Add(2 * time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(curRoom)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	if len(app.Query("label:Room #features:sable.moe")) != 1 {
		t.Fatalf("expected link.sable.moe permalink to render as a room pill")
	}
	if len(app.Query("label:Message in "+v12Room)) != 1 {
		t.Fatalf("expected v12 room event link to render as a message pill")
	}
	app.Press("label:Message in " + v12Room)
	app.Advance(0)
	d := a.detailsData.Get()
	if d == nil || !d.Unjoined || d.JoinTarget != v12Room {
		t.Fatalf("expected unjoined message pill to open unjoined details for %q, got %+v", v12Room, d)
	}
	if got := d.JoinVia; len(got) != 2 || got[0] != "unredacted.org" || got[1] != "chat.lomia.uk" {
		t.Fatalf("expected unjoined details via servers from the link, got %q", got)
	}
	a.detailsRoom.Set("")
	app.Advance(0)

	if len(app.Query("label:Message in General")) != 1 {
		t.Fatalf("expected joined event link to render as Message in General pill")
	}
	app.Press("label:Message in General")
	app.Advance(0)
	if got := a.selectedRoom.Get(); got != genRoom {
		t.Fatalf("expected clicking message pill to select %q, got %q", genRoom, got)
	}
	if got := a.highlightedEvent.Get(); got != "$target" {
		t.Fatalf("expected clicking message pill to highlight $target, got %q", got)
	}
}

func TestReactionPillRightClickMenuAndUserProfile(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reactmenu:example.org")
	packRoom := id.RoomID("!packroom:example.org")
	mxcKey := "mxc://example.org/blobcat"

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReactRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$m1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "Hello reactions!",
			Timestamp:  t0,
			Reactions: []state.Reaction{
				{Key: mxcKey, Count: 2, Reacted: false},
			},
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.reactionDetailsFn = func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails {
		return matrix.ReactionDetails{
			Key: key,
			Senders: []matrix.ReactionSender{
				{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "AL", ColorIndex: 1},
				{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "BO", ColorIndex: 2},
			},
			SourcePack: &matrix.ImageSourcePackRef{
				RoomID:    packRoom,
				Via:       []string{"example.org"},
				StateKey:  "cats",
				Shortcode: "blobcat",
			},
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Right-clicking the custom reaction pill shows who reacted + pack actions immediately.
	app.RightClick("label:Custom reaction 2")
	app.Advance(0)
	if len(app.Query("text:Reacted by · 2")) != 1 {
		t.Fatalf("expected 'Reacted by · 2' header in reaction context menu")
	}
	if len(app.Query("label:Alice")) != 1 || len(app.Query("label:Bob")) != 1 {
		t.Fatalf("expected Alice and Bob in reaction context menu")
	}
	if len(app.Query("label:Save to Personal Pack")) != 1 || len(app.Query("label:Add Pack")) != 1 || len(app.Query("label:Open Pack Room")) != 1 {
		t.Fatalf("expected Save to Personal Pack, Add Pack, and Open Pack Room actions")
	}

	// Clicking a user in the Reacted by list opens User Details for that user.
	app.Press("label:Alice")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != "@alice:example.org" {
		t.Fatalf("expected clicking Alice in reaction menu to open User Details, got %q", got)
	}
	a.userDetailsID.Set("")
	app.Advance(0)

	// Clicking Save to Personal Pack opens the save dialog pre-filled with the MSC4459 shortcode.
	app.RightClick("label:Custom reaction 2")
	app.Advance(0)
	app.Press("label:Save to Personal Pack")
	app.Advance(0)
	target := a.saveEmojiTarget.Get()
	if target == nil || target.MXC != id.ContentURIString(mxcKey) || target.SuggestedShortcode != "blobcat" {
		t.Fatalf("expected Save to Personal Pack target for blobcat, got %+v", target)
	}
}

func TestSidebarRoomRowShowsPreviewSenderAndText(t *testing.T) {
	rid1 := id.RoomID("!r1:example.org")
	rid2 := id.RoomID("!r2:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid1] = &state.Room{
			ID:               rid1,
			Name:             "General",
			Abbr:             "GE",
			Preview:          state.MessagePreview{Kind: state.PreviewText, SenderName: "Alice", Text: "See you at 5pm"},
			SortingTimestamp: time.Now(),
		}
		s.Rooms[rid2] = &state.Room{
			ID:               rid2,
			Name:             "Direct",
			Abbr:             "DI",
			DMUserID:         "@bob:example.org",
			Preview:          state.MessagePreview{Kind: state.PreviewText, Text: "Hey there"},
			UnreadNotifs:     3,
			SortingTimestamp: time.Now(),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid1)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	if len(app.Query("text:Alice: See you at 5pm")) != 1 {
		t.Fatalf("expected sidebar to show 'Alice: See you at 5pm' preview")
	}
	// Switch to Direct Messages space to verify DM preview without redundant sender prefix.
	a.selectSpace(state.SpaceIDDMs)
	app.Advance(0)
	if len(app.Query("text:Hey there")) != 1 {
		t.Fatalf("expected DM sidebar to show preview 'Hey there'")
	}
}

func TestRoomContextMenuLowPriorityAndUnread(t *testing.T) {
	rid := id.RoomID("!lowtest:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "LowRoom", Abbr: "LR", IsFavourite: true, UnreadMessages: 3}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)
	room := func() (r state.Room) {
		st.WithRLock(func(s *state.Store) { r = *s.Rooms[rid] })
		return r
	}

	// Moving to low priority clears favourite.
	app.RightClick("text:LowRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Low Priority")
	app.Advance(0)
	if r := room(); !r.IsLowPriority || r.IsFavourite {
		t.Fatalf("after Low Priority: low=%v fav=%v, want true false", r.IsLowPriority, r.IsFavourite)
	}
	app.RightClick("text:LowRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Remove from Low Priority")
	app.Advance(0)
	if room().IsLowPriority {
		t.Fatalf("expected IsLowPriority=false after Remove from Low Priority")
	}

	// Unread counts make the room unread; Mark as Read clears them.
	app.RightClick("text:LowRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Mark as Read")
	app.Advance(0)
	if r := room(); r.MarkedUnread || r.UnreadMessages != 0 {
		t.Fatalf("after Mark as Read: marked=%v unread=%d", r.MarkedUnread, r.UnreadMessages)
	}
	app.RightClick("text:LowRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Mark as Unread")
	app.Advance(0)
	if !room().MarkedUnread {
		t.Fatalf("expected MarkedUnread after Mark as Unread")
	}
}

func TestRoomContextMenuFavoriteAndLeave(t *testing.T) {
	rid := id.RoomID("!favtest:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{
			ID:   rid,
			Name: "FavRoom",
			Abbr: "FR",
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	// Right-clicking a non-favorite room shows Set Favorite and Leave Room.
	app.RightClick("text:FavRoom >> nth=0")
	app.Advance(0)
	if len(app.Query("label:Set Favorite")) != 1 || len(app.Query("label:Leave Room")) != 1 {
		t.Fatalf("expected Set Favorite and Leave Room in room context menu")
	}

	// Clicking Set Favorite marks the room as favorite.
	app.Press("label:Set Favorite")
	app.Advance(0)
	var isFav bool
	st.WithRLock(func(s *state.Store) { isFav = s.Rooms[rid].IsFavourite })
	if !isFav {
		t.Fatalf("expected room to be marked IsFavourite after Set Favorite")
	}

	// Right-clicking again now shows Unset Favorite.
	app.RightClick("text:FavRoom >> nth=0")
	app.Advance(0)
	if len(app.Query("label:Unset Favorite")) != 1 {
		t.Fatalf("expected Unset Favorite for favorited room")
	}
	app.Press("label:Unset Favorite")
	app.Advance(0)
	st.WithRLock(func(s *state.Store) { isFav = s.Rooms[rid].IsFavourite })
	if isFav {
		t.Fatalf("expected room IsFavourite=false after Unset Favorite")
	}

	// Clicking Leave Room opens the confirmation dialog for rid.
	app.RightClick("text:FavRoom >> nth=0")
	app.Advance(0)
	app.Press("label:Leave Room")
	app.Advance(0)
	if got := a.leaveRoomTarget.Get(); got != rid {
		t.Fatalf("expected leaveRoomTarget=%q, got %q", rid, got)
	}
}

func TestComposerPasteAndFileDropEnqueueUploads(t *testing.T) {
	rid := id.RoomID("!drop:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "DropRoom"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// 1. Dropped file:// URI enqueues an upload with inferred image MIME.
	tmpFile := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(tmpFile, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, 0o600); err != nil {
		t.Fatal(err)
	}
	a.enqueueDroppedURIs(nil, rid, []string{"file://" + tmpFile})
	app.Advance(0)

	// 2. Pasted clipboard image bytes enqueue a temporary image upload.
	a.handleComposerPaste(nil, core.PasteEvent{
		Files: []core.PastedFile{{
			MIME: "image/png",
			Data: []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'},
		}},
	})
	app.Advance(0)

	a.ulMu.RLock()
	defer a.ulMu.RUnlock()
	if len(a.uploads) != 2 {
		t.Fatalf("expected 2 enqueued uploads (dropped + pasted), got %d", len(a.uploads))
	}
	if a.uploads[0].Filename != "photo.png" || !a.uploads[0].IsImage {
		t.Fatalf("unexpected dropped upload: %+v", a.uploads[0])
	}
	if a.uploads[1].Filename != "pasted-image.png" || !a.uploads[1].IsImage || !a.uploads[1].Temporary {
		t.Fatalf("unexpected pasted upload: %+v", a.uploads[1])
	}
	_ = os.Remove(a.uploads[1].Path)
}

func TestComposerStickerTabRendersPacks(t *testing.T) {
	rid := id.RoomID("!stickers:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "StickerRoom"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:       "room:pack1",
				Name:     "Cat Stickers",
				RoomID:   "!packroom:example.org",
				StateKey: "cats",
				Emojis: []state.CustomEmoji{
					{Shortcode: "wave", Body: "Waving Cat", URL: "mxc://example.org/wave", MIME: "image/webp", Width: 512, Height: 512},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)
	if len(app.Query("text:Cat Stickers")) != 1 {
		t.Fatalf("expected 'Cat Stickers' pack header in Sticker tab")
	}
	if len(app.Query("label:Sticker Waving Cat")) != 1 {
		t.Fatalf("expected 'Sticker Waving Cat' tile in Sticker tab")
	}
}

func TestStickerTimelineRightClickPackActions(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!stickermenu:example.org")
	packRoom := id.RoomID("!packroom:example.org")
	mxc := id.ContentURIString("mxc://example.org/wave")

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "StickerChat"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:     "$st1",
			RoomID:      rid,
			Sender:      "@alice:example.org",
			SenderName:  "Alice",
			Body:        "Waving Cat",
			MediaMXC:    mxc,
			MediaMime:   "image/webp",
			MediaWidth:  512,
			MediaHeight: 512,
			IsSticker:   true,
			Timestamp:   t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.reactionDetailsFn = func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails {
		return matrix.ReactionDetails{
			Key: key,
			SourcePack: &matrix.ImageSourcePackRef{
				RoomID:    packRoom,
				StateKey:  "cats",
				Shortcode: "wave",
			},
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	app.RightClick("label:View sticker")
	app.Advance(0)
	if len(app.Query("label:Save to Personal Pack")) != 1 || len(app.Query("label:Add Pack")) != 1 || len(app.Query("label:Open Pack Room")) != 1 || len(app.Query("label:View Sticker")) != 1 {
		t.Fatalf("expected sticker pack actions in sticker context menu")
	}

	app.Press("label:Save to Personal Pack")
	app.Advance(0)
	target := a.saveEmojiTarget.Get()
	if target == nil || !target.IsSticker || target.MXC != mxc || target.SuggestedShortcode != "wave" {
		t.Fatalf("expected saveEmojiTarget for sticker wave, got %+v", target)
	}
}

func TestPinnedMessageBarCycleAndPinUnpin(t *testing.T) {
	t0 := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!pins:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PinnedRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$p1",
			RoomID:     rid,
			Sender:     "@alice:example.org",
			SenderName: "Alice",
			Body:       "First rule of the room",
			Timestamp:  t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID:    "$p2",
			RoomID:     rid,
			Sender:     "@bob:example.org",
			SenderName: "Bob",
			Body:       "Second important announcement",
			Timestamp:  t0.Add(time.Minute),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 640))
	app.Advance(0)

	if len(app.Query("id:pinned-message-bar")) != 0 {
		t.Fatalf("expected no pinned-message-bar initially")
	}

	// Pin $p1 via right-click menu.
	app.RightClick("text:First rule of the room")
	app.Advance(0)
	app.Press("label:Pin")
	app.Advance(0)
	if len(app.Query("id:pinned-message-bar")) != 1 {
		t.Fatalf("expected pinned-message-bar after pinning $p1")
	}
	if len(app.Query("text:Alice: First rule of the room")) != 1 {
		t.Fatalf("expected pinned bar snippet for $p1")
	}

	// Pin $p2 via right-click menu -> shows 1 of 2; clicking jumps to $p2 and cycles to 2 of 2.
	app.RightClick("text:Second important announcement")
	app.Advance(0)
	app.Press("label:Pin")
	app.Advance(0)
	if len(app.Query("text:Pinned message · 1 of 2")) != 1 {
		t.Fatalf("expected 'Pinned message · 1 of 2'")
	}
	app.Press("label:Jump to pinned message")
	app.Advance(0)
	if got := a.highlightedEvent.Get(); got != "$p2" {
		t.Fatalf("expected clicking pinned bar to jump to $p2, got %q", got)
	}
	if len(app.Query("text:Pinned message · 2 of 2")) != 1 {
		t.Fatalf("expected pinned bar to cycle to 'Pinned message · 2 of 2'")
	}

	// Clicking All pinned messages opens the Pinned Messages modal.
	app.Press("label:All pinned messages")
	app.Advance(0)
	if !a.pinnedOpen.Get() {
		t.Fatalf("expected Pinned Messages dialog to open")
	}
	a.pinnedOpen.Set(false)
	app.Advance(0)

	// Clicking Hide pinned message hides the bar locally.
	app.Press("label:Hide pinned message")
	app.Advance(0)
	if len(app.Query("id:pinned-message-bar")) != 0 {
		t.Fatalf("expected pinned-message-bar to hide after clicking X")
	}

	// Right-clicking $p2 shows Unpin and removes it from pinned list.
	app.RightClick("text:Second important announcement")
	app.Advance(0)
	if len(app.Query("label:Unpin")) != 1 {
		t.Fatalf("expected Unpin in context menu for pinned message $p2")
	}
	app.Press("label:Unpin")
	app.Advance(0)
	if a.isMessagePinned(rid, "$p2") {
		t.Fatalf("expected $p2 to be unpinned")
	}
}

func TestInlineStatusMessageRendersPillsAndWraps(t *testing.T) {
	rid := id.RoomID("!status-ui:example.org")
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test", Abbr: "T"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A", ColorIndex: 1},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", ColorIndex: 2},
		}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$m1",
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  now,
				Body:       "Hello",
			},
			{
				EventID:          "$st1",
				RoomID:           rid,
				Sender:           "@alice:example.org",
				SenderName:       "Alice",
				Timestamp:        now.Add(5 * time.Second),
				IsStatus:         true,
				StatusKind:       state.StatusMemberInvited,
				StatusTarget:     "@bob:example.org",
				StatusTargetName: "Bob",
			},
			{
				EventID:     "$st2",
				RoomID:      rid,
				Sender:      "@alice:example.org",
				SenderName:  "Alice",
				Timestamp:   now.Add(10 * time.Second),
				IsStatus:    true,
				StatusKind:  state.StatusTopicChanged,
				StatusValue: "A deliberately very long room topic that must wrap onto multiple lines inside a narrow chat viewport without overflowing",
			},
			{
				EventID:    "$m2",
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  now.Add(15 * time.Second),
				Body:       "After status",
			},
		}
		s.TimelineRev[rid] = 1
	})

	// Status message must break sender grouping for $m2.
	var tl []*state.Message
	st.WithRLock(func(s *state.Store) { tl = s.Timelines[rid] })
	compiled := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: tl})
	if compiled.Rows[3].Compact {
		t.Fatalf("expected message after status event not to be compacted into previous sender group")
	}

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(420, 600))
	app.Advance(0)

	rows := app.Query("id:status-message-row")
	if len(rows) != 2 {
		t.Fatalf("expected 2 inline status-message-row nodes, got %d", len(rows))
	}
	// Long topic status row must wrap onto multiple lines (taller than single-line ~30pt).
	if h := rows[1].Bounds().Size.Height; h <= 40 {
		t.Fatalf("expected long status row to wrap onto multiple lines in 420pt window, got height %.1f", h)
	}
}

func TestStatusGroupCollapsesMoreThanThreeAndToggles(t *testing.T) {
	rid := id.RoomID("!status-group:example.org")
	now := time.Now()
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test", Abbr: "T"}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A", ColorIndex: 1},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", ColorIndex: 2},
		}
		s.Timelines[rid] = []*state.Message{
			{EventID: "$s1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: now, IsStatus: true, StatusKind: state.StatusRoomCreated},
			{EventID: "$s2", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: now.Add(time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
			{EventID: "$s3", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: now.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
			{EventID: "$s4", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: now.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusMemberInvited, StatusTarget: "@bob:example.org", StatusTargetName: "Bob"},
			{EventID: "$s5", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: now.Add(4 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
			{EventID: "$m1", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: now.Add(5 * time.Second), Body: "Hi!"},
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(640, 600))
	app.Advance(0)

	// 5 consecutive status events collapse into 1 group row with 0 expanded status lines.
	if got := len(app.Query("id:status-group-row")); got != 1 {
		t.Fatalf("expected 1 status-group-row, got %d", got)
	}
	if got := len(app.Query("id:status-message-row")); got != 0 {
		t.Fatalf("expected 0 expanded status-message-row while collapsed, got %d", got)
	}
	app.Find("text:5 room updates")

	// Clicking the toggle expands all 5 status lines inline.
	app.Press("id:status-group-toggle")
	app.Advance(0)
	if got := len(app.Query("id:status-message-row")); got != 5 {
		t.Fatalf("expected 5 expanded status-message-row after expand, got %d", got)
	}

	// Clicking the header collapses them back.
	app.Press("id:status-group-collapse")
	app.Advance(0)
	if got := len(app.Query("id:status-message-row")); got != 0 {
		t.Fatalf("expected 0 expanded status-message-row after collapse, got %d", got)
	}
}

func TestStickerPickerVirtualizesLargePacks(t *testing.T) {
	rid := id.RoomID("!stickers:example.org")
	emojis := make([]state.CustomEmoji, 2000)
	for i := range emojis {
		emojis[i] = state.CustomEmoji{
			Shortcode: fmt.Sprintf("stk_%04d", i),
			Body:      fmt.Sprintf("Sticker %d", i),
			URL:       id.ContentURIString(fmt.Sprintf("mxc://example.org/s%d", i)),
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Stickers", Abbr: "S"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{Name: "Mega Pack", RoomID: rid, StateKey: "mega", Emojis: emojis},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 650))
	app.Advance(0)

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)

	if len(app.Query("label:Sticker Sticker 0")) != 1 {
		t.Fatalf("expected first sticker to be mounted")
	}
	if len(app.Query("label:Sticker Sticker 1999")) != 0 {
		t.Fatalf("expected far off-screen sticker #1999 not to be mounted")
	}
	if buttons := len(app.Query("role:button")); buttons >= 200 {
		t.Fatalf("expected virtualized sticker picker to mount only visible rows (< 200 buttons total), got %d for 2000 stickers", buttons)
	}
}

func TestStickerPickerScrollRecyclingShowsCorrectPacks(t *testing.T) {
	rid := id.RoomID("!stickers-recycle:example.org")
	makePack := func(name, sk string, count int) state.CustomEmojiPack {
		items := make([]state.CustomEmoji, count)
		for i := range items {
			items[i] = state.CustomEmoji{
				Shortcode: fmt.Sprintf("%s_%02d", sk, i),
				Body:      fmt.Sprintf("%s item %d", name, i),
				URL:       id.ContentURIString(fmt.Sprintf("mxc://example.org/%s/%d", sk, i)),
			}
		}
		return state.CustomEmojiPack{Name: name, RoomID: rid, StateKey: sk, Emojis: items}
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Stickers", Abbr: "S"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			makePack("Personal", "user", 20),
			makePack("Cats", "cats", 20),
			makePack("Dogs", "dogs", 20),
			makePack("Birds", "birds", 20),
		}
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 650))
	app.Advance(0)

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)

	if len(app.Query("text:Personal")) != 1 {
		t.Fatalf("expected Personal header initially, got %d", len(app.Query("text:Personal")))
	}

	// Scroll the sticker list down past Personal, Cats, and Dogs into Birds.
	for i := 0; i < 10; i++ {
		app.Scroll("id:sticker-picker-list", 120)
		app.Advance(0)
	}

	if got := len(app.Query("text:Personal")); got != 0 {
		t.Fatalf("expected Personal header to scroll off-screen (not reappear via recycled rows), got %d", got)
	}
	if got := len(app.Query("text:Birds")); got != 1 {
		t.Fatalf("expected Birds header after scrolling down, got %d", got)
	}
	if got := len(app.Query("label:Sticker Birds item 0")); got != 1 {
		t.Fatalf("expected 'Sticker Birds item 0' button after scrolling down, got %d", got)
	}
}

func TestRoomDetailsMembersRowShowsAvatarStackAndOpensMembers(t *testing.T) {
	rid := id.RoomID("!members-row:example.org")
	members := make([]state.Member, 15)
	for i := range members {
		members[i] = state.Member{
			UserID:      id.UserID(fmt.Sprintf("@u%d:example.org", i)),
			DisplayName: fmt.Sprintf("User %d", i),
			Abbr:        "U",
			ColorIndex:  i % 10,
		}
	}
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@u0:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Group", Abbr: "G", MemberCount: 15}
		s.Members[rid] = members
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	app.Advance(0)

	a.detailsRoom.Set(rid)
	a.detailsData.Set(&matrix.RoomDetails{
		ID:            rid,
		Name:          "Group",
		Abbr:          "G",
		JoinedMembers: 15,
	})
	app.Advance(0)

	// 15 members -> 10 shown + "+5" overflow badge.
	if len(app.Query("text:+5")) != 1 {
		t.Fatalf("expected +5 overflow badge on Members row")
	}

	// Clicking the Members row closes Room Details and opens the Members panel.
	app.Press("text:+5")
	app.Advance(0)
	if a.detailsRoom.Get() != "" {
		t.Fatalf("expected Room Details to close after clicking Members row")
	}
	if a.rightPane.Get() != "members" {
		t.Fatalf("expected Members panel to open after clicking Members row, got %q", a.rightPane.Get())
	}
}

func TestUpArrowEditsLastOwnMessage(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!uparrow:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "UpRoom"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$old", RoomID: rid, Sender: "@me:example.org", SenderName: "Me",
			Body: "Older own text", Timestamp: t0,
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$img", RoomID: rid, Sender: "@me:example.org", SenderName: "Me",
			Body: "photo.png", MsgType: "m.image", MediaMXC: "mxc://example.org/img", Timestamp: t0.Add(10 * time.Second),
		})
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$alice", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Body: "Alice reply", Timestamp: t0.Add(20 * time.Second),
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Up in an empty composer skips others' messages and own media.
	app.Focus("text:Message UpRoom")
	app.Key("up")
	app.Advance(0)
	if e := a.editingMsg.Get(); e == nil || e.EventID != "$old" {
		t.Fatalf("expected Up to edit $old, got %+v", e)
	}
	if got := a.composerText.Get(); got != "Older own text" {
		t.Fatalf("expected composer populated with own text, got %q", got)
	}
	app.Key("escape")
	app.Advance(0)
	if a.editingMsg.Get() != nil || a.composerText.Get() != "" {
		t.Fatalf("expected Escape to cancel edit")
	}

	// Up while an input method composes is the input method's.
	app.Compose("text:Message UpRoom", "ni")
	app.Key("up")
	app.Advance(0)
	if a.editingMsg.Get() != nil {
		t.Fatalf("expected Up to be ignored while composing")
	}
	app.Compose("text:Message UpRoom", "")
	app.Advance(0)

	// Up with text in the composer moves the caret, not into edit mode.
	app.Type("text:Message UpRoom", "draft")
	app.Advance(0)
	app.Key("up")
	app.Advance(0)
	if a.editingMsg.Get() != nil || a.composerText.Get() != "draft" {
		t.Fatalf("expected Up with a draft to leave it alone, editing=%+v text=%q", a.editingMsg.Get(), a.composerText.Get())
	}
}

func TestPickerPackTabsRecentCapsAndFilter(t *testing.T) {
	rid := id.RoomID("!picker-tabs:example.org")
	makePack := func(name, sk string, count int) state.CustomEmojiPack {
		items := make([]state.CustomEmoji, count)
		for i := range items {
			items[i] = state.CustomEmoji{
				Shortcode: fmt.Sprintf("%s_%02d", sk, i),
				Body:      fmt.Sprintf("%s item %d", name, i),
				URL:       id.ContentURIString(fmt.Sprintf("mxc://example.org/%s/%d", sk, i)),
			}
		}
		return state.CustomEmojiPack{ID: sk, Name: name, RoomID: rid, StateKey: sk, Emojis: items}
	}

	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@alice:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Picker", Abbr: "P"}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			makePack("Cats", "cats", 12),
			makePack("Dogs", "dogs", 12),
			makePack("Birds", "birds", 12),
		}
	}
	a.customEmojiPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			makePack("Blobs", "blobs", 14),
			makePack("Foxes", "foxes", 14),
		}
	}

	// Recent caps: up to 8 stickers and 7 inline emojis, most recent first & deduped.
	for i := 0; i < 10; i++ {
		a.recordRecentSticker(state.CustomEmojiPack{Name: "Cats", RoomID: rid, StateKey: "cats"}, state.CustomEmoji{
			Shortcode: fmt.Sprintf("cats_%02d", i),
			Body:      fmt.Sprintf("Cats item %d", i),
			URL:       id.ContentURIString(fmt.Sprintf("mxc://example.org/cats/%d", i)),
		})
		a.recordRecentInlineEmoji(state.CustomEmojiPack{Name: "Blobs", RoomID: rid, StateKey: "blobs"}, state.CustomEmoji{
			Shortcode: fmt.Sprintf("blobs_%02d", i),
			URL:       id.ContentURIString(fmt.Sprintf("mxc://example.org/blobs/%d", i)),
		})
	}
	gotPrefs := a.prefsStore.Get()
	if len(gotPrefs.RecentStickers) != 8 {
		t.Fatalf("expected RecentStickers capped at 8, got %d", len(gotPrefs.RecentStickers))
	}
	if gotPrefs.RecentStickers[0].Shortcode != "cats_09" {
		t.Fatalf("expected most recent sticker first, got %q", gotPrefs.RecentStickers[0].Shortcode)
	}
	if len(gotPrefs.RecentInlineEmoji) != 7 {
		t.Fatalf("expected RecentInlineEmoji capped at 7, got %d", len(gotPrefs.RecentInlineEmoji))
	}
	if gotPrefs.RecentInlineEmoji[0].Shortcode != "blobs_09" {
		t.Fatalf("expected most recent inline emoji first, got %q", gotPrefs.RecentInlineEmoji[0].Shortcode)
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 650))
	app.Advance(0)

	// Open picker -> Sticker tab.
	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)

	// Pack tab strip sits below the filter input.
	filterInput := app.Find("label:Search stickers")
	packTabs := app.Find("id:sticker-pack-tabs")
	if packTabs.WindowFrame().Origin.Y <= filterInput.WindowFrame().Origin.Y {
		t.Fatalf("expected sticker pack tabs (y=%.1f) below filter input (y=%.1f)", packTabs.WindowFrame().Origin.Y, filterInput.WindowFrame().Origin.Y)
	}

	// Recent tab is present with Recent header.
	if len(app.Query("id:sticker-pack-tab-recent")) != 1 {
		t.Fatalf("expected sticker recent pack tab")
	}

	// Clicking Birds tab jumps to Birds and remembers it.
	app.Press("id:sticker-pack-tab-birds")
	app.Advance(0)
	app.Advance(0)
	if got := a.prefsStore.Get().LastStickerPack; got != "birds" {
		t.Fatalf("expected LastStickerPack = %q, got %q", "birds", got)
	}
	if len(app.Query("label:Sticker Birds item 0")) != 1 {
		t.Fatalf("expected Birds item 0 visible after pressing Birds pack tab")
	}

	// Filtering stickers by pack name + item index works across all packs.
	app.Type("label:Search stickers", "dogs 5")
	app.Advance(0)
	if len(app.Query("label:Sticker Dogs item 5")) != 1 {
		t.Fatalf("expected filtered Dogs item 5 to appear")
	}
	if len(app.Query("label:Sticker Birds item 0")) != 0 {
		t.Fatalf("expected non-matching Birds item 0 to be filtered out")
	}

	// Clear filter button resets query.
	app.Press("label:Clear filter")
	app.Advance(0)
	if len(app.Query("id:sticker-pack-tab-recent")) != 1 {
		t.Fatalf("expected recent tab still present after clearing filter")
	}

	// Switch to Inline tab, verify tabs sit below filter, pick Foxes, and filter by pack name.
	app.Press("id:emoji-picker-tab-inline")
	app.Advance(0)
	inlineInput := app.Find("label:Search custom emojis")
	inlineTabs := app.Find("id:inline-pack-tabs")
	if inlineTabs.WindowFrame().Origin.Y <= inlineInput.WindowFrame().Origin.Y {
		t.Fatalf("expected inline pack tabs (y=%.1f) below filter input (y=%.1f)", inlineTabs.WindowFrame().Origin.Y, inlineInput.WindowFrame().Origin.Y)
	}
	app.Press("id:inline-pack-tab-foxes")
	app.Advance(0)
	app.Advance(0)
	if got := a.prefsStore.Get().LastInlinePack; got != "foxes" {
		t.Fatalf("expected LastInlinePack = %q, got %q", "foxes", got)
	}
	app.Type("label:Search custom emojis", ":foxes_03:")
	app.Advance(0)
	if len(app.Query("label::foxes_03:")) != 1 {
		t.Fatalf("expected :foxes_03: to match when filtering with colons")
	}

	// Reopening the picker restores the remembered Sticker pack tab (Birds).
	app.Press("id:composer-emoji-button") // close
	app.Advance(0)
	app.Press("id:composer-emoji-button") // reopen
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)
	app.Advance(0)
	if len(app.Query("label:Sticker Birds item 0")) != 1 {
		t.Fatalf("expected reopened sticker picker to restore remembered pack Birds")
	}
}

func TestReplyFocusesComposerInput(t *testing.T) {
	t0 := time.Date(2026, 12, 8, 22, 0, 0, 0, time.UTC)
	rid := id.RoomID("!reply-focus:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "ReplyRoom", Abbr: "R"}
		s.UpsertMessageLocked(rid, &state.Message{
			EventID: "$m1", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice",
			Body: "Hello there", Timestamp: t0,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	var msg *state.Message
	st.WithRLock(func(s *state.Store) {
		msg = s.Timelines[rid][0]
	})
	a.startReplyToMessage(msg)
	app.Advance(0)
	app.Advance(0)

	composer := app.Find("text:Message ReplyRoom")
	if !composer.Focused {
		t.Fatalf("expected composer input to be focused after starting reply")
	}
}

func TestPageKeysScrollTimeline(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)
	rid := id.RoomID("!page:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "PageRoom"}
		for i := 0; i < 80; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID: id.EventID(fmt.Sprintf("$p%d", i)), RoomID: rid,
				Sender: "@alice:example.org", SenderName: "Alice",
				Body: fmt.Sprintf("Line %d", i), Timestamp: t0.Add(time.Duration(i) * time.Hour),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$p79", Timestamp: t0.Add(79 * time.Hour)}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1200, 700))
	settle := func() {
		for i := 0; i < 4; i++ {
			app.Advance(time.Second)
		}
	}
	settle()
	following := func() bool {
		return a.chatView.IsFollowingBottom()
	}
	y0, contentH, vpH := a.chatView.Metrics()
	if maxY := contentH - vpH; maxY < 3*vpH || math.Abs(float64(y0-maxY)) > 2 || !following() {
		t.Fatalf("want restore at bottom of a long timeline: y=%.1f max=%.1f vpH=%.1f follow=%v", y0, maxY, vpH, following())
	}
	page := vpH * chatPageFraction
	v := a.chatView
	// pageUp presses Page Up and returns how far the content moved, measured
	// at the row that was on top, since rows above it may measure meanwhile.
	pageUp := func() core.Points {
		idx, _, off, _ := v.TopPosition()
		app.Key("pageup")
		settle()
		y, _, _ := v.Metrics()
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.layout.OffsetAt(idx) + off - y
	}

	// Page Up pages the timeline from the focused composer.
	app.Focus("text:Message PageRoom")
	if moved := pageUp(); math.Abs(float64(moved-page)) > 2 || following() {
		t.Fatalf("Page Up from composer moved %.1f, want %.1f, follow=%v", moved, page, following())
	}
	if moved := pageUp(); math.Abs(float64(moved-page)) > 2 {
		t.Fatalf("second Page Up moved %.1f, want %.1f", moved, page)
	}
	app.Key("pagedown")
	settle()
	app.Key("pagedown")
	settle()
	y3, contentH, vpH := a.chatView.Metrics()
	if math.Abs(float64(contentH-vpH-y3)) > 2 || !following() {
		t.Fatalf("Page Down back: y=%.1f, want bottom %.1f, follow=%v", y3, contentH-vpH, following())
	}

	// Another text field keeps its own Page Up.
	a.openRightPane("members")
	settle()
	app.Focus("text:Search members")
	app.Key("pageup")
	settle()
	if y4, _, _ := a.chatView.Metrics(); math.Abs(float64(y4-y3)) > 2 {
		t.Fatalf("Page Up in member search scrolled the timeline: y=%.1f, want %.1f", y4, y3)
	}
}

func TestRepeatedPageScrollStepsFromInFlightTarget(t *testing.T) {
	rid := id.RoomID("!pagerepeat:example.org")
	msgs := make([]*state.Message, 200)
	for i := range msgs {
		msgs[i] = &state.Message{EventID: id.EventID(fmt.Sprintf("$r%d", i)), RoomID: rid, Body: "x"}
	}
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)
	_, contentH, _ := v.Metrics()
	at := func(y core.Points) {
		v.OnScroll(nil, core.ScrollEvent{
			Offset: core.Point{Y: y}, ContentSize: core.Size{Width: 600, Height: contentH}, Size: core.Size{Width: 600, Height: 400},
		})
	}
	target := func() core.Points {
		v.mu.Lock()
		defer v.mu.Unlock()
		return v.page.toY
	}
	page := 400 * chatPageFraction

	at(4000)
	v.PageScroll(nil, -1)
	if got := target(); got != 4000-page {
		t.Fatalf("first page target %.1f, want %.1f", got, 4000-page)
	}
	// Midway through the animation a second press steps on from the target.
	at(3800)
	v.PageScroll(nil, -1)
	if got := target(); got != 4000-2*page {
		t.Fatalf("repeated page target %.1f, want %.1f", got, 4000-2*page)
	}
	// A wheel scroll that leaves the page's path starts the next page afresh.
	at(3900)
	v.PageScroll(nil, -1)
	if got := target(); got != 3900-page {
		t.Fatalf("page after wheel target %.1f, want %.1f", got, 3900-page)
	}
}
func TestFocusedTimelinePillFooterAndReadIsolation(t *testing.T) {
	rid := id.RoomID("!focused:example.org")
	base := time.Now().Add(-2 * time.Hour)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Focused", HistoryStart: state.HistoryReached}
		for i := 50; i < 60; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$live%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("Live %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$live59",
			Timestamp: base.Add(59 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Install a detached FocusedTimeline centered on an old message.
	st.WithLock(func(s *state.Store) {
		focusedMsgs := make([]*state.Message, 0, 12)
		for i := 0; i < 12; i++ {
			focusedMsgs = append(focusedMsgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$old%d", i)),
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  base.Add(time.Duration(i) * time.Second),
				Body:       fmt.Sprintf("Old %d", i),
			})
		}
		s.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{
			TargetEventID: "$old6",
			Messages:      focusedMsgs,
			StartToken:    "start_tok",
			EndToken:      "end_tok",
			HistoryStart:  state.HistoryMore,
			HistoryEnd:    state.HistoryMore,
		})
	})
	a.NotifyStateChanged()
	app.Advance(0)

	if target := app.Find("text:Old 6"); target.Frame.Size.Width <= 0 {
		t.Fatalf("expected focused target 'Old 6' to render, got %+v", target.Frame)
	}
	if footer := app.Find("text:Loading newer messages…"); footer.Frame.Size.Width <= 0 {
		t.Fatalf("expected bottom 'Loading newer messages…' footer in focused mode, got %+v", footer.Frame)
	}
	if pill := app.Find("text:Jump to latest messages"); pill.Frame.Size.Width <= 0 {
		t.Fatalf("expected 'Jump to latest messages' pill in focused mode, got %+v", pill.Frame)
	}

	// Scrolling inside focused mode must not overwrite the room's read position or scroll anchor.
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 20},
		ContentSize: core.Size{Width: 600, Height: 1200},
		Size:        core.Size{Width: 600, Height: 400},
	})
	st.WithRLock(func(s *state.Store) {
		pos := s.ReadPositions[rid]
		if pos.EventID != "$live59" || pos.ScrollAnchorID != "" {
			t.Fatalf("focused scroll mutated ReadPosition: %+v", pos)
		}
	})

	// Clicking the pill exits focused mode and returns to the live timeline.
	app.Press("text:Jump to latest messages")
	app.Advance(0)

	st.WithRLock(func(s *state.Store) {
		if s.FocusedTimelines[rid] != nil {
			t.Fatal("expected FocusedTimeline to be cleared after clicking Jump to latest")
		}
	})
	if live := app.Find("text:Live 59"); live.Frame.Size.Width <= 0 {
		t.Fatalf("expected live message 'Live 59' after returning to live, got %+v", live.Frame)
	}
}

func TestFocusedTimelineSeamlessReturnToLivePreservesUnread(t *testing.T) {
	rid := id.RoomID("!seamless:example.org")
	base := time.Now().Add(-time.Hour)
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Seamless", HistoryStart: state.HistoryReached}
		// Live has $m25..$m55, with $m50..$m55 unread (arrived while viewing focused).
		for i := 25; i <= 55; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("Msg %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$m49",
			Timestamp: base.Add(49 * time.Minute),
		}
		// Focused has caught up to $m49 (HistoryReached) before $m50..$m55 arrived.
		focusedMsgs := make([]*state.Message, 0, 50)
		for i := 0; i <= 49; i++ {
			focusedMsgs = append(focusedMsgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Timestamp:  base.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("Msg %d", i),
			})
		}
		s.SetFocusedTimelineLocked(rid, &state.FocusedTimeline{
			TargetEventID: "$m10",
			Messages:      focusedMsgs,
			HistoryStart:  state.HistoryReached,
			HistoryEnd:    state.HistoryReached,
		})
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	// Scroll to the bottom of the focused slice ($m49), where top visible message is already in live.
	_, contentH, vpH := a.chatView.Metrics()
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: max(core.Points(0), contentH-vpH)},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	app.Advance(0)

	st.WithRLock(func(s *state.Store) {
		if s.FocusedTimelines[rid] != nil {
			t.Fatal("expected seamless return to clear FocusedTimeline")
		}
		if got := s.ReadPositions[rid].EventID; got != "$m49" {
			t.Fatalf("seamless return falsely marked newer unread live messages as read: ReadPosition=%q, want $m49", got)
		}
	})
}
func TestGoToBottomAnimatedDoesNotFlashWindowOrPill(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!animbottom:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "AnimBottom", HistoryStart: state.HistoryReached}
		for i := 0; i < 60; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$ab%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Anim line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$ab59",
			Timestamp: t0.Add(59 * 3 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	_, contentH, vpH := a.chatView.Metrics()
	maxY := max(core.Points(0), contentH-vpH)
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: max(core.Points(0), maxY-vpH)})
	app.Advance(0)
	startY, contentH, vpH := a.chatView.Metrics()
	maxY = max(core.Points(0), contentH-vpH)

	if !a.chatView.IsAwayFromBottom() {
		t.Fatal("expected awayFromBottom=true when scrolled 1 screen up")
	}
	beforeGroups := slices.Clone(a.chatView.groupsSig.GetUntracked())

	// Launch animated scroll to bottom (before nsgotest commits the ScrollTo).
	a.chatView.ScrollToBottomAndMarkRead(nil, rid, true)

	scrollYAfterLaunch, _, _ := a.chatView.Metrics()
	if math.Abs(float64(scrollYAfterLaunch-startY)) > 1 {
		t.Fatalf("animated launch jumped scrollY from %.1f to %.1f (causes blank window flash)", startY, scrollYAfterLaunch)
	}
	if afterGroups := a.chatView.groupsSig.GetUntracked(); !slices.Equal(beforeGroups, afterGroups) {
		t.Fatal("animated launch unmounted/changed visible rows before platform started animating")
	}
	if a.chatView.IsAwayFromBottom() {
		t.Fatal("expected Go to bottom pill hidden immediately on click")
	}

	// Simulate real platform multi-frame animation reports from startY -> maxY.
	steps := []core.Points{
		startY + (maxY-startY)*0.25,
		startY + (maxY-startY)*0.50,
		startY + (maxY-startY)*0.75,
	}
	for _, y := range steps {
		a.chatView.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: y},
			ContentSize: core.Size{Width: 600, Height: contentH},
			Size:        core.Size{Width: 600, Height: vpH},
		})
		if a.chatView.IsAwayFromBottom() {
			t.Fatalf("Go to bottom pill flashed back at intermediate frame y=%.1f", y)
		}
		if !a.chatView.IsFollowingBottom() {
			t.Fatalf("followBottom flipped false at intermediate frame y=%.1f", y)
		}
		if !a.chatView.HasPin() {
			t.Fatalf("pin cleared prematurely at intermediate frame y=%.1f", y)
		}
		st.WithRLock(func(s *state.Store) {
			if anchor := s.ReadPositions[rid].ScrollAnchorID; anchor != "" {
				t.Fatalf("intermediate animation frame y=%.1f wrote bogus ScrollAnchorID=%q", y, anchor)
			}
		})
	}

	// Final animation frame arrives at maxY, followed by EventScrollEnd.
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: maxY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	a.chatView.OnScrollEnd()
	if a.chatView.IsAwayFromBottom() {
		t.Fatal("expected awayFromBottom=false after animation landed at bottom")
	}
	if !a.chatView.IsFollowingBottom() {
		t.Fatal("expected followBottom=true after animation landed at bottom")
	}

	app.Advance(0)
	scrolls := app.Find("id:chat-timeline-scroll").Scrolls
	if len(scrolls) == 0 || !scrolls[len(scrolls)-1].Animated {
		t.Fatalf("expected short Go to bottom (<= 2 screens) to issue animated ScrollTo, scrolls=%+v", scrolls)
	}
}

func TestGoToBottomFarDistanceDowngradesToInstantJump(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!farbottom:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "FarBottom", HistoryStart: state.HistoryReached}
		for i := 0; i < 120; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$fb%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Far line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$fb119",
			Timestamp: t0.Add(119 * 3 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// Scroll to the very top (> 2 screens away from bottom).
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	prevScrollCount := len(app.Find("id:chat-timeline-scroll").Scrolls)

	app.Press("text:Go to bottom")
	app.Advance(0)

	scrolls := app.Find("id:chat-timeline-scroll").Scrolls
	if len(scrolls) <= prevScrollCount {
		t.Fatalf("expected ScrollTo command after clicking Go to bottom, count=%d", len(scrolls))
	}
	for _, cmd := range scrolls[prevScrollCount:] {
		if cmd.Animated {
			t.Fatalf("expected far (> 2 screens) Go to bottom to downgrade to non-animated jump, got %+v", cmd)
		}
	}
	if got := app.Query("text:Go to bottom"); len(got) != 0 {
		t.Fatalf("expected Go to bottom pill hidden after jump, got %d", len(got))
	}
	if n := app.Find("text:Far line 119"); n.Frame.Size.Width <= 0 {
		t.Fatal("expected latest message rendered after instant jump to bottom")
	}
}

func TestGoToBottomAnimatedYieldsToUserInterrupt(t *testing.T) {
	setup := func(t *testing.T) (*App, *state.Store, id.RoomID, []*state.Message, core.Points, core.Points, core.Points) {
		t.Helper()
		t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
		rid := id.RoomID("!interrupt:example.org")
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.LoggedIn = true
			s.Account.Verified = true
			s.Account.UserID = "@me:example.org"
			s.Rooms[rid] = &state.Room{ID: rid, Name: "Interrupt", HistoryStart: state.HistoryReached}
			for i := 0; i < 60; i++ {
				s.UpsertMessageLocked(rid, &state.Message{
					EventID:    id.EventID(fmt.Sprintf("$in%d", i)),
					RoomID:     rid,
					Sender:     "@alice:example.org",
					SenderName: "Alice",
					Body:       fmt.Sprintf("Interrupt line %d", i),
					Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
				})
			}
			s.ReadPositions[rid] = state.ReadPosition{
				EventID:   "$in59",
				Timestamp: t0.Add(59 * 3 * time.Minute),
			}
		})
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
		a.SetInitialRoom(rid)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
		for i := 0; i < 4; i++ {
			app.Advance(0)
		}
		_, contentH, vpH := a.chatView.Metrics()
		maxY := max(core.Points(0), contentH-vpH)
		app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: max(core.Points(0), maxY-vpH)})
		app.Advance(0)
		startY, contentH, vpH := a.chatView.Metrics()
		var msgs []*state.Message
		st.WithRLock(func(s *state.Store) {
			msgs = append([]*state.Message(nil), s.Timelines[rid]...)
		})
		return a, st, rid, msgs, startY, contentH, vpH
	}

	t.Run("reverse_wheel_immediately_cancels", func(t *testing.T) {
		a, _, rid, _, startY, contentH, vpH := setup(t)
		a.chatView.ScrollToBottomAndMarkRead(nil, rid, true)

		// Frame 1 advances toward bottom.
		a.chatView.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: startY + 120},
			ContentSize: core.Size{Width: 600, Height: contentH},
			Size:        core.Size{Width: 600, Height: vpH},
		})
		if a.chatView.IsAwayFromBottom() || !a.chatView.HasPin() {
			t.Fatal("expected animation active on frame 1")
		}

		// User scrolls back up (reverse direction): must yield control immediately.
		a.chatView.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: startY + 60},
			ContentSize: core.Size{Width: 600, Height: contentH},
			Size:        core.Size{Width: 600, Height: vpH},
		})
		if a.chatView.HasPin() {
			t.Fatal("expected reverse user scroll to clear animated pin")
		}
		if a.chatView.IsFollowingBottom() {
			t.Fatal("expected reverse user scroll to set followBottom=false")
		}
		if !a.chatView.IsAwayFromBottom() {
			t.Fatal("expected Go to bottom pill to reappear after reverse user scroll")
		}
	})

	t.Run("scroll_end_partway_cancels", func(t *testing.T) {
		a, _, rid, _, startY, contentH, vpH := setup(t)
		a.chatView.ScrollToBottomAndMarkRead(nil, rid, true)

		a.chatView.OnScroll(nil, core.ScrollEvent{
			Offset:      core.Point{Y: startY + 120},
			ContentSize: core.Size{Width: 600, Height: contentH},
			Size:        core.Size{Width: 600, Height: vpH},
		})
		// Scroll comes to rest partway (e.g. interrupted by same-direction wheel).
		a.chatView.OnScrollEnd()
		if a.chatView.HasPin() {
			t.Fatal("expected OnScrollEnd partway to clear animated pin")
		}
		if a.chatView.IsFollowingBottom() {
			t.Fatal("expected OnScrollEnd partway to set followBottom=false")
		}
		if !a.chatView.IsAwayFromBottom() {
			t.Fatal("expected Go to bottom pill to reappear when scroll rests partway")
		}
	})

	t.Run("glide_drift_before_first_frame_does_not_abort", func(t *testing.T) {
		a, _, rid, _, startY, contentH, vpH := setup(t)
		maxY := max(core.Points(0), contentH-vpH)
		a.chatView.ScrollToBottomAndMarkRead(nil, rid, true)

		// Touchpad upward glide drifted 30pt before platform applied ItemScrollTo.
		for _, y := range []core.Points{startY - 30, startY + 100, maxY} {
			a.chatView.OnScroll(nil, core.ScrollEvent{
				Offset:      core.Point{Y: y},
				ContentSize: core.Size{Width: 600, Height: contentH},
				Size:        core.Size{Width: 600, Height: vpH},
			})
			if a.chatView.IsAwayFromBottom() {
				t.Fatalf("pill flashed back at y=%.1f after glide handoff", y)
			}
		}
		a.chatView.OnScrollEnd()
		if !a.chatView.IsFollowingBottom() {
			t.Fatal("expected followBottom=true after glide handoff reached bottom")
		}
	})
}

func TestJumpToMessageAnimatedPreservesWindowAndSyncsPill(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!animjump:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "AnimJump", HistoryStart: state.HistoryReached}
		for i := 0; i < 80; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$aj%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Jump line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$aj79",
			Timestamp: t0.Add(79 * 3 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	startY, contentH, vpH := a.chatView.Metrics()
	var msgs []*state.Message
	st.WithRLock(func(s *state.Store) {
		msgs = append([]*state.Message(nil), s.Timelines[rid]...)
	})

	// Jump to a nearby message (~1 screen up): animates without blanking launch frame.
	targetIdx := 65
	a.chatView.JumpToMessage(rid, msgs[targetIdx].EventID)

	afterLaunchY, _, _ := a.chatView.Metrics()
	if math.Abs(float64(afterLaunchY-startY)) > 1 {
		t.Fatalf("animated JumpToMessage jumped scrollY from %.1f to %.1f on launch", startY, afterLaunchY)
	}
	a.chatView.mu.Lock()
	targetY := a.chatView.anim.targetY
	animating := a.chatView.mode == chatModeAnimatingJump
	a.chatView.mu.Unlock()
	if !animating {
		t.Fatal("expected nearby JumpToMessage to animate")
	}

	// Mid-flight upward frames keep pin active and show the Go to bottom pill once away from bottom.
	midY := (startY + targetY) / 2
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: midY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if !a.chatView.HasPin() {
		t.Fatal("expected JumpToMessage pin to stay active during upward animation")
	}
	if !a.chatView.IsAwayFromBottom() {
		t.Fatal("expected Go to bottom pill to show once JumpToMessage scrolls away from bottom")
	}

	// Landing clears animating state and keeps Go to bottom pill visible.
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: targetY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	a.chatView.OnScrollEnd()
	if !a.chatView.IsAwayFromBottom() {
		t.Fatal("expected Go to bottom pill visible after JumpToMessage landed away from bottom")
	}
	app.Advance(0)

	// Jump to a far message (> 2 screens away): downgrades to instant non-animated jump.
	prevScrolls := len(app.Find("id:chat-timeline-scroll").Scrolls)
	a.chatView.JumpToMessage(rid, msgs[5].EventID)
	app.Advance(0)
	scrolls := app.Find("id:chat-timeline-scroll").Scrolls
	if len(scrolls) <= prevScrolls {
		t.Fatalf("expected ScrollTo command for far JumpToMessage, count=%d", len(scrolls))
	}
	for _, cmd := range scrolls[prevScrolls:] {
		if cmd.Animated {
			t.Fatalf("expected far (> 2 screens) JumpToMessage to downgrade to non-animated jump, got %+v", cmd)
		}
	}
}

func TestGoToBottomAnimatedRowMeasurementRebasesAndRetargetsSmoothly(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!animmeasure:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "AnimMeasure", HistoryStart: state.HistoryReached}
		for i := 0; i < 60; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$am%d", i)),
				RoomID:     rid,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				Body:       fmt.Sprintf("Measure line %d", i),
				Timestamp:  t0.Add(time.Duration(i) * 3 * time.Minute),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:   "$am59",
			Timestamp: t0.Add(59 * 3 * time.Minute),
		}
	})

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	_, contentH, vpH := a.chatView.Metrics()
	maxY := max(core.Points(0), contentH-vpH)
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: max(core.Points(0), maxY-vpH)})
	app.Advance(0)
	startY, contentH, vpH := a.chatView.Metrics()
	var msgs []*state.Message
	st.WithRLock(func(s *state.Store) {
		msgs = append([]*state.Message(nil), s.Timelines[rid]...)
	})

	prevScrolls := len(app.Find("id:chat-timeline-scroll").Scrolls)
	a.chatView.ScrollToBottomAndMarkRead(nil, rid, true)

	// Mid-animation frame.
	midY := startY + 120
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: midY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})

	// Row strictly above viewport shrinks by 40pt: platform AnchorContent shifts offset by -40pt.
	a.chatView.mu.Lock()
	aboveH := a.chatView.layout.RowHeight(0)
	a.chatView.mu.Unlock()
	a.chatView.OnRowMeasured("$am0", 0, max(core.Points(10), aboveH-40))

	// Rebased offset (-40pt + 20pt animation progress = midY - 20) must stay on animation path.
	_, contentH, vpH = a.chatView.Metrics()
	a.chatView.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: midY - 20},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if !a.chatView.HasPin() || a.chatView.IsAwayFromBottom() {
		t.Fatal("shrink above viewport during animation falsely cancelled animated pin")
	}

	// Row below viewport grows by +80pt: must retarget with Animated=true, never interrupt with Animated=false.
	a.chatView.mu.Lock()
	tailH := a.chatView.layout.RowHeight(len(msgs) - 1)
	a.chatView.mu.Unlock()
	a.chatView.OnRowMeasured("$am59", 0, tailH+80)
	a.chatView.SyncScrollTo()
	app.Advance(0)

	scrolls := app.Find("id:chat-timeline-scroll").Scrolls
	if len(scrolls) <= prevScrolls {
		t.Fatalf("expected animated ScrollTo commands, count=%d", len(scrolls))
	}
	for _, cmd := range scrolls[prevScrolls:] {
		if !cmd.By && !cmd.Animated {
			t.Fatalf("OnRowMeasured interrupted animated scroll with non-animated ScrollTo: %+v", cmd)
		}
	}
}

func TestVideoMessageOpensInMediaViewer(t *testing.T) {
	st := state.NewStore()
	rid := id.RoomID("!test:example.org")
	img := &state.Message{EventID: "$1", RoomID: rid, MsgType: "m.image", MediaMXC: "mxc://ex/1", Body: "first.png", SenderName: "Alice"}
	vid := &state.Message{
		EventID: "$2", RoomID: rid, MsgType: "m.video", MediaMXC: "mxc://ex/2", Body: "clip.mp4", SenderName: "Bob",
		MediaWidth: 1280, MediaHeight: 720, MediaDuration: 61 * time.Second, MediaThumbMXC: "mxc://ex/2t",
	}
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@test:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test Room"}
		s.Timelines[rid] = []*state.Message{img, vid}
	})
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 760))
	app.Advance(0)

	if !slices.Contains(app.Texts(), "1:01") {
		t.Fatalf("video length missing from timeline texts %v", app.Texts())
	}
	app.Press("label:Play video")
	cur := a.lightbox.Get()
	if cur == nil || cur.EventID != "$2" || !cur.IsVideo || cur.Thumb.MXC != "mxc://ex/2t" {
		t.Fatalf("lightbox after pressing the video = %+v, want the video with its thumbnail", cur)
	}
	app.Advance(0)
	if app.Exists("label:Zoom in") || app.Exists("label:Edit image") {
		t.Fatal("picture controls shown for a video")
	}
	app.Press("label:Previous")
	if cur := a.lightbox.Get(); cur == nil || cur.EventID != "$1" || cur.IsVideo {
		t.Fatalf("after prev: got %+v, want the picture $1", cur)
	}
	app.Advance(0)
	if !app.Exists("label:Zoom in") {
		t.Fatal("zoom controls missing for a picture")
	}
}

func TestFormatVideoDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                    "0:00",
		9*time.Second + 400*time.Millisecond: "0:09",
		61 * time.Second:                     "1:01",
		time.Hour + 2*time.Minute + 3*time.Second: "1:02:03",
	} {
		if got := formatVideoDuration(d); got != want {
			t.Errorf("formatVideoDuration(%v) = %q, want %q", d, got, want)
		}
	}
}
