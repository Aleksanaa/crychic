// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// maxMutualRoomsPages caps pagination so a misbehaving homeserver cannot loop
// forever when returning next_batch tokens.
const maxMutualRoomsPages = 20

// mutualRoomsDBBatchSize keeps CurrentState.GetMany well below SQLite's
// 999-parameter bind limit (3 parameters per RoomStateGUID).
const mutualRoomsDBBatchSize = 200

// MutualRoom holds resolved display metadata for a room shared with another user.
type MutualRoom struct {
	RoomID      id.RoomID
	Name        string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	IsSpace     bool
	IsDM        bool
	IsEncrypted bool
}

// MutualRoomsResult holds the resolved mutual rooms shared with a user.
type MutualRoomsResult struct {
	Rooms        []MutualRoom
	TotalCount   int
	FromFallback bool
}

// GetMutualRooms fetches the rooms shared with userID via MSC2666 / Matrix v1.19
// mutual_rooms pagination, falling back to locally known shared rooms when the
// homeserver does not implement the endpoint. Spaces are excluded so the list
// and count match Crychic's room list conventions.
func (s *Service) GetMutualRooms(ctx context.Context, userID id.UserID) (*MutualRoomsResult, error) {
	if userID == "" || s.isSelfUserID(userID) {
		return &MutualRoomsResult{}, nil
	}
	if s.client == nil || s.client.Client == nil {
		return nil, ErrClientUnavailable
	}

	cli := s.client.Client
	var roomIDs []id.RoomID
	seenRooms := make(map[id.RoomID]struct{})
	seenBatches := make(map[string]struct{})
	var nextBatch string

	for page := 0; page < maxMutualRoomsPages; page++ {
		var resp *mautrix.RespMutualRooms
		var err error
		if nextBatch == "" {
			resp, err = cli.GetMutualRooms(ctx, userID)
		} else {
			resp, err = cli.GetMutualRooms(ctx, userID, mautrix.ReqMutualRooms{From: nextBatch})
		}
		if err != nil {
			if page == 0 && isMutualRoomsUnsupported(cli, err) {
				return s.localMutualRooms(ctx, userID), nil
			}
			return nil, err
		}
		if resp == nil {
			break
		}
		for _, rid := range resp.Joined {
			if rid == "" {
				continue
			}
			if _, dup := seenRooms[rid]; dup {
				continue
			}
			seenRooms[rid] = struct{}{}
			roomIDs = append(roomIDs, rid)
		}
		if resp.NextBatch == "" {
			break
		}
		if _, dup := seenBatches[resp.NextBatch]; dup {
			break
		}
		seenBatches[resp.NextBatch] = struct{}{}
		nextBatch = resp.NextBatch
	}

	return s.resolveMutualRooms(ctx, roomIDs, false), nil
}

func (s *Service) isSelfUserID(userID id.UserID) bool {
	if userID == "" {
		return false
	}
	if s.client != nil && s.client.Client != nil && s.client.Client.UserID == userID {
		return true
	}
	if s.store != nil {
		var self id.UserID
		s.store.WithRLock(func(st *state.Store) {
			self = st.Account.UserID
		})
		if self != "" && self == userID {
			return true
		}
	}
	return false
}

// isMutualRoomsUnsupported reports whether err indicates the homeserver does
// not implement the mutual rooms endpoint (either via SpecVersions or an HTTP
// unrecognized/unsupported response).
func isMutualRoomsUnsupported(cli *mautrix.Client, err error) bool {
	if err == nil {
		return false
	}
	// mautrix returns a plain error without sending an HTTP request when
	// SpecVersions advertises neither stable v1.19 nor unstable MSC2666.
	if cli != nil && cli.SpecVersions != nil &&
		!cli.SpecVersions.Supports(mautrix.FeatureStableMutualRooms) &&
		!cli.SpecVersions.Supports(mautrix.FeatureUnstableMutualRooms) {
		return true
	}
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var respErr mautrix.RespError
	if errors.As(err, &respErr) {
		if respErr.ErrCode == mautrix.MUnrecognized.ErrCode || respErr.ErrCode == "M_UNSUPPORTED" {
			return true
		}
	}
	var respErrPtr *mautrix.RespError
	if errors.As(err, &respErrPtr) && respErrPtr != nil {
		if respErrPtr.ErrCode == mautrix.MUnrecognized.ErrCode || respErrPtr.ErrCode == "M_UNSUPPORTED" {
			return true
		}
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) {
		if httpErr.RespError != nil {
			switch httpErr.RespError.ErrCode {
			case mautrix.MUnrecognized.ErrCode, "M_UNSUPPORTED":
				return true
			case "":
				return httpErr.IsStatus(http.StatusNotFound) || httpErr.IsStatus(http.StatusNotImplemented)
			default:
				return false
			}
		}
		return httpErr.IsStatus(http.StatusNotFound) || httpErr.IsStatus(http.StatusNotImplemented)
	}
	return false
}

// localMutualRooms collects shared non-space rooms known locally from the
// in-memory store and hicli's CurrentState database table.
func (s *Service) localMutualRooms(ctx context.Context, userID id.UserID) *MutualRoomsResult {
	if s.store == nil {
		return &MutualRoomsResult{FromFallback: true}
	}

	matched := make(map[id.RoomID]struct{})
	var candidates []id.RoomID
	dmRooms := make(map[id.RoomID]struct{})

	s.store.WithRLock(func(st *state.Store) {
		for rid, members := range st.Members {
			if r, ok := st.Rooms[rid]; ok && r.IsSpace {
				continue
			}
			for _, m := range members {
				if m.UserID == userID {
					matched[rid] = struct{}{}
					break
				}
			}
		}
		for rid, r := range st.Rooms {
			if r == nil || r.IsSpace {
				continue
			}
			if _, ok := matched[rid]; ok {
				continue
			}
			if r.DMUserID == userID {
				dmRooms[rid] = struct{}{}
			}
			candidates = append(candidates, rid)
		}
	})

	dbChecked := make(map[id.RoomID]bool)
	if len(candidates) > 0 && s.client != nil && s.client.DB != nil && s.client.DB.CurrentState != nil {
		for start := 0; start < len(candidates); start += mutualRoomsDBBatchSize {
			end := min(start+mutualRoomsDBBatchSize, len(candidates))
			keys := make([]database.RoomStateGUID, 0, end-start)
			for _, rid := range candidates[start:end] {
				keys = append(keys, database.RoomStateGUID{
					RoomID:   rid,
					Type:     event.StateMember,
					StateKey: string(userID),
				})
			}
			evts, err := s.client.DB.CurrentState.GetMany(ctx, keys)
			if err != nil {
				continue
			}
			for _, evt := range evts {
				if evt == nil || len(evt.Content) == 0 {
					continue
				}
				dbChecked[evt.RoomID] = true
				var mc event.MemberEventContent
				if json.Unmarshal(evt.Content, &mc) == nil && mc.Membership == event.MembershipJoin {
					matched[evt.RoomID] = struct{}{}
				}
			}
		}
	}

	// Include known DM rooms when CurrentState has no contradicting membership event.
	for rid := range dmRooms {
		if !dbChecked[rid] {
			matched[rid] = struct{}{}
		}
	}

	roomIDs := make([]id.RoomID, 0, len(matched))
	for rid := range matched {
		roomIDs = append(roomIDs, rid)
	}
	return s.resolveMutualRooms(ctx, roomIDs, true)
}

func (s *Service) resolveMutualRooms(ctx context.Context, roomIDs []id.RoomID, fromFallback bool) *MutualRoomsResult {
	if len(roomIDs) == 0 {
		return &MutualRoomsResult{FromFallback: fromFallback}
	}

	type storeSnapshot struct {
		found       bool
		name        string
		abbr        string
		alias       id.RoomAlias
		avatarMXC   id.ContentURIString
		colorIndex  int
		isSpace     bool
		isDM        bool
		isEncrypted bool
	}

	snaps := make(map[id.RoomID]storeSnapshot, len(roomIDs))
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			for _, rid := range roomIDs {
				if r, ok := st.Rooms[rid]; ok && r != nil {
					snaps[rid] = storeSnapshot{
						found:       true,
						name:        r.Name,
						abbr:        r.Abbr,
						alias:       r.CanonicalAlias,
						avatarMXC:   r.AvatarMXC,
						colorIndex:  r.ColorIndex,
						isSpace:     r.IsSpace,
						isDM:        r.DMUserID != "",
						isEncrypted: r.IsEncrypted,
					}
				}
			}
		})
	}

	rooms := make([]MutualRoom, 0, len(roomIDs))
	for _, rid := range roomIDs {
		snap := snaps[rid]
		mr := MutualRoom{
			RoomID:      rid,
			Name:        snap.name,
			Abbr:        snap.abbr,
			AvatarMXC:   snap.avatarMXC,
			ColorIndex:  state.ColorIndexFor(string(rid)),
			IsSpace:     snap.isSpace,
			IsDM:        snap.isDM,
			IsEncrypted: snap.isEncrypted,
		}
		if snap.found {
			mr.ColorIndex = snap.colorIndex
		}

		// Fill missing metadata from hicli's local room table when available.
		if (!snap.found || mr.Name == "" || mr.AvatarMXC == "") && s.client != nil && s.client.DB != nil && s.client.DB.Room != nil {
			if dbRoom, err := s.client.DB.Room.Get(ctx, rid); err == nil && dbRoom != nil {
				if dbRoom.GetType() == event.RoomTypeSpace {
					mr.IsSpace = true
				}
				if mr.Name == "" && dbRoom.Name != nil && *dbRoom.Name != "" {
					mr.Name = *dbRoom.Name
				}
				if mr.Name == "" && dbRoom.CanonicalAlias != nil && *dbRoom.CanonicalAlias != "" {
					mr.Name = string(*dbRoom.CanonicalAlias)
				}
				if mr.AvatarMXC == "" && dbRoom.Avatar != nil && !dbRoom.Avatar.IsEmpty() {
					mr.AvatarMXC = dbRoom.Avatar.CUString()
				}
				if !mr.IsDM && dbRoom.DMUserID != nil && *dbRoom.DMUserID != "" {
					mr.IsDM = true
				}
				if !mr.IsEncrypted && dbRoom.EncryptionEvent != nil {
					mr.IsEncrypted = true
				}
			}
		}

		if mr.IsSpace {
			continue
		}
		if mr.Name == "" {
			if snap.alias != "" {
				mr.Name = string(snap.alias)
			} else {
				mr.Name = string(rid)
			}
		}
		if mr.Abbr == "" {
			mr.Abbr = state.AbbrFor(mr.Name)
		}
		rooms = append(rooms, mr)
	}

	slices.SortFunc(rooms, func(a, b MutualRoom) int {
		aRaw := a.Name == string(a.RoomID)
		bRaw := b.Name == string(b.RoomID)
		if aRaw != bRaw {
			if !aRaw {
				return -1
			}
			return 1
		}
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.RoomID, b.RoomID)
	})

	return &MutualRoomsResult{
		Rooms:        rooms,
		TotalCount:   len(rooms),
		FromFallback: fromFallback,
	}
}
