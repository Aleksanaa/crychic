// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// CanPinMessages reports whether the logged-in user has power level to update
// m.room.pinned_events in roomID.
func (s *Service) CanPinMessages(ctx context.Context, roomID id.RoomID) bool {
	if s == nil || s.client == nil || s.client.ClientStore == nil || roomID == "" {
		return false
	}
	self := s.selfUserID()
	if self == "" {
		return false
	}
	pl, err := s.client.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil || pl == nil {
		return false
	}
	return pl.GetUserLevel(self) >= pl.GetEventLevel(event.StatePinnedEvents)
}

// LoadRoomPinnedMessages reads the room's m.room.pinned_events state event from
// local storage, resolves snippets from timeline/DB, and asynchronously fetches
// any pinned events not yet in local storage.
func (s *Service) LoadRoomPinnedMessages(ctx context.Context, roomID id.RoomID) {
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" {
		return
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StatePinnedEvents, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		s.store.WithLock(func(st *state.Store) {
			delete(st.PinnedMessages, roomID)
		})
		return
	}
	var content event.PinnedEventsEventContent
	if json.Unmarshal(evt.Content, &content) != nil {
		return
	}
	s.applyPinnedEventIDs(ctx, roomID, content.Pinned)
}

func (s *Service) applyPinnedEventIDs(ctx context.Context, roomID id.RoomID, rawIDs []id.EventID) {
	// Deduplicate while reversing so the most recently pinned message is first.
	ordered := make([]id.EventID, 0, len(rawIDs))
	seen := make(map[id.EventID]struct{}, len(rawIDs))
	for i := len(rawIDs) - 1; i >= 0; i-- {
		eid := rawIDs[i]
		if eid == "" {
			continue
		}
		if _, dup := seen[eid]; dup {
			continue
		}
		seen[eid] = struct{}{}
		ordered = append(ordered, eid)
	}

	if len(ordered) == 0 {
		s.store.WithLock(func(st *state.Store) {
			delete(st.PinnedMessages, roomID)
		})
		s.notify()
		return
	}

	// Build initial list from in-memory timelines and local DB.
	timelineByID := make(map[id.EventID]*state.Message)
	s.store.WithRLock(func(st *state.Store) {
		for _, tl := range [][]*state.Message{st.Timelines[roomID], st.ActiveTimelineLocked(roomID)} {
			for _, m := range tl {
				if m != nil && m.EventID != "" {
					timelineByID[m.EventID] = m
				}
			}
		}
	})

	pins := make([]state.PinnedMessage, 0, len(ordered))
	var missing []id.EventID
	for _, eid := range ordered {
		if m, ok := timelineByID[eid]; ok {
			pins = append(pins, pinnedFromMessage(m))
			continue
		}
		if s.client != nil && s.client.DB != nil {
			if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eid); err == nil && ev != nil {
				if m := s.convertEvent(ev); m != nil {
					pins = append(pins, pinnedFromMessage(m))
					continue
				}
			}
		}
		pins = append(pins, state.PinnedMessage{
			EventID: eid,
			Preview: state.MessagePreview{Kind: state.PreviewLoadingPinned},
		})
		missing = append(missing, eid)
	}

	s.store.WithLock(func(st *state.Store) {
		st.PinnedMessages[roomID] = pins
	})
	s.notify()

	if len(missing) > 0 && s.client != nil {
		go s.resolveMissingPinnedEvents(roomID, missing)
	}
}

func pinnedFromMessage(m *state.Message) state.PinnedMessage {
	preview := BuildMessagePreview(m, "", true)
	if !preview.HasContent() {
		preview = state.MessagePreview{Kind: state.PreviewMessage}
	}
	pm := state.PinnedMessage{
		EventID:    m.EventID,
		Sender:     m.Sender,
		SenderName: m.SenderName,
		Preview:    preview,
		Timestamp:  m.Timestamp,
		Resolved:   true,
	}
	if m.ServerNotice != nil && !m.IsRedacted {
		pm.Body = m.Body
		pm.ServerNotice = m.ServerNotice
	}
	return pm
}

func (s *Service) resolveMissingPinnedEvents(roomID id.RoomID, ids []id.EventID) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	changed := false
	for _, eid := range ids {
		ev, err := s.client.GetEvent(ctx, roomID, eid)
		if err != nil || ev == nil {
			continue
		}
		m := s.convertEvent(ev)
		if m == nil {
			continue
		}
		pm := pinnedFromMessage(m)
		s.store.WithLock(func(st *state.Store) {
			list := st.PinnedMessages[roomID]
			for i := range list {
				if list[i].EventID == eid {
					list[i] = pm
					changed = true
				}
			}
		})
	}
	if changed {
		s.notify()
	}
}

func (s *Service) currentPinnedIDs(ctx context.Context, roomID id.RoomID) []id.EventID {
	if s == nil || s.client == nil || s.client.DB == nil {
		return nil
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StatePinnedEvents, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		return nil
	}
	var content event.PinnedEventsEventContent
	if json.Unmarshal(evt.Content, &content) != nil {
		return nil
	}
	return content.Pinned
}

// PinMessage adds eventID to the room's m.room.pinned_events state event.
func (s *Service) PinMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return errors.New("not connected")
	}
	if roomID == "" || eventID == "" {
		return errors.New("invalid message")
	}
	cur := s.currentPinnedIDs(ctx, roomID)
	if slices.Contains(cur, eventID) {
		return nil
	}
	next := append(slices.Clone(cur), eventID)
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StatePinnedEvents, "", &event.PinnedEventsEventContent{
		Pinned: next,
	}); err != nil {
		return err
	}
	s.applyPinnedEventIDs(ctx, roomID, next)
	return nil
}

// UnpinMessage removes eventID from the room's m.room.pinned_events state event.
func (s *Service) UnpinMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return errors.New("not connected")
	}
	if roomID == "" || eventID == "" {
		return errors.New("invalid message")
	}
	cur := s.currentPinnedIDs(ctx, roomID)
	next := make([]id.EventID, 0, len(cur))
	for _, eid := range cur {
		if eid != eventID {
			next = append(next, eid)
		}
	}
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StatePinnedEvents, "", &event.PinnedEventsEventContent{
		Pinned: next,
	}); err != nil {
		return err
	}
	s.applyPinnedEventIDs(ctx, roomID, next)
	return nil
}
