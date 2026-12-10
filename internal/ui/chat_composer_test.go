// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func TestComposerStickerTabRendersPacks(t *testing.T) {
	rid := id.RoomID("!stickers:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "StickerRoom"}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
