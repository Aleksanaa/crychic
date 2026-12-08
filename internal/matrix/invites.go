// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"

	"crychic/internal/state"
)

// applyInvitesLocked mirrors hicli's invited_room table. hicli announces new
// invites but never announces their removal: a joined room shows up in Rooms
// and a rejected or revoked invite shows up in LeftRooms.
func applyInvitesLocked(st *state.Store, syncEvt *jsoncmd.SyncComplete) {
	for _, ir := range syncEvt.InvitedRooms {
		if ir != nil {
			st.Invites[ir.ID] = convertInvite(ir, st.Account.UserID)
		}
	}
	for roomID := range syncEvt.Rooms {
		delete(st.Invites, roomID)
	}
	for _, roomID := range syncEvt.LeftRooms {
		delete(st.Invites, roomID)
	}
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
