// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type focusedPaginateKey struct {
	roomID  id.RoomID
	forward bool
}

const (
	focusedContextLimit  = 50
	focusedPaginateLimit = 50
)

func cloneMessage(m *state.Message) *state.Message {
	if m == nil {
		return nil
	}
	cp := *m
	if len(m.Reactions) > 0 {
		cp.Reactions = append([]state.Reaction(nil), m.Reactions...)
	}
	if len(m.Receipts) > 0 {
		cp.Receipts = append([]state.Receipt(nil), m.Receipts...)
	}
	if m.ReplyTo != nil {
		ref := *m.ReplyTo
		cp.ReplyTo = &ref
	}
	return &cp
}

func (s *Service) cacheEvents(roomID id.RoomID, groups ...[]*database.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, evts := range groups {
		for _, ev := range evts {
			if ev == nil {
				continue
			}
			s.eventCache.Put(ev.RowID, ev)
			s.cacheStateEventLocked(roomID, ev)
		}
	}
}

// spliceLiveOverlapLocked bridges focusedMsgs onto live when any event after
// minIdx already exists in live, returning the bridged slice and true if
// live was reached. Live messages are cloned so live and focused slices never
// share *state.Message pointers.
func spliceLiveOverlapLocked(focusedMsgs, live []*state.Message, minIdx int) ([]*state.Message, bool) {
	if len(live) == 0 || minIdx < 0 || minIdx >= len(focusedMsgs) {
		return focusedMsgs, false
	}
	liveIndex := make(map[id.EventID]int, len(live))
	for i, m := range live {
		if m != nil && m.EventID != "" {
			liveIndex[m.EventID] = i
		}
	}
	overlapFocused := -1
	overlapLive := -1
	for i := minIdx; i < len(focusedMsgs); i++ {
		m := focusedMsgs[i]
		if m == nil || m.EventID == "" {
			continue
		}
		if li, ok := liveIndex[m.EventID]; ok {
			overlapFocused = i
			overlapLive = li
			break
		}
	}
	if overlapFocused < 0 {
		return focusedMsgs, false
	}
	seen := make(map[id.EventID]struct{}, overlapFocused+len(live)-overlapLive)
	out := make([]*state.Message, 0, overlapFocused+len(live)-overlapLive)
	for _, m := range focusedMsgs[:overlapFocused] {
		if m == nil {
			continue
		}
		if m.EventID != "" {
			seen[m.EventID] = struct{}{}
		}
		out = append(out, m)
	}
	for _, m := range live[overlapLive:] {
		if m == nil {
			continue
		}
		if m.EventID != "" {
			if _, dup := seen[m.EventID]; dup {
				continue
			}
			seen[m.EventID] = struct{}{}
		}
		out = append(out, cloneMessage(m))
	}
	return out, true
}

// FocusMessage loads an event and its surrounding context via /context and
// installs a detached FocusedTimeline for roomID when the event is not already
// in the room's live timeline. Returns the resolved target event ID and true on
// success.
func (s *Service) FocusMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID) (id.EventID, bool) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || targetEventID == "" {
		return "", false
	}
	if root := s.threadRootOfEventID(ctx, roomID, targetEventID); root != "" {
		targetEventID = root
	}
	resolved, err := s.focusEvent(ctx, roomID, targetEventID, false)
	return resolved, err == nil
}

// FocusReadMarker is FocusMessage for a read marker, which may point at an
// event Crychic does not render; that resolves to the nearest rendered message.
func (s *Service) FocusReadMarker(ctx context.Context, roomID id.RoomID, markerID id.EventID) (id.EventID, bool) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || markerID == "" {
		return "", false
	}
	resolved, err := s.focusEvent(ctx, roomID, markerID, true)
	return resolved, err == nil
}

// errFocusTargetNotRendered reports a /context target that produces no
// rendered message when the caller did not ask for the nearest one.
var errFocusTargetNotRendered = errors.New("focus target is not rendered")

// focusEvent is FocusMessage's implementation. With nearest set, a target
// Crychic does not render (state, redacted, hidden) resolves to the first
// rendered message after it, else the last one before it.
func (s *Service) focusEvent(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, nearest bool) (id.EventID, error) {

	inLive := false
	s.store.WithLock(func(st *state.Store) {
		if st.MessageIndexLocked(roomID, targetEventID) >= 0 {
			inLive = true
			st.ClearFocusedTimelineLocked(roomID)
		}
	})
	if inLive {
		s.notify()
		return targetEventID, nil
	}

	resp, err := s.client.GetEventContext(ctx, roomID, targetEventID, focusedContextLimit)
	if err != nil {
		s.log.Debug().Err(err).Stringer("room_id", roomID).Stringer("event_id", targetEventID).Msg("GetEventContext failed")
		return "", err
	}
	if resp == nil || resp.Event == nil {
		return "", errFocusTargetNotRendered
	}

	s.cacheEvents(roomID, resp.RelatedEvents, resp.Before, []*database.Event{resp.Event}, resp.After)
	s.refreshThreadSummariesFor(ctx, roomID, resp.Before, []*database.Event{resp.Event}, resp.After)

	resolvedTarget := targetEventID
	if resp.Event.RelationType == event.RelReplace && resp.Event.RelatesTo != "" {
		resolvedTarget = resp.Event.RelatesTo
	}

	seen := make(map[id.EventID]struct{}, 1+len(resp.Before)+len(resp.After))
	msgs := make([]*state.Message, 0, 1+len(resp.Before)+len(resp.After))
	appendConverted := func(ev *database.Event) {
		if ev == nil {
			return
		}
		msg := s.convertEvent(ev)
		if msg == nil || msg.ThreadRoot != "" {
			return
		}
		if msg.EventID != "" {
			if _, dup := seen[msg.EventID]; dup {
				return
			}
			seen[msg.EventID] = struct{}{}
		}
		msgs = append(msgs, msg)
	}
	// /context returns events_before in reverse chronological order and events_after in chronological order.
	for i := len(resp.Before) - 1; i >= 0; i-- {
		appendConverted(resp.Before[i])
	}
	targetPos := len(msgs)
	appendConverted(resp.Event)
	for _, ev := range resp.After {
		appendConverted(ev)
	}

	if err := ctx.Err(); err != nil {
		return "", err
	}
	targetIdx := state.MessageIndexInSlice(msgs, resolvedTarget)
	if targetIdx < 0 {
		if !nearest || len(msgs) == 0 {
			return "", errFocusTargetNotRendered
		}
		targetIdx = min(targetPos, len(msgs)-1)
		resolvedTarget = msgs[targetIdx].EventID
	}

	var missingReplies []id.EventID
	var installed bool
	s.store.WithLock(func(st *state.Store) {
		if ctx.Err() != nil {
			return
		}
		installed = true
		if st.MessageIndexLocked(roomID, resolvedTarget) >= 0 {
			st.ClearFocusedTimelineLocked(roomID)
			return
		}
		bridged, hitLive := spliceLiveOverlapLocked(msgs, st.Timelines[roomID], targetIdx+1)
		startToken := resp.Start
		endToken := resp.End
		historyStart := state.HistoryMore
		if startToken == "" {
			historyStart = state.HistoryReached
		}
		historyEnd := state.HistoryMore
		if hitLive || endToken == "" {
			endToken = ""
			historyEnd = state.HistoryReached
		}
		ft := &state.FocusedTimeline{
			TargetEventID: resolvedTarget,
			Messages:      bridged,
			StartToken:    startToken,
			EndToken:      endToken,
			HistoryStart:  historyStart,
			HistoryEnd:    historyEnd,
		}
		st.SetFocusedTimelineLocked(roomID, ft)
		missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
	})
	if !installed {
		return "", ctx.Err()
	}

	s.notify()
	s.resolvePendingRepliesAsync(roomID, missingReplies)
	return resolvedTarget, nil
}

func (s *Service) claimFocusedPagination(roomID id.RoomID, forward bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.focusedPaginating == nil {
		s.focusedPaginating = make(map[focusedPaginateKey]bool)
	}
	k := focusedPaginateKey{roomID: roomID, forward: forward}
	if s.focusedPaginating[k] {
		return false
	}
	s.focusedPaginating[k] = true
	return true
}

func (s *Service) releaseFocusedPagination(roomID id.RoomID, forward bool) {
	s.mu.Lock()
	delete(s.focusedPaginating, focusedPaginateKey{roomID: roomID, forward: forward})
	s.mu.Unlock()
}

// PaginateFocusedOlder extends roomID's active FocusedTimeline backward using
// manual /messages pagination until at least one older rendered message is
// prepended or history start is reached.
func (s *Service) PaginateFocusedOlder(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil
	}
	if !s.claimFocusedPagination(roomID, false) {
		return nil
	}
	defer s.releaseFocusedPagination(roomID, false)

	var session uint64
	var token string
	var reached bool
	s.store.WithLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil {
			reached = true
			return
		}
		session = ft.Session
		token = ft.StartToken
		if ft.HistoryStart == state.HistoryReached || token == "" {
			reached = true
			return
		}
		ft.LoadingOlder = true
	})
	if reached {
		return nil
	}
	s.notify()
	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil && ft.Session == session {
				ft.LoadingOlder = false
			}
		})
		s.notify()
	}()

	for {
		resp, err := s.client.PaginateManual(ctx, roomID, "", token, mautrix.DirectionBackward, focusedPaginateLimit)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedOlder failed")
			return err
		}
		s.cacheEvents(roomID, resp.RelatedEvents, resp.Events)
		s.refreshThreadSummariesFor(ctx, roomID, resp.Events)

		// DirectionBackward returns newest first; reverse into chronological order.
		converted := make([]*state.Message, 0, len(resp.Events))
		for i := len(resp.Events) - 1; i >= 0; i-- {
			if msg := s.convertEvent(resp.Events[i]); msg != nil && msg.ThreadRoot == "" {
				converted = append(converted, msg)
			}
		}

		var added int
		var done bool
		var missingReplies []id.EventID
		s.store.WithLock(func(st *state.Store) {
			ft := st.FocusedTimelines[roomID]
			if ft == nil || ft.Session != session {
				done = true
				return
			}
			existing := make(map[id.EventID]struct{}, len(ft.Messages))
			for _, m := range ft.Messages {
				if m != nil && m.EventID != "" {
					existing[m.EventID] = struct{}{}
				}
			}
			prefix := make([]*state.Message, 0, len(converted))
			for _, m := range converted {
				if m.EventID != "" {
					if _, dup := existing[m.EventID]; dup {
						continue
					}
					existing[m.EventID] = struct{}{}
				}
				prefix = append(prefix, m)
			}
			added = len(prefix)
			if added > 0 {
				ft.Messages = append(prefix, ft.Messages...)
			}
			nextToken := resp.NextBatch
			if nextToken == "" || nextToken == token || len(resp.Events) == 0 {
				ft.StartToken = ""
				ft.HistoryStart = state.HistoryReached
				done = true
			} else {
				ft.StartToken = nextToken
				ft.HistoryStart = state.HistoryMore
			}
			if added > 0 || done {
				ft.Rev++
			}
			missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
		})
		s.resolvePendingRepliesAsync(roomID, missingReplies)
		if added > 0 || done {
			return nil
		}
		token = resp.NextBatch
	}
}

// PaginateFocusedNewer extends roomID's active FocusedTimeline forward using
// manual /messages pagination until at least one newer rendered message is
// appended, the live timeline is reached, or the server reports no newer events.
func (s *Service) PaginateFocusedNewer(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil
	}
	if !s.claimFocusedPagination(roomID, true) {
		return nil
	}
	defer s.releaseFocusedPagination(roomID, true)

	var session uint64
	var token string
	var reached bool
	s.store.WithLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil {
			reached = true
			return
		}
		session = ft.Session
		token = ft.EndToken
		if ft.HistoryEnd == state.HistoryReached || token == "" {
			reached = true
			return
		}
		ft.LoadingNewer = true
	})
	if reached {
		return nil
	}
	s.notify()
	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil && ft.Session == session {
				ft.LoadingNewer = false
			}
		})
		s.notify()
	}()

	for {
		resp, err := s.client.PaginateManual(ctx, roomID, "", token, mautrix.DirectionForward, focusedPaginateLimit)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateFocusedNewer failed")
			return err
		}
		s.cacheEvents(roomID, resp.RelatedEvents, resp.Events)
		s.refreshThreadSummariesFor(ctx, roomID, resp.Events)

		// DirectionForward returns events in chronological order.
		converted := make([]*state.Message, 0, len(resp.Events))
		for _, ev := range resp.Events {
			if msg := s.convertEvent(ev); msg != nil && msg.ThreadRoot == "" {
				converted = append(converted, msg)
			}
		}

		var added int
		var done bool
		var missingReplies []id.EventID
		s.store.WithLock(func(st *state.Store) {
			ft := st.FocusedTimelines[roomID]
			if ft == nil || ft.Session != session {
				done = true
				return
			}
			existing := make(map[id.EventID]struct{}, len(ft.Messages))
			for _, m := range ft.Messages {
				if m != nil && m.EventID != "" {
					existing[m.EventID] = struct{}{}
				}
			}
			prevLen := len(ft.Messages)
			for _, m := range converted {
				if m.EventID != "" {
					if _, dup := existing[m.EventID]; dup {
						continue
					}
					existing[m.EventID] = struct{}{}
				}
				ft.Messages = append(ft.Messages, m)
			}
			var hitLive bool
			ft.Messages, hitLive = spliceLiveOverlapLocked(ft.Messages, st.Timelines[roomID], prevLen)
			added = len(ft.Messages) - prevLen

			nextToken := resp.NextBatch
			if hitLive || nextToken == "" || nextToken == token || len(resp.Events) == 0 {
				ft.EndToken = ""
				ft.HistoryEnd = state.HistoryReached
				done = true
			} else {
				ft.EndToken = nextToken
				ft.HistoryEnd = state.HistoryMore
			}
			if added > 0 || done {
				ft.Rev++
			}
			missingReplies = s.resolveSliceRepliesLocked(ft.Messages, nil)
		})
		s.resolvePendingRepliesAsync(roomID, missingReplies)
		if added > 0 || done {
			return nil
		}
		token = resp.NextBatch
	}
}

// ClearFocusedTimeline removes any focused context for roomID without
// emitting a separate state-change notification.
func (s *Service) ClearFocusedTimeline(roomID id.RoomID) bool {
	if s == nil || s.store == nil || roomID == "" {
		return false
	}
	var cleared bool
	s.store.WithLock(func(st *state.Store) {
		cleared = st.ClearFocusedTimelineLocked(roomID)
	})
	return cleared
}

// PromoteFocusedToLive atomically clears roomID's focused timeline once it has
// reached the live history end and topID is present in the live timeline.
func (s *Service) PromoteFocusedToLive(roomID id.RoomID, topID id.EventID) (switched, caughtUp bool) {
	if s == nil || s.store == nil || roomID == "" || topID == "" {
		return false, false
	}
	s.store.WithLock(func(st *state.Store) {
		ft := st.FocusedTimelines[roomID]
		if ft == nil || ft.HistoryEnd != state.HistoryReached {
			return
		}
		live := st.Timelines[roomID]
		if len(live) == 0 || state.MessageIndexInSlice(live, topID) < 0 {
			return
		}
		latest := live[len(live)-1]
		if len(ft.Messages) > 0 && ft.Messages[len(ft.Messages)-1] != nil && latest != nil {
			caughtUp = ft.Messages[len(ft.Messages)-1].EventID == latest.EventID
		}
		st.ClearFocusedTimelineLocked(roomID)
		switched = true
	})
	return switched, caughtUp
}
