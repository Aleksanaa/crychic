// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// RoomSource is what developer mode shows about a room: the servers in it
// and its current state, as stored on this device.
type RoomSource struct {
	// Servers lists the servers of joined members and of published aliases,
	// most joined members first.
	Servers []RoomServer
	// State lists current state events except memberships, by type and state key.
	State []RoomStateEntry
	// Members counts the room's m.room.member events.
	Members int
}

type RoomServer struct {
	Name   string
	Joined int
	// Alias reports that a published alias of the room lives on this server.
	Alias bool
}

type RoomStateEntry struct {
	Type     string
	StateKey string
	EventID  id.EventID
}

// GetRoomSource reads the room's current state. It loads the full member
// list first when this device has not, so no server is left out.
func (s *Service) GetRoomSource(ctx context.Context, roomID id.RoomID) (*RoomSource, error) {
	if s.client == nil || s.client.DB == nil {
		return nil, ErrClientUnavailable
	}
	fetchMembers := true
	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil && dbRoom.HasMemberList {
		fetchMembers = false
	}
	evts, err := s.client.GetRoomState(ctx, roomID, true, fetchMembers, false)
	if err != nil {
		return nil, err
	}
	return roomSourceFrom(evts), nil
}

func roomSourceFrom(evts []*database.Event) *RoomSource {
	src := &RoomSource{}
	servers := make(map[string]*RoomServer)
	server := func(name string) *RoomServer {
		srv, ok := servers[name]
		if !ok {
			srv = &RoomServer{Name: name}
			servers[name] = srv
		}
		return srv
	}
	for _, evt := range evts {
		if evt == nil || evt.StateKey == nil {
			continue
		}
		switch evt.Type {
		case event.StateMember.Type:
			src.Members++
			var c struct {
				Membership event.Membership `json:"membership"`
			}
			if json.Unmarshal(evt.Content, &c) == nil && c.Membership == event.MembershipJoin {
				if name := id.UserID(*evt.StateKey).Homeserver(); name != "" {
					server(name).Joined++
				}
			}
			continue
		case event.StateCanonicalAlias.Type:
			var c event.CanonicalAliasEventContent
			if json.Unmarshal(evt.Content, &c) == nil {
				for _, alias := range append([]id.RoomAlias{c.Alias}, c.AltAliases...) {
					if _, name, ok := strings.Cut(string(alias), ":"); ok && name != "" {
						server(name).Alias = true
					}
				}
			}
		}
		src.State = append(src.State, RoomStateEntry{Type: evt.Type, StateKey: *evt.StateKey, EventID: evt.ID})
	}
	for _, srv := range servers {
		src.Servers = append(src.Servers, *srv)
	}
	slices.SortFunc(src.Servers, func(a, b RoomServer) int {
		return cmp.Or(cmp.Compare(b.Joined, a.Joined), strings.Compare(a.Name, b.Name))
	})
	slices.SortFunc(src.State, func(a, b RoomStateEntry) int {
		return cmp.Or(strings.Compare(a.Type, b.Type), strings.Compare(a.StateKey, b.StateKey))
	})
	return src
}
