// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// RoomModerationCaps describes the current user's moderation permissions in a room.
type RoomModerationCaps struct {
	OwnPowerLevel         int
	InviteLevel           int
	KickLevel             int
	BanLevel              int
	PowerLevelsEventLevel int
	CanInvite             bool
	CanKick               bool
	CanBan                bool
	CanChangePowerLevels  bool
}

// CanKickUser reports whether the current user can kick a member at targetLevel.
func (c RoomModerationCaps) CanKickUser(targetLevel int) bool {
	return c.CanKick && c.OwnPowerLevel > targetLevel
}

// CanBanUser reports whether the current user can ban a member at targetLevel.
func (c RoomModerationCaps) CanBanUser(targetLevel int) bool {
	return c.CanBan && c.OwnPowerLevel > targetLevel
}

// CanChangeUserLevel reports whether the current user can change a member's power level.
func (c RoomModerationCaps) CanChangeUserLevel(targetLevel int) bool {
	return c.CanChangePowerLevels && c.OwnPowerLevel > targetLevel
}

// BannedMember describes a user currently banned from a room.
type BannedMember struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	Reason      string
}

func (s *Service) roomCreateEvent(ctx context.Context, roomID id.RoomID) *event.Event {
	if roomID == "" {
		return nil
	}
	s.mu.Lock()
	cached := s.createEvents[roomID]
	s.mu.Unlock()
	if cached != nil {
		return cached
	}
	if s.client == nil || s.client.DB == nil {
		return nil
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateCreate, "")
	if err != nil || evt == nil {
		return nil
	}
	createEvt := parseCreateEvent(roomID, evt)
	if createEvt == nil {
		return nil
	}
	s.mu.Lock()
	if s.createEvents == nil {
		s.createEvents = make(map[id.RoomID]*event.Event)
	}
	s.createEvents[roomID] = createEvt
	s.mu.Unlock()
	return createEvt
}

func (s *Service) roomPowerLevels(ctx context.Context, roomID id.RoomID) *event.PowerLevelsEventContent {
	if roomID == "" {
		return nil
	}
	s.mu.Lock()
	cached := s.powerLevels[roomID]
	s.mu.Unlock()
	if cached != nil {
		if cached.CreateEvent == nil {
			if createEvt := s.roomCreateEvent(ctx, roomID); createEvt != nil {
				s.mu.Lock()
				cached.CreateEvent = createEvt
				s.mu.Unlock()
			}
		}
		return cached
	}
	createEvt := s.roomCreateEvent(ctx, roomID)
	if s.client == nil || s.client.DB == nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StatePowerLevels, "")
	if err != nil || evt == nil || len(evt.Content) == 0 {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	var pl event.PowerLevelsEventContent
	if err := json.Unmarshal(evt.Content, &pl); err != nil {
		if createEvt != nil {
			return &event.PowerLevelsEventContent{CreateEvent: createEvt}
		}
		return nil
	}
	pl.CreateEvent = createEvt
	s.mu.Lock()
	if s.powerLevels == nil {
		s.powerLevels = make(map[id.RoomID]*event.PowerLevelsEventContent)
	}
	s.powerLevels[roomID] = &pl
	s.mu.Unlock()
	return &pl
}

// GetRoomModerationCaps returns the current user's moderation capabilities in roomID.
func (s *Service) GetRoomModerationCaps(ctx context.Context, roomID id.RoomID) RoomModerationCaps {
	if roomID == "" {
		return RoomModerationCaps{}
	}
	selfID := s.selfUserID()
	if selfID == "" {
		return RoomModerationCaps{}
	}
	pl := s.roomPowerLevels(ctx, roomID)
	if pl == nil {
		// No power levels event cached yet: default Matrix spec values.
		return RoomModerationCaps{
			InviteLevel:           0,
			KickLevel:             50,
			BanLevel:              50,
			PowerLevelsEventLevel: 50,
		}
	}
	own := pl.GetUserLevel(selfID)
	inviteLvl := pl.Invite()
	kickLvl := pl.Kick()
	banLvl := pl.Ban()
	plLvl := pl.GetEventLevel(event.StatePowerLevels)
	return RoomModerationCaps{
		OwnPowerLevel:         own,
		InviteLevel:           inviteLvl,
		KickLevel:             kickLvl,
		BanLevel:              banLvl,
		PowerLevelsEventLevel: plLvl,
		CanInvite:             own >= inviteLvl,
		CanKick:               own >= kickLvl,
		CanBan:                own >= banLvl,
		CanChangePowerLevels:  own >= plLvl,
	}
}

// GetMemberPowerLevel returns userID's power level in roomID.
func (s *Service) GetMemberPowerLevel(ctx context.Context, roomID id.RoomID, userID id.UserID) int {
	if roomID == "" || userID == "" {
		return 0
	}
	pl := s.roomPowerLevels(ctx, roomID)
	if pl == nil {
		return 0
	}
	return pl.GetUserLevel(userID)
}

// InviteUser invites userID into roomID.
func (s *Service) InviteUser(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	uid := id.UserID(strings.TrimSpace(string(userID)))
	if !strings.HasPrefix(string(uid), "@") || !strings.Contains(string(uid), ":") {
		return fmt.Errorf("enter a full Matrix ID (e.g. @user:example.org)")
	}
	_, err := s.client.Client.InviteUser(ctx, roomID, &mautrix.ReqInviteUser{UserID: uid})
	return err
}

// KickUser removes userID from roomID with an optional reason.
func (s *Service) KickUser(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || userID == "" {
		return fmt.Errorf("client unavailable")
	}
	_, err := s.client.Client.KickUser(ctx, roomID, &mautrix.ReqKickUser{
		UserID: userID,
		Reason: strings.TrimSpace(reason),
	})
	return err
}

// BanUser bans userID from roomID with an optional reason.
func (s *Service) BanUser(ctx context.Context, roomID id.RoomID, userID id.UserID, reason string) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || userID == "" {
		return fmt.Errorf("client unavailable")
	}
	_, err := s.client.Client.BanUser(ctx, roomID, &mautrix.ReqBanUser{
		UserID: userID,
		Reason: strings.TrimSpace(reason),
	})
	return err
}

// UnbanUser unbans userID from roomID.
func (s *Service) UnbanUser(ctx context.Context, roomID id.RoomID, userID id.UserID) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || userID == "" {
		return fmt.Errorf("client unavailable")
	}
	_, err := s.client.Client.UnbanUser(ctx, roomID, &mautrix.ReqUnbanUser{
		UserID: userID,
	})
	return err
}

// SetMemberPowerLevel updates userID's power level in roomID's m.room.power_levels state event.
func (s *Service) SetMemberPowerLevel(ctx context.Context, roomID id.RoomID, userID id.UserID, level int) error {
	if s.client == nil || s.client.Client == nil || roomID == "" || userID == "" {
		return fmt.Errorf("client unavailable")
	}
	pl := &event.PowerLevelsEventContent{}
	if err := s.client.Client.StateEvent(ctx, roomID, event.StatePowerLevels, "", pl); err != nil {
		// Fall back to local cached power levels if server state fetch fails.
		if cached := s.roomPowerLevels(ctx, roomID); cached != nil {
			pl = cached.Clone()
		} else {
			return fmt.Errorf("fetch power levels: %w", err)
		}
	}
	pl.CreateEvent = s.roomCreateEvent(ctx, roomID)
	pl.SetUserLevel(userID, level)
	if _, err := s.client.Client.SendStateEvent(ctx, roomID, event.StatePowerLevels, "", pl); err != nil {
		return err
	}

	plCopy := pl.Clone()
	s.mu.Lock()
	if s.powerLevels == nil {
		s.powerLevels = make(map[id.RoomID]*event.PowerLevelsEventContent)
	}
	s.powerLevels[roomID] = plCopy
	s.mu.Unlock()

	// Optimistically update the member list power level and role label.
	s.store.WithLock(func(st *state.Store) {
		members := st.Members[roomID]
		for i := range members {
			if members[i].UserID == userID {
				members[i].PowerLevel = level
				members[i].RoleLabel = formatPowerRole(level)
				break
			}
		}
		st.MembersRev[roomID]++
	})
	s.notify()
	return nil
}

// GetBannedMembers returns all users currently banned in roomID from local state.
func (s *Service) GetBannedMembers(ctx context.Context, roomID id.RoomID) []BannedMember {
	if s.client == nil || s.client.DB == nil || roomID == "" {
		return nil
	}
	evts, err := s.client.DB.CurrentState.GetMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	var out []BannedMember
	for _, evt := range evts {
		if evt == nil || evt.StateKey == nil || *evt.StateKey == "" || len(evt.Content) == 0 {
			continue
		}
		var mc event.MemberEventContent
		if err := json.Unmarshal(evt.Content, &mc); err != nil {
			continue
		}
		if mc.Membership != event.MembershipBan {
			continue
		}
		uid := id.UserID(*evt.StateKey)
		name := mc.Displayname
		if name == "" {
			name = string(uid)
		}
		out = append(out, BannedMember{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   mc.AvatarURL,
			ColorIndex:  state.ColorIndexFor(string(uid)),
			Reason:      mc.Reason,
		})
	}
	slices.SortFunc(out, func(a, b BannedMember) int {
		return strings.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
	return out
}
