// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"errors"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const spaceHierarchyTTL = 2 * time.Minute

// EnsureSpaceHierarchy fetches the child rooms of a Matrix space in the
// background so unjoined rooms can be listed in the room sidebar.
func (s *Service) EnsureSpaceHierarchy(spaceID id.RoomID) {
	if s == nil || spaceID == "" || spaceID == state.SpaceIDHome || spaceID == state.SpaceIDDMs {
		return
	}
	s.mu.Lock()
	if s.spaceHierarchyInflight[spaceID] {
		s.mu.Unlock()
		return
	}
	if last, ok := s.spaceHierarchyFetched[spaceID]; ok && time.Since(last) < spaceHierarchyTTL {
		s.mu.Unlock()
		return
	}
	s.spaceHierarchyInflight[spaceID] = true
	s.mu.Unlock()

	go func() {
		defer func() {
			s.mu.Lock()
			delete(s.spaceHierarchyInflight, spaceID)
			s.spaceHierarchyFetched[spaceID] = time.Now()
			s.mu.Unlock()
		}()

		cli := s.client
		if cli == nil || !cli.IsLoggedIn() || cli.Client == nil || cli.Client.HomeserverURL == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		maxDepth := 2
		resp, err := cli.Client.Hierarchy(ctx, spaceID, &mautrix.ReqHierarchy{
			Limit:    100,
			MaxDepth: &maxDepth,
		})
		if err != nil || resp == nil {
			return
		}

		viaByRoom := make(map[id.RoomID][]string)
		for _, ch := range resp.Rooms {
			if ch == nil {
				continue
			}
			for _, ce := range ch.ChildrenState {
				if ce == nil || ce.Type != event.StateSpaceChild || ce.StateKey == nil || *ce.StateKey == "" {
					continue
				}
				childID := id.RoomID(*ce.StateKey)
				if _, exists := viaByRoom[childID]; exists {
					continue
				}
				var via []string
				if rawVia, ok := ce.Content.Raw["via"].([]any); ok {
					for _, v := range rawVia {
						if sv, ok := v.(string); ok && sv != "" {
							via = append(via, sv)
						}
					}
				}
				if len(via) > 0 {
					viaByRoom[childID] = via
				}
			}
		}

		_, fallbackServer, _ := strings.Cut(string(spaceID), ":")
		out := make([]state.SpaceChildRoom, 0, len(resp.Rooms))
		seen := make(map[id.RoomID]struct{}, len(resp.Rooms))
		for _, ch := range resp.Rooms {
			if ch == nil || ch.RoomID == "" || ch.RoomID == spaceID || ch.RoomType == event.RoomTypeSpace {
				continue
			}
			if _, dup := seen[ch.RoomID]; dup {
				continue
			}
			seen[ch.RoomID] = struct{}{}
			name := strings.TrimSpace(ch.Name)
			if name == "" {
				if ch.CanonicalAlias != "" {
					name = string(ch.CanonicalAlias)
				} else {
					name = string(ch.RoomID)
				}
			}
			via := viaByRoom[ch.RoomID]
			if len(via) == 0 && fallbackServer != "" {
				via = []string{fallbackServer}
			}
			out = append(out, state.SpaceChildRoom{
				ID:               ch.RoomID,
				CanonicalAlias:   ch.CanonicalAlias,
				Name:             name,
				Abbr:             state.AbbrFor(name),
				Topic:            strings.TrimSpace(ch.Topic),
				AvatarMXC:        ch.AvatarURL,
				NumJoinedMembers: ch.NumJoinedMembers,
				JoinRule:         ch.JoinRule,
				Encryption:       ch.Encryption,
				RoomVersion:      string(ch.RoomVersion),
				ColorIndex:       state.ColorIndexFor(string(ch.RoomID)),
				Via:              via,
			})
		}

		s.store.WithLock(func(st *state.Store) {
			st.SpaceHierarchy[spaceID] = out
		})
		s.notify()
	}()
}

// GetRoomSummary fetches public metadata for an unjoined room or space
// (name, topic, avatar, canonical alias, member count) via MSC3266 / Matrix
// room summary.
func (s *Service) GetRoomSummary(ctx context.Context, roomIDOrAlias string, via []string) (*state.SpaceChildRoom, error) {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || s.client.Client == nil || s.client.Client.HomeserverURL == nil {
		return nil, ErrNotLoggedIn
	}
	target := strings.TrimSpace(roomIDOrAlias)
	if target == "" {
		return nil, errors.New("empty room target")
	}
	resp, err := s.client.Client.GetRoomSummary(ctx, target, via...)
	if err != nil || resp == nil {
		return nil, err
	}
	name := strings.TrimSpace(resp.Name)
	if name == "" {
		if resp.CanonicalAlias != "" {
			name = string(resp.CanonicalAlias)
		} else if resp.RoomID != "" {
			name = string(resp.RoomID)
		} else {
			name = target
		}
	}
	colorKey := string(resp.RoomID)
	if colorKey == "" {
		colorKey = target
	}
	enc := resp.Encryption
	if enc == "" {
		enc = resp.UnstableEncryption
	}
	ver := resp.RoomVersion
	if ver == "" {
		ver = resp.UnstableRoomVersion
	}
	if ver == "" {
		ver = resp.UnstableRoomVersionOld
	}
	return &state.SpaceChildRoom{
		ID:               resp.RoomID,
		CanonicalAlias:   resp.CanonicalAlias,
		Name:             name,
		Abbr:             state.AbbrFor(name),
		Topic:            strings.TrimSpace(resp.Topic),
		AvatarMXC:        resp.AvatarURL,
		NumJoinedMembers: resp.NumJoinedMembers,
		IsSpace:          resp.RoomType == event.RoomTypeSpace,
		JoinRule:         resp.JoinRule,
		Encryption:       enc,
		RoomVersion:      string(ver),
		ColorIndex:       state.ColorIndexFor(colorKey),
		Via:              via,
	}, nil
}
