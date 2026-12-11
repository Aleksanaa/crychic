// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	roomDirectoryPageSize = 30
	// roomDirectoryTimeout bounds a directory search: the homeserver relays
	// one of another server over federation and may wait long on a server
	// that does not answer.
	roomDirectoryTimeout = 30 * time.Second
	userDirectoryLimit   = 20
)

// DirectoryRoom is one public room listed by a room directory.
type DirectoryRoom struct {
	RoomID        id.RoomID
	Alias         id.RoomAlias
	Name          string
	Topic         string
	AvatarMXC     id.ContentURIString
	Members       int
	JoinRule      event.JoinRule
	IsSpace       bool
	WorldReadable bool
	Joined        bool
}

// DirectoryPage is one page of a room directory search. NextBatch is empty on
// the last page.
type DirectoryPage struct {
	Rooms     []DirectoryRoom
	NextBatch string
	Total     int
}

// SearchRoomDirectory searches the public room directory of server, or of the
// user's homeserver when server is empty, for rooms of the networks network
// picks, continuing from since.
func (s *Service) SearchRoomDirectory(ctx context.Context, query, server string, network DirectoryNetworkFilter, since string) (*DirectoryPage, error) {
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	req := &mautrix.ReqPublicRooms{
		Limit:  roomDirectoryPageSize,
		Since:  since,
		Server: s.directoryServer(server),
	}
	if network.InstanceID != "" {
		req.ThirdPartyInstanceID = network.InstanceID
	} else {
		req.IncludeAllNetworks = network.All
	}
	if q := strings.TrimSpace(query); q != "" {
		req.Filter = &mautrix.PublicRoomsFilter{GenericSearchTerm: q}
	}
	ctx, cancel := context.WithTimeout(ctx, roomDirectoryTimeout)
	defer cancel()
	resp, err := s.client.Client.PublicRooms(ctx, req)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, ErrDirectoryTimeout
	}
	if err != nil {
		return nil, err
	}
	page := &DirectoryPage{Total: resp.TotalRoomCountEstimate}
	// A server that repeats the token it was given would page forever.
	if resp.NextBatch != since {
		page.NextBatch = resp.NextBatch
	}
	page.Rooms = make([]DirectoryRoom, 0, len(resp.Chunk))
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range resp.Chunk {
			if r == nil || r.RoomID == "" {
				continue
			}
			_, joined := st.Rooms[r.RoomID]
			page.Rooms = append(page.Rooms, DirectoryRoom{
				RoomID:        r.RoomID,
				Alias:         r.CanonicalAlias,
				Name:          r.Name,
				Topic:         r.Topic,
				AvatarMXC:     r.AvatarURL,
				Members:       r.NumJoinedMembers,
				JoinRule:      r.JoinRule,
				IsSpace:       r.RoomType == event.RoomTypeSpace,
				WorldReadable: r.WorldReadable,
				Joined:        joined,
			})
		}
	})
	return page, nil
}

// directoryServer normalizes a server name typed by the user, leaving it
// empty for the user's own homeserver so the request stays local.
func (s *Service) directoryServer(server string) string {
	server = strings.TrimSpace(server)
	server = strings.TrimPrefix(server, "https://")
	server = strings.TrimPrefix(server, "http://")
	server = strings.TrimSuffix(server, "/")
	if server == "" {
		return ""
	}
	if _, own, err := s.client.Client.UserID.Parse(); err == nil && strings.EqualFold(server, own) {
		return ""
	}
	return server
}

// DirectoryUser is one user found in the homeserver's user directory.
type DirectoryUser struct {
	UserID      id.UserID
	DisplayName string
	AvatarMXC   id.ContentURIString
}

// UserDirectoryResult holds a user directory search. Limited reports that the
// homeserver had more matches than it returned.
type UserDirectoryResult struct {
	Users   []DirectoryUser
	Limited bool
}

// SearchUserDirectory searches the homeserver's user directory, leaving out
// the user themself.
func (s *Service) SearchUserDirectory(ctx context.Context, query string) (*UserDirectoryResult, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return &UserDirectoryResult{}, nil
	}
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}
	resp, err := s.client.Client.SearchUserDirectory(ctx, query, userDirectoryLimit)
	if err != nil {
		return nil, err
	}
	res := &UserDirectoryResult{Limited: resp.Limited, Users: make([]DirectoryUser, 0, len(resp.Results))}
	for _, u := range resp.Results {
		if u == nil || u.UserID == "" || s.isSelfUserID(u.UserID) {
			continue
		}
		res.Users = append(res.Users, DirectoryUser{
			UserID:      u.UserID,
			DisplayName: u.DisplayName,
			AvatarMXC:   u.AvatarURL.CUString(),
		})
	}
	return res, nil
}
