// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// RoomDetails holds rich Matrix room or space metadata sourced from hicli's
// local state database and in-memory store.
type RoomDetails struct {
	ID         id.RoomID
	IsSpace    bool
	Name       string
	Abbr       string
	Topic      string
	AvatarMXC  id.ContentURIString
	ColorIndex int

	CanonicalAlias id.RoomAlias
	AltAliases     []id.RoomAlias
	DMUserID       id.UserID

	JoinedMembers  int
	InvitedMembers int

	IsEncrypted   bool
	EncryptionAlg string

	JoinRule          string
	HistoryVisibility string
	GuestAccess       string
	RoomVersion       string
	Federated         bool
	HasFederateFlag   bool
	Creator           id.UserID
	CreatorName       string
	CreatorAvatarMXC  id.ContentURIString
	CreatedAt         time.Time
	YourRole          string

	TombstoneBody        string
	TombstoneReplacement id.RoomID

	ChildRooms     int
	ChildSpaces    int
	ParentSpaces   []string
	ParentSpaceIDs []id.RoomID
}

// GetRoomDetails aggregates room or space details from hicli's local database
// and the in-memory store without requiring extra network round-trips.
func (s *Service) GetRoomDetails(ctx context.Context, roomID id.RoomID) *RoomDetails {
	if roomID == "" {
		return nil
	}
	d := &RoomDetails{
		ID:         roomID,
		ColorIndex: state.ColorIndexFor(string(roomID)),
		Federated:  true,
	}

	var ownUser id.UserID
	var spaceEdgeChildren []id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		ownUser = st.Account.UserID
		if r, ok := st.Rooms[roomID]; ok {
			d.IsSpace = r.IsSpace
			d.Name = r.Name
			d.Abbr = r.Abbr
			d.Topic = r.Topic
			d.AvatarMXC = r.AvatarMXC
			d.ColorIndex = r.ColorIndex
			d.DMUserID = r.DMUserID
			d.IsEncrypted = r.IsEncrypted
			d.JoinedMembers = r.MemberCount
		}
		if d.JoinedMembers == 0 {
			d.JoinedMembers = len(st.Members[roomID])
		}
		if children, ok := st.SpaceEdges[roomID]; ok {
			spaceEdgeChildren = append(spaceEdgeChildren, children...)
		}
		// Find parent spaces that reference this room.
		for spID, children := range st.SpaceEdges {
			for _, cid := range children {
				if cid == roomID {
					if sp, ok := st.Rooms[spID]; ok {
						d.ParentSpaceIDs = append(d.ParentSpaceIDs, spID)
						if sp.Name != "" {
							d.ParentSpaces = append(d.ParentSpaces, sp.Name)
						}
					}
					break
				}
			}
		}
	})

	if s.client == nil || s.client.DB == nil {
		return d
	}

	// 1. Read hicli's room row metadata.
	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err == nil && dbRoom != nil {
		if dbRoom.GetType() == event.RoomTypeSpace {
			d.IsSpace = true
		}
		if dbRoom.Name != nil && *dbRoom.Name != "" && d.Name == "" {
			d.Name = *dbRoom.Name
		}
		if dbRoom.Topic != nil && *dbRoom.Topic != "" {
			d.Topic = *dbRoom.Topic
		}
		if dbRoom.Avatar != nil && !dbRoom.Avatar.IsEmpty() && d.AvatarMXC == "" {
			d.AvatarMXC = dbRoom.Avatar.CUString()
		}
		if dbRoom.CanonicalAlias != nil && *dbRoom.CanonicalAlias != "" {
			d.CanonicalAlias = *dbRoom.CanonicalAlias
		}
		if dbRoom.DMUserID != nil && *dbRoom.DMUserID != "" {
			d.DMUserID = *dbRoom.DMUserID
		}
		if dbRoom.LazyLoadSummary != nil {
			if dbRoom.LazyLoadSummary.JoinedMemberCount != nil && *dbRoom.LazyLoadSummary.JoinedMemberCount > 0 {
				d.JoinedMembers = *dbRoom.LazyLoadSummary.JoinedMemberCount
			}
			if dbRoom.LazyLoadSummary.InvitedMemberCount != nil && *dbRoom.LazyLoadSummary.InvitedMemberCount > 0 {
				d.InvitedMembers = *dbRoom.LazyLoadSummary.InvitedMemberCount
			}
		}
		if dbRoom.EncryptionEvent != nil {
			d.IsEncrypted = true
			d.EncryptionAlg = formatEncryptionAlg(dbRoom.EncryptionEvent.Algorithm)
		}
		if dbRoom.CreationContent != nil {
			if dbRoom.CreationContent.RoomVersion != "" {
				d.RoomVersion = string(dbRoom.CreationContent.RoomVersion)
			}
			if dbRoom.CreationContent.Creator != "" {
				d.Creator = dbRoom.CreationContent.Creator
			}
			if dbRoom.CreationContent.Federate != nil {
				d.Federated = *dbRoom.CreationContent.Federate
				d.HasFederateFlag = true
			}
		}
		if dbRoom.Tombstone != nil {
			d.TombstoneBody = dbRoom.Tombstone.Body
			d.TombstoneReplacement = dbRoom.Tombstone.ReplacementRoom
		}
	}

	// 2. Read all non-member current state events from matrix.db.
	childIDs := make(map[id.RoomID]struct{}, len(spaceEdgeChildren))
	for _, cid := range spaceEdgeChildren {
		childIDs[cid] = struct{}{}
	}

	if evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID); err == nil {
		for _, evt := range evts {
			if evt == nil || len(evt.Content) == 0 {
				continue
			}
			switch evt.Type {
			case event.StateCreate.Type:
				var c event.CreateEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					if c.RoomVersion != "" {
						d.RoomVersion = string(c.RoomVersion)
					}
					if c.Creator != "" {
						d.Creator = c.Creator
					} else if d.Creator == "" && evt.Sender != "" {
						d.Creator = evt.Sender
					}
					if c.Federate != nil {
						d.Federated = *c.Federate
						d.HasFederateFlag = true
					}
					if c.Type == event.RoomTypeSpace {
						d.IsSpace = true
					}
				}
				if !evt.Timestamp.IsZero() {
					d.CreatedAt = evt.Timestamp.Time
				}
			case event.StateCanonicalAlias.Type:
				var c event.CanonicalAliasEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					if c.Alias != "" {
						d.CanonicalAlias = c.Alias
					}
					if len(c.AltAliases) > 0 {
						d.AltAliases = c.AltAliases
					}
				}
			case event.StateTopic.Type:
				var c event.TopicEventContent
				if json.Unmarshal(evt.Content, &c) == nil && c.Topic != "" {
					d.Topic = c.Topic
				}
			case event.StateJoinRules.Type:
				var c event.JoinRulesEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.JoinRule = formatJoinRule(c.JoinRule)
				}
			case event.StateHistoryVisibility.Type:
				var c event.HistoryVisibilityEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.HistoryVisibility = formatHistoryVisibility(c.HistoryVisibility)
				}
			case event.StateGuestAccess.Type:
				var c event.GuestAccessEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.GuestAccess = formatGuestAccess(c.GuestAccess)
				}
			case event.StateEncryption.Type:
				var c event.EncryptionEventContent
				if json.Unmarshal(evt.Content, &c) == nil && c.Algorithm != "" {
					d.IsEncrypted = true
					d.EncryptionAlg = formatEncryptionAlg(c.Algorithm)
				}
			case event.StateTombstone.Type:
				var c event.TombstoneEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					d.TombstoneBody = c.Body
					d.TombstoneReplacement = c.ReplacementRoom
				}
			case event.StatePowerLevels.Type:
				// Computed below via roomPowerLevels so room v12+ creator power is respected.
			case event.StateSpaceChild.Type:
				if evt.StateKey != nil && *evt.StateKey != "" {
					var c event.SpaceChildEventContent
					if json.Unmarshal(evt.Content, &c) == nil && len(c.Via) > 0 {
						childIDs[id.RoomID(*evt.StateKey)] = struct{}{}
					}
				}
			}
		}
	}

	if ownUser != "" {
		if pl := s.roomPowerLevels(ctx, roomID); pl != nil {
			d.YourRole = formatPowerRole(pl.GetUserLevel(ownUser))
		}
	}

	if d.IsSpace && len(childIDs) > 0 {
		s.store.WithRLock(func(st *state.Store) {
			for cid := range childIDs {
				if r, ok := st.Rooms[cid]; ok && r.IsSpace {
					d.ChildSpaces++
				} else {
					d.ChildRooms++
				}
			}
		})
	}

	if d.Creator != "" {
		if ud := s.GetUserDetails(ctx, d.Creator, roomID); ud != nil {
			d.CreatorName = ud.DisplayName
			d.CreatorAvatarMXC = ud.AvatarMXC
		}
	}

	if d.Name == "" {
		if d.CanonicalAlias != "" {
			d.Name = string(d.CanonicalAlias)
		} else {
			d.Name = string(roomID)
		}
	}
	if d.Abbr == "" {
		d.Abbr = state.AbbrFor(d.Name)
	}
	return d
}

// LeaveRoom leaves a Matrix room or space.
func (s *Service) LeaveRoom(ctx context.Context, roomID id.RoomID) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	_, err := s.client.Client.LeaveRoom(ctx, roomID)
	return err
}

// SetRoomFavourite adds or removes the Matrix m.favourite tag on roomID.
func (s *Service) SetRoomFavourite(ctx context.Context, roomID id.RoomID, fav bool) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	var wasLowPriority bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			wasLowPriority = r.IsLowPriority
		}
	})
	var err error
	if fav {
		if wasLowPriority {
			_ = s.client.Client.RemoveTag(ctx, roomID, event.RoomTagLowPriority)
		}
		err = s.client.Client.AddTag(ctx, roomID, event.RoomTagFavourite, 0.5)
	} else {
		err = s.client.Client.RemoveTag(ctx, roomID, event.RoomTagFavourite)
	}
	if err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.IsFavourite = fav
			if fav {
				r.IsLowPriority = false
			}
		}
	})
	s.notify()
	return nil
}

// SetRoomLowPriority adds or removes the Matrix m.lowpriority tag on roomID.
func (s *Service) SetRoomLowPriority(ctx context.Context, roomID id.RoomID, low bool) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	var wasFav bool
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			wasFav = r.IsFavourite
		}
	})
	var err error
	if low {
		if wasFav {
			_ = s.client.Client.RemoveTag(ctx, roomID, event.RoomTagFavourite)
		}
		err = s.client.Client.AddTag(ctx, roomID, event.RoomTagLowPriority, 0.5)
	} else {
		err = s.client.Client.RemoveTag(ctx, roomID, event.RoomTagLowPriority)
	}
	if err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.IsLowPriority = low
			if low {
				r.IsFavourite = false
			}
		}
	})
	s.notify()
	return nil
}

// SetRoomMuted mutes or unmutes notifications for roomID via Matrix room push rules.
func (s *Service) SetRoomMuted(ctx context.Context, roomID id.RoomID, muted bool) error {
	if s.client == nil || s.client.API == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	if _, err := s.client.API.MuteRoom(ctx, &jsoncmd.MuteRoomParams{
		RoomID: roomID,
		Muted:  muted,
	}); err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.IsMuted = muted
		}
	})
	s.notify()
	return nil
}

// SetRoomMarkedUnread sets or clears the room's m.marked_unread flag (and marks
// the latest message read when clearing).
func (s *Service) SetRoomMarkedUnread(ctx context.Context, roomID id.RoomID, unread bool) error {
	if s.client == nil || s.client.Client == nil || roomID == "" {
		return fmt.Errorf("client unavailable")
	}
	if err := s.client.Client.SetRoomAccountData(ctx, roomID, event.AccountDataMarkedUnread.Type, &event.MarkedUnreadEventContent{
		Unread: unread,
	}); err != nil {
		return err
	}
	var latestEventID id.EventID
	s.store.WithLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			r.MarkedUnread = unread
			if !unread {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.UnreadHighlights = 0
			}
		}
		if !unread {
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latestEventID = tl[len(tl)-1].EventID
			}
		}
	})
	if !unread && latestEventID != "" {
		go s.MarkRead(context.Background(), roomID, latestEventID)
	}
	s.notify()
	return nil
}

// UserDetails holds profile, presence, room role, and DM info for a Matrix user.
type UserDetails struct {
	UserID      id.UserID
	RoomID      id.RoomID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
	Presence    state.PresenceState
	RoomRole    string
	PowerLevel  int
	ExistingDM  id.RoomID
	IsSelf      bool
	SharedRooms int
}

// GetUserDetails gathers known details for userID (optionally in roomID) from
// local state without blocking on network requests.
func (s *Service) GetUserDetails(ctx context.Context, userID id.UserID, roomID id.RoomID) *UserDetails {
	if userID == "" {
		return nil
	}
	d := &UserDetails{
		UserID:     userID,
		RoomID:     roomID,
		ColorIndex: state.ColorIndexFor(string(userID)),
	}

	s.store.WithRLock(func(st *state.Store) {
		d.IsSelf = st.Account.UserID == userID
		d.Presence = st.Presence[userID]
		if d.IsSelf {
			if st.Account.DisplayName != "" {
				d.DisplayName = st.Account.DisplayName
			}
			if st.Account.AvatarMXC != "" {
				d.AvatarMXC = st.Account.AvatarMXC
			}
		}
		// Check members in the active room first for display name, avatar, and role.
		if roomID != "" {
			for _, m := range st.Members[roomID] {
				if m.UserID == userID {
					if m.DisplayName != "" {
						d.DisplayName = m.DisplayName
					}
					if m.AvatarMXC != "" {
						d.AvatarMXC = m.AvatarMXC
					}
					d.PowerLevel = m.PowerLevel
					d.RoomRole = formatPowerRole(m.PowerLevel)
					break
				}
			}
			if d.DisplayName == "" {
				for i := len(st.Timelines[roomID]) - 1; i >= 0; i-- {
					msg := st.Timelines[roomID][i]
					if msg.Sender == userID {
						if msg.SenderName != "" {
							d.DisplayName = msg.SenderName
						}
						if msg.SenderAvatarMXC != "" {
							d.AvatarMXC = msg.SenderAvatarMXC
						}
						break
					}
				}
			}
		}
		// Look for an existing DM room and count shared rooms.
		for _, r := range st.Rooms {
			if r.IsSpace {
				continue
			}
			if r.DMUserID == userID && d.ExistingDM == "" {
				d.ExistingDM = r.ID
			}
		}
		for rid, members := range st.Members {
			if r, ok := st.Rooms[rid]; ok && r.IsSpace {
				continue
			}
			for _, m := range members {
				if m.UserID == userID {
					d.SharedRooms++
					if d.DisplayName == "" && m.DisplayName != "" {
						d.DisplayName = m.DisplayName
					}
					if d.AvatarMXC == "" && m.AvatarMXC != "" {
						d.AvatarMXC = m.AvatarMXC
					}
					break
				}
			}
		}
	})

	// Fallback to service member cache if needed.
	if d.DisplayName == "" || d.AvatarMXC == "" {
		s.mu.Lock()
		if roomID != "" {
			if meta, ok := s.memberNames[roomID][userID]; ok {
				if d.DisplayName == "" && meta.DisplayName != "" {
					d.DisplayName = meta.DisplayName
				}
				if d.AvatarMXC == "" && meta.AvatarMXC != "" {
					d.AvatarMXC = meta.AvatarMXC
				}
			}
		}
		if d.RoomRole == "" && roomID != "" {
			if pl := s.powerLevels[roomID]; pl != nil {
				d.RoomRole = formatPowerRole(pl.GetUserLevel(userID))
			}
		}
		s.mu.Unlock()
	}

	if (d.DisplayName == "" || d.AvatarMXC == "") && roomID != "" && s.client != nil && s.client.DB != nil {
		if evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateMember, string(userID)); err == nil && evt != nil && len(evt.Content) > 0 {
			var mc event.MemberEventContent
			if json.Unmarshal(evt.Content, &mc) == nil {
				if d.DisplayName == "" && mc.Displayname != "" {
					d.DisplayName = mc.Displayname
				}
				if d.AvatarMXC == "" && mc.AvatarURL != "" {
					d.AvatarMXC = mc.AvatarURL
				}
			}
		}
	}

	if d.DisplayName == "" {
		d.DisplayName = string(userID)
	}
	d.Abbr = state.AbbrFor(d.DisplayName)
	return d
}

// OpenOrCreateDM returns an existing direct chat with userID or creates a new
// encrypted direct message room and records it in m.direct account data.
func (s *Service) OpenOrCreateDM(ctx context.Context, userID id.UserID) (id.RoomID, error) {
	if userID == "" || s.client == nil || s.client.API == nil {
		return "", fmt.Errorf("client unavailable")
	}
	var existing id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		for _, r := range st.Rooms {
			if !r.IsSpace && r.DMUserID == userID {
				existing = r.ID
				break
			}
		}
	})
	if existing != "" {
		return existing, nil
	}

	resp, err := s.client.API.CreateRoom(ctx, &mautrix.ReqCreateRoom{
		Preset:   "trusted_private_chat",
		IsDirect: true,
		Invite:   []id.UserID{userID},
		InitialState: []*event.Event{
			{
				Type: event.StateEncryption,
				Content: event.Content{
					Parsed: &event.EncryptionEventContent{
						Algorithm: id.AlgorithmMegolmV1,
					},
				},
			},
		},
	})
	if err != nil {
		return "", err
	}
	return resp.RoomID, nil
}

func formatJoinRule(r event.JoinRule) string {
	switch r {
	case event.JoinRulePublic:
		return "Public (anyone can join)"
	case event.JoinRuleInvite:
		return "Invite only"
	case event.JoinRuleKnock:
		return "Knock to request access"
	case event.JoinRuleRestricted:
		return "Space members or invite"
	case event.JoinRuleKnockRestricted:
		return "Space members, knock, or invite"
	case event.JoinRulePrivate:
		return "Private"
	default:
		if r == "" {
			return ""
		}
		return string(r)
	}
}

func formatHistoryVisibility(v event.HistoryVisibility) string {
	switch v {
	case event.HistoryVisibilityWorldReadable:
		return "Anyone (world readable)"
	case event.HistoryVisibilityShared:
		return "All members (shared)"
	case event.HistoryVisibilityInvited:
		return "Members since invited"
	case event.HistoryVisibilityJoined:
		return "Members since joining"
	default:
		if v == "" {
			return ""
		}
		return string(v)
	}
}

func formatGuestAccess(g event.GuestAccess) string {
	switch g {
	case event.GuestAccessCanJoin:
		return "Allowed"
	case event.GuestAccessForbidden:
		return "Not allowed"
	default:
		return ""
	}
}

func formatEncryptionAlg(alg id.Algorithm) string {
	if alg == id.AlgorithmMegolmV1 {
		return "End-to-end encrypted"
	}
	if alg == "" {
		return "End-to-end encrypted"
	}
	return "End-to-end encrypted (" + string(alg) + ")"
}

func formatPowerRole(level int) string {
	switch {
	case level >= 100:
		return fmt.Sprintf("Admin (%d)", level)
	case level >= 50:
		return fmt.Sprintf("Moderator (%d)", level)
	default:
		return fmt.Sprintf("Member (%d)", level)
	}
}

// FormatMessageLink returns a standard matrix.to permalink for an event in a room.
func FormatMessageLink(roomID id.RoomID, eventID id.EventID) string {
	if roomID == "" || eventID == "" || strings.HasPrefix(string(eventID), "~") {
		return ""
	}
	escRoom := strings.ReplaceAll(url.PathEscape(string(roomID)), "%21", "!")
	escEvent := url.PathEscape(string(eventID))
	link := "https://matrix.to/#/" + escRoom + "/" + escEvent
	if idx := strings.IndexByte(string(roomID), ':'); idx >= 0 && idx+1 < len(roomID) {
		server := string(roomID[idx+1:])
		if server != "" {
			link += "?via=" + url.QueryEscape(server)
		}
	}
	return link
}

// MessageSource holds inspectable metadata and pretty-printed event JSON for
// the Message Properties / View Source dialog.
type MessageSource struct {
	EventID       id.EventID
	RoomID        id.RoomID
	Sender        id.UserID
	SenderName    string
	EventType     string
	Timestamp     time.Time
	Encrypted     bool
	SessionID     id.SessionID
	DecryptedJSON string
	OriginalJSON  string
	MatrixToLink  string
}

func decodeJSONForDisplay(raw []byte) any {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return string(raw)
	}
	return v
}

func marshalPrettyJSON(v any) string {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return ""
	}
	return strings.TrimRight(buf.String(), "\n")
}

// GetMessageSource loads event metadata and pretty-printed JSON source for
// roomID/eventID from the local cache or database.
func (s *Service) GetMessageSource(ctx context.Context, roomID id.RoomID, eventID id.EventID) *MessageSource {
	if s == nil || roomID == "" || eventID == "" {
		return nil
	}
	s.mu.Lock()
	ev := s.eventCache.GetByID(eventID)
	s.mu.Unlock()
	if ev == nil && s.client != nil && s.client.DB != nil {
		ev, _ = s.client.DB.Event.GetByID(ctx, roomID, eventID)
	}
	if ev == nil {
		return nil
	}

	evType := ev.Type
	if ev.DecryptedType != "" {
		evType = ev.DecryptedType
	}
	src := &MessageSource{
		EventID:      ev.ID,
		RoomID:       ev.RoomID,
		Sender:       ev.Sender,
		SenderName:   s.resolveMemberName(ev.RoomID, ev.Sender),
		EventType:    evType,
		Timestamp:    ev.Timestamp.Time,
		Encrypted:    ev.Type == event.EventEncrypted.Type,
		SessionID:    ev.MegolmSessionID,
		MatrixToLink: FormatMessageLink(ev.RoomID, ev.ID),
	}

	// Build a clean full event envelope for OriginalJSON and (if encrypted) DecryptedJSON.
	origEnv := map[string]any{
		"event_id":         ev.ID,
		"room_id":          ev.RoomID,
		"sender":           ev.Sender,
		"type":             ev.Type,
		"origin_server_ts": ev.Timestamp.UnixMilli(),
		"content":          decodeJSONForDisplay(ev.Content),
	}
	if len(ev.Unsigned) > 2 {
		origEnv["unsigned"] = decodeJSONForDisplay(ev.Unsigned)
	}
	src.OriginalJSON = marshalPrettyJSON(origEnv)

	if len(ev.Decrypted) > 0 {
		decEnv := map[string]any{
			"event_id":         ev.ID,
			"room_id":          ev.RoomID,
			"sender":           ev.Sender,
			"type":             evType,
			"origin_server_ts": ev.Timestamp.UnixMilli(),
			"content":          decodeJSONForDisplay(ev.Decrypted),
		}
		src.DecryptedJSON = marshalPrettyJSON(decEnv)
	}

	return src
}
