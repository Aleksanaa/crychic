// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/state"
)

func TestServerNoticeCard(t *testing.T) {
	en := locales.In("en")
	for _, tt := range []struct {
		name           string
		notice         *state.ServerNotice
		limit, contact string
	}{
		{name: "nil"},
		{
			name:    "monthly active users",
			notice:  &state.ServerNotice{Type: state.ServerNoticeUsageLimitReached, LimitType: state.LimitTypeMonthlyActiveUser, AdminContact: "mailto:admin@example.org"},
			limit:   "This server has reached its monthly active user limit",
			contact: "mailto:admin@example.org",
		},
		{
			name:   "unknown limit type",
			notice: &state.ServerNotice{Type: state.ServerNoticeUsageLimitReached, LimitType: "storage"},
			limit:  "This server has reached a usage limit",
		},
		{
			name:   "unsafe contact is dropped",
			notice: &state.ServerNotice{Type: "org.example.maintenance", AdminContact: "javascript:alert(1)"},
		},
		{
			name:    "other type keeps contact",
			notice:  &state.ServerNotice{Type: "org.example.maintenance", AdminContact: "https://example.org/support"},
			contact: "https://example.org/support",
		},
	} {
		limit, contact := serverNoticeCard(en, tt.notice)
		if limit != tt.limit || contact != tt.contact {
			t.Errorf("%s: got (%q, %q), want (%q, %q)", tt.name, limit, contact, tt.limit, tt.contact)
		}
	}
}

func TestServerNoticeCardOnlyInServerNoticesRoom(t *testing.T) {
	rid := id.RoomID("!notices:example.org")
	notice := &state.Message{
		EventID: "$n1", RoomID: rid, Sender: "@notices:example.org", SenderName: "Server",
		MsgType: "m.server_notice", Body: "Limit reached", Timestamp: time.Now(),
		ServerNotice: &state.ServerNotice{Type: state.ServerNoticeUsageLimitReached, LimitType: state.LimitTypeMonthlyActiveUser, AdminContact: "mailto:admin@example.org"},
	}
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Notices", IsServerNotice: true}
		s.Timelines[rid] = []*state.Message{notice}
		s.TimelineRev[rid] = 1
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.selectRoom(rid)
	app.Advance(0)

	if got := len(app.Query("id:server-notice-contact")); got != 1 {
		t.Fatalf("contact rows = %d, want 1", got)
	}
	texts := app.Texts()
	for _, want := range []string{"Server Notices", "This server has reached its monthly active user limit", "Limit reached"} {
		if !slices.Contains(texts, want) {
			t.Fatalf("missing %q in %v", want, texts)
		}
	}

	// Outside the server notices room the notice fields are ignored and the
	// body reads like any other message.
	st.WithLock(func(s *state.Store) { s.Rooms[rid].IsServerNotice = false })
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	if got := len(app.Query("id:server-notice-card")); got != 0 {
		t.Fatalf("notice card shown outside the server notices room")
	}
	if !slices.Contains(app.Texts(), "Limit reached") {
		t.Fatal("body hidden outside the server notices room")
	}
}

func TestServerNoticeBannerReplacesPinnedBar(t *testing.T) {
	rid := id.RoomID("!notices:example.org")
	notice := &state.ServerNotice{Type: state.ServerNoticeUsageLimitReached, LimitType: state.LimitTypeMonthlyActiveUser, AdminContact: "mailto:admin@example.org"}
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Notices", IsServerNotice: true}
		s.PinnedMessages[rid] = []state.PinnedMessage{
			{EventID: "$n1", Body: "Limit reached", ServerNotice: notice, Resolved: true, Preview: state.MessagePreview{Kind: state.PreviewMessage, Text: "Limit reached"}},
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.selectRoom(rid)
	app.Advance(0)

	count := func(q string) int { return len(app.Query(q)) }
	bump := func(f func(s *state.Store)) {
		st.WithLock(f)
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
		app.Advance(0)
	}
	if count("id:server-notice-banner") != 1 || count("id:server-notice-banner-contact") != 1 || count("id:pinned-message-bar") != 0 {
		t.Fatalf("active notice: banner=%d contact=%d pinned bar=%d", count("id:server-notice-banner"), count("id:server-notice-banner-contact"), count("id:pinned-message-bar"))
	}
	if !slices.Contains(app.Texts(), "This server has reached its monthly active user limit") {
		t.Fatalf("banner limit text missing in %v", app.Texts())
	}

	// A pinned ordinary message still uses the normal pinned bar.
	bump(func(s *state.Store) {
		s.PinnedMessages[rid] = append(s.PinnedMessages[rid], state.PinnedMessage{EventID: "$p1", Resolved: true, Preview: state.MessagePreview{Kind: state.PreviewMessage, Text: "Welcome"}})
	})
	if count("id:server-notice-banner") != 1 || count("id:pinned-message-bar") != 1 {
		t.Fatalf("mixed pins: banner=%d pinned bar=%d", count("id:server-notice-banner"), count("id:pinned-message-bar"))
	}
	pinned, notices := a.splitRoomPins(rid)
	if len(pinned) != 1 || pinned[0].EventID != "$p1" || len(notices) != 1 || notices[0].EventID != "$n1" {
		t.Fatalf("split = %+v / %+v", pinned, notices)
	}

	// Unpinning the notice clears the banner.
	bump(func(s *state.Store) { s.PinnedMessages[rid] = s.PinnedMessages[rid][1:] })
	if count("id:server-notice-banner") != 0 {
		t.Fatal("banner still shown after the notice was unpinned")
	}

	// Outside the server notices room a pinned notice is an ordinary pin.
	bump(func(s *state.Store) {
		s.Rooms[rid].IsServerNotice = false
		s.PinnedMessages[rid] = []state.PinnedMessage{{EventID: "$n1", Body: "Limit reached", ServerNotice: notice, Resolved: true, Preview: state.MessagePreview{Kind: state.PreviewMessage, Text: "Limit reached"}}}
	})
	if count("id:server-notice-banner") != 0 || count("id:pinned-message-bar") != 1 {
		t.Fatalf("untagged room: banner=%d pinned bar=%d", count("id:server-notice-banner"), count("id:pinned-message-bar"))
	}
}
