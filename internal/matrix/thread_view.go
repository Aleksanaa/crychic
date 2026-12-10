// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const threadPageLimit = 50

// Relation places a new message: as a reply, inside a thread, or both.
type Relation struct {
	ReplyTo *state.ReplyRef
	// Thread is the root of the thread the message goes into.
	Thread id.EventID
}

// ReplyRelation is a reply to ref in the main timeline.
func ReplyRelation(ref *state.ReplyRef) Relation {
	return Relation{ReplyTo: ref}
}

// relatesTo builds the m.relates_to and m.mentions content of rel. The
// replied-to sender is mentioned so they get notified in group rooms; hicli
// drops the own user from mentions. A thread
// message that replies to nothing carries an is_falling_back reply to the
// thread's latest event, so clients without threads still show context.
func (s *Service) relatesTo(roomID id.RoomID, rel Relation) (*event.RelatesTo, *event.Mentions) {
	var mentions *event.Mentions
	if rel.ReplyTo != nil && rel.ReplyTo.EventID != "" && rel.ReplyTo.Sender != "" {
		mentions = &event.Mentions{UserIDs: []id.UserID{rel.ReplyTo.Sender}}
	}
	if rel.Thread == "" {
		if rel.ReplyTo == nil || rel.ReplyTo.EventID == "" {
			return nil, nil
		}
		return &event.RelatesTo{InReplyTo: &event.InReplyTo{EventID: rel.ReplyTo.EventID}}, mentions
	}
	out := &event.RelatesTo{Type: event.RelThread, EventID: rel.Thread}
	if rel.ReplyTo != nil && rel.ReplyTo.EventID != "" {
		out.InReplyTo = &event.InReplyTo{EventID: rel.ReplyTo.EventID}
		return out, mentions
	}
	out.InReplyTo = &event.InReplyTo{EventID: s.threadFallbackTarget(roomID, rel.Thread)}
	out.IsFallingBack = true
	return out, nil
}

// threadFallbackTarget is the latest known event of the thread at root.
func (s *Service) threadFallbackTarget(roomID id.RoomID, root id.EventID) id.EventID {
	target := root
	s.store.WithRLock(func(st *state.Store) {
		if tt := st.ThreadTimelines[roomID]; tt != nil && tt.RootID == root {
			for i := len(tt.Messages) - 1; i >= 0; i-- {
				m := tt.Messages[i]
				if m != nil && m.ThreadRoot == root && !m.IsPending && !strings.HasPrefix(string(m.EventID), "~") {
					target = m.EventID
					return
				}
			}
		}
		if sum, ok := st.Threads[roomID][root]; ok && sum.Latest.EventID != "" {
			target = sum.Latest.EventID
		}
	})
	return target
}

// OpenThread shows the thread at rootID in roomID: the root and locally known
// replies at once, then the newest page from the server.
func (s *Service) OpenThread(ctx context.Context, roomID id.RoomID, rootID id.EventID) error {
	if s == nil || s.client == nil || roomID == "" || rootID == "" {
		return ErrClientUnavailable
	}
	var session uint64
	s.store.WithLock(func(st *state.Store) {
		tt := st.OpenThreadLocked(roomID, rootID)
		tt.LoadingOlder = true
		session = tt.Session
	})
	s.notify()
	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.Session == session {
				tt.LoadingOlder = false
			}
		})
		s.notify()
	}()

	var local []*database.Event
	if root, err := s.client.GetEvent(ctx, roomID, rootID); err == nil && root != nil {
		local = append(local, root)
	}
	if s.client.DB != nil {
		if replies, err := s.client.DB.Event.GetRelatedEvents(ctx, roomID, rootID, event.RelThread, ""); err == nil {
			local = append(local, replies...)
		}
	}
	s.cacheEvents(roomID, local)
	s.applyThreadPage(roomID, session, local, "", false)
	s.notify()

	if !s.client.IsLoggedIn() {
		return nil
	}
	return s.paginateThread(ctx, roomID, session, rootID, "")
}

// PaginateThreadOlder loads the next older page of roomID's open thread.
func (s *Service) PaginateThreadOlder(ctx context.Context, roomID id.RoomID) error {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" {
		return nil
	}
	var session uint64
	var rootID id.EventID
	var token string
	s.store.WithLock(func(st *state.Store) {
		tt := st.ThreadTimelines[roomID]
		if tt == nil || tt.LoadingOlder || tt.HistoryStart == state.HistoryReached || tt.NextBatch == "" {
			return
		}
		tt.LoadingOlder = true
		session, rootID, token = tt.Session, tt.RootID, tt.NextBatch
	})
	if session == 0 {
		return nil
	}
	s.notify()
	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if tt := st.ThreadTimelines[roomID]; tt != nil && tt.Session == session {
				tt.LoadingOlder = false
			}
		})
		s.notify()
	}()
	return s.paginateThread(ctx, roomID, session, rootID, token)
}

func (s *Service) paginateThread(ctx context.Context, roomID id.RoomID, session uint64, rootID id.EventID, token string) error {
	resp, err := s.client.PaginateManual(ctx, roomID, rootID, token, mautrix.DirectionBackward, threadPageLimit)
	if err != nil {
		s.log.Debug().Err(err).Stringer("room_id", roomID).Stringer("thread_root", rootID).Msg("Thread pagination failed")
		return err
	}
	s.cacheEvents(roomID, resp.RelatedEvents, resp.Events)
	s.applyThreadPage(roomID, session, resp.Events, resp.NextBatch, true)
	s.refreshThreadSummaries(ctx, roomID, []id.EventID{rootID})
	return nil
}

// applyThreadPage merges evts into roomID's open thread if it is still
// session. With paged set, nextBatch is the server token for older replies.
func (s *Service) applyThreadPage(roomID id.RoomID, session uint64, evts []*database.Event, nextBatch string, paged bool) {
	msgs := make([]*state.Message, 0, len(evts))
	for _, ev := range evts {
		if msg := s.convertEvent(ev); msg != nil {
			msgs = append(msgs, msg)
		}
	}
	var missing []id.EventID
	s.store.WithLock(func(st *state.Store) {
		tt := st.ThreadTimelines[roomID]
		if tt == nil || tt.Session != session {
			return
		}
		for _, msg := range msgs {
			if msg.ThreadRoot == tt.RootID || msg.EventID == tt.RootID {
				st.UpsertThreadMessageLocked(roomID, msg)
			}
		}
		if paged {
			tt.NextBatch = nextBatch
			tt.HistoryStart = state.HistoryMore
			if nextBatch == "" {
				tt.HistoryStart = state.HistoryReached
			}
		}
		tt.Rev++
		missing = s.resolveSliceRepliesLocked(tt.Messages, nil)
	})
	s.resolvePendingRepliesAsync(roomID, missing)
}

// ThreadRootOf returns the root of the thread evtID belongs to, or "" when
// it is in the main timeline; it may fetch the event from the server.
func (s *Service) ThreadRootOf(ctx context.Context, roomID id.RoomID, evtID id.EventID) id.EventID {
	if root := s.threadRootOfEventID(ctx, roomID, evtID); root != "" || s.client == nil || !s.client.IsLoggedIn() {
		return root
	}
	ev, err := s.client.GetEvent(ctx, roomID, evtID)
	if err != nil {
		return ""
	}
	return threadRootOf(ev)
}

// CloseThread drops roomID's open thread.
func (s *Service) CloseThread(roomID id.RoomID) {
	if s == nil {
		return
	}
	var closed bool
	s.store.WithLock(func(st *state.Store) {
		closed = st.CloseThreadLocked(roomID)
	})
	if closed {
		s.notify()
	}
}
