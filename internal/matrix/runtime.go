// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"github.com/tidwall/gjson"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type memberMeta struct {
	DisplayName string
	AvatarMXC   id.ContentURIString
	Membership  string
}

// storeLocalAccount shows the stored account as logged in.
func (s *Service) storeLocalAccount(acc *database.Account) {
	s.store.WithLock(func(st *state.Store) {
		st.Account.Initialized = true
		st.Account.LoggedIn = true
		st.Account.UserID = acc.UserID
		st.Account.DeviceID = acc.DeviceID
		st.Account.HomeserverURL = acc.HomeserverURL
		if acc.DisplayName != "" {
			st.Account.DisplayName = acc.DisplayName
		} else {
			st.Account.DisplayName = string(acc.UserID)
		}
		st.Account.AvatarMXC = acc.AvatarURL.CUString()
	})
}

// SetActiveRoom records the room currently shown by the UI so background
// sync, avatar prewarming, presence fetches, and LRU eviction pin it without
// reading UI navigation state back from state.Store.
func (s *Service) SetActiveRoom(roomID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeRoom = roomID
	s.mu.Unlock()
}

// ActiveRoom returns the room currently pinned as active.
func (s *Service) ActiveRoom() id.RoomID {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	rid := s.activeRoom
	s.mu.Unlock()
	return rid
}

// SetActiveSpace records the rail space currently shown by the UI.
func (s *Service) SetActiveSpace(spaceID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeSpace = spaceID
	s.mu.Unlock()
}

// ActiveSpace returns the rail space currently selected, defaulting to Home.
func (s *Service) ActiveSpace() id.RoomID {
	if s == nil {
		return state.SpaceIDHome
	}
	s.mu.Lock()
	sid := s.activeSpace
	s.mu.Unlock()
	if sid == "" {
		return state.SpaceIDHome
	}
	return sid
}

// InitialSelection returns the restored space and room resolved during local preload.
func (s *Service) InitialSelection() (spaceID, roomID id.RoomID) {
	if s == nil {
		return state.SpaceIDHome, ""
	}
	s.mu.Lock()
	spaceID, roomID = s.activeSpace, s.activeRoom
	s.mu.Unlock()
	if spaceID == "" {
		spaceID = state.SpaceIDHome
	}
	return spaceID, roomID
}

// SetPreferredSelection sets the space and room to restore when loading local state.
func (s *Service) SetPreferredSelection(spaceID, roomID id.RoomID) {
	s.mu.Lock()
	s.preferredSpace = spaceID
	s.preferredRoom = roomID
	s.mu.Unlock()
}

func (s *Service) clearMemoryCaches() {
	s.mu.Lock()
	clear(s.loadedRooms)
	clear(s.paginating)
	s.roomLRU.Clear()
	clear(s.memberNames)
	clear(s.powerLevels)
	clear(s.createEvents)
	clear(s.joinRules)
	clear(s.roomJoinRules)
	clear(s.roomMediaPreview)
	clear(s.revealedMedia)
	clear(s.canonicalAliases)
	s.eventCache.Clear()
	clear(s.replyFetching)
	clear(s.replyMisses)
	clear(s.presenceFetched)
	clear(s.sentReceipts)
	clear(s.presenceInflight)
	s.presenceUnsupported = false
	clear(s.senderInsecure)
	clear(s.userProfiles)
	s.mu.Unlock()
}

func (s *Service) roomMembersSnapshot(roomID id.RoomID) []state.Member {
	if s == nil || roomID == "" {
		return nil
	}
	var out []state.Member
	s.store.WithRLock(func(st *state.Store) {
		if ms := st.Members[roomID]; len(ms) > 0 {
			out = append([]state.Member(nil), ms...)
		}
	})
	return out
}

func (s *Service) notify() {
	if s.onChange != nil {
		s.onChange()
	}
}

func (s *Service) selfUserID() id.UserID {
	var uid id.UserID
	s.store.WithRLock(func(st *state.Store) {
		uid = st.Account.UserID
	})
	return uid
}

func (s *Service) cacheStateEventLocked(roomID id.RoomID, ev *database.Event) {
	if ev == nil || ev.StateKey == nil {
		return
	}
	switch ev.Type {
	case event.StateMember.Type:
		uid := id.UserID(*ev.StateKey)
		membership := gjson.GetBytes(ev.Content, "membership").Str
		if s.memberNames[roomID] == nil {
			s.memberNames[roomID] = make(map[id.UserID]memberMeta)
		}
		prev := s.memberNames[roomID][uid]
		meta := memberMeta{
			DisplayName: gjson.GetBytes(ev.Content, "displayname").Str,
			AvatarMXC:   id.ContentURIString(gjson.GetBytes(ev.Content, "avatar_url").Str),
			Membership:  membership,
		}
		// On leave/ban, preserve previous display name and avatar for rendering
		// historical messages while excluding the user from active room members.
		if meta.DisplayName == "" {
			meta.DisplayName = prev.DisplayName
		}
		if meta.AvatarMXC == "" {
			meta.AvatarMXC = prev.AvatarMXC
		}
		s.memberNames[roomID][uid] = meta
	case event.StateCreate.Type:
		if createEvt := parseCreateEvent(roomID, ev); createEvt != nil {
			if s.createEvents == nil {
				s.createEvents = make(map[id.RoomID]*event.Event)
			}
			s.createEvents[roomID] = createEvt
			if pl := s.powerLevels[roomID]; pl != nil {
				pl.CreateEvent = createEvt
			}
		}
	case event.StatePowerLevels.Type:
		var pl event.PowerLevelsEventContent
		if err := json.Unmarshal(ev.Content, &pl); err == nil {
			pl.CreateEvent = s.createEvents[roomID]
			if s.powerLevels == nil {
				s.powerLevels = make(map[id.RoomID]*event.PowerLevelsEventContent)
			}
			s.powerLevels[roomID] = &pl
		}
	case event.StateJoinRules.Type:
		delete(s.joinRules, roomID)
		if s.roomJoinRules == nil {
			s.roomJoinRules = make(map[id.RoomID]event.JoinRule)
		}
		s.roomJoinRules[roomID] = event.JoinRule(gjson.GetBytes(ev.Content, "join_rule").Str)
	case event.StateCanonicalAlias.Type:
		delete(s.canonicalAliases, roomID)
	}
}

func (s *Service) resolveMemberName(roomID id.RoomID, uid id.UserID) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.memberNames[roomID]; ok {
		if meta, ok := m[uid]; ok && meta.DisplayName != "" {
			return meta.DisplayName
		}
	}
	return string(uid)
}

func (s *Service) resolveMemberAvatar(roomID id.RoomID, uid id.UserID) id.ContentURIString {
	s.mu.Lock()
	defer s.mu.Unlock()
	if m, ok := s.memberNames[roomID]; ok {
		return m[uid].AvatarMXC
	}
	return ""
}
