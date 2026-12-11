// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestReadPositionsDBRoundTrip(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "matrix.db")
	db, err := sqlite.Open("file:" + dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := ensureReadPositionSchema(ctx, db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	rid1 := id.RoomID("!r1:example.org")
	rid2 := id.RoomID("!r2:example.org")
	ts1 := time.UnixMilli(1700000001000)
	ts2 := time.UnixMilli(1700000002000)

	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1", Timestamp: ts1}); err != nil {
		t.Fatalf("save rid1: %v", err)
	}
	if err := saveReadPositionDB(ctx, db, rid2, state.ReadPosition{EventID: "$ev2", Timestamp: ts2, ScrollAnchorID: "$old2", ScrollAnchorOffset: 18.5}); err != nil {
		t.Fatalf("save rid2: %v", err)
	}
	// Upsert rid1 to a newer event with a scroll anchor and pixel offset.
	ts1New := time.UnixMilli(1700000005000)
	if err := saveReadPositionDB(ctx, db, rid1, state.ReadPosition{EventID: "$ev1b", Timestamp: ts1New, ScrollAnchorID: "$anchor1", ScrollAnchorOffset: 42.25}); err != nil {
		t.Fatalf("update rid1: %v", err)
	}

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("loaded %d positions, want 2", len(loaded))
	}
	if loaded[rid1].EventID != "$ev1b" || loaded[rid1].Timestamp.UnixMilli() != ts1New.UnixMilli() || loaded[rid1].ScrollAnchorID != "$anchor1" || loaded[rid1].ScrollAnchorOffset != 42.25 {
		t.Fatalf("rid1 = %+v, want $ev1b @ %v anchor $anchor1 offset 42.25", loaded[rid1], ts1New)
	}
	if loaded[rid2].EventID != "$ev2" || loaded[rid2].Timestamp.UnixMilli() != ts2.UnixMilli() || loaded[rid2].ScrollAnchorID != "$old2" || loaded[rid2].ScrollAnchorOffset != 18.5 {
		t.Fatalf("rid2 = %+v, want $ev2 @ %v anchor $old2 offset 18.5", loaded[rid2], ts2)
	}

	if err := clearReadPositionsDB(ctx, db); err != nil {
		t.Fatalf("clear: %v", err)
	}
	loaded, err = loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load after clear: %v", err)
	}
	if len(loaded) != 0 {
		t.Fatalf("expected 0 positions after clear, got %d", len(loaded))
	}
}

func TestEarliestTimelineRowIDIncludesNegative(t *testing.T) {
	msgs := []*state.Message{
		{EventID: "$a", TimelineRowID: -42},
		{EventID: "$b", TimelineRowID: -5},
		{EventID: "$c", TimelineRowID: 0},
		{EventID: "$d", TimelineRowID: 10},
	}
	got, ok := earliestTimelineRowID(msgs)
	if !ok || got != -42 {
		t.Fatalf("earliestTimelineRowID = (%d, %v), want (-42, true)", got, ok)
	}
	if _, ok := earliestTimelineRowID([]*state.Message{{EventID: "$p", TimelineRowID: 0}}); ok {
		t.Fatal("expected ok=false when only zero TimelineRowIDs are present")
	}
}

func TestServiceQueueAndFlushReadPositions(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "matrix.db")
	db, err := sqlite.Open("file:" + dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = db.Close() }()

	ctx := context.Background()
	if err := ensureReadPositionSchema(ctx, db); err != nil {
		t.Fatalf("ensure schema: %v", err)
	}

	svc := &Service{sqlDB: db, readSaveDebounce: time.Hour}
	r1 := id.RoomID("!r1:example.org")
	r2 := id.RoomID("!r2:example.org")
	ts := time.UnixMilli(1700000009000)

	// Debounced write stays queued until flushed, coalescing newer values.
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$old", Timestamp: ts}, false)
	svc.QueueReadPosition(r1, state.ReadPosition{EventID: "$new", Timestamp: ts, ScrollAnchorID: "$a1", ScrollAnchorOffset: 12.5}, false)
	svc.QueueReadPosition(r2, state.ReadPosition{EventID: "$e2", Timestamp: ts}, false)
	svc.FlushReadPositions()

	loaded, err := loadReadPositionsDB(ctx, db)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got := loaded[r1]; got.EventID != "$new" || got.ScrollAnchorID != "$a1" || got.ScrollAnchorOffset != 12.5 {
		t.Fatalf("r1 = %+v, want $new with anchor $a1 @ 12.5", got)
	}
	if got := loaded[r2]; got.EventID != "$e2" {
		t.Fatalf("r2 = %+v, want $e2", got)
	}
}

func TestMarkReadUsesConfiguredReceiptType(t *testing.T) {
	if got := (&Service{}).readReceiptType(); got != event.ReceiptTypeRead {
		t.Fatalf("nil prefs readReceiptType = %q, want %q", got, event.ReceiptTypeRead)
	}

	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "matrix.db")
	sqlDB, err := sqlite.Open("file:" + dbPath)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	defer func() { _ = sqlDB.Close() }()

	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatalf("wrap dbutil: %v", err)
	}
	hicliDB := database.New(rawDB)
	if err := hicliDB.Upgrade(ctx); err != nil {
		t.Fatalf("upgrade hicli db: %v", err)
	}

	const roomID = id.RoomID("!priv:example.org")
	const eventID = id.EventID("$evt1")
	if err := hicliDB.Room.CreateRow(ctx, roomID); err != nil {
		t.Fatalf("create room row: %v", err)
	}

	reqs := make(chan map[string]string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]string
		_ = json.Unmarshal(body, &payload)
		reqs <- payload
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}

	ps := config.NewPrefsStore("", config.DefaultPreferences())
	svc := &Service{
		prefs:        ps,
		sentReceipts: make(map[receiptKey]id.EventID),
		client: &hicli.HiClient{
			Client:  cli,
			DB:      hicliDB,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}

	// Default preference sends public m.read receipt.
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		if got["m.read"] != string(eventID) || got["m.read.private"] != "" || got["m.fully_read"] != string(eventID) {
			t.Fatalf("public read markers = %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for public read marker request")
	}

	// Enabling private read receipts switches to m.read.private.
	ps.Save(func(p *config.Preferences) { p.PrivateReadReceipts = true })
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		if got["m.read.private"] != string(eventID) || got["m.read"] != "" || got["m.fully_read"] != string(eventID) {
			t.Fatalf("private read markers = %v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for private read marker request")
	}

	// Re-entering an already read room sends nothing.
	svc.MarkRead(ctx, roomID, eventID)
	select {
	case got := <-reqs:
		t.Fatalf("repeated receipt sent again: %v", got)
	case <-time.After(300 * time.Millisecond):
	}
}

func TestApplyReceiptsLockedHandlesPrivateReceipts(t *testing.T) {
	const roomID = id.RoomID("!room:example.org")
	const ownUser = id.UserID("@me:example.org")
	const otherUser = id.UserID("@alice:example.org")
	const evtID = id.EventID("$m1")

	st := state.NewStore()
	st.Account.UserID = ownUser
	st.Timelines[roomID] = []*state.Message{{EventID: evtID, Sender: otherUser, Body: "hi"}}

	svc := &Service{memberNames: make(map[id.RoomID]map[id.UserID]memberMeta)}
	svc.applyReceiptsLocked(st, roomID, map[id.EventID][]*database.Receipt{
		evtID: {
			{UserID: ownUser, EventID: evtID, ReceiptType: event.ReceiptTypeReadPrivate, Timestamp: jsontime.UnixMilliNow()},
			{UserID: otherUser, EventID: evtID, ReceiptType: event.ReceiptTypeRead, Timestamp: jsontime.UnixMilliNow()},
		},
	})

	receipts := st.Timelines[roomID][0].Receipts
	if len(receipts) != 1 || receipts[0].UserID != otherUser {
		t.Fatalf("timeline receipts = %+v, want only %s", receipts, otherUser)
	}
}

func TestSetTypingRespectsPrivacyPreference(t *testing.T) {
	type typingReq struct {
		Typing  bool  `json:"typing"`
		Timeout int64 `json:"timeout"`
	}

	reqs := make(chan typingReq, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var req typingReq
		_ = json.Unmarshal(body, &req)
		reqs <- req
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "{}")
	}))
	t.Cleanup(srv.Close)

	cli, err := mautrix.NewClient(srv.URL, "@me:example.org", "token")
	if err != nil {
		t.Fatal(err)
	}

	const roomID = id.RoomID("!typing:example.org")
	ctx := context.Background()

	// When disabled from the start, neither typing=true nor typing=false sends a request.
	disabledPrefs := config.DefaultPreferences()
	disabledPrefs.DisableTypingNotifications = true
	psDisabled := config.NewPrefsStore("", disabledPrefs)
	svcDisabled := &Service{
		client: &hicli.HiClient{
			Client:  cli,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}
	svcDisabled.SetPrefsStore(psDisabled)
	svcDisabled.SetTyping(ctx, roomID, true)
	svcDisabled.SetTyping(ctx, roomID, false)
	select {
	case got := <-reqs:
		t.Fatalf("unexpected typing request while disabled: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}

	// When enabled, SetTyping(true) sends typing=true; disabling while active clears it once,
	// and subsequent SetTyping calls send nothing.
	ps := config.NewPrefsStore("", config.DefaultPreferences())
	svc := &Service{
		client: &hicli.HiClient{
			Client:  cli,
			Account: &database.Account{UserID: "@me:example.org"},
		},
	}
	svc.SetPrefsStore(ps)

	svc.SetTyping(ctx, roomID, true)
	select {
	case got := <-reqs:
		if !got.Typing || got.Timeout != int64(typingTimeout/time.Millisecond) {
			t.Fatalf("typing start = %+v, want typing=true timeout=%d", got, typingTimeout/time.Millisecond)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for typing=true request")
	}

	ps.Save(func(p *config.Preferences) { p.DisableTypingNotifications = true })
	select {
	case got := <-reqs:
		if got.Typing {
			t.Fatalf("expected typing=false when disabling active typing, got %+v", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for typing=false cleanup request")
	}

	svc.SetTyping(ctx, roomID, true)
	svc.SetTyping(ctx, roomID, false)
	select {
	case got := <-reqs:
		t.Fatalf("unexpected typing request after disabling: %+v", got)
	case <-time.After(100 * time.Millisecond):
	}
}
