// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const ignoredUsersKey = "ignored_users"

// revealPageSize bounds each local timeline read when restoring messages from
// a user who is no longer ignored.
const revealPageSize = 200

// parseIgnoredUsers returns the sorted user IDs in m.ignored_user_list.
// Missing or malformed content ignores nobody.
func parseIgnoredUsers(raw []byte) []id.UserID {
	if len(raw) == 0 {
		return nil
	}
	var content struct {
		IgnoredUsers map[id.UserID]json.RawMessage `json:"ignored_users"`
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return nil
	}
	users := make([]id.UserID, 0, len(content.IgnoredUsers))
	for uid := range content.IgnoredUsers {
		if uid != "" {
			users = append(users, uid)
		}
	}
	slices.Sort(users)
	return users
}

// buildIgnoredUserList adds or removes userID in m.ignored_user_list content,
// keeping other users' per-user objects and unknown top-level keys untouched.
// changed is false when the list already has the requested state.
func buildIgnoredUserList(existing []byte, userID id.UserID, ignore bool) (content map[string]json.RawMessage, users []id.UserID, changed bool, err error) {
	content = make(map[string]json.RawMessage)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil {
			return nil, nil, false, err
		}
		if content == nil {
			content = make(map[string]json.RawMessage)
		}
	}
	list := make(map[id.UserID]json.RawMessage)
	if raw, ok := content[ignoredUsersKey]; ok && string(raw) != "null" {
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, nil, false, err
		}
		if list == nil {
			list = make(map[id.UserID]json.RawMessage)
		}
	}
	_, present := list[userID]
	if present != ignore {
		changed = true
		if ignore {
			list[userID] = json.RawMessage(`{}`)
		} else {
			delete(list, userID)
		}
		encoded, err := json.Marshal(list)
		if err != nil {
			return nil, nil, false, err
		}
		content[ignoredUsersKey] = encoded
	}
	for uid := range list {
		users = append(users, uid)
	}
	slices.Sort(users)
	return content, users, changed, nil
}

func (s *Service) isIgnoredSender(userID id.UserID) bool {
	set := s.ignoredUsers.Load()
	if set == nil {
		return false
	}
	_, ok := (*set)[userID]
	return ok
}

// setIgnoredUsersLocked makes users the ignored list and hides non-state
// events from newly ignored users in the loaded timelines, as the server only
// stops sending their future events. It returns the users no longer ignored,
// whose hidden messages the caller restores with revealUsers.
func (s *Service) setIgnoredUsersLocked(st *state.Store, users []id.UserID) (unignored []id.UserID) {
	next := make(map[id.UserID]struct{}, len(users))
	for _, uid := range users {
		next[uid] = struct{}{}
	}
	added := make(map[id.UserID]struct{})
	if prev := s.ignoredUsers.Load(); prev != nil {
		for uid := range *prev {
			if _, ok := next[uid]; !ok {
				unignored = append(unignored, uid)
			}
		}
		for uid := range next {
			if _, ok := (*prev)[uid]; !ok {
				added[uid] = struct{}{}
			}
		}
	} else {
		added = next
	}
	s.ignoredUsers.Store(&next)
	st.Account.IgnoredUsers = users
	if len(added) > 0 {
		hideIgnoredMessagesLocked(st, added)
	}
	return unignored
}

func hideIgnoredMessagesLocked(st *state.Store, users map[id.UserID]struct{}) {
	keep := func(msgs []*state.Message) ([]*state.Message, bool) {
		out := make([]*state.Message, 0, len(msgs))
		for _, m := range msgs {
			if m != nil && !m.IsStatus {
				if _, ok := users[m.Sender]; ok {
					continue
				}
			}
			out = append(out, m)
		}
		return out, len(out) != len(msgs)
	}
	for roomID, tl := range st.Timelines {
		if out, removed := keep(tl); removed {
			st.Timelines[roomID] = out
			st.TimelineRev[roomID]++
			updateRoomPreviewFromTimelineLocked(st, roomID)
		}
	}
	for _, ft := range st.FocusedTimelines {
		if ft == nil {
			continue
		}
		if out, removed := keep(ft.Messages); removed {
			ft.Messages = out
			ft.Rev++
		}
	}
}

// revealUsers restores messages from users who are no longer ignored within
// the range each room has loaded, read from the local timeline. Messages older
// than the earliest loaded one return through normal older-history loading,
// unless the room already reached its start. Events the server withheld while
// they were ignored stay missing until a fresh sync.
func (s *Service) revealUsers(ctx context.Context, users []id.UserID) {
	if len(users) == 0 || s.client == nil || s.client.DB == nil {
		return
	}
	wanted := make(map[id.UserID]struct{}, len(users))
	for _, uid := range users {
		wanted[uid] = struct{}{}
	}
	earliest := make(map[id.RoomID]database.TimelineRowID)
	s.store.WithRLock(func(st *state.Store) {
		for roomID, tl := range st.Timelines {
			minID, ok := earliestTimelineRowID(tl)
			if r := st.Rooms[roomID]; r != nil && r.HistoryStart == state.HistoryReached {
				minID, ok = 0, true
			}
			if ok {
				earliest[roomID] = minID
			}
		}
	})
	revealed := false
	for roomID, minID := range earliest {
		var msgs []*state.Message
		before := database.TimelineRowID(math.MaxInt64)
		for before > minID {
			evts, err := s.client.DB.Timeline.Get(ctx, roomID, revealPageSize, before)
			if err != nil {
				s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("Failed to read timeline to reveal unignored users")
				break
			}
			for _, ev := range evts {
				if ev.TimelineRowID < minID {
					continue
				}
				if _, ok := wanted[ev.Sender]; !ok {
					continue
				}
				if msg := s.convertEvent(ev); msg != nil {
					msgs = append(msgs, msg)
				}
			}
			if len(evts) < revealPageSize {
				break
			}
			before = evts[len(evts)-1].TimelineRowID
		}
		if len(msgs) == 0 {
			continue
		}
		revealed = true
		s.store.WithLock(func(st *state.Store) {
			for _, msg := range msgs {
				st.UpsertMessageLocked(roomID, msg)
			}
			s.backfillTimelineProfilesLocked(st, roomID)
			updateRoomPreviewFromTimelineLocked(st, roomID)
		})
	}
	if revealed {
		s.notify()
	}
}

func applyIgnoredUserListLocked(s *Service, st *state.Store, accountData map[event.Type]*database.AccountData) (unignored []id.UserID) {
	ad, ok := accountData[event.AccountDataIgnoredUserList]
	if !ok {
		return nil
	}
	var users []id.UserID
	if ad != nil {
		users = parseIgnoredUsers(ad.Content)
	}
	if slices.Equal(users, st.Account.IgnoredUsers) {
		return nil
	}
	return s.setIgnoredUsersLocked(st, users)
}

func (s *Service) loadIgnoredUserList(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, event.AccountDataIgnoredUserList)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read ignored user list from local DB")
		return
	}
	var users []id.UserID
	if ad != nil {
		users = parseIgnoredUsers(ad.Content)
	}
	s.store.WithLock(func(st *state.Store) {
		s.setIgnoredUsersLocked(st, users)
	})
}

// IgnoreUser adds userID to the account's ignored user list and hides their
// messages.
func (s *Service) IgnoreUser(ctx context.Context, userID id.UserID) error {
	return s.setUserIgnored(ctx, userID, true)
}

// UnignoreUser removes userID from the account's ignored user list and shows
// their already loaded messages again.
func (s *Service) UnignoreUser(ctx context.Context, userID id.UserID) error {
	return s.setUserIgnored(ctx, userID, false)
}

// setUserIgnored reads the list from the server rather than the synced copy so
// a change made on another device in the meantime is not overwritten.
func (s *Service) setUserIgnored(ctx context.Context, userID id.UserID, ignore bool) error {
	if s.client == nil || s.client.Client == nil || userID == "" {
		return ErrClientUnavailable
	}
	if userID == s.client.Client.UserID {
		return ErrIgnoreSelf
	}
	s.ignoreMu.Lock()
	defer s.ignoreMu.Unlock()

	var existing json.RawMessage
	err := s.client.Client.GetAccountData(ctx, event.AccountDataIgnoredUserList.Type, &existing)
	if err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	content, users, changed, err := buildIgnoredUserList(existing, userID, ignore)
	if err != nil {
		return err
	}
	if changed {
		if err := s.client.Client.SetAccountData(ctx, event.AccountDataIgnoredUserList.Type, content); err != nil {
			return err
		}
	}
	var unignored []id.UserID
	s.store.WithLock(func(st *state.Store) {
		unignored = s.setIgnoredUsersLocked(st, users)
	})
	s.notify()
	s.revealUsers(ctx, unignored)
	return nil
}
