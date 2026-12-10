// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// jumpDateHomeserver answers timestamp_to_event from a per-direction table
// (a missing entry is M_NOT_FOUND) and /context with $m3..$m7 around any
// target, where the target itself is the event in contextEvent.
type jumpDateHomeserver struct {
	mu           sync.Mutex
	byDir        map[string]id.EventID
	tsStatus     int
	tsBody       string
	contextEvent map[string]any
	tsQueries    []string
}

func (f *jumpDateHomeserver) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	base := time.UnixMilli(1700000000000)
	msg := func(eventID id.EventID, offsetSec int) map[string]any {
		return map[string]any{
			"type":             "m.room.message",
			"event_id":         eventID,
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": base.Add(time.Duration(offsetSec) * time.Second).UnixMilli(),
			"content":          map[string]any{"msgtype": "m.text", "body": string(eventID)},
		}
	}
	switch {
	case strings.HasSuffix(r.URL.Path, "/timestamp_to_event"):
		q := r.URL.Query()
		f.mu.Lock()
		f.tsQueries = append(f.tsQueries, q.Get("dir")+":"+q.Get("ts"))
		evID, ok := f.byDir[q.Get("dir")]
		f.mu.Unlock()
		if f.tsStatus != 0 {
			w.WriteHeader(f.tsStatus)
			_, _ = w.Write([]byte(f.tsBody))
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"no event"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"event_id": evID, "origin_server_ts": base.UnixMilli()})
	case strings.Contains(r.URL.Path, "/context/"):
		target := f.contextEvent
		if target == nil {
			target = msg("$m5", 5)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"start":         "b_tok",
			"end":           "f_tok",
			"events_before": []map[string]any{msg("$m4", 4), msg("$m3", 3)},
			"event":         target,
			"events_after":  []map[string]any{msg("$m6", 6), msg("$m7", 7)},
		})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"errcode":"M_UNRECOGNIZED","error":"unexpected"}`))
	}
}

func focusedTarget(svc *Service) id.EventID {
	var target id.EventID
	svc.store.WithRLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[paginateRoom]; ft != nil {
			target = ft.TargetEventID
		}
	})
	return target
}

func TestJumpToDateFocusesForwardFromLocalMidnight(t *testing.T) {
	hs := &jumpDateHomeserver{byDir: map[string]id.EventID{"f": "$m5"}}
	svc := newFocusedTestService(t, hs)
	loc := time.FixedZone("UTC+9", 9*3600)
	day := time.Date(2026, 3, 14, 17, 30, 0, 0, loc)

	got, err := svc.JumpToDate(context.Background(), paginateRoom, day)
	if err != nil || got != "$m5" {
		t.Fatalf("JumpToDate = (%q, %v), want ($m5, nil)", got, err)
	}
	wantTS := time.Date(2026, 3, 14, 0, 0, 0, 0, loc).UnixMilli()
	if len(hs.tsQueries) != 1 || hs.tsQueries[0] != "f:"+strconv.FormatInt(wantTS, 10) {
		t.Fatalf("timestamp queries = %v, want [f:%d]", hs.tsQueries, wantTS)
	}
	if target := focusedTarget(svc); target != "$m5" {
		t.Fatalf("focused target = %q, want $m5", target)
	}
}

func TestJumpToDateFallsBackBackwardFromEndOfDay(t *testing.T) {
	hs := &jumpDateHomeserver{byDir: map[string]id.EventID{"b": "$m5"}}
	svc := newFocusedTestService(t, hs)
	day := time.Date(2026, 3, 14, 0, 0, 0, 0, time.UTC)

	got, err := svc.JumpToDate(context.Background(), paginateRoom, day)
	if err != nil || got != "$m5" {
		t.Fatalf("JumpToDate = (%q, %v), want ($m5, nil)", got, err)
	}
	wantEnd := time.Date(2026, 3, 15, 0, 0, 0, 0, time.UTC).UnixMilli() - 1
	if len(hs.tsQueries) != 2 || hs.tsQueries[1] != "b:"+strconv.FormatInt(wantEnd, 10) {
		t.Fatalf("timestamp queries = %v, want second b:%d", hs.tsQueries, wantEnd)
	}
}

func TestJumpToDateUnrenderedTargetLandsOnNextMessage(t *testing.T) {
	hs := &jumpDateHomeserver{
		byDir: map[string]id.EventID{"f": "$r1"},
		contextEvent: map[string]any{
			"type":             "m.reaction",
			"event_id":         "$r1",
			"room_id":          paginateRoom,
			"sender":           "@bob:example.org",
			"origin_server_ts": time.UnixMilli(1700000000000).Add(5 * time.Second).UnixMilli(),
			"content":          map[string]any{"m.relates_to": map[string]any{"rel_type": "m.annotation", "event_id": "$m4", "key": "x"}},
		},
	}
	svc := newFocusedTestService(t, hs)

	got, err := svc.JumpToDate(context.Background(), paginateRoom, time.Now())
	if err != nil || got != "$m6" {
		t.Fatalf("JumpToDate = (%q, %v), want ($m6, nil)", got, err)
	}
	if target := focusedTarget(svc); target != "$m6" {
		t.Fatalf("focused target = %q, want $m6", target)
	}
	want := "$m3,$m4,$m6,$m7"
	if ids := strings.Join(eventIDStrings(focusedEventIDs(svc)), ","); ids != want {
		t.Fatalf("focused messages = %s, want %s", ids, want)
	}
}

func TestJumpToDateErrors(t *testing.T) {
	cases := []struct {
		name   string
		hs     *jumpDateHomeserver
		want   error
		verbat string
	}{
		{name: "not found", hs: &jumpDateHomeserver{}, want: ErrJumpDateNoMessages},
		{name: "unrecognized", hs: &jumpDateHomeserver{tsStatus: http.StatusNotFound, tsBody: `{"errcode":"M_UNRECOGNIZED","error":"Unrecognized request"}`}, want: ErrJumpDateUnsupported},
		{name: "bare 404", hs: &jumpDateHomeserver{tsStatus: http.StatusNotFound, tsBody: "<html>Not Found</html>"}, want: ErrJumpDateUnsupported},
		{name: "forbidden", hs: &jumpDateHomeserver{tsStatus: http.StatusForbidden, tsBody: `{"errcode":"M_FORBIDDEN","error":"You are not in this room"}`}, verbat: "You are not in this room"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc := newFocusedTestService(t, tc.hs)
			_, err := svc.JumpToDate(context.Background(), paginateRoom, time.Now())
			if tc.want != nil && !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if tc.verbat != "" && (err == nil || !strings.Contains(err.Error(), tc.verbat) || errors.Is(err, ErrJumpDateUnsupported) || errors.Is(err, ErrJumpDateNoMessages)) {
				t.Fatalf("err = %v, want homeserver error containing %q", err, tc.verbat)
			}
			if target := focusedTarget(svc); target != "" {
				t.Fatalf("focused target = %q, want none", target)
			}
		})
	}
}
