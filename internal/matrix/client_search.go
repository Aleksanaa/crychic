// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"slices"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"
)

// SearchLocal runs a fast local search across synced messages.
func (s *Service) SearchLocal(ctx context.Context, query string, roomID id.RoomID) ([]state.SearchHit, error) {
	evts, err := s.searchEvents(ctx, query, roomID, 50)
	if err != nil {
		return nil, err
	}
	return s.eventsToSearchHits(evts), nil
}

// searchEvents loads the newest stored messages matching query, newest first.
func (s *Service) searchEvents(ctx context.Context, query string, roomID id.RoomID, limit int) ([]*database.Event, error) {
	if s.client == nil || s.sqlDB == nil {
		return nil, nil
	}
	ids, err := searchEventRowIDs(ctx, s.sqlDB, query, roomID, limit)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, ids...)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(evts, func(a, b *database.Event) int { return b.Timestamp.Compare(a.Timestamp.Time) })
	return evts, nil
}

// SearchServer runs a server-side search across unencrypted rooms on the homeserver.
func (s *Service) SearchServer(ctx context.Context, query string, roomID id.RoomID) ([]state.SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" || s.client == nil || s.client.API == nil {
		return nil, nil
	}
	var roomIDs []id.RoomID
	if roomID != "" {
		roomIDs = []id.RoomID{roomID}
	}
	resp, err := s.client.API.SearchServer(ctx, &jsoncmd.SearchServerParams{
		SearchTerm: query,
		RoomIDs:    roomIDs,
		Limit:      50,
		SortByTime: true,
	})
	if err != nil {
		return nil, err
	}
	return s.eventsToSearchHits(resp.Events), nil
}

// GetRecentMentions returns recent synced messages mentioning the current user.
func (s *Service) GetRecentMentions(ctx context.Context) ([]state.SearchHit, error) {
	if s.client == nil {
		return nil, nil
	}
	var selfID id.UserID
	var displayName string
	s.store.WithRLock(func(st *state.Store) {
		selfID = st.Account.UserID
		displayName = strings.TrimSpace(st.Account.DisplayName)
	})
	if selfID == "" {
		return nil, nil
	}
	localpart, _, _ := selfID.Parse()
	terms := []string{string(selfID)}
	if localpart != "" && localpart != string(selfID) {
		terms = append(terms, localpart)
	}
	if displayName != "" && !strings.EqualFold(displayName, localpart) && !strings.EqualFold(displayName, string(selfID)) {
		terms = append(terms, displayName)
	}

	seen := make(map[id.EventID]bool)
	var hits []state.SearchHit
	for _, term := range terms {
		evts, err := s.searchEvents(ctx, term, "", 40)
		if err != nil {
			continue
		}
		for _, evt := range evts {
			if evt == nil || evt.Sender == selfID || seen[evt.ID] {
				continue
			}
			msg := s.convertEvent(evt)
			if msg == nil {
				continue
			}
			seen[evt.ID] = true
			rname := string(evt.RoomID)
			s.store.WithRLock(func(st *state.Store) {
				if r, ok := st.Rooms[evt.RoomID]; ok && r.Name != "" {
					rname = r.Name
				}
			})
			hits = append(hits, state.SearchHit{
				RoomID:     evt.RoomID,
				RoomName:   rname,
				EventID:    evt.ID,
				SenderName: msg.SenderName,
				Body:       msg.Body,
				Timestamp:  msg.Timestamp,
			})
		}
	}
	// Sort newest first.
	for i := 0; i < len(hits); i++ {
		for j := i + 1; j < len(hits); j++ {
			if hits[j].Timestamp.After(hits[i].Timestamp) {
				hits[i], hits[j] = hits[j], hits[i]
			}
		}
	}
	if len(hits) > 50 {
		hits = hits[:50]
	}
	return hits, nil
}

func (s *Service) eventsToSearchHits(evts []*database.Event) []state.SearchHit {
	hits := make([]state.SearchHit, 0, len(evts))
	s.store.WithRLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil {
				continue
			}
			msg := s.convertEvent(evt)
			if msg == nil {
				continue
			}
			rname := string(evt.RoomID)
			if r, ok := st.Rooms[evt.RoomID]; ok && r.Name != "" {
				rname = r.Name
			}
			hits = append(hits, state.SearchHit{
				RoomID:     evt.RoomID,
				RoomName:   rname,
				EventID:    evt.ID,
				SenderName: msg.SenderName,
				Body:       msg.Body,
				Timestamp:  msg.Timestamp,
			})
		}
	})
	return hits
}
