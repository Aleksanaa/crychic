// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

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
	a1 := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st1)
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
		aN := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), stN)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
