// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestChatViewAsyncAnchorRestoreWithCollapsedStatusGroupStaysAligned(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 11, 50, 0, 0, time.UTC)
	rid := id.RoomID("!collapsed-anchor:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		// Initially only the latest message is loaded; saved anchor "$target" is older.
		s.Timelines[rid] = []*state.Message{
			{EventID: "$latest", RoomID: rid, Sender: "@alice:example.org", SenderName: "Alice", SenderAbbr: "A", Timestamp: t0.Add(10 * time.Minute), Body: "latest"},
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$latest",
			Timestamp:          t0.Add(10 * time.Minute),
			ScrollAnchorID:     "$target",
			ScrollAnchorOffset: 6,
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
		if target != "$target" {
			return false
		}
		st.WithLock(func(s *state.Store) {
			// Prepend 4 consecutive status events (collapses 4 -> 1, delta K=3)
			// followed by a multi-message group containing "$target".
			loaded := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$s4", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
				{EventID: "$target", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute), Body: "HTMX"},
				{EventID: "$g1", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute + time.Second), Body: "compact follow-up"},
				{EventID: "$g2", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil", SenderAbbr: "N", Timestamp: t0.Add(2 * time.Minute), Body: "next sender"},
			}
			// Add enough trailing messages so content exceeds the 600pt viewport and scrolling to row 1 does not clamp to 0.
			for i := 0; i < 20; i++ {
				loaded = append(loaded, &state.Message{
					EventID:    id.EventID(fmt.Sprintf("$tail%d", i)),
					RoomID:     roomID,
					Sender:     "@carol:example.org",
					SenderName: "Carol",
					SenderAbbr: "C",
					Timestamp:  t0.Add(time.Duration(3+i) * 3 * time.Minute),
					Body:       fmt.Sprintf("tail %d", i),
				})
			}
			s.Timelines[roomID] = append(loaded, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return true
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.rev = core.NewSignal(cx, uint64(0))
		a.selectedRoom = core.NewSignal(cx, rid)
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
		cx.Effect(func() {
			cv.SyncFromStore(cx)
		})
		return core.View{}
	}, nsgotest.Size(800, 600))

	// Advance until async loader finishes and posts back to UI thread.
	deadline := time.Now().Add(2 * time.Second)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !cv.IsRestored() {
		t.Fatal("expected chatView to finish async anchor restore")
	}

	// Compiled model must have 25 rows: [status-group($s1..$s4), $target, $g1(compact), $g2, 20 tails, $latest].
	cv.mu.Lock()
	rowCount := cv.model.Len()
	cv.mu.Unlock()
	if rowCount != 25 {
		t.Fatalf("compiled model rows = %d, want 25 (4 status collapsed to 1 + 24 msgs)", rowCount)
	}

	// TopPosition must land on row 1 ($target), NOT row 4 (raw index offset by K=3).
	idx, evID, _, ok := cv.TopPosition()
	if !ok || idx != 1 || evID != "$target" {
		t.Fatalf("TopPosition() = (%d, %q, ok=%v), want (1, $target, true)", idx, evID, ok)
	}

	// Leading groups published to UI must match compiled model exactly:
	// 1 status group (HasAvatar=false) + aleksana [2 rows] + Nil [1 row].
	groups := cv.groupsSig.GetUntracked()
	wantPrefix := []chatGroupItem{
		{Key: "status-group:$s1", HasAvatar: false},
		{Key: "$target", HasAvatar: true},
		{Key: "$g2", HasAvatar: true},
	}
	if len(groups) < len(wantPrefix) || !slices.Equal(groups[:len(wantPrefix)], wantPrefix) {
		t.Fatalf("groupsSig prefix = %+v, want %+v", groups, wantPrefix)
	}
	if keys := cv.groupSlots["$target"].rowKeysSig.GetUntracked(); !slices.Equal(keys, []string{"$target", "$g1"}) {
		t.Fatalf("$target group rows = %v, want [$target $g1]", keys)
	}
	if head := cv.groupSlots["$target"].headSig.GetUntracked(); head.Sender != "@aleksana:example.org" || head.Abbr != "a" {
		t.Fatalf("$target head snapshot = %+v, want aleksana", head)
	}
	if snap := cv.rowSlots["$g1"].sig.GetUntracked(); !snap.Compact || snap.Msg == nil || snap.Msg.Body != "compact follow-up" {
		t.Fatalf("$g1 snapshot = %+v, want compact follow-up", snap)
	}
}

func TestChatViewFineGrainedRowSignalsIsolateSingleRowUpdate(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!finegrain:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Fine"}
		for i := 0; i < 6; i++ {
			s.UpsertMessageLocked(rid, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$m%d", i)),
				RoomID:     rid,
				Sender:     id.UserID(fmt.Sprintf("@u%d:example.org", i)),
				SenderName: fmt.Sprintf("User%d", i),
				Timestamp:  t0.Add(time.Duration(i) * time.Minute),
				Body:       fmt.Sprintf("body %d", i),
			})
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m5", Timestamp: t0.Add(5 * time.Minute)}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	runs := make(map[string]int)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.rev = core.NewSignal(cx, uint64(0))
		a.selectedRoom = core.NewSignal(cx, rid)
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
		cx.Effect(func() {
			cv.SyncFromStore(cx)
		})
		return core.View{
			Children: []core.Node{
				core.Each(
					func() []chatGroupItem { return cv.groupsSig.Get() },
					func(g chatGroupItem) string { return g.Key },
					func(groupCx *core.Scope, item func() chatGroupItem, _ func() int) core.Node {
						slot := cv.BindGroupSlot(groupCx, item().Key)
						return core.View{
							Children: []core.Node{
								core.Each(
									func() []string { return slot.rowKeysSig.Get() },
									func(k string) string { return k },
									func(rowCx *core.Scope, keyFn func() string, _ func() int) core.Node {
										rkey := keyFn()
										rslot := cv.BindRowSlot(rowCx, rkey)
										return core.Text{
											ContentFunc: func() string {
												runs[rkey]++
												snap := rslot.sig.Get()
												if snap.Msg != nil {
													return snap.Msg.Body
												}
												return ""
											},
										}
									},
								),
							},
						}
					},
				),
			},
		}
	}, nsgotest.Size(800, 600))
	app.Advance(0)

	before := make(map[string]int, len(runs))
	for k, c := range runs {
		before[k] = c
	}

	// Mutate ONLY $m2 in place (just like matrix/state reaction & edit updates do) and bump TimelineRev.
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid][2].Body = "edited body 2"
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)

	if runs["$m2"] <= before["$m2"] {
		t.Fatalf("expected $m2 binding to re-run on edit, before=%d after=%d", before["$m2"], runs["$m2"])
	}
	for i := 0; i < 6; i++ {
		k := fmt.Sprintf("$m%d", i)
		if k == "$m2" {
			continue
		}
		if runs[k] != before[k] {
			t.Fatalf("untouched sibling row %s re-ran on $m2 edit: before=%d after=%d", k, before[k], runs[k])
		}
	}

	// Unrelated App.rev update (e.g. typing indicator in another room) must trigger 0 row updates.
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	for i := 0; i < 6; i++ {
		k := fmt.Sprintf("$m%d", i)
		want := before[k]
		if k == "$m2" {
			want = runs["$m2"]
		}
		if runs[k] != want {
			t.Fatalf("unrelated rev bump re-ran row %s: got %d want %d", k, runs[k], want)
		}
	}
}

func TestChatViewUnreadAutoFollowMapsLastReadThroughCollapsedStatusGroup(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!unread-collapsed:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Unread"}
		// 5 consecutive status events (collapses 5 -> 1 row at index 0), followed by $read (row 1),
		// then 10 unread messages ($u0..$u9 -> rows 2..11).
		msgs := []*state.Message{
			{EventID: "$s1", RoomID: rid, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
			{EventID: "$s2", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
			{EventID: "$s3", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
			{EventID: "$s4", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			{EventID: "$s5", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(4 * time.Second), IsStatus: true, StatusKind: state.StatusRoomNameChanged},
			{EventID: "$read", RoomID: rid, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(time.Minute), Body: "last read"},
		}
		for i := 0; i < 10; i++ {
			msgs = append(msgs, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$u%d", i)),
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Timestamp:  t0.Add(time.Duration(2+i) * time.Minute),
				Body:       fmt.Sprintf("unread %d", i),
			})
		}
		s.Timelines[rid] = msgs
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$read", Timestamp: t0.Add(time.Minute)}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 800, Height: 200}})
	cv.SyncFromStore(nil)

	// $read is at raw index 5, but compiled display index 1, so the unread
	// divider below it is display row 2, not raw index 6.
	cv.mu.Lock()
	gotMode := cv.mode
	gotKey := cv.pin.key
	gotHint := cv.pin.rowHint
	cv.mu.Unlock()
	if gotMode != chatModePinned || gotKey != chatUnreadDividerKey || gotHint != 2 {
		t.Fatalf("after >=8 unread restore: mode=%d key=%q hint=%d, want (Pinned, %s, 2)", gotMode, gotKey, gotHint, chatUnreadDividerKey)
	}
	if cv.IsFollowingBottom() {
		t.Fatal("expected IsFollowingBottom()=false after >=8 unread restore")
	}

	// Verify that real EventID is also used when TopPosition lands on the collapsed status group.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 800, Height: 2000},
		Size:        core.Size{Width: 800, Height: 200},
	})
	idx, evID, _, ok := cv.TopPosition()
	if !ok || idx != 0 || evID != "$s1" {
		t.Fatalf("TopPosition at top status group = (%d, %q, ok=%v), want (0, $s1, true) with real Matrix EventID", idx, evID, ok)
	}
}

func TestChatViewAnimatedJumpStateMachineAndPageScroll(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!sm:example.org")
	raw := make([]*state.Message, 80)
	for i := range raw {
		raw[i] = &state.Message{
			EventID:   id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:    rid,
			Sender:    "@alice:example.org",
			Timestamp: t0.Add(time.Duration(i) * 5 * time.Minute),
			Body:      fmt.Sprintf("message %d", i),
		}
	}
	m := buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: raw})
	cv := newChatView(nil)
	cv.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	cv.installModel(m, false)
	cv.mu.Lock()
	cv.restored = true
	cv.mu.Unlock()

	_, contentH, vpH := cv.Metrics()
	maxY := contentH - vpH
	// Start ~1.2 viewports above bottom so ScrollToEnd(animated=true) stays animated.
	startY := maxY - vpH*1.2
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeFreeScroll {
		t.Fatalf("mode = %d, want FreeScroll", cv.Mode())
	}

	cv.ScrollToEnd(true, true)
	if cv.Mode() != chatModeAnimatingJump || !cv.IsFollowingBottom() {
		t.Fatalf("after animated ScrollToEnd: mode=%d follow=%v, want AnimatingJump & true", cv.Mode(), cv.IsFollowingBottom())
	}

	// Mid-animation progress frame stays AnimatingJump.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY + vpH*0.5},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeAnimatingJump {
		t.Fatalf("mid-animation mode = %d, want AnimatingJump", cv.Mode())
	}

	// Reverse wheel scroll interrupts immediately.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: startY + vpH*0.2},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	if cv.Mode() != chatModeFreeScroll || cv.IsFollowingBottom() {
		t.Fatalf("after reverse interrupt: mode=%d follow=%v, want FreeScroll & false", cv.Mode(), cv.IsFollowingBottom())
	}

	// Far jump (> 2 viewports) downgrades to instant Pinned.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.ScrollToEnd(true, true)
	if cv.Mode() == chatModeAnimatingJump {
		t.Fatal("expected >2-viewport ScrollToEnd to downgrade from AnimatingJump to instant")
	}

	// PageUp repeated mid-flight steps from previous target.
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 2000},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	page := vpH * chatPageFraction
	cv.PageScroll(nil, -1)
	cv.mu.Lock()
	t1 := cv.page.toY
	cv.mu.Unlock()
	if math.Abs(float64(t1-(2000-page))) > 0.5 {
		t.Fatalf("first PageScroll target = %.1f, want %.1f", t1, 2000-page)
	}
	cv.OnScroll(nil, core.ScrollEvent{
		Offset:      core.Point{Y: 1850},
		ContentSize: core.Size{Width: 600, Height: contentH},
		Size:        core.Size{Width: 600, Height: vpH},
	})
	cv.PageScroll(nil, -1)
	cv.mu.Lock()
	t2 := cv.page.toY
	cv.mu.Unlock()
	if math.Abs(float64(t2-(2000-2*page))) > 0.5 {
		t.Fatalf("repeated PageScroll target = %.1f, want %.1f", t2, 2000-2*page)
	}
}

func TestChatViewLegacySyntheticAnchorNormalizesAndReadWatermarkUsesRealEventID(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!legacy-anchor:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Legacy"}
		s.Timelines[rid] = []*state.Message{
			{EventID: "$m9", RoomID: rid, Sender: "@a:example.org", Timestamp: t0.Add(time.Hour), Body: "latest"},
		}
		// Legacy persisted anchor using synthetic "status-group:$s1" ID.
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:        "$s1",
			Timestamp:      t0,
			ScrollAnchorID: "status-group:$s1",
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cv := newChatView(a)
	var requestedTarget id.EventID
	cv.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
		requestedTarget = target
		st.WithLock(func(s *state.Store) {
			older := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$s4", RoomID: roomID, Sender: "@a:example.org", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			}
			s.Timelines[roomID] = append(older, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return true
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.scopeMu.Lock()
		a.rootCx = cx
		a.scopeMu.Unlock()
		a.rev = core.NewSignal(cx, uint64(0))
		a.selectedRoom = core.NewSignal(cx, rid)
		cv.BindSignals(cx)
		cv.OnLayout(cx, core.Bounds{Size: core.Size{Width: 800, Height: 600}})
		cx.Effect(func() { cv.SyncFromStore(cx) })
		return core.View{}
	}, nsgotest.Size(800, 600))

	deadline := time.Now().Add(2 * time.Second)
	for !cv.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if requestedTarget != "$s1" {
		t.Fatalf("loadMessageContext target = %q, want normalized real EventID $s1", requestedTarget)
	}

	// Scrolling over a collapsed status group must advance ReadPosition to the real last status event ($s4), never "status-group:$s1".
	st.WithLock(func(s *state.Store) {
		s.Timelines[rid] = s.Timelines[rid][:4] // only the collapsed status group
		s.TimelineRev[rid]++
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	app.Advance(0)
	_, contentH, vpH := cv.Metrics()
	// First event delivers the platform echo of the restore ScrollTo(0); second is user scroll.
	ev := core.ScrollEvent{
		Offset:      core.Point{Y: 0},
		ContentSize: core.Size{Width: 800, Height: contentH},
		Size:        core.Size{Width: 800, Height: vpH},
	}
	cv.OnScroll(nil, ev)
	cv.OnScroll(nil, ev)
	st.WithRLock(func(s *state.Store) {
		if got := s.ReadPositions[rid].EventID; got != "$s4" {
			t.Fatalf("ReadPosition.EventID after viewing status group = %q, want real event $s4", got)
		}
	})
}

func TestChatViewEndToEndAsyncAnchorWithCollapsedStatusGroupAvatarAlignment(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 11, 50, 0, 0, time.UTC)
	rid := id.RoomID("!e2e-collapsed-avatar:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", HistoryStart: state.HistoryReached}
		// Initial 1-message stub while saved scroll anchor ($aleksana0) is older.
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$latest",
				RoomID:     rid,
				Sender:     "@carol:example.org",
				SenderName: "Carol",
				SenderAbbr: "C",
				Timestamp:  t0.Add(2 * time.Hour),
				Body:       "Latest message",
			},
		}
		s.ReadPositions[rid] = state.ReadPosition{
			EventID:            "$latest",
			Timestamp:          t0.Add(2 * time.Hour),
			ScrollAnchorID:     "$aleksana0",
			ScrollAnchorOffset: 0,
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	a.chatView.loadMessageContextFn = func(_ context.Context, roomID id.RoomID, target id.EventID) bool {
		if target != "$aleksana0" {
			return false
		}
		st.WithLock(func(s *state.Store) {
			// 4 consecutive status events collapse 4 -> 1 (K=3 index delta vs raw slice),
			// followed by aleksana (2 compact msgs), Nil Carulia (1 msg), and 20 trailing msgs.
			loaded := []*state.Message{
				{EventID: "$s1", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
				{EventID: "$s2", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
				{EventID: "$s3", RoomID: roomID, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusMemberInvited, StatusTarget: "@nil:example.org", StatusTargetName: "Nil Carulia"},
				{EventID: "$s4", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil Carulia", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
				{EventID: "$aleksana0", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute), Body: "HTMX message one"},
				{EventID: "$aleksana1", RoomID: roomID, Sender: "@aleksana:example.org", SenderName: "aleksana", SenderAbbr: "a", Timestamp: t0.Add(time.Minute + 5*time.Second), Body: "compact follow-up"},
				{EventID: "$nil0", RoomID: roomID, Sender: "@nil:example.org", SenderName: "Nil Carulia", SenderAbbr: "NC", Timestamp: t0.Add(2 * time.Minute), Body: "Nil reply message"},
			}
			for i := 0; i < 20; i++ {
				loaded = append(loaded, &state.Message{
					EventID:    id.EventID(fmt.Sprintf("$c%d", i)),
					RoomID:     roomID,
					Sender:     "@carol:example.org",
					SenderName: "Carol",
					SenderAbbr: "C",
					Timestamp:  t0.Add(time.Duration(5+i*3) * time.Minute),
					Body:       fmt.Sprintf("Carol line %d", i),
				})
			}
			s.Timelines[roomID] = append(loaded, s.Timelines[roomID]...)
			s.TimelineRev[roomID]++
		})
		return true
	}

	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 700))
	deadline := time.Now().Add(2 * time.Second)
	for !a.chatView.IsRestored() && time.Now().Before(deadline) {
		app.Advance(10 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	if !a.chatView.IsRestored() {
		t.Fatal("expected chatView to finish async anchor restore")
	}
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// TopPosition must land on compiled row 1 ($aleksana0), not shifted by K=3.
	idx, evID, _, ok := a.chatView.TopPosition()
	if !ok || idx != 1 || evID != "$aleksana0" {
		t.Fatalf("TopPosition() = (%d, %q, ok=%v), want (1, $aleksana0, true)", idx, evID, ok)
	}

	// Verify sticky avatars sit beside their exact sender names (no K=3 shift, no duplicate avatar).
	scroll := app.Find("id:chat-timeline-scroll")
	for _, want := range []struct {
		key  string
		name string
	}{
		{"$aleksana0", "aleksana"},
		{"$nil0", "Nil Carulia"},
	} {
		nameFrame := app.Find("text:" + want.name).WindowFrame()
		avatarMatches := app.Query("id:sticky-avatar:" + want.key)
		if len(avatarMatches) != 1 {
			t.Fatalf("expected exactly 1 sticky-avatar:%s, got %d", want.key, len(avatarMatches))
		}
		avatarY := avatarMatches[0].WindowFrame().Origin.Y + scroll.StickyShift(avatarMatches[0].ID)
		wantY := nameFrame.Origin.Y + messageAvatarMarginTop
		if math.Abs(float64(avatarY-wantY)) > 2 {
			t.Fatalf("%s avatar at y=%.1f, want beside sender name at %.1f", want.key, avatarY, wantY)
		}
	}

	// Collapsed status group must never spawn a sticky avatar, and no stray '?' fallback avatar may exist.
	if got := app.Query("id:sticky-avatar:status-group:$s1"); len(got) != 0 {
		t.Fatalf("status group unexpectedly mounted a sticky avatar: %d", len(got))
	}
	if stray := app.Query("text:?"); len(stray) != 0 {
		t.Fatalf("unexpected stray '?' fallback avatar rendered in timeline: %d", len(stray))
	}
}

func TestChatViewEndToEndInPlaceEditAndReactionUpdateRenderedRow(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	rid := id.RoomID("!e2e-inplace:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "EditRoom", HistoryStart: state.HistoryReached}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:       "$m0",
				RoomID:        rid,
				Sender:        "@alice:example.org",
				SenderName:    "Alice",
				SenderAbbr:    "A",
				Timestamp:     t0,
				Body:          "initial rich text",
				FormattedBody: "<p><strong>initial rich text</strong></p>",
			},
			{
				EventID:    "$m1",
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				SenderAbbr: "B",
				Timestamp:  t0.Add(time.Minute),
				Body:       "untouched sibling",
			},
		}
		s.ReadPositions[rid] = state.ReadPosition{EventID: "$m1", Timestamp: t0.Add(time.Minute)}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	for i := 0; i < 3; i++ {
		app.Advance(0)
	}
	if n := app.Find("text:untouched sibling"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected sibling message rendered, got %+v", n.Frame)
	}

	// Mutate $m0 in place (edit + reaction) and notify state changed.
	st.WithLock(func(s *state.Store) {
		m0 := s.Timelines[rid][0]
		m0.Body = "edited rich text"
		m0.FormattedBody = "<p><em>edited rich text</em></p>"
		m0.IsEdited = true
		m0.Reactions = []state.Reaction{{Key: "🔥", Count: 3}}
		s.TimelineRev[rid]++
	})
	a.NotifyStateChanged()
	app.Advance(0)
	app.Advance(0)

	if n := app.Find("text:edited rich text"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected in-place edited rich text to render, got %+v", n.Frame)
	}
	if n := app.Find("text:🔥"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected in-place reaction to render, got %+v", n.Frame)
	}
	if n := app.Find("text:untouched sibling"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected untouched sibling to remain rendered, got %+v", n.Frame)
	}
}

func TestChatViewEndToEndStatusGroupAnchorPersistsRealEventIDAcrossRoomSwitch(t *testing.T) {
	t0 := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	roomA := id.RoomID("!e2e-sg-a:example.org")
	roomB := id.RoomID("!e2e-sg-b:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[roomA] = &state.Room{ID: roomA, Name: "Room A", HistoryStart: state.HistoryReached}
		s.Rooms[roomB] = &state.Room{ID: roomB, Name: "Room B", HistoryStart: state.HistoryReached}

		tl := []*state.Message{
			{EventID: "$s1", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0, IsStatus: true, StatusKind: state.StatusRoomCreated},
			{EventID: "$s2", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(time.Second), IsStatus: true, StatusKind: state.StatusEncryptionEnabled},
			{EventID: "$s3", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(2 * time.Second), IsStatus: true, StatusKind: state.StatusTopicChanged},
			{EventID: "$s4", RoomID: roomA, Sender: "@alice:example.org", SenderName: "Alice", Timestamp: t0.Add(3 * time.Second), IsStatus: true, StatusKind: state.StatusRoomNameChanged},
			{EventID: "$s5", RoomID: roomA, Sender: "@bob:example.org", SenderName: "Bob", Timestamp: t0.Add(4 * time.Second), IsStatus: true, StatusKind: state.StatusMemberJoined},
		}
		for i := 0; i < 30; i++ {
			tl = append(tl, &state.Message{
				EventID:    id.EventID(fmt.Sprintf("$a%d", i)),
				RoomID:     roomA,
				Sender:     "@alice:example.org",
				SenderName: "Alice",
				SenderAbbr: "A",
				Timestamp:  t0.Add(time.Duration(2+i*3) * time.Minute),
				Body:       fmt.Sprintf("Room A msg %d", i),
			})
		}
		s.Timelines[roomA] = tl
		s.ReadPositions[roomA] = state.ReadPosition{EventID: "$a29", Timestamp: tl[len(tl)-1].Timestamp}
		s.TimelineRev[roomA] = 1

		s.Timelines[roomB] = []*state.Message{
			{EventID: "$b0", RoomID: roomB, Sender: "@bob:example.org", SenderName: "Bob", SenderAbbr: "B", Timestamp: t0, Body: "Room B msg"},
		}
		s.ReadPositions[roomB] = state.ReadPosition{EventID: "$b0", Timestamp: t0}
		s.TimelineRev[roomB] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(roomA)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1000, 640))
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}

	// Scroll to the very top so the collapsed status group is the top-visible row.
	app.ScrollTo("id:chat-timeline-scroll", core.Point{Y: 0})
	app.Advance(0)
	app.Advance(0)

	// Switch away to Room B: Room A must save real EventID "$s1", never "status-group:$s1".
	a.selectRoom(roomB)
	app.Advance(0)
	var savedAnchor id.EventID
	st.WithRLock(func(s *state.Store) {
		savedAnchor = s.ReadPositions[roomA].ScrollAnchorID
	})
	if savedAnchor != "$s1" {
		t.Fatalf("persisted ScrollAnchorID for status group = %q, want real EventID $s1", savedAnchor)
	}

	// Switch back to Room A: must restore to top with collapsed status group visible.
	a.selectRoom(roomA)
	for i := 0; i < 4; i++ {
		app.Advance(0)
	}
	if n := app.Find("text:5 room updates"); n.Frame.Size.Width <= 0 {
		t.Fatalf("expected restored Room A to show '5 room updates' status group, got %+v", n.Frame)
	}
	idx, evID, _, ok := a.chatView.TopPosition()
	if !ok || idx != 0 || evID != "$s1" {
		t.Fatalf("restored TopPosition() = (%d, %q, ok=%v), want (0, $s1, true)", idx, evID, ok)
	}
}
