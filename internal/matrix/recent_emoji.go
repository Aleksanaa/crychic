// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

const (
	recentEmojiType = "m.recent_emoji"
	// maxRecentEmoji is the spec's recommended maximum array length.
	maxRecentEmoji = 100
	// maxRecentEmojiTotal keeps counters below 2^53 as the schema requires.
	maxRecentEmojiTotal        = 1<<53 - 1
	defaultRecentEmojiDebounce = 2 * time.Second
)

var accountDataRecentEmoji = event.Type{Type: recentEmojiType, Class: event.AccountDataEventType}

// recentEmojiEntry is one schema-conforming element of recent_emoji. fields
// holds the element's full JSON object so unknown keys survive rewrites.
type recentEmojiEntry struct {
	emoji  string
	total  float64
	fields map[string]json.RawMessage
}

// recentEmojiContent is parsed m.recent_emoji content. extra holds every
// top-level key other than recent_emoji.
type recentEmojiContent struct {
	entries []recentEmojiEntry
	extra   map[string]json.RawMessage
}

// parseRecentEmoji decodes m.recent_emoji content, dropping elements that do
// not match the schema (missing or empty emoji, non-numeric, negative, or
// out-of-range totals). Entries with unrecognised emoji values are kept.
func parseRecentEmoji(raw []byte) recentEmojiContent {
	var out recentEmojiContent
	if len(raw) == 0 {
		return out
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return out
	}
	var items []json.RawMessage
	if list, ok := obj["recent_emoji"]; ok {
		_ = json.Unmarshal(list, &items)
	}
	delete(obj, "recent_emoji")
	if len(obj) > 0 {
		out.extra = obj
	}
	for _, item := range items {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(item, &fields); err != nil || fields == nil {
			continue
		}
		var emoji string
		if err := json.Unmarshal(fields["emoji"], &emoji); err != nil || emoji == "" {
			continue
		}
		var total float64
		if err := json.Unmarshal(fields["total"], &total); err != nil || total < 0 || total > maxRecentEmojiTotal {
			continue
		}
		out.entries = append(out.entries, recentEmojiEntry{emoji: emoji, total: total, fields: fields})
	}
	return out
}

// withUses applies uses in order: each emoji moves (or is added) to the front
// with its counter incremented (or initialized), merging any duplicate
// entries. The result is truncated to maxRecentEmoji.
func (c recentEmojiContent) withUses(uses []string) recentEmojiContent {
	entries := append([]recentEmojiEntry(nil), c.entries...)
	for _, use := range uses {
		if use == "" {
			continue
		}
		used := recentEmojiEntry{emoji: use}
		kept := entries[:0:0]
		for _, e := range entries {
			if e.emoji != use {
				kept = append(kept, e)
				continue
			}
			if used.fields == nil {
				used.fields = e.fields
			}
			used.total += e.total
		}
		used.total = math.Min(used.total+1, maxRecentEmojiTotal)
		fields := make(map[string]json.RawMessage, len(used.fields)+2)
		for k, v := range used.fields {
			fields[k] = v
		}
		fields["emoji"], _ = json.Marshal(use)
		fields["total"], _ = json.Marshal(used.total)
		used.fields = fields
		entries = append([]recentEmojiEntry{used}, kept...)
	}
	if len(entries) > maxRecentEmoji {
		entries = entries[:maxRecentEmoji]
	}
	return recentEmojiContent{entries: entries, extra: c.extra}
}

func (c recentEmojiContent) marshal() map[string]any {
	out := make(map[string]any, len(c.extra)+1)
	for k, v := range c.extra {
		out[k] = v
	}
	list := make([]map[string]json.RawMessage, len(c.entries))
	for i, e := range c.entries {
		list[i] = e.fields
	}
	out["recent_emoji"] = list
	return out
}

// emojis returns the entries' emoji values in order without duplicates.
func (c recentEmojiContent) emojis() []string {
	out := make([]string, 0, len(c.entries))
	seen := make(map[string]struct{}, len(c.entries))
	for _, e := range c.entries {
		if _, ok := seen[e.emoji]; ok {
			continue
		}
		seen[e.emoji] = struct{}{}
		out = append(out, e.emoji)
	}
	return out
}

// publishRecentEmojiLocked recomputes Account.RecentEmoji from the synced
// content plus uses that are not yet confirmed by the server. Callers hold
// the store lock; recentEmojiMu is taken inside it.
func (s *Service) publishRecentEmojiLocked(st *state.Store) {
	s.recentEmojiMu.Lock()
	uses := append(append([]string(nil), s.recentEmojiInflight...), s.recentEmojiPending...)
	view := s.recentEmojiSynced.withUses(uses).emojis()
	s.recentEmojiMu.Unlock()
	st.Account.RecentEmoji = view
}

func (s *Service) setRecentEmojiSyncedLocked(st *state.Store, raw []byte) {
	parsed := parseRecentEmoji(raw)
	s.recentEmojiMu.Lock()
	s.recentEmojiSynced = parsed
	s.recentEmojiMu.Unlock()
	s.publishRecentEmojiLocked(st)
}

func (s *Service) applyRecentEmojiLocked(st *state.Store, accountData map[event.Type]*database.AccountData) {
	for t, ad := range accountData {
		if t.Type != recentEmojiType {
			continue
		}
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		s.setRecentEmojiSyncedLocked(st, raw)
		return
	}
}

func (s *Service) loadRecentEmoji(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" || s.store == nil {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, accountDataRecentEmoji)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read recent emoji from local DB")
		return
	}
	var raw []byte
	if ad != nil {
		raw = ad.Content
	}
	s.store.WithLock(func(st *state.Store) { s.setRecentEmojiSyncedLocked(st, raw) })
}

// RecordEmojiUse records emoji uses (in usage order) in the account's recent
// emoji list. Uses are shown immediately and written in one coalesced update
// after a short delay or on Stop.
func (s *Service) RecordEmojiUse(emojis ...string) {
	uses := make([]string, 0, len(emojis))
	for _, e := range emojis {
		if e = strings.TrimSpace(e); e != "" {
			uses = append(uses, e)
		}
	}
	if s == nil || s.store == nil || len(uses) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		s.recentEmojiMu.Lock()
		s.recentEmojiPending = append(s.recentEmojiPending, uses...)
		if s.recentEmojiTimer != nil {
			s.recentEmojiTimer.Stop()
		}
		delay := s.recentEmojiDebounce
		if delay <= 0 {
			delay = defaultRecentEmojiDebounce
		}
		s.recentEmojiTimer = time.AfterFunc(delay, func() { _ = s.FlushRecentEmoji(context.Background()) })
		s.recentEmojiMu.Unlock()
		s.publishRecentEmojiLocked(st)
	})
	s.notify()
}

// FlushRecentEmoji writes queued emoji uses on top of the server's current
// m.recent_emoji content. Uses stay queued for the next flush on failure.
func (s *Service) FlushRecentEmoji(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.recentEmojiWriteMu.Lock()
	defer s.recentEmojiWriteMu.Unlock()

	s.recentEmojiMu.Lock()
	if s.recentEmojiTimer != nil {
		s.recentEmojiTimer.Stop()
		s.recentEmojiTimer = nil
	}
	uses := s.recentEmojiPending
	s.recentEmojiPending = nil
	s.recentEmojiInflight = uses
	s.recentEmojiMu.Unlock()
	if len(uses) == 0 {
		return nil
	}

	updated, err := s.writeRecentEmoji(ctx, uses)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to save recent emoji")
		s.recentEmojiMu.Lock()
		s.recentEmojiPending = append(uses, s.recentEmojiPending...)
		s.recentEmojiInflight = nil
		s.recentEmojiMu.Unlock()
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		s.recentEmojiMu.Lock()
		s.recentEmojiSynced = updated
		s.recentEmojiInflight = nil
		s.recentEmojiMu.Unlock()
		s.publishRecentEmojiLocked(st)
	})
	s.notify()
	return nil
}

func (s *Service) writeRecentEmoji(ctx context.Context, uses []string) (recentEmojiContent, error) {
	if s.client == nil || s.client.Client == nil {
		return recentEmojiContent{}, ErrClientUnavailable
	}
	var existing json.RawMessage
	err := s.client.Client.GetAccountData(ctx, recentEmojiType, &existing)
	if err != nil && !errors.Is(err, mautrix.MNotFound) {
		return recentEmojiContent{}, err
	}
	updated := parseRecentEmoji(existing).withUses(uses)
	if err := s.client.Client.SetAccountData(ctx, recentEmojiType, updated.marshal()); err != nil {
		return recentEmojiContent{}, err
	}
	return updated, nil
}

func (s *Service) flushRecentEmojiOnExit() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.FlushRecentEmoji(ctx)
}

func (s *Service) discardPendingRecentEmoji() {
	s.recentEmojiMu.Lock()
	if s.recentEmojiTimer != nil {
		s.recentEmojiTimer.Stop()
		s.recentEmojiTimer = nil
	}
	s.recentEmojiPending = nil
	s.recentEmojiSynced = recentEmojiContent{}
	s.recentEmojiMu.Unlock()
}
