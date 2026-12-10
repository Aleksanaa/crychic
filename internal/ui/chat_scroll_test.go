// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

			a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	if raw := app.Query("text:" + mxc); len(raw) != 0 {
		t.Fatalf("custom reaction must not render raw mxc URI string")
	}
	if cnt := app.Find("label:Custom reaction 4 >> text:/^4$/"); cnt.Frame.Size.Width <= 0 {
		t.Fatalf("expected custom reaction count '4' to render")
	}
	if std := app.Find("label:Reaction 👍 2 >> text:👍"); std.Frame.Size.Width <= 0 {
		t.Fatalf("expected standard emoji reaction '👍' to render")
	}
	if stdCnt := app.Find("label:Reaction 👍 2 >> text:/^2$/"); stdCnt.Frame.Size.Width <= 0 {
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
	longCnt := app.Find("label:Reaction " + longKey + " 7 >> text:/^7$/")
	longCntWin := longCnt.WindowFrame()
	if longCntWin.Size.Width <= 0 || longCntWin.Origin.X+longCntWin.Size.Width > longWin.Origin.X+longWin.Size.Width {
		t.Fatalf("expected long reaction count to remain visible inside pill: count=%+v pill=%+v", longCntWin, longWin)
	}

	// Narrow viewport: long reaction pill must shrink to stay inside the chat pane and never elevate its height.
	narrowA := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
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
