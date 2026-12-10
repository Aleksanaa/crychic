// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"sync"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func (s *Service) evictInactiveRooms(roomIDs []id.RoomID) {
	if len(roomIDs) == 0 {
		return
	}
	s.mu.Lock()
	for _, rid := range roomIDs {
		delete(s.loadedRooms, rid)
		delete(s.memberNames, rid)
		delete(s.powerLevels, rid)
		delete(s.createEvents, rid)
	}
	s.mu.Unlock()

	active := s.ActiveRoom()
	s.store.WithLock(func(st *state.Store) {
		for _, rid := range roomIDs {
			if rid == active {
				continue
			}
			delete(st.Members, rid)
			st.MembersRev[rid]++
			trimTimelineHeadLocked(st, rid, maxInactiveTimelineMsgs)
			st.DropThreadsLocked(rid)
		}
	})
}

// EnsureRoomLoaded hydrates room member state and timeline messages from hicli's
// local matrix.db first (instant, zero network wait), and only fetches the full
// member list from the server if hicli hasn't cached it yet (HasMemberList == false).
func (s *Service) EnsureRoomLoaded(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	s.mu.Lock()
	pinned := s.activeRoom
	evicted := s.roomLRU.Touch(roomID, pinned)
	already := s.loadedRooms[roomID]
	s.loadedRooms[roomID] = true
	s.mu.Unlock()

	if len(evicted) > 0 {
		s.evictInactiveRooms(evicted)
	}
	if already {
		go s.fetchRoomPresence(context.Background(), roomID)
		return
	}

	// 1. Read cached room state (members + power levels) synchronously from local matrix.db
	// so Paginate converts messages with real display names & avatars on the very first pass.
	if evts, err := s.client.GetRoomState(ctx, roomID, true, false, false); err == nil && len(evts) > 0 {
		s.ingestRoomState(roomID, evts)
		s.notify()
	}
	s.LoadRoomPinnedMessages(ctx, roomID)

	// 2. Paginate timeline (hicli serves from local matrix.db first) and, only if
	// hicli hasn't fetched this room's full member list yet, fetch members in parallel.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := s.client.Paginate(ctx, roomID, 0, 50, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to paginate room")
			return
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
	}()

	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err != nil || dbRoom == nil || !dbRoom.HasMemberList {
		wg.Add(1)
		go func() {
			defer wg.Done()
			evts, err := s.client.GetRoomState(ctx, roomID, true, true, false)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch room members")
				return
			}
			s.ingestRoomState(roomID, evts)
			s.notify()
		}()
	}

	wg.Wait()
	go s.fetchRoomPresence(context.Background(), roomID)
}

// earliestTimelineRowID returns the smallest non-zero TimelineRowID in msgs.
// Back-paginated messages in hicli use negative TimelineRowIDs, so both
// negative and positive values must be considered.
func earliestTimelineRowID(msgs []*state.Message) (database.TimelineRowID, bool) {
	var minID database.TimelineRowID
	var found bool
	for _, m := range msgs {
		if m != nil && m.TimelineRowID != 0 && (!found || m.TimelineRowID < minID) {
			minID = m.TimelineRowID
			found = true
		}
	}
	return minID, found
}

// nextPaginationCursor returns the smallest TimelineRowID among cursor and evts.
// Events the timeline does not render count too: hicli serves everything below
// the cursor from its local timeline before asking the server, so a cursor at
// the oldest rendered message would return the same unrendered events forever.
func nextPaginationCursor(cursor database.TimelineRowID, evts []*database.Event) database.TimelineRowID {
	for _, ev := range evts {
		if ev != nil && ev.TimelineRowID != 0 && (cursor == 0 || ev.TimelineRowID < cursor) {
			cursor = ev.TimelineRowID
		}
	}
	return cursor
}

// PaginateOlder loads older history until at least one older message is
// rendered or history is complete. The chat list asks again only once a new
// earliest message appears, so stopping earlier would stall it.
func (s *Service) PaginateOlder(ctx context.Context, roomID id.RoomID) error {
	if roomID == "" || !s.client.IsLoggedIn() {
		return nil
	}
	s.mu.Lock()
	if s.paginating[roomID] {
		s.mu.Unlock()
		return nil
	}
	s.paginating[roomID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.paginating, roomID)
		s.mu.Unlock()
	}()

	var reached bool
	var earliest database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			reached = r.HistoryStart == state.HistoryReached
		}
		earliest, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return nil
	}

	s.store.WithLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			r.LoadingOlder = true
		}
	})
	s.notify()

	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if r, ok := st.Rooms[roomID]; ok {
				r.LoadingOlder = false
			}
		})
		s.notify()
	}()

	cursor := earliest
	for {
		resp, err := s.client.Paginate(ctx, roomID, cursor, 40, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("PaginateOlder failed")
			return err
		}
		s.ingestPagination(roomID, resp)
		var newEarliest database.TimelineRowID
		var newHasMin bool
		s.store.WithRLock(func(st *state.Store) {
			newEarliest, newHasMin = earliestTimelineRowID(st.Timelines[roomID])
		})
		if !resp.HasMore || (newHasMin && (!hasMin || newEarliest < earliest)) {
			return nil
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
}

// LoadMessageContext paginates older messages in roomID until targetEventID is
// present in the room's loaded timeline or no older history remains.
func (s *Service) LoadMessageContext(ctx context.Context, roomID id.RoomID, targetEventID id.EventID) bool {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || targetEventID == "" {
		return false
	}
	if root := s.threadRootOfEventID(ctx, roomID, targetEventID); root != "" {
		targetEventID = root
	}

	targetLoaded := func() bool {
		var found bool
		s.store.WithRLock(func(st *state.Store) {
			found = st.MessageIndexLocked(roomID, targetEventID) >= 0
		})
		return found
	}
	if targetLoaded() {
		return true
	}
	var reached bool
	var cursor database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			reached = r.HistoryStart == state.HistoryReached
		}
		cursor, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return false
	}

	const maxPages = 12
	for page := 0; page < maxPages; page++ {
		resp, err := s.client.Paginate(ctx, roomID, cursor, 50, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Stringer("target_event_id", targetEventID).Msg("Failed to load message context")
			return false
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
		if targetLoaded() {
			return true
		}
		if !resp.HasMore {
			return false
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
	return false
}

// replyRelation returns the m.relates_to and m.mentions for a reply to
// replyTo. The replied-to sender is mentioned so they get notified in group
// rooms; hicli drops the own user from mentions.
func replyRelation(replyTo *state.ReplyRef) (*event.RelatesTo, *event.Mentions) {
	if replyTo == nil || replyTo.EventID == "" {
		return nil, nil
	}
	relatesTo := &event.RelatesTo{InReplyTo: &event.InReplyTo{EventID: replyTo.EventID}}
	if replyTo.Sender == "" {
		return relatesTo, nil
	}
	return relatesTo, &event.Mentions{UserIDs: []id.UserID{replyTo.Sender}}
}
