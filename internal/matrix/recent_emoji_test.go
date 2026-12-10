// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

func TestParseRecentEmojiPrunesInvalidAndKeepsUnknown(t *testing.T) {
	raw := `{
		"future": {"k": 1},
		"recent_emoji": [
			{"emoji": "🚀", "total": 3},
			{"emoji": "🚀", "total": -1},
			{"emoji": "x-custom:cat", "total": 2, "meta": "keep"},
			{"emoji": "", "total": 1},
			{"total": 1},
			{"emoji": "👍"},
			{"emoji": "👍", "total": "1"},
			{"emoji": "👍", "total": 9007199254740993},
			"not an object",
			{"emoji": 5, "total": 1},
			{"emoji": "🎉", "total": 0}
		]
	}`
	c := parseRecentEmoji([]byte(raw))
	if got, want := c.emojis(), []string{"🚀", "x-custom:cat", "🎉"}; !slices.Equal(got, want) {
		t.Fatalf("emojis = %v, want %v", got, want)
	}
	if string(c.extra["future"]) != `{"k": 1}` {
		t.Fatalf("extra = %v, want future preserved", c.extra)
	}
	for _, raw := range []string{"", "null", "[]", "not json", `{"recent_emoji":{}}`} {
		if got := parseRecentEmoji([]byte(raw)).emojis(); len(got) != 0 {
			t.Fatalf("parseRecentEmoji(%q) = %v, want empty", raw, got)
		}
	}
}

func TestRecentEmojiWithUsesOrderingAndCounters(t *testing.T) {
	c := parseRecentEmoji([]byte(`{"recent_emoji":[
		{"emoji":"🚀","total":3},
		{"emoji":"x-future","total":7,"extra":true},
		{"emoji":"👍","total":1},
		{"emoji":"🚀","total":2}
	]}`))
	got := c.withUses([]string{"👍", "🔥", "🚀"})
	if want := []string{"🚀", "🔥", "👍", "x-future"}; !slices.Equal(got.emojis(), want) {
		t.Fatalf("order = %v, want %v", got.emojis(), want)
	}
	totals := map[string]float64{}
	for _, e := range got.entries {
		totals[e.emoji] = e.total
	}
	if totals["🚀"] != 6 || totals["🔥"] != 1 || totals["👍"] != 2 || totals["x-future"] != 7 {
		t.Fatalf("totals = %v", totals)
	}
	body, err := json.Marshal(got.marshal())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"extra":true`) {
		t.Fatalf("unknown entry fields lost: %s", body)
	}
	if len(c.entries) != 4 {
		t.Fatalf("withUses mutated the receiver: %d entries", len(c.entries))
	}
}

func TestRecentEmojiWithUsesCapsLength(t *testing.T) {
	var c recentEmojiContent
	var uses []string
	for i := range maxRecentEmoji + 5 {
		uses = append(uses, fmt.Sprintf("e%d", i))
	}
	got := c.withUses(uses)
	if len(got.entries) != maxRecentEmoji {
		t.Fatalf("len = %d, want %d", len(got.entries), maxRecentEmoji)
	}
	if got.entries[0].emoji != uses[len(uses)-1] || got.entries[maxRecentEmoji-1].emoji != "e5" {
		t.Fatalf("truncation dropped the wrong end: first %q last %q", got.entries[0].emoji, got.entries[maxRecentEmoji-1].emoji)
	}
}

type recentEmojiServer struct {
	mu     sync.Mutex
	stored []byte
	puts   []string
	fail   bool
}

func (h *recentEmojiServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/account_data/m.recent_emoji") {
		http.NotFound(w, r)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.fail {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"errcode":"M_UNKNOWN","error":"boom"}`)
		return
	}
	switch r.Method {
	case http.MethodGet:
		if h.stored == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"not found"}`)
			return
		}
		_, _ = w.Write(h.stored)
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		h.stored = body
		h.puts = append(h.puts, string(body))
		_, _ = io.WriteString(w, "{}")
	}
}

func newRecentEmojiTestService(t *testing.T, h http.Handler) *Service {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cli, err := mautrix.NewClient(srv.URL, inviteSelf, "token")
	if err != nil {
		t.Fatal(err)
	}
	return &Service{
		store:               state.NewStore(),
		client:              &hicli.HiClient{Client: cli},
		recentEmojiDebounce: time.Hour,
	}
}

func accountRecentEmoji(svc *Service) []string {
	var out []string
	svc.store.WithRLock(func(st *state.Store) { out = slices.Clone(st.Account.RecentEmoji) })
	return out
}

func TestRecordEmojiUseCoalescesAndMergesRemoteContent(t *testing.T) {
	hs := &recentEmojiServer{}
	svc := newRecentEmojiTestService(t, hs)

	svc.RecordEmojiUse("👍")
	svc.RecordEmojiUse("🔥", "👍")
	if got, want := accountRecentEmoji(svc), []string{"👍", "🔥"}; !slices.Equal(got, want) {
		t.Fatalf("optimistic state = %v, want %v", got, want)
	}

	// Another device wrote meanwhile; the sync carrying it must not hide queued uses.
	remote := `{"other":1,"recent_emoji":[{"emoji":"🎉","total":4},{"emoji":"x-future","total":1},{"emoji":"🔥","total":2}]}`
	hs.mu.Lock()
	hs.stored = []byte(remote)
	hs.mu.Unlock()
	svc.applySyncComplete(&jsoncmd.SyncComplete{AccountData: map[event.Type]*database.AccountData{
		accountDataRecentEmoji: {Content: json.RawMessage(remote)},
	}})
	if got, want := accountRecentEmoji(svc), []string{"👍", "🔥", "🎉", "x-future"}; !slices.Equal(got, want) {
		t.Fatalf("state after remote sync = %v, want %v", got, want)
	}

	if err := svc.FlushRecentEmoji(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(hs.puts) != 1 {
		t.Fatalf("puts = %d, want 1 coalesced write", len(hs.puts))
	}
	var body struct {
		Other       int `json:"other"`
		RecentEmoji []struct {
			Emoji string  `json:"emoji"`
			Total float64 `json:"total"`
		} `json:"recent_emoji"`
	}
	if err := json.Unmarshal([]byte(hs.puts[0]), &body); err != nil {
		t.Fatal(err)
	}
	if body.Other != 1 {
		t.Fatalf("top-level unknown key lost: %s", hs.puts[0])
	}
	got := make([]string, 0, len(body.RecentEmoji))
	for _, e := range body.RecentEmoji {
		got = append(got, fmt.Sprintf("%s=%v", e.Emoji, e.Total))
	}
	if want := []string{"👍=2", "🔥=3", "🎉=4", "x-future=1"}; !slices.Equal(got, want) {
		t.Fatalf("written = %v, want %v", got, want)
	}

	if err := svc.FlushRecentEmoji(context.Background()); err != nil || len(hs.puts) != 1 {
		t.Fatalf("empty flush wrote again: err=%v puts=%d", err, len(hs.puts))
	}
}

func TestFlushRecentEmojiFailureKeepsUses(t *testing.T) {
	hs := &recentEmojiServer{fail: true}
	svc := newRecentEmojiTestService(t, hs)
	svc.RecordEmojiUse("👍")
	if err := svc.FlushRecentEmoji(context.Background()); err == nil {
		t.Fatal("expected error")
	}
	if got := accountRecentEmoji(svc); !slices.Equal(got, []string{"👍"}) {
		t.Fatalf("state after failure = %v, want queued use kept", got)
	}
	hs.mu.Lock()
	hs.fail = false
	hs.mu.Unlock()
	svc.RecordEmojiUse("🔥")
	if err := svc.FlushRecentEmoji(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := parseRecentEmoji([]byte(hs.puts[0])).emojis(); !slices.Equal(got, []string{"🔥", "👍"}) {
		t.Fatalf("retried write = %v", got)
	}
}

func TestRecordEmojiUseDebouncedWrite(t *testing.T) {
	hs := &recentEmojiServer{}
	svc := newRecentEmojiTestService(t, hs)
	svc.recentEmojiDebounce = 20 * time.Millisecond
	svc.RecordEmojiUse("👍")
	svc.RecordEmojiUse("👍")
	deadline := time.Now().Add(2 * time.Second)
	for {
		hs.mu.Lock()
		n := len(hs.puts)
		hs.mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("debounced write did not happen")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond)
	hs.mu.Lock()
	defer hs.mu.Unlock()
	if len(hs.puts) != 1 || !strings.Contains(hs.puts[0], `"total":2`) {
		t.Fatalf("puts = %v, want one write with total 2", hs.puts)
	}
}

func TestRecentEmojiLocalDBLoadAndClearState(t *testing.T) {
	svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "{}")
	}))
	ctx := context.Background()
	if _, err := svc.client.DB.AccountData.Put(ctx, inviteSelf, accountDataRecentEmoji, json.RawMessage(`{"recent_emoji":[{"emoji":"🚀","total":1}]}`)); err != nil {
		t.Fatal(err)
	}
	svc.loadRecentEmoji(ctx)
	if got := accountRecentEmoji(svc); !slices.Equal(got, []string{"🚀"}) {
		t.Fatalf("loaded = %v", got)
	}
	svc.applySyncComplete(&jsoncmd.SyncComplete{ClearState: true})
	if got := accountRecentEmoji(svc); len(got) != 0 {
		t.Fatalf("after ClearState = %v, want empty", got)
	}
}
