// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	paginateRoom      = id.RoomID("!p:example.org")
	paginateNewest    = id.EventID("$newest")
	paginateMiddle    = id.EventID("$middle")
	paginateOldest    = id.EventID("$oldest")
	paginateFirstPage = "t1"
	paginateLastPage  = "t2"
)

// unrenderedTailHomeserver serves /messages as two pages. The first page holds
// a message followed by an older reaction, so its oldest event is one the
// timeline never renders. The second page holds the first message of the room.
type unrenderedTailHomeserver struct {
	// reactionOnly drops the message from the first page.
	reactionOnly bool

	mu    sync.Mutex
	froms []string
}

func (f *unrenderedTailHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodGet || !strings.HasSuffix(r.URL.Path, "/messages") {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
		return
	}
	from := r.URL.Query().Get("from")
	f.mu.Lock()
	f.froms = append(f.froms, from)
	f.mu.Unlock()

	base := time.UnixMilli(1700000000000)
	message := func(eventID id.EventID, age time.Duration) map[string]any {
		return map[string]any{
			"type":             "m.room.message",
			"event_id":         eventID,
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(-age).UnixMilli(),
			"content":          map[string]any{"msgtype": "m.text", "body": string(eventID)},
		}
	}
	var chunk []map[string]any
	end := ""
	switch from {
	case paginateFirstPage:
		chunk = []map[string]any{{
			"type":             "m.reaction",
			"event_id":         "$reaction",
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(-2 * time.Minute).UnixMilli(),
			"content": map[string]any{"m.relates_to": map[string]any{
				"rel_type": "m.annotation", "event_id": paginateNewest, "key": "+1",
			}},
		}}
		if !f.reactionOnly {
			chunk = append([]map[string]any{message(paginateMiddle, time.Minute)}, chunk...)
		}
		end = paginateLastPage
	case paginateLastPage:
		chunk = []map[string]any{message(paginateOldest, time.Hour)}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"start": from, "end": end, "chunk": chunk})
}

func (f *unrenderedTailHomeserver) seenFroms() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.froms...)
}

// newUnrenderedTailService opens a room whose local timeline holds one message
// and whose server history continues at paginateFirstPage, and loads that
// message the way EnsureRoomLoaded does.
func newUnrenderedTailService(t *testing.T, hs *unrenderedTailHomeserver) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := db.Room.SetPrevBatch(ctx, paginateRoom, paginateFirstPage); err != nil {
		t.Fatalf("set prev_batch: %v", err)
	}
	rowID, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateNewest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(1700000000000)),
		Content:   json.RawMessage(`{"msgtype":"m.text","body":"newest"}`),
		Unsigned:  json.RawMessage(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store newest event: %v", err)
	}
	if _, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{rowID}); err != nil {
		t.Fatalf("append newest event: %v", err)
	}

	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom}
	})
	resp, err := svc.client.Paginate(ctx, paginateRoom, 0, 50, false)
	if err != nil {
		t.Fatalf("initial paginate: %v", err)
	}
	svc.ingestPagination(paginateRoom, resp)
	if !timelineHas(svc, paginateNewest) {
		t.Fatal("newest message not loaded")
	}
	return svc
}

func timelineHas(svc *Service, eventID id.EventID) bool {
	var found bool
	svc.store.WithRLock(func(st *state.Store) {
		found = st.MessageIndexLocked(paginateRoom, eventID) >= 0
	})
	return found
}

// Each history request must continue below every event already fetched, not
// below the oldest rendered message.
func TestPaginateOlderPassesUnrenderedTail(t *testing.T) {
	hs := &unrenderedTailHomeserver{}
	svc := newUnrenderedTailService(t, hs)

	for range 3 {
		if err := svc.PaginateOlder(context.Background(), paginateRoom); err != nil {
			t.Fatalf("PaginateOlder: %v", err)
		}
	}
	if !timelineHas(svc, paginateMiddle) || !timelineHas(svc, paginateOldest) {
		t.Fatalf("history not fully loaded after 3 PaginateOlder calls; /messages from tokens: %q, want %q", hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

// The chat list asks for older history once per new earliest row, so a single
// call must keep going until an older message is rendered.
func TestPaginateOlderContinuesPastUnrenderedPage(t *testing.T) {
	hs := &unrenderedTailHomeserver{reactionOnly: true}
	svc := newUnrenderedTailService(t, hs)

	if err := svc.PaginateOlder(context.Background(), paginateRoom); err != nil {
		t.Fatalf("PaginateOlder: %v", err)
	}
	if !timelineHas(svc, paginateOldest) {
		t.Fatalf("oldest message not loaded after one PaginateOlder call; /messages from tokens: %q, want %q", hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

func TestLoadMessageContextPassesUnrenderedTail(t *testing.T) {
	hs := &unrenderedTailHomeserver{}
	svc := newUnrenderedTailService(t, hs)

	if !svc.LoadMessageContext(context.Background(), paginateRoom, paginateOldest) {
		t.Fatalf("LoadMessageContext did not reach %s; /messages from tokens: %q, want %q", paginateOldest, hs.seenFroms(), []string{paginateFirstPage, paginateLastPage})
	}
}

// Even after server history is complete (PrevBatch == "end"), local DB events
// above the loaded in-memory window must still paginate, and room metadata
// refreshes from sync must not overwrite HistoryStart or LoadingOlder.
func TestPaginateOlderReadsLocalDBWhenPrevBatchComplete(t *testing.T) {
	hs := &unrenderedTailHomeserver{}
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	db := svc.client.DB
	if err := db.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	if err := db.Room.SetPrevBatch(ctx, paginateRoom, database.PrevBatchPaginationComplete); err != nil {
		t.Fatalf("set prev_batch: %v", err)
	}
	base := time.UnixMilli(1700000000000)
	oldRow, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateOldest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(base.Add(-time.Hour)),
		Content:   json.RawMessage(`{"msgtype":"m.text","body":"oldest"}`),
		Unsigned:  json.RawMessage(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store oldest event: %v", err)
	}
	newRow, err := db.Event.Upsert(ctx, &database.Event{
		RoomID:    paginateRoom,
		ID:        paginateNewest,
		Sender:    "@bob:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(base),
		Content:   json.RawMessage(`{"msgtype":"m.text","body":"newest"}`),
		Unsigned:  json.RawMessage(`{}`),
		Reactions: map[string]int{},
	})
	if err != nil {
		t.Fatalf("store newest event: %v", err)
	}
	tuples, err := db.Timeline.Append(ctx, paginateRoom, []database.EventRowID{oldRow, newRow})
	if err != nil {
		t.Fatalf("append timeline: %v", err)
	}

	dbRoom, err := db.Room.Get(ctx, paginateRoom)
	if err != nil || dbRoom == nil {
		t.Fatalf("get db room: %v", err)
	}
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		// Simulate initial sync delivering room meta (PrevBatch="end") and only the newest event.
		r := svc.convertRoom(dbRoom, nil)
		if r.HistoryStart != state.HistoryUnknown {
			t.Fatalf("convertRoom HistoryStart = %v, want HistoryUnknown", r.HistoryStart)
		}
		r.LoadingOlder = true
		// Subsequent sync refresh must preserve HistoryStart and LoadingOlder.
		r = svc.convertRoom(dbRoom, r)
		if r.HistoryStart != state.HistoryUnknown || !r.LoadingOlder {
			t.Fatalf("convertRoom lost pagination state: HistoryStart=%v LoadingOlder=%v", r.HistoryStart, r.LoadingOlder)
		}
		r.LoadingOlder = false
		st.Rooms[paginateRoom] = r
		st.UpsertMessageLocked(paginateRoom, &state.Message{
			EventID:       paginateNewest,
			RoomID:        paginateRoom,
			TimelineRowID: tuples[1].Timeline,
			Timestamp:     base,
			Body:          "newest",
		})
	})

	if err := svc.PaginateOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("first PaginateOlder: %v", err)
	}
	if !timelineHas(svc, paginateOldest) {
		t.Fatalf("expected %s to load from local DB despite PrevBatch=end", paginateOldest)
	}
	if err := svc.PaginateOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("second PaginateOlder: %v", err)
	}
	var hsState state.HistoryStart
	svc.store.WithRLock(func(st *state.Store) {
		hsState = st.Rooms[paginateRoom].HistoryStart
	})
	if hsState != state.HistoryReached {
		t.Fatalf("HistoryStart after exhausting local DB = %v, want HistoryReached", hsState)
	}
	if froms := hs.seenFroms(); len(froms) != 0 {
		t.Fatalf("expected 0 /messages requests when PrevBatch=end, got %q", froms)
	}
}

func TestTrimTimelineHeadResetsHistoryStart(t *testing.T) {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Rooms[paginateRoom] = &state.Room{
			ID:           paginateRoom,
			HistoryStart: state.HistoryReached,
		}
		for i := 0; i < 5; i++ {
			s.Timelines[paginateRoom] = append(s.Timelines[paginateRoom], &state.Message{
				EventID: id.EventID("$m" + string(rune('0'+i))),
				RoomID:  paginateRoom,
			})
		}
		trimTimelineHeadLocked(s, paginateRoom, 3)
		if got := len(s.Timelines[paginateRoom]); got != 3 {
			t.Fatalf("trimmed len = %d, want 3", got)
		}
		if got := s.Rooms[paginateRoom].HistoryStart; got != state.HistoryMore {
			t.Fatalf("HistoryStart after trim = %v, want HistoryMore", got)
		}
	})
}
