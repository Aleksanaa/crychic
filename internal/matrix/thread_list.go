// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const threadListPageLimit = 20

// ThreadListItem is one thread of a room's thread list.
type ThreadListItem struct {
	Root    *state.Message
	Summary state.ThreadSummary
}

// ThreadListPage is a page of a room's threads, newest activity first.
type ThreadListPage struct {
	Items []ThreadListItem
	// NextBatch fetches the next older page; "" on the last page.
	NextBatch string
}

// SupportsThreadList reports whether the server lists threads (Matrix v1.4).
func (s *Service) SupportsThreadList() bool {
	return s.threadedReceipts()
}

// ListThreads fetches a page of roomID's threads from the server, only those
// the user took part in when participated is set. Their reply counts update
// the room's thread summaries where the server knows more replies.
func (s *Service) ListThreads(ctx context.Context, roomID id.RoomID, participated bool, from string) (*ThreadListPage, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil, ErrClientUnavailable
	}
	include := mautrix.ThreadIncludeAll
	if participated {
		include = mautrix.ThreadIncludeParticipated
	}
	resp, err := s.client.GetThreads(ctx, roomID, include, from, threadListPageLimit)
	if err != nil {
		return nil, err
	}
	var events []*database.Event
	page := &ThreadListPage{NextBatch: resp.NextBatch}
	for _, entry := range resp.Threads {
		if entry == nil || entry.Root == nil {
			continue
		}
		events = append(events, entry.Root)
		if entry.LatestEvent != nil {
			events = append(events, entry.LatestEvent)
		}
		root := s.convertEvent(entry.Root)
		if root == nil {
			continue
		}
		sum := state.ThreadSummary{Count: entry.Count, Participated: entry.CurrentUserParticipated}
		if entry.LatestEvent != nil {
			sum.LatestAt = entry.LatestEvent.Timestamp.Time
			if ref := s.buildReplyRefFromEvent(entry.LatestEvent); ref != nil {
				sum.Latest = *ref
			}
		}
		page.Items = append(page.Items, ThreadListItem{Root: root, Summary: sum})
	}
	s.cacheEvents(roomID, events)
	s.adoptServerThreadSummaries(roomID, page.Items)
	return page, nil
}

// adoptServerThreadSummaries takes the server's summaries of items over local
// ones that know fewer replies, as the local database misses history it never
// synced.
func (s *Service) adoptServerThreadSummaries(roomID id.RoomID, items []ThreadListItem) {
	changed := false
	s.store.WithLock(func(st *state.Store) {
		if len(st.Timelines[roomID]) == 0 && st.Threads[roomID] == nil {
			return
		}
		for _, it := range items {
			rootID := it.Root.EventID
			if local, ok := st.Threads[roomID][rootID]; ok && local.Count >= it.Summary.Count {
				continue
			}
			if st.SetThreadSummariesLocked(roomID, []id.EventID{rootID}, map[id.EventID]state.ThreadSummary{rootID: it.Summary}) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}
