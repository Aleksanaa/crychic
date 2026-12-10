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

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// threadHomeserver serves one thread, $troot with replies $tr1 and $tr2 and
// a reaction to $tr1, over /relations, /event and /threads.
type threadHomeserver struct {
	mu        sync.Mutex
	relations []string
}

func threadEvent(evtID string, ts int64, content map[string]any) map[string]any {
	return map[string]any{
		"event_id":         evtID,
		"room_id":          string(paginateRoom),
		"sender":           "@bob:example.org",
		"type":             "m.room.message",
		"origin_server_ts": 1700000000000 + ts*1000,
		"content":          content,
	}
}

func threadReply(evtID string, ts int64) map[string]any {
	return threadEvent(evtID, ts, map[string]any{
		"msgtype":      "m.text",
		"body":         evtID,
		"m.relates_to": map[string]any{"rel_type": "m.thread", "event_id": "$troot", "is_falling_back": true, "m.in_reply_to": map[string]any{"event_id": "$troot"}},
	})
}

func (h *threadHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.EscapedPath()
	switch {
	case strings.Contains(path, "/relations/"):
		h.mu.Lock()
		h.relations = append(h.relations, path)
		h.mu.Unlock()
		reaction := map[string]any{
			"event_id": "$react", "room_id": string(paginateRoom), "sender": "@bob:example.org",
			"type": "m.reaction", "origin_server_ts": 1700000003500,
			"content": map[string]any{"m.relates_to": map[string]any{"rel_type": "m.annotation", "event_id": "$tr1", "key": "👍"}},
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"chunk": []any{threadReply("$tr2", 4), reaction, threadReply("$tr1", 3)}})
	case strings.Contains(path, "/event/"):
		_ = json.NewEncoder(w).Encode(threadEvent("$troot", 1, map[string]any{"msgtype": "m.text", "body": "root"}))
	case strings.HasSuffix(path, "/threads"):
		root := threadEvent("$troot", 1, map[string]any{"msgtype": "m.text", "body": "root"})
		root["unsigned"] = map[string]any{"m.relations": map[string]any{"m.thread": map[string]any{
			"count": 7, "current_user_participated": true, "latest_event": threadReply("$tr2", 4),
		}}}
		_ = json.NewEncoder(w).Encode(map[string]any{"chunk": []any{root}})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

func TestOpenThreadLoadsRootAndReplies(t *testing.T) {
	hs := &threadHomeserver{}
	svc := newFocusedTestService(t, hs)
	ctx := context.Background()

	if err := svc.OpenThread(ctx, paginateRoom, "$troot"); err != nil {
		t.Fatalf("OpenThread: %v", err)
	}
	var got []id.EventID
	var reactions []state.Reaction
	svc.store.WithRLock(func(st *state.Store) {
		tt := st.ThreadTimelines[paginateRoom]
		if tt == nil {
			t.Fatal("no open thread")
		}
		for _, m := range tt.Messages {
			got = append(got, m.EventID)
			if m.EventID == "$tr1" {
				reactions = m.Reactions
			}
		}
		if tt.HistoryStart != state.HistoryReached {
			t.Errorf("history = %v, want reached", tt.HistoryStart)
		}
		if len(st.Timelines[paginateRoom]) != 2 {
			t.Errorf("main timeline gained thread events: %v", st.Timelines[paginateRoom])
		}
	})
	if strings.Join(eventIDStrings(got), ",") != "$troot,$tr1,$tr2" {
		t.Fatalf("thread = %v, want root then replies", got)
	}
	// Fetching the whole thread without a rel_type filter brings the
	// reactions of its replies along.
	if len(reactions) != 1 || reactions[0].Key != "👍" {
		t.Errorf("reactions of $tr1 = %+v, want one 👍", reactions)
	}
	for _, p := range hs.relations {
		if strings.HasSuffix(p, "/m.thread") {
			t.Errorf("thread pagination filtered by rel_type: %s", p)
		}
	}
}

func TestListThreadsUsesServerAggregation(t *testing.T) {
	svc := newFocusedTestService(t, &threadHomeserver{})
	page, err := svc.ListThreads(context.Background(), paginateRoom, false, "")
	if err != nil {
		t.Fatalf("ListThreads: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items = %+v, want one thread", page.Items)
	}
	it := page.Items[0]
	if it.Root.EventID != "$troot" || it.Summary.Count != 7 || !it.Summary.Participated || it.Summary.Latest.EventID != "$tr2" {
		t.Fatalf("item = root %s, summary %+v", it.Root.EventID, it.Summary)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if sum := st.Threads[paginateRoom]["$troot"]; sum.Count != 7 {
			t.Errorf("stored summary = %+v, want the server's 7 replies", sum)
		}
	})
}
