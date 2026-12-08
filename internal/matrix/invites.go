// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"

	"crychic/internal/state"
)

// applyInvitesLocked mirrors hicli's invited_room table. hicli announces new
// invites but never announces their removal: a joined room shows up in Rooms
// and a rejected or revoked invite shows up in LeftRooms.
func applyInvitesLocked(st *state.Store, syncEvt *jsoncmd.SyncComplete) (added []state.Invite, removed []id.RoomID) {
	for _, ir := range syncEvt.InvitedRooms {
		if ir == nil {
			continue
		}
		_, existed := st.Invites[ir.ID]
		inv := convertInvite(ir, st.Account.UserID)
		st.Invites[ir.ID] = inv
		if !existed {
			added = append(added, inv)
		}
	}
	for roomID := range syncEvt.Rooms {
		if _, existed := st.Invites[roomID]; existed {
			delete(st.Invites, roomID)
			removed = append(removed, roomID)
		}
	}
	for _, roomID := range syncEvt.LeftRooms {
		if _, existed := st.Invites[roomID]; existed {
			delete(st.Invites, roomID)
			removed = append(removed, roomID)
		}
	}
	return added, removed
}

// AcceptInvite joins an invited room. The invite leaves the store when the
// joined room arrives in sync.
func (s *Service) AcceptInvite(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	// FromInvite makes hicli record a direct invite in m.direct before joining.
	_, err := s.client.API.JoinRoom(ctx, &jsoncmd.JoinRoomParams{
		RoomIDOrAlias: string(roomID),
		FromInvite:    true,
	})
	return err
}

// RejectInvite declines an invite. hicli's LeaveRoom also deletes the stored
// invite, which the server may never echo back as a left room.
func (s *Service) RejectInvite(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	_, err := s.client.API.LeaveRoom(ctx, &jsoncmd.LeaveRoomParams{RoomID: roomID})
	if err != nil && !inviteAlreadyGone(err) {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		delete(st.Invites, roomID)
		st.RebuildSpacesLocked()
	})
	s.notify()
	if s.notifications != nil {
		s.notifications.dismiss(roomID)
	}
	return nil
}

// RejectInviteAndIgnoreInviter ignores the inviter, then declines the invite.
// Ignoring first keeps a failed attempt retryable: the invite stays visible
// until both steps succeed, and ignoring twice is a no-op.
func (s *Service) RejectInviteAndIgnoreInviter(ctx context.Context, roomID id.RoomID) error {
	var inviter id.UserID
	s.store.WithRLock(func(st *state.Store) {
		inviter = st.Invites[roomID].Inviter
	})
	if inviter == "" {
		return fmt.Errorf("inviter of %s is unknown", roomID)
	}
	if err := s.ignoreUser(ctx, inviter); err != nil {
		return err
	}
	return s.RejectInvite(ctx, roomID)
}

// ignoreUser adds userID to m.ignored_user_list. It reads the list from the
// server rather than the synced copy so a change made on another device in
// the meantime is not overwritten.
func (s *Service) ignoreUser(ctx context.Context, userID id.UserID) error {
	if s.client == nil || s.client.Client == nil || userID == "" {
		return fmt.Errorf("client unavailable")
	}
	var content event.IgnoredUserListEventContent
	err := s.client.Client.GetAccountData(ctx, event.AccountDataIgnoredUserList.Type, &content)
	if err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	if _, ok := content.IgnoredUsers[userID]; ok {
		return nil
	}
	if content.IgnoredUsers == nil {
		content.IgnoredUsers = make(map[id.UserID]event.IgnoredUser)
	}
	content.IgnoredUsers[userID] = event.IgnoredUser{}
	return s.client.Client.SetAccountData(ctx, event.AccountDataIgnoredUserList.Type, &content)
}

// inviteAlreadyGone matches the leave errors after which hicli deletes the
// stored invite anyway: the invite was revoked or the room no longer exists.
func inviteAlreadyGone(err error) bool {
	return errors.Is(err, mautrix.MNotFound) ||
		errors.Is(err, mautrix.MForbidden) ||
		// Synapse answers M_UNKNOWN here instead of M_NOT_FOUND.
		strings.Contains(err.Error(), "Not a known room")
}

func convertInvite(ir *database.InvitedRoom, self id.UserID) state.Invite {
	inv := state.Invite{
		RoomID:     ir.ID,
		ColorIndex: state.ColorIndexFor(string(ir.ID)),
		ReceivedAt: ir.CreatedAt.Time,
	}
	var name string
	memberContent := make(map[id.UserID][]byte)
	for _, evt := range ir.InviteState {
		if evt == nil || evt.StateKey == nil {
			continue
		}
		raw := evt.Content.VeryRaw
		switch evt.Type.Type {
		case event.StateCreate.Type:
			inv.IsSpace = gjson.GetBytes(raw, "type").Str == string(event.RoomTypeSpace)
		case event.StateRoomName.Type:
			name = gjson.GetBytes(raw, "name").Str
		case event.StateCanonicalAlias.Type:
			inv.CanonicalAlias = id.RoomAlias(gjson.GetBytes(raw, "alias").Str)
		case event.StateTopic.Type:
			inv.Topic = gjson.GetBytes(raw, "topic").Str
		case event.StateRoomAvatar.Type:
			inv.AvatarMXC = id.ContentURIString(gjson.GetBytes(raw, "url").Str)
		case event.StateEncryption.Type:
			inv.IsEncrypted = gjson.GetBytes(raw, "algorithm").Str != ""
		case event.StateMember.Type:
			target := id.UserID(*evt.StateKey)
			memberContent[target] = raw
			if target == self && gjson.GetBytes(raw, "membership").Str == string(event.MembershipInvite) {
				inv.Inviter = evt.Sender
				inv.IsDirect = gjson.GetBytes(raw, "is_direct").Bool()
				inv.Reason = gjson.GetBytes(raw, "reason").Str
			}
		}
	}
	if inv.Inviter != "" {
		inv.InviterName = string(inv.Inviter)
		if raw, ok := memberContent[inv.Inviter]; ok {
			if dn := gjson.GetBytes(raw, "displayname").Str; dn != "" {
				inv.InviterName = dn
			}
			inv.InviterAvatarMXC = id.ContentURIString(gjson.GetBytes(raw, "avatar_url").Str)
		}
	}
	switch {
	case name != "":
		inv.Name = name
	case inv.CanonicalAlias != "":
		inv.Name = string(inv.CanonicalAlias)
	case inv.IsDirect && inv.InviterName != "":
		inv.Name = inv.InviterName
	default:
		inv.Name = string(inv.RoomID)
	}
	inv.Abbr = state.AbbrFor(inv.Name)
	return inv
}
