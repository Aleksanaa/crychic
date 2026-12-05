// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"

	"crychic/internal/cache"
	"crychic/internal/state"
)

func (s *Service) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *jsoncmd.ClientState:
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = evt.Initialized
			st.Account.LoggedIn = evt.IsLoggedIn
			verified := evt.IsVerified
			if !verified && evt.IsLoggedIn && s.client.Account != nil && s.client.Account.NextBatch != "" {
				// Already-synced session: keep workspace mounted while startup verification check runs.
				verified = true
			}
			st.Account.Verified = verified
			st.Account.HasCrossSigning = evt.VerificationState.HasCrossSigning
			st.Account.HasSSSS = evt.VerificationState.HasSSSS
			st.Account.UserID = evt.UserID
			st.Account.DeviceID = evt.DeviceID
			st.Account.HomeserverURL = evt.HomeserverURL
			if evt.Displayname != "" {
				st.Account.DisplayName = evt.Displayname
			} else if evt.UserID != "" {
				st.Account.DisplayName = string(evt.UserID)
			}
			st.Account.AvatarMXC = evt.AvatarURL
		})
		s.notify()

	case *jsoncmd.SyncStatus:
		s.store.WithLock(func(st *state.Store) {
			st.Account.SyncStatus = string(evt.Type)
			st.Account.SyncError = evt.Error
		})
		s.notify()

	case *jsoncmd.SyncComplete:
		s.applySyncComplete(evt)
		s.notify()

	case *jsoncmd.EventsDecrypted:
		for _, dbEvt := range evt.Events {
			s.ingestSingleEvent(evt.RoomID, dbEvt)
		}
		s.notify()

	case *jsoncmd.Typing:
		var names []string
		selfID := s.selfUserID()
		for _, uid := range evt.UserIDs {
			if uid == selfID {
				continue
			}
			names = append(names, s.resolveMemberName(evt.RoomID, uid))
		}
		s.store.WithLock(func(st *state.Store) {
			st.Typing[evt.RoomID] = names
		})
		s.notify()

	case *jsoncmd.SendComplete:
		if evt.Event != nil {
			s.ingestSingleEvent(evt.Event.RoomID, evt.Event)
			s.notify()
		}
	}
}

func (s *Service) selfUserID() id.UserID {
	var uid id.UserID
	s.store.WithRLock(func(st *state.Store) {
		uid = st.Account.UserID
	})
	return uid
}

func (s *Service) applySyncComplete(syncEvt *jsoncmd.SyncComplete) {
	if syncEvt == nil {
		return
	}
	if syncEvt.ClearState {
		s.clearMemoryCaches()
		if s.media != nil {
			s.media.Clear()
		}
		s.store.Clear()
	}

	var profileBatch []cache.ProfileEntry
	var leftRooms []id.RoomID

	s.store.WithLock(func(st *state.Store) {
		// 1. Update space edges
		for spaceID, edges := range syncEvt.SpaceEdges {
			children := make([]id.RoomID, 0, len(edges))
			for _, edge := range edges {
				if edge != nil && edge.ChildID != "" {
					children = append(children, edge.ChildID)
				}
			}
			st.SpaceEdges[spaceID] = children
		}

		// 2. Remove left rooms from state and in-memory caches
		if len(syncEvt.LeftRooms) > 0 {
			leftRooms = append(leftRooms, syncEvt.LeftRooms...)
			s.mu.Lock()
			for _, rid := range syncEvt.LeftRooms {
				delete(s.loadedRooms, rid)
				s.roomLRU.Remove(rid)
				delete(s.memberNames, rid)
				delete(s.powerLevels, rid)
			}
			s.mu.Unlock()
			for _, rid := range syncEvt.LeftRooms {
				delete(st.Rooms, rid)
				delete(st.Timelines, rid)
				delete(st.TimelineRev, rid)
				delete(st.Members, rid)
				delete(st.MembersRev, rid)
				delete(st.Typing, rid)
			}
		}

		// 3. Apply room updates
		for roomID, sr := range syncEvt.Rooms {
			if sr == nil {
				continue
			}
			if sr.Meta != nil {
				st.Rooms[roomID] = s.convertRoom(sr.Meta, st.Rooms[roomID])
			}
			// Index events by row ID for state/timeline resolution
			localEvents := make(map[database.EventRowID]*database.Event, len(sr.Events))
			s.mu.Lock()
			for _, ev := range sr.Events {
				if ev == nil {
					continue
				}
				localEvents[ev.RowID] = ev
				s.eventCache.Put(ev.RowID, ev)
				if entry, ok := s.cacheStateEventLocked(roomID, ev); ok {
					profileBatch = append(profileBatch, entry)
				}
			}
			if sr.Reset {
				// Gappy / limited Matrix sync: invalidate cached loaded marker so
				// older history can be re-paginated cleanly from the new sync gap.
				delete(s.loadedRooms, roomID)
			}
			isLoaded := s.loadedRooms[roomID]
			s.mu.Unlock()

			// Apply account data (tags -> favourites / lowpriority)
			if tagData, ok := sr.AccountData[event.AccountDataRoomTags]; ok && tagData != nil {
				var tags event.TagEventContent
				if err := json.Unmarshal(tagData.Content, &tags); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						_, r.IsFavourite = tags.Tags[event.RoomTagFavourite]
						_, r.IsLowPriority = tags.Tags[event.RoomTagLowPriority]
					}
				}
			}

			if sr.Reset {
				st.Timelines[roomID] = nil
				st.TimelineRev[roomID]++
			}

			// Ingest timeline events
			for _, tuple := range sr.Timeline {
				ev := localEvents[tuple.Event]
				if ev == nil {
					s.mu.Lock()
					ev = s.eventCache.Get(tuple.Event)
					s.mu.Unlock()
				}
				if ev == nil {
					continue
				}
				evCopy := *ev
				evCopy.TimelineRowID = tuple.Timeline
				if msg := s.convertEvent(&evCopy); msg != nil {
					st.UpsertMessageLocked(roomID, msg)
				}
			}

			// Keep in-memory timelines strictly bounded during long-running sync sessions.
			limit := maxInactiveTimelineMsgs
			if roomID == st.SelectedRoom || isLoaded {
				limit = maxActiveTimelineMsgs
			}
			if tl := st.Timelines[roomID]; len(tl) > limit {
				trimmed := make([]*state.Message, limit)
				copy(trimmed, tl[len(tl)-limit:])
				st.Timelines[roomID] = trimmed
				st.TimelineRev[roomID]++
			}

			// Apply read receipts
			if len(sr.Receipts) > 0 {
				s.applyReceiptsLocked(st, roomID, sr.Receipts)
			}

			// Backfill sender names & avatars for any timeline messages whose member
			// state arrived in this sync batch.
			s.backfillTimelineProfilesLocked(st, roomID)
		}

		st.RebuildSpacesLocked()
	})

	if s.cache != nil && len(leftRooms) > 0 {
		go func(rooms []id.RoomID) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for _, rid := range rooms {
				_ = s.cache.DeleteRoomProfiles(ctx, string(rid))
			}
		}(leftRooms)
	}
	s.persistProfilesAsync(profileBatch)
}

func (s *Service) persistProfilesAsync(entries []cache.ProfileEntry) {
	if s.cache == nil || len(entries) == 0 {
		return
	}
	go func(batch []cache.ProfileEntry) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.cache.PutProfiles(ctx, batch)
	}(entries)
}

func (s *Service) ingestPagination(roomID id.RoomID, resp *jsoncmd.PaginationResponse) bool {
	if resp == nil {
		return false
	}
	var profileBatch []cache.ProfileEntry
	s.mu.Lock()
	for _, ev := range resp.RelatedEvents {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
		}
	}
	for _, ev := range resp.Events {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
			if entry, ok := s.cacheStateEventLocked(roomID, ev); ok {
				profileBatch = append(profileBatch, entry)
			}
		}
	}
	s.mu.Unlock()

	changed := false
	s.store.WithLock(func(st *state.Store) {
		beforeRev := st.TimelineRev[roomID]
		for _, ev := range resp.Events {
			if msg := s.convertEvent(ev); msg != nil {
				st.UpsertMessageLocked(roomID, msg)
			}
		}
		if len(resp.Receipts) > 0 {
			s.applyReceiptsLocked(st, roomID, resp.Receipts)
		}
		if r, ok := st.Rooms[roomID]; ok {
			r.CanPaginate = resp.HasMore
		}
		changed = st.TimelineRev[roomID] != beforeRev
	})

	s.persistProfilesAsync(profileBatch)
	return changed
}

func (s *Service) ingestRoomState(roomID id.RoomID, evts []*database.Event) {
	var members []state.Member
	var profileBatch []cache.ProfileEntry
	s.mu.Lock()
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		if entry, ok := s.cacheStateEventLocked(roomID, ev); ok {
			profileBatch = append(profileBatch, entry)
		}
	}
	pl := s.powerLevels[roomID]
	metaMap := s.memberNames[roomID]
	for uid, meta := range metaMap {
		if meta.Membership == "leave" || meta.Membership == "ban" {
			continue
		}
		name := meta.DisplayName
		if name == "" {
			name = string(uid)
		}
		level := 0
		if pl != nil {
			level = pl.GetUserLevel(uid)
		}
		members = append(members, state.Member{
			UserID:      uid,
			DisplayName: name,
			Abbr:        state.AbbrFor(name),
			AvatarMXC:   meta.AvatarMXC,
			PowerLevel:  level,
			RoleLabel:   roleForPowerLevel(level),
			ColorIndex:  state.ColorIndexFor(string(uid)),
		})
	}
	s.mu.Unlock()

	slices.SortFunc(members, func(a, b state.Member) int {
		if a.PowerLevel != b.PowerLevel {
			return cmp.Compare(b.PowerLevel, a.PowerLevel)
		}
		return cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})

	s.store.WithLock(func(st *state.Store) {
		st.Members[roomID] = members
		st.MembersRev[roomID]++
		if r, ok := st.Rooms[roomID]; ok && len(members) > 0 {
			r.MemberCount = len(members)
		}
		// Backfill sender display names and avatars on already-loaded timeline messages.
		s.backfillTimelineProfilesLocked(st, roomID)
	})

	s.persistProfilesAsync(profileBatch)
}

func (s *Service) backfillTimelineProfilesLocked(st *state.Store, roomID id.RoomID) {
	timeline := st.Timelines[roomID]
	if len(timeline) == 0 {
		return
	}
	s.mu.Lock()
	metaMap := s.memberNames[roomID]
	if len(metaMap) == 0 {
		s.mu.Unlock()
		return
	}
	// Snapshot to avoid holding s.mu while mutating timeline.
	snap := make(map[id.UserID]memberMeta, len(metaMap))
	for uid, meta := range metaMap {
		snap[uid] = meta
	}
	s.mu.Unlock()

	changed := false
	for _, msg := range timeline {
		if meta, ok := snap[msg.Sender]; ok {
			if meta.DisplayName != "" && msg.SenderName != meta.DisplayName {
				msg.SenderName = meta.DisplayName
				msg.SenderAbbr = state.AbbrFor(meta.DisplayName)
				changed = true
			}
			if meta.AvatarMXC != "" && msg.SenderAvatarMXC != meta.AvatarMXC {
				msg.SenderAvatarMXC = meta.AvatarMXC
				changed = true
			}
		}
		for i := range msg.Receipts {
			if meta, ok := snap[msg.Receipts[i].UserID]; ok {
				if meta.DisplayName != "" && msg.Receipts[i].Display != meta.DisplayName {
					msg.Receipts[i].Display = meta.DisplayName
					msg.Receipts[i].Abbr = state.AbbrFor(meta.DisplayName)
					changed = true
				}
				if meta.AvatarMXC != "" && msg.Receipts[i].AvatarMXC != meta.AvatarMXC {
					msg.Receipts[i].AvatarMXC = meta.AvatarMXC
					changed = true
				}
			}
		}
	}
	if changed {
		st.TimelineRev[roomID]++
	}
}

func roleForPowerLevel(level int) string {
	switch {
	case level >= 100:
		return "Admins"
	case level >= 50:
		return "Moderators"
	default:
		return "Members"
	}
}

func (s *Service) cacheStateEventLocked(roomID id.RoomID, ev *database.Event) (cache.ProfileEntry, bool) {
	if ev == nil || ev.StateKey == nil {
		return cache.ProfileEntry{}, false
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
		return cache.ProfileEntry{
			RoomID:      string(roomID),
			UserID:      string(uid),
			DisplayName: meta.DisplayName,
			AvatarMXC:   string(meta.AvatarMXC),
			Membership:  meta.Membership,
		}, true
	case event.StatePowerLevels.Type:
		var pl event.PowerLevelsEventContent
		if err := json.Unmarshal(ev.Content, &pl); err == nil {
			s.powerLevels[roomID] = &pl
		}
	}
	return cache.ProfileEntry{}, false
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

func (s *Service) ingestSingleEvent(roomID id.RoomID, ev *database.Event) {
	if ev == nil {
		return
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		st.UpsertMessageLocked(roomID, msg)
	})
}

func (s *Service) convertRoom(r *database.Room, prev *state.Room) *state.Room {
	out := &state.Room{
		ID:               r.ID,
		IsSpace:          r.GetType() == event.RoomTypeSpace,
		IsEncrypted:      r.EncryptionEvent != nil && r.EncryptionEvent.Algorithm != "",
		UnreadMessages:   r.UnreadMessages,
		UnreadNotifs:     r.UnreadNotifications,
		UnreadHighlights: r.UnreadHighlights,
		MarkedUnread:     ptr.Val(r.MarkedUnread),
		SortingTimestamp: r.SortingTimestamp.Time,
		PrevBatch:        r.PrevBatch,
		CanPaginate:      r.PrevBatch != database.PrevBatchPaginationComplete,
		ColorIndex:       state.ColorIndexFor(string(r.ID)),
	}
	if prev != nil {
		out.IsFavourite = prev.IsFavourite
		out.IsLowPriority = prev.IsLowPriority
		out.IsMuted = prev.IsMuted
		out.PreviewText = prev.PreviewText
		out.MemberCount = prev.MemberCount
	}
	if r.Name != nil && *r.Name != "" {
		out.Name = *r.Name
	} else if r.CanonicalAlias != nil && *r.CanonicalAlias != "" {
		out.Name = string(*r.CanonicalAlias)
	} else {
		out.Name = string(r.ID)
	}
	out.Abbr = state.AbbrFor(out.Name)
	if r.Topic != nil {
		out.Topic = *r.Topic
	}
	if r.Avatar != nil && !r.Avatar.IsEmpty() {
		out.AvatarMXC = r.Avatar.CUString()
	}
	if r.DMUserID != nil {
		out.DMUserID = *r.DMUserID
	}
	if r.LazyLoadSummary != nil && r.LazyLoadSummary.JoinedMemberCount != nil {
		out.MemberCount = *r.LazyLoadSummary.JoinedMemberCount
	}
	return out
}

func (s *Service) convertEvent(ev *database.Event) *state.Message {
	if ev == nil {
		return nil
	}
	evtType := ev.Type
	raw := ev.Content
	if ev.DecryptedType != "" {
		evtType = ev.DecryptedType
		raw = ev.Decrypted
	}

	// Only render message-like events in the chat timeline.
	if evtType != event.EventMessage.Type && evtType != event.EventSticker.Type && evtType != event.EventEncrypted.Type {
		return nil
	}
	// Edits are merged onto their target event; skip standalone m.replace events.
	if ev.RelationType == event.RelReplace {
		return nil
	}

	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	msg := &state.Message{
		EventID:         ev.ID,
		RowID:           ev.RowID,
		TimelineRowID:   ev.TimelineRowID,
		TransactionID:   ev.TransactionID,
		RoomID:          ev.RoomID,
		Sender:          ev.Sender,
		SenderName:      senderName,
		SenderAbbr:      state.AbbrFor(senderName),
		SenderAvatarMXC: s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		SenderColorIdx:  state.ColorIndexFor(string(ev.Sender)),
		Timestamp:       ev.Timestamp.Time,
		IsRedacted:      ev.RedactedBy != "",
		IsPending:       strings.HasPrefix(string(ev.ID), "~"),
		SendError:       ev.SendError,
		DecryptionError: ev.DecryptionError,
	}

	if msg.IsRedacted {
		msg.Body = "Message deleted"
		return msg
	}
	if ev.DecryptionError != "" && len(ev.Decrypted) == 0 {
		msg.Body = "Unable to decrypt message (" + ev.DecryptionError + ")"
		return msg
	}

	msg.MsgType = gjson.GetBytes(raw, "msgtype").Str
	msg.Body = gjson.GetBytes(raw, "body").Str
	msg.FormattedBody = gjson.GetBytes(raw, "formatted_body").Str
	if urlStr := gjson.GetBytes(raw, "url").Str; urlStr != "" {
		msg.MediaMXC = id.ContentURIString(urlStr)
	}
	msg.MediaMime = gjson.GetBytes(raw, "info.mimetype").Str

	// Reply reference
	if replyID := gjson.GetBytes(raw, `m\.relates_to.m\.in_reply_to.event_id`).Str; replyID != "" {
		msg.ReplyTo = &state.ReplyRef{
			EventID:    id.EventID(replyID),
			SenderName: "Reply",
			Snippet:    replyID,
		}
	}

	// Pre-aggregated reaction counts
	if len(ev.Reactions) > 0 {
		for key, count := range ev.Reactions {
			if count <= 0 {
				continue
			}
			var ownID id.EventID
			if ownList := ev.OwnReactions[key]; len(ownList) > 0 {
				ownID = ownList[0]
			}
			msg.Reactions = append(msg.Reactions, state.Reaction{
				Key:        key,
				Count:      count,
				Reacted:    ownID != "",
				OwnEventID: ownID,
			})
		}
		slices.SortFunc(msg.Reactions, func(a, b state.Reaction) int {
			return cmp.Compare(a.Key, b.Key)
		})
	}

	if ev.LastEditRowID != 0 {
		msg.IsEdited = true
	}

	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now()
	}

	return msg
}

func (s *Service) applyReceiptsLocked(st *state.Store, roomID id.RoomID, receipts map[id.EventID][]*database.Receipt) {
	timeline := st.Timelines[roomID]
	if len(timeline) == 0 {
		return
	}
	for evtID, list := range receipts {
		for _, msg := range timeline {
			if msg.EventID != evtID {
				continue
			}
			out := make([]state.Receipt, 0, len(list))
			for _, rc := range list {
				if rc == nil {
					continue
				}
				name := s.resolveMemberName(roomID, rc.UserID)
				out = append(out, state.Receipt{
					UserID:     rc.UserID,
					Display:    name,
					Abbr:       state.AbbrFor(name),
					AvatarMXC:  s.resolveMemberAvatar(roomID, rc.UserID),
					ColorIndex: state.ColorIndexFor(string(rc.UserID)),
				})
			}
			msg.Receipts = out
			st.TimelineRev[roomID]++
		}
	}
}
