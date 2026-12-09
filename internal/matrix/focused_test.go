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

type focusedContextHomeserver struct {
	mu           sync.Mutex
	contextCalls int
	messageCalls []string
}

func (f *focusedContextHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	base := time.UnixMilli(1700000000000)
	msg := func(eventID id.EventID, offsetSec int, body string) map[string]any {
		return map[string]any{
			"type":             "m.room.message",
			"event_id":         eventID,
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(time.Duration(offsetSec) * time.Second).UnixMilli(),
			"content":          map[string]any{"msgtype": "m.text", "body": body},
		}
	}

	if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/context/") {
		f.mu.Lock()
		f.contextCalls++
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"start": "b_tok_1",
			"end":   "f_tok_1",
			// Matrix /context returns events_before in reverse chronological order.
			"events_before": []map[string]any{
				msg("$m4", 4, "msg 4"),
				msg("$m3", 3, "msg 3"),
			},
			"event": msg("$m5", 5, "msg 5"),
			"events_after": []map[string]any{
				msg("$m6", 6, "msg 6"),
				msg("$m7", 7, "msg 7"),
			},
		})
		return
	}

	if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/messages") {
		dir := r.URL.Query().Get("dir")
		from := r.URL.Query().Get("from")
		f.mu.Lock()
		f.messageCalls = append(f.messageCalls, dir+":"+from)
		f.mu.Unlock()

		switch dir + ":" + from {
		case "b:b_tok_1":
			// DirectionBackward returns newest first.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"start": from,
				"end":   "",
				"chunk": []map[string]any{
					msg("$m2", 2, "msg 2"),
					msg("$m1", 1, "msg 1"),
				},
			})
		case "f:f_tok_1":
			// DirectionForward returns oldest first; $m9 overlaps with live timeline.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"start": from,
				"end":   "f_tok_2",
				"chunk": []map[string]any{
					msg("$m8", 8, "msg 8"),
					msg("$m9", 9, "msg 9"),
				},
			})
		default:
			_ = json.NewEncoder(w).Encode(map[string]any{"start": from, "end": "", "chunk": []map[string]any{}})
		}
		return
	}

	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
}

func newFocusedTestService(t *testing.T, hs http.Handler) *Service {
	t.Helper()
	svc := newHicliTestService(t, hs)
	ctx := context.Background()
	if err := svc.client.DB.Room.CreateRow(ctx, paginateRoom); err != nil {
		t.Fatalf("create room: %v", err)
	}
	base := time.UnixMilli(1700000000000)
	svc.store.WithLock(func(st *state.Store) {
		st.Account.UserID = inviteSelf
		st.Rooms[paginateRoom] = &state.Room{ID: paginateRoom}
		st.Timelines[paginateRoom] = []*state.Message{
			{EventID: "$m9", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base.Add(9 * time.Second), Body: "msg 9 live"},
			{EventID: "$m10", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base.Add(10 * time.Second), Body: "msg 10 live"},
		}
	})
	return svc
}

func focusedEventIDs(svc *Service) []id.EventID {
	var out []id.EventID
	svc.store.WithRLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[paginateRoom]; ft != nil {
			for _, m := range ft.Messages {
				out = append(out, m.EventID)
			}
		}
	})
	return out
}

func TestFocusMessageLoadsContextAndPaginatesBothDirections(t *testing.T) {
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	resolved, ok := svc.FocusMessage(ctx, paginateRoom, "$m5")
	if !ok || resolved != "$m5" {
		t.Fatalf("FocusMessage = (%q, %v), want ($m5, true)", resolved, ok)
	}

	wantInitial := []id.EventID{"$m3", "$m4", "$m5", "$m6", "$m7"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantInitial), ",") {
		t.Fatalf("focused messages = %v, want %v", got, wantInitial)
	}

	// Live timeline must remain untouched.
	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[paginateRoom]) != 2 {
			t.Fatalf("live timeline len = %d, want 2", len(st.Timelines[paginateRoom]))
		}
		ft := st.FocusedTimelines[paginateRoom]
		if ft.HistoryStart != state.HistoryMore || ft.HistoryEnd != state.HistoryMore {
			t.Fatalf("focused history bounds = (%v, %v), want (More, More)", ft.HistoryStart, ft.HistoryEnd)
		}
	})

	if err := svc.PaginateFocusedOlder(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedOlder: %v", err)
	}
	wantAfterOlder := []id.EventID{"$m1", "$m2", "$m3", "$m4", "$m5", "$m6", "$m7"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantAfterOlder), ",") {
		t.Fatalf("focused after older = %v, want %v", got, wantAfterOlder)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if got := st.FocusedTimelines[paginateRoom].HistoryStart; got != state.HistoryReached {
			t.Fatalf("HistoryStart after empty end token = %v, want HistoryReached", got)
		}
	})

	if err := svc.PaginateFocusedNewer(ctx, paginateRoom); err != nil {
		t.Fatalf("PaginateFocusedNewer: %v", err)
	}
	// Bridging onto live appends $m8, then splices cloned $m9 and $m10 from live.
	wantAfterNewer := []id.EventID{"$m1", "$m2", "$m3", "$m4", "$m5", "$m6", "$m7", "$m8", "$m9", "$m10"}
	if got := focusedEventIDs(svc); strings.Join(eventIDStrings(got), ",") != strings.Join(eventIDStrings(wantAfterNewer), ",") {
		t.Fatalf("focused after newer = %v, want %v", got, wantAfterNewer)
	}
	svc.store.WithRLock(func(st *state.Store) {
		ft := st.FocusedTimelines[paginateRoom]
		if ft.HistoryEnd != state.HistoryReached || ft.EndToken != "" {
			t.Fatalf("HistoryEnd=%v EndToken=%q after reaching live, want (HistoryReached, empty)", ft.HistoryEnd, ft.EndToken)
		}
		if ft.Messages[len(ft.Messages)-1] == st.Timelines[paginateRoom][1] {
			t.Fatal("focused and live slices must not share *state.Message pointers")
		}
	})
}

func TestFocusMessageInLiveClearsFocusedAndSkipsContext(t *testing.T) {
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if _, ok := svc.FocusMessage(ctx, paginateRoom, "$m5"); !ok {
		t.Fatal("initial FocusMessage failed")
	}
	resolved, ok := svc.FocusMessage(ctx, paginateRoom, "$m10")
	if !ok || resolved != "$m10" {
		t.Fatalf("FocusMessage on live event = (%q, %v), want ($m10, true)", resolved, ok)
	}
	hs.mu.Lock()
	calls := hs.contextCalls
	hs.mu.Unlock()
	if calls != 1 {
		t.Fatalf("contextCalls = %d, want 1 (live event should not hit /context)", calls)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.FocusedTimelines[paginateRoom] != nil {
			t.Fatal("expected FocusedTimeline to be cleared when targeting a live event")
		}
	})
}

func TestFocusMessageCancelledDoesNotInstallFocusedTimeline(t *testing.T) {
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, ok := svc.FocusMessage(ctx, paginateRoom, "$m5"); ok {
		t.Fatal("expected cancelled FocusMessage to return false")
	}
	svc.store.WithRLock(func(st *state.Store) {
		if st.FocusedTimelines[paginateRoom] != nil {
			t.Fatal("cancelled FocusMessage must not install a FocusedTimeline")
		}
	})
}

func TestFocusedTimelineDecryptionAndReactionIsolation(t *testing.T) {
	hs := &focusedContextHomeserver{}
	svc := newFocusedTestService(t, hs)

	base := time.UnixMilli(1700000000000)
	svc.store.WithLock(func(st *state.Store) {
		st.SetFocusedTimelineLocked(paginateRoom, &state.FocusedTimeline{
			TargetEventID: "$enc1",
			Messages: []*state.Message{
				{EventID: "$enc1", RoomID: paginateRoom, Sender: "@bob:example.org", Timestamp: base, DecryptionError: "missing key"},
			},
			HistoryStart: state.HistoryReached,
			HistoryEnd:   state.HistoryMore,
		})
	})

	svc.ingestDecryptedEvent(paginateRoom, &database.Event{
		RoomID:        paginateRoom,
		ID:            "$enc1",
		Sender:        "@bob:example.org",
		Type:          "m.room.encrypted",
		DecryptedType: "m.room.message",
		Decrypted:     json.RawMessage(`{"msgtype":"m.text","body":"decrypted secret"}`),
		Timestamp:     jsontime.UM(base),
		TimelineRowID: 0,
	})

	svc.store.WithLock(func(st *state.Store) {
		applyLocalReactionDeltaLocked(st, paginateRoom, "$enc1", "👍", "$react1", 1)
	})

	svc.store.WithRLock(func(st *state.Store) {
		if len(st.Timelines[paginateRoom]) != 2 {
			t.Fatalf("decrypted detached event polluted live timeline: len=%d, want 2", len(st.Timelines[paginateRoom]))
		}
		ft := st.FocusedTimelines[paginateRoom]
		if ft == nil || len(ft.Messages) != 1 {
			t.Fatalf("unexpected focused timeline: %+v", ft)
		}
		if ft.Messages[0].Body != "decrypted secret" || ft.Messages[0].DecryptionError != "" {
			t.Fatalf("focused message not updated after decryption: %+v", ft.Messages[0])
		}
		if len(ft.Messages[0].Reactions) != 1 || ft.Messages[0].Reactions[0].Key != "👍" {
			t.Fatalf("focused message reaction missing: %+v", ft.Messages[0].Reactions)
		}
	})
}

func eventIDStrings(ids []id.EventID) []string {
	out := make([]string, len(ids))
	for i, eid := range ids {
		out[i] = string(eid)
	}
	return out
}
