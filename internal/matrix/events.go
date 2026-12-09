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

	"crychic/internal/state"
)

func (s *Service) handleEvent(raw any) {
	switch evt := raw.(type) {
	case *jsoncmd.ClientState:
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = evt.Initialized
			st.Account.LoggedIn = evt.IsLoggedIn
			verified := evt.IsVerified
			if !verified && !evt.VerificationState.StateChecked && evt.IsLoggedIn && s.client.Account != nil &&
				(s.client.Account.NextBatch != "" || s.hasLocalVerificationSecrets(context.Background())) {
				// Already-synced or locally-verified session: keep workspace mounted while startup verification check runs.
				verified = true
			}
			st.Account.Verified = verified
			st.Account.VerificationChecked = evt.VerificationState.StateChecked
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
		s.syncToDevicePollState()

	case *jsoncmd.SyncStatus:
		s.store.WithLock(func(st *state.Store) {
			st.Account.SyncStatus = string(evt.Type)
			st.Account.SyncError = evt.Error
		})
		s.notify()

	case *jsoncmd.SyncComplete:
		addedInvites, removedInvites := s.applySyncComplete(evt)
		s.notify()
		s.dispatchNotifications(evt, addedInvites, removedInvites)
		s.dispatchDeviceNotificationSettings(evt.AccountData)
		ctx := s.log.WithContext(context.Background())
		for _, td := range evt.ToDevice {
			s.routeToDevice(ctx, td.Sender, td.Type, td.Content)
		}

	case *jsoncmd.EventsDecrypted:
		for _, dbEvt := range evt.Events {
			s.ingestDecryptedEvent(evt.RoomID, dbEvt)
		}
		s.notify()
		s.releaseDecryptedNotifications(evt.RoomID, evt.Events)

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
			evCopy := *evt.Event
			if evt.Error != nil && (evCopy.SendError == "" || evCopy.SendError == "not sent") {
				evCopy.SendError = evt.Error.Error()
			}
			s.ingestSingleEvent(evCopy.RoomID, &evCopy)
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

type redactionInfo struct {
	sender id.UserID
	reason string
}

func extractEditNewContent(ev *database.Event) (body, formattedBody, msgType string, ok bool) {
	if ev == nil {
		return "", "", "", false
	}
	raw := ev.Content
	if len(ev.Decrypted) > 0 {
		raw = ev.Decrypted
	}
	nc := gjson.GetBytes(raw, "m\\.new_content")
	if !nc.Exists() || !nc.IsObject() {
		return "", "", "", false
	}
	body = nc.Get("body").Str
	if nc.Get("format").Str == string(event.FormatHTML) {
		formattedBody = nc.Get("formatted_body").Str
	}
	msgType = nc.Get("msgtype").Str
	return body, formattedBody, msgType, true
}

func (s *Service) applySyncComplete(syncEvt *jsoncmd.SyncComplete) (addedInvites []state.Invite, removedInvites []id.RoomID) {
	if syncEvt == nil {
		return nil, nil
	}
	if syncEvt.ClearState {
		s.clearMemoryCaches()
		if s.media != nil {
			s.media.Clear()
		}
		s.store.Clear()
		s.loadReadPositions(context.Background())
	}

	pendingReplies := make(map[id.RoomID][]id.EventID)
	reactionTargets := make(map[id.RoomID]map[id.EventID]struct{})
	redactionTargets := make(map[id.RoomID]map[id.EventID]redactionInfo)
	editUpdates := make(map[id.RoomID][]*database.Event)
	missingPreviewRows := make(map[database.EventRowID]id.RoomID)
	pinnedUpdateRooms := make(map[id.RoomID]struct{})
	addTarget := func(m map[id.RoomID]map[id.EventID]struct{}, roomID id.RoomID, evtID id.EventID) {
		if roomID == "" || evtID == "" {
			return
		}
		set := m[roomID]
		if set == nil {
			set = make(map[id.EventID]struct{})
			m[roomID] = set
		}
		set[evtID] = struct{}{}
	}

	activeRoom := s.ActiveRoom()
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
			s.mu.Lock()
			for _, rid := range syncEvt.LeftRooms {
				delete(s.loadedRooms, rid)
				s.roomLRU.Remove(rid)
				delete(s.memberNames, rid)
				delete(s.powerLevels, rid)
				delete(s.createEvents, rid)
			}
			s.mu.Unlock()
			for _, rid := range syncEvt.LeftRooms {
				delete(st.Rooms, rid)
				delete(st.SpaceEdges, rid)
				delete(st.Timelines, rid)
				delete(st.TimelineRev, rid)
				delete(st.FocusedTimelines, rid)
				delete(st.Members, rid)
				delete(st.MembersRev, rid)
				delete(st.Typing, rid)
				delete(st.ReadPositions, rid)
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
			memberStateChanged := false
			s.mu.Lock()
			for _, ev := range sr.Events {
				if ev == nil {
					continue
				}
				localEvents[ev.RowID] = ev
				s.eventCache.Put(ev.RowID, ev)
				s.cacheStateEventLocked(roomID, ev)
				if ev.StateKey != nil {
					switch ev.Type {
					case event.StateMember.Type, event.StatePowerLevels.Type, event.StateCreate.Type:
						memberStateChanged = true
					}
				}
				switch ev.GetType() {
				case event.EventReaction:
					if target := ev.RelatesTo; target != "" {
						addTarget(reactionTargets, roomID, target)
					} else {
						raw := ev.Content
						if len(ev.Decrypted) > 0 {
							raw = ev.Decrypted
						}
						if t := id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str); t != "" {
							addTarget(reactionTargets, roomID, t)
						}
					}
				case event.EventRedaction:
					target := ev.RelatesTo
					if target == "" {
						target = id.EventID(gjson.GetBytes(ev.Content, "redacts").Str)
					}
					if target != "" {
						if redactionTargets[roomID] == nil {
							redactionTargets[roomID] = make(map[id.EventID]redactionInfo)
						}
						redactionTargets[roomID][target] = redactionInfo{
							sender: ev.Sender,
							reason: gjson.GetBytes(ev.Content, "reason").Str,
						}
					}
				case event.StatePinnedEvents:
					pinnedUpdateRooms[roomID] = struct{}{}
				case event.EventMessage:
					isReplace := ev.RelationType == event.RelReplace
					if !isReplace {
						raw := ev.Content
						if len(ev.Decrypted) > 0 {
							raw = ev.Decrypted
						}
						isReplace = gjson.GetBytes(raw, "m\\.relates_to.rel_type").Str == string(event.RelReplace)
					}
					if isReplace {
						editUpdates[roomID] = append(editUpdates[roomID], ev)
					}
				}
			}
			if sr.Reset {
				// Gappy / limited Matrix sync: invalidate cached loaded marker so
				// older history can be re-paginated cleanly from the new sync gap.
				delete(s.loadedRooms, roomID)
			}
			isLoaded := s.loadedRooms[roomID]
			var updatedMembers []state.Member
			if memberStateChanged {
				updatedMembers = s.buildMembersLocked(roomID)
			}
			s.mu.Unlock()

			if memberStateChanged {
				st.Members[roomID] = updatedMembers
				st.MembersRev[roomID]++
				if r, ok := st.Rooms[roomID]; ok && len(updatedMembers) > 0 {
					r.MemberCount = len(updatedMembers)
				}
				s.backfillTimelineProfilesLocked(st, roomID)
			}

			// Apply account data (tags -> favourites / lowpriority, marked_unread)
			if tagData, ok := sr.AccountData[event.AccountDataRoomTags]; ok && tagData != nil {
				var tags event.TagEventContent
				if err := json.Unmarshal(tagData.Content, &tags); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						_, r.IsFavourite = tags.Tags[event.RoomTagFavourite]
						_, r.IsLowPriority = tags.Tags[event.RoomTagLowPriority]
					}
				}
			}
			if unreadData, ok := sr.AccountData[event.AccountDataMarkedUnread]; ok && unreadData != nil {
				var mu event.MarkedUnreadEventContent
				if err := json.Unmarshal(unreadData.Content, &mu); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.MarkedUnread = mu.Unread
					}
				}
			}
			if s.client != nil {
				if rs := s.client.PushRules.Load(); rs != nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.NotifyLevel = roomNotifyLevel(rs, roomID)
					}
				}
			}

			if sr.Reset {
				st.Timelines[roomID] = nil
				st.TimelineRev[roomID]++
				if r := st.Rooms[roomID]; r != nil {
					r.HistoryStart = state.HistoryUnknown
				}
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

			// Populate room sidebar preview ("who said what") from latest timeline
			// message or hicli's PreviewEventRowID.
			if r := st.Rooms[roomID]; r != nil && !r.IsSpace {
				if !updateRoomPreviewFromTimelineLocked(st, roomID) && sr.Meta != nil && sr.Meta.PreviewEventRowID != 0 {
					ev := localEvents[sr.Meta.PreviewEventRowID]
					if ev == nil {
						s.mu.Lock()
						ev = s.eventCache.Get(sr.Meta.PreviewEventRowID)
						s.mu.Unlock()
					}
					if ev != nil {
						if msg := s.convertEvent(ev); msg != nil {
							r.Preview = BuildMessagePreview(msg, st.Account.UserID, r.DMUserID != "")
						}
					} else {
						missingPreviewRows[sr.Meta.PreviewEventRowID] = roomID
					}
				}
			}

			// Apply incoming m.replace edits live onto existing timeline messages.
			if edits := editUpdates[roomID]; len(edits) > 0 {
				liveChanged := false
				st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
					changed := false
					for _, editEv := range edits {
						targetID := editEv.RelatesTo
						if targetID == "" {
							raw := editEv.Content
							if len(editEv.Decrypted) > 0 {
								raw = editEv.Decrypted
							}
							targetID = id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str)
						}
						if targetID == "" {
							continue
						}
						body, fmtBody, msgType, ok := extractEditNewContent(editEv)
						if !ok {
							continue
						}
						for _, msg := range msgs {
							if msg != nil && msg.EventID == targetID && !msg.IsRedacted {
								msg.Body = body
								msg.FormattedBody = fmtBody
								if msgType != "" {
									msg.MsgType = msgType
								}
								msg.IsEdited = true
								if !editEv.Timestamp.Time.IsZero() {
									msg.EditedAt = editEv.Timestamp.Time
								}
								changed = true
							}
						}
					}
					if changed && len(msgs) > 0 && len(st.Timelines[roomID]) > 0 && &msgs[0] == &st.Timelines[roomID][0] {
						liveChanged = true
					}
					return changed
				})
				if liveChanged {
					updateRoomPreviewFromTimelineLocked(st, roomID)
				}
			}

			// Keep in-memory timelines strictly bounded during long-running sync sessions.
			limit := maxInactiveTimelineMsgs
			if roomID == activeRoom || isLoaded {
				limit = maxActiveTimelineMsgs
			}
			trimTimelineHeadLocked(st, roomID, limit)

			// Apply read receipts
			if len(sr.Receipts) > 0 {
				s.applyReceiptsLocked(st, roomID, sr.Receipts)
			} else if len(st.ReadReceipts[roomID]) > 0 {
				st.SyncTimelineReceiptsLocked(roomID)
			}

			// Backfill sender names & avatars for any timeline messages whose member
			// state arrived in this sync batch, and resolve reply previews.
			s.backfillTimelineProfilesLocked(st, roomID)
			if missing := s.resolveTimelineRepliesLocked(st, roomID); len(missing) > 0 {
				pendingReplies[roomID] = append(pendingReplies[roomID], missing...)
			}
		}

		// A push rule change can move the level of rooms outside this batch.
		if _, ok := syncEvt.AccountData[event.AccountDataPushRules]; ok && s.client != nil {
			rs := s.client.PushRules.Load()
			for roomID, r := range st.Rooms {
				r.NotifyLevel = roomNotifyLevel(rs, roomID)
			}
		}

		addedInvites, removedInvites = applyInvitesLocked(st, syncEvt)
		st.RebuildSpacesLocked()
	})

	if len(missingPreviewRows) > 0 {
		s.resolveMissingRoomPreviews(missingPreviewRows)
	}
	if len(pinnedUpdateRooms) > 0 {
		pCtx, pCancel := context.WithTimeout(context.Background(), 5*time.Second)
		for rid := range pinnedUpdateRooms {
			s.LoadRoomPinnedMessages(pCtx, rid)
		}
		pCancel()
	}

	if len(reactionTargets) > 0 || len(redactionTargets) > 0 {
		s.applySyncReactionAndRedactionUpdates(reactionTargets, redactionTargets)
	}

	for roomID, ids := range pendingReplies {
		s.resolvePendingRepliesAsync(roomID, ids)
	}
	return addedInvites, removedInvites
}

func (s *Service) resolveMissingRoomPreviews(missingPreviewRows map[database.EventRowID]id.RoomID) {
	if len(missingPreviewRows) == 0 || s.client == nil || s.client.DB == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	rowIDs := make([]database.EventRowID, 0, len(missingPreviewRows))
	for rowID := range missingPreviewRows {
		rowIDs = append(rowIDs, rowID)
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, rowIDs...)
	if err != nil || len(evts) == 0 {
		return
	}
	type previewUpdate struct {
		roomID id.RoomID
		msg    *state.Message
	}
	updates := make([]previewUpdate, 0, len(evts))
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		rid, ok := missingPreviewRows[ev.RowID]
		if !ok {
			rid = ev.RoomID
		}
		if msg := s.convertEvent(ev); msg != nil {
			updates = append(updates, previewUpdate{roomID: rid, msg: msg})
		}
	}
	if len(updates) == 0 {
		return
	}
	s.store.WithLock(func(st *state.Store) {
		for _, u := range updates {
			r := st.Rooms[u.roomID]
			if r == nil || r.IsSpace {
				continue
			}
			if tl := st.Timelines[u.roomID]; len(tl) > 0 {
				if last := tl[len(tl)-1]; last != nil && last.Timestamp.After(u.msg.Timestamp) {
					continue
				}
			}
			r.Preview = BuildMessagePreview(u.msg, st.Account.UserID, r.DMUserID != "")
		}
	})
}

func (s *Service) applySyncReactionAndRedactionUpdates(
	reactionTargets map[id.RoomID]map[id.EventID]struct{},
	redactionTargets map[id.RoomID]map[id.EventID]redactionInfo,
) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// Resolve redactions: if a redacted event was a reaction, refresh its target
	// message's reaction counts; if it was a timeline message, mark it deleted.
	redactedMessages := make(map[id.RoomID]map[id.EventID]redactionInfo)
	for roomID, ids := range redactionTargets {
		for redactedID, info := range ids {
			s.mu.Lock()
			ev := s.eventCache.GetByID(redactedID)
			s.mu.Unlock()
			if ev == nil && s.client != nil && s.client.DB != nil {
				ev, _ = s.client.DB.Event.GetByID(ctx, roomID, redactedID)
			}
			if ev != nil && ev.GetType() == event.EventReaction {
				target := ev.RelatesTo
				if target == "" {
					raw := ev.Content
					if len(ev.Decrypted) > 0 {
						raw = ev.Decrypted
					}
					target = id.EventID(gjson.GetBytes(raw, "m\\.relates_to.event_id").Str)
				}
				if target != "" {
					set := reactionTargets[roomID]
					if set == nil {
						set = make(map[id.EventID]struct{})
						reactionTargets[roomID] = set
					}
					set[target] = struct{}{}
				}
				continue
			}
			if redactedMessages[roomID] == nil {
				redactedMessages[roomID] = make(map[id.EventID]redactionInfo)
			}
			redactedMessages[roomID][redactedID] = info
		}
	}

	if len(redactedMessages) > 0 {
		s.store.WithLock(func(st *state.Store) {
			for roomID, ids := range redactedMessages {
				liveChanged := false
				st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
					changed := false
					for _, msg := range msgs {
						if info, ok := ids[msg.EventID]; ok && !msg.IsRedacted {
							redactorName := ""
							if info.sender != "" {
								redactorName = s.resolveMemberName(roomID, info.sender)
							}
							msg.IsRedacted = true
							msg.IsEdited = false
							msg.RedactedBySender = info.sender
							msg.RedactedByName = redactorName
							msg.RedactedReason = info.reason
							msg.Body = ""
							msg.FormattedBody = ""
							msg.MediaMXC = ""
							msg.MediaFile = nil
							msg.Reactions = nil
							changed = true
						}
					}
					if changed && len(msgs) > 0 && len(st.Timelines[roomID]) > 0 && &msgs[0] == &st.Timelines[roomID][0] {
						liveChanged = true
					}
					return changed
				})
				if liveChanged {
					updateRoomPreviewFromTimelineLocked(st, roomID)
				}
			}
		})
	}

	for roomID, ids := range reactionTargets {
		targetList := make([]id.EventID, 0, len(ids))
		for evtID := range ids {
			targetList = append(targetList, evtID)
		}
		s.refreshMessageReactions(ctx, roomID, targetList)
	}
}

func (s *Service) refreshMessageReactions(ctx context.Context, roomID id.RoomID, targetIDs []id.EventID) {
	if s.client == nil || s.client.DB == nil || len(targetIDs) == 0 {
		return
	}
	evts := make([]*database.Event, 0, len(targetIDs))
	for _, evtID := range targetIDs {
		ev, err := s.client.DB.Event.GetByID(ctx, roomID, evtID)
		if err == nil && ev != nil {
			evts = append(evts, ev)
		}
	}
	if len(evts) == 0 {
		return
	}
	if err := s.client.DB.Event.FillReactionCounts(ctx, roomID, evts); err != nil {
		return
	}
	byID := make(map[id.EventID][]state.Reaction, len(evts))
	for _, ev := range evts {
		byID[ev.ID] = convertEventReactions(ev)
	}
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				next, ok := byID[msg.EventID]
				if !ok {
					continue
				}
				if !slices.Equal(msg.Reactions, next) {
					msg.Reactions = append([]state.Reaction(nil), next...)
					changed = true
				}
			}
			return changed
		})
	})
}

func convertEventReactions(ev *database.Event) []state.Reaction {
	if ev == nil || len(ev.Reactions) == 0 {
		return nil
	}
	out := make([]state.Reaction, 0, len(ev.Reactions))
	for key, count := range ev.Reactions {
		if count <= 0 {
			continue
		}
		var ownID id.EventID
		if ownList := ev.OwnReactions[key]; len(ownList) > 0 {
			ownID = ownList[0]
		}
		out = append(out, state.Reaction{
			Key:        key,
			Count:      count,
			Reacted:    ownID != "",
			OwnEventID: ownID,
		})
	}
	slices.SortFunc(out, func(a, b state.Reaction) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return out
}

func applyLocalReactionDeltaLocked(st *state.Store, roomID id.RoomID, eventID id.EventID, emoji string, ownEventID id.EventID, delta int) bool {
	return st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
		for _, msg := range msgs {
			if msg == nil || msg.EventID != eventID {
				continue
			}
			idx := -1
			for i, r := range msg.Reactions {
				if r.Key == emoji {
					idx = i
					break
				}
			}
			if delta > 0 {
				if idx >= 0 {
					if !msg.Reactions[idx].Reacted {
						msg.Reactions[idx].Count++
					}
					msg.Reactions[idx].Reacted = true
					if ownEventID != "" {
						msg.Reactions[idx].OwnEventID = ownEventID
					}
				} else {
					msg.Reactions = append(msg.Reactions, state.Reaction{
						Key:        emoji,
						Count:      1,
						Reacted:    true,
						OwnEventID: ownEventID,
					})
					slices.SortFunc(msg.Reactions, func(a, b state.Reaction) int {
						return cmp.Compare(a.Key, b.Key)
					})
				}
			} else if delta < 0 && idx >= 0 {
				msg.Reactions[idx].Count--
				msg.Reactions[idx].Reacted = false
				msg.Reactions[idx].OwnEventID = ""
				if msg.Reactions[idx].Count <= 0 {
					msg.Reactions = append(msg.Reactions[:idx], msg.Reactions[idx+1:]...)
				}
			}
			return true
		}
		return false
	})
}

func (s *Service) ingestPagination(roomID id.RoomID, resp *jsoncmd.PaginationResponse) bool {
	if resp == nil {
		return false
	}
	s.mu.Lock()
	for _, ev := range resp.RelatedEvents {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
		}
	}
	for _, ev := range resp.Events {
		if ev != nil {
			s.eventCache.Put(ev.RowID, ev)
			s.cacheStateEventLocked(roomID, ev)
		}
	}
	s.mu.Unlock()

	changed := false
	var missingReplies []id.EventID
	s.store.WithLock(func(st *state.Store) {
		beforeRev := st.TimelineRev[roomID]
		for _, ev := range resp.Events {
			if msg := s.convertEvent(ev); msg != nil {
				st.UpsertMessageLocked(roomID, msg)
			}
		}
		if len(resp.Receipts) > 0 {
			s.applyReceiptsLocked(st, roomID, resp.Receipts)
		} else if len(st.ReadReceipts[roomID]) > 0 {
			st.SyncTimelineReceiptsLocked(roomID)
		}
		missingReplies = s.resolveTimelineRepliesLocked(st, roomID)
		historyChanged := false
		if r, ok := st.Rooms[roomID]; ok {
			next := state.HistoryReached
			if resp.HasMore {
				next = state.HistoryMore
			}
			if r.HistoryStart != next {
				r.HistoryStart = next
				historyChanged = true
			}
		}
		changed = historyChanged || st.TimelineRev[roomID] != beforeRev
	})

	s.resolvePendingRepliesAsync(roomID, missingReplies)
	return changed
}

func (s *Service) buildMembersLocked(roomID id.RoomID) []state.Member {
	pl := s.powerLevels[roomID]
	metaMap := s.memberNames[roomID]
	members := make([]state.Member, 0, len(metaMap))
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
			ColorIndex:  state.ColorIndexFor(string(uid)),
		})
	}
	slices.SortFunc(members, func(a, b state.Member) int {
		if a.PowerLevel != b.PowerLevel {
			return cmp.Compare(b.PowerLevel, a.PowerLevel)
		}
		return cmp.Compare(strings.ToLower(a.DisplayName), strings.ToLower(b.DisplayName))
	})
	return members
}

func (s *Service) ingestRoomState(roomID id.RoomID, evts []*database.Event) {
	s.mu.Lock()
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		s.cacheStateEventLocked(roomID, ev)
	}
	members := s.buildMembersLocked(roomID)
	s.mu.Unlock()

	s.store.WithLock(func(st *state.Store) {
		st.Members[roomID] = members
		st.MembersRev[roomID]++
		if r, ok := st.Rooms[roomID]; ok && len(members) > 0 {
			r.MemberCount = len(members)
		}
		// Backfill sender display names and avatars on already-loaded timeline messages.
		s.backfillTimelineProfilesLocked(st, roomID)
	})
}

func (s *Service) backfillTimelineProfilesLocked(st *state.Store, roomID id.RoomID) {
	if len(st.Timelines[roomID]) == 0 && st.FocusedTimelines[roomID] == nil {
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

	st.ForEachRoomTimelineLocked(roomID, func(timeline []*state.Message) bool {
		changed := false
		for _, msg := range timeline {
			if msg == nil {
				continue
			}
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
			if msg.ReplyTo != nil && msg.ReplyTo.Sender != "" {
				if meta, ok := snap[msg.ReplyTo.Sender]; ok {
					if meta.DisplayName != "" && msg.ReplyTo.SenderName != meta.DisplayName {
						msg.ReplyTo.SenderName = meta.DisplayName
						msg.ReplyTo.SenderAbbr = state.AbbrFor(meta.DisplayName)
						changed = true
					}
					if meta.AvatarMXC != "" && msg.ReplyTo.SenderAvatarMXC != meta.AvatarMXC {
						msg.ReplyTo.SenderAvatarMXC = meta.AvatarMXC
						changed = true
					}
				}
			}
		}
		return changed
	})
	receiptChanged := false
	for uid, rc := range st.ReadReceipts[roomID] {
		meta, ok := snap[uid]
		if !ok {
			continue
		}
		updated := false
		if meta.DisplayName != "" && rc.Display != meta.DisplayName {
			rc.Display = meta.DisplayName
			rc.Abbr = state.AbbrFor(meta.DisplayName)
			updated = true
		}
		if meta.AvatarMXC != "" && rc.AvatarMXC != meta.AvatarMXC {
			rc.AvatarMXC = meta.AvatarMXC
			updated = true
		}
		if updated {
			st.ReadReceipts[roomID][uid] = rc
			receiptChanged = true
		}
	}
	if receiptChanged {
		st.SyncTimelineReceiptsLocked(roomID)
	}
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
	}
}

func parseCreateEvent(roomID id.RoomID, ev *database.Event) *event.Event {
	if ev == nil || len(ev.Content) == 0 {
		return nil
	}
	var cc event.CreateEventContent
	if err := json.Unmarshal(ev.Content, &cc); err != nil {
		return nil
	}
	return &event.Event{
		Type:    event.StateCreate,
		ID:      ev.ID,
		RoomID:  roomID,
		Sender:  ev.Sender,
		Content: event.Content{Parsed: &cc},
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

// ingestDecryptedEvent updates a newly decrypted event in whichever timeline
// already holds it. Detached /context events (TimelineRowID == 0) update only
// the focused timeline and never pollute the live timeline.
func (s *Service) ingestDecryptedEvent(roomID id.RoomID, ev *database.Event) {
	if ev == nil {
		return
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		return
	}
	var savePos state.ReadPosition
	var saveRead bool
	s.store.WithLock(func(st *state.Store) {
		if ft := st.FocusedTimelines[roomID]; ft != nil {
			if idx := state.MessageIndexInSlice(ft.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(ft.Messages[idx], cp)
				ft.Messages[idx] = cp
				ft.Rev++
			}
		}
		if ev.TimelineRowID == 0 && st.MessageIndexLocked(roomID, msg.EventID) < 0 {
			return
		}
		st.UpsertMessageLocked(roomID, msg)
		updateRoomPreviewFromTimelineLocked(st, roomID)
		if !msg.IsPending && st.Account.UserID != "" && msg.Sender == st.Account.UserID {
			if st.AdvanceReadPositionLocked(roomID, msg) {
				st.SetScrollAnchorLocked(roomID, "", 0)
				savePos = st.ReadPositions[roomID]
				saveRead = true
			}
		}
	})
	if saveRead {
		go func() {
			_ = s.SaveReadPosition(context.Background(), roomID, savePos)
		}()
	}
}

func (s *Service) ingestSingleEvent(roomID id.RoomID, ev *database.Event) {
	if ev == nil {
		return
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		return
	}
	var savePos state.ReadPosition
	var saveRead bool
	s.store.WithLock(func(st *state.Store) {
		st.UpsertMessageLocked(roomID, msg)
		updateRoomPreviewFromTimelineLocked(st, roomID)
		if !msg.IsPending && st.Account.UserID != "" && msg.Sender == st.Account.UserID {
			if st.AdvanceReadPositionLocked(roomID, msg) {
				st.SetScrollAnchorLocked(roomID, "", 0)
				savePos = st.ReadPositions[roomID]
				saveRead = true
			}
		}
	})
	if saveRead {
		go func() {
			_ = s.SaveReadPosition(context.Background(), roomID, savePos)
		}()
	}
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
		ColorIndex:       state.ColorIndexFor(string(r.ID)),
	}
	if prev != nil {
		out.HistoryStart = prev.HistoryStart
		out.LoadingOlder = prev.LoadingOlder
		out.IsFavourite = prev.IsFavourite
		out.IsLowPriority = prev.IsLowPriority
		out.NotifyLevel = prev.NotifyLevel
		out.Preview = prev.Preview
		out.MemberCount = prev.MemberCount
	}
	if r.CanonicalAlias != nil {
		out.CanonicalAlias = *r.CanonicalAlias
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

func collapsePreviewSpaces(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	return strings.Join(strings.Fields(s), " ")
}

// BuildMessagePreview builds a locale-independent structured preview for a
// message. The UI formats it in the active locale.
func BuildMessagePreview(msg *state.Message, selfUser id.UserID, isDM bool) state.MessagePreview {
	if msg == nil {
		return state.MessagePreview{}
	}
	if msg.IsStatus {
		return state.MessagePreview{
			Kind:   state.PreviewStatus,
			Status: msg,
		}
	}
	senderName := strings.TrimSpace(msg.SenderName)
	if senderName == "" && msg.Sender != "" {
		senderName = strings.TrimPrefix(string(msg.Sender), "@")
		if colon := strings.IndexByte(senderName, ':'); colon > 0 {
			senderName = senderName[:colon]
		}
	}
	var p state.MessagePreview
	switch {
	case selfUser != "" && msg.Sender == selfUser:
		p.SenderSelf = true
	case !isDM:
		p.SenderName = senderName
	}

	switch {
	case msg.IsRedacted:
		p.Kind = state.PreviewRedacted
	case msg.DecryptionError != "":
		p.Kind = state.PreviewDecryptionError
	case msg.IsSticker:
		p.Kind = state.PreviewSticker
	case msg.MsgType == string(event.MsgImage):
		p.Kind = state.PreviewImage
	case msg.MsgType == string(event.MsgVideo):
		p.Kind = state.PreviewVideo
	case msg.MsgType == string(event.MsgAudio):
		p.Kind = state.PreviewAudio
	case msg.MsgType == string(event.MsgFile):
		p.Kind = state.PreviewFile
		p.Text = collapsePreviewSpaces(msg.MediaFilename)
	case msg.MsgType == string(event.MsgEmote):
		p.Kind = state.PreviewEmote
		p.Text = collapsePreviewSpaces(msg.Body)
		if !p.SenderSelf {
			p.EmoteActorName = senderName
		}
		p.SenderName = ""
	default:
		body := collapsePreviewSpaces(msg.Body)
		if body != "" {
			p.Kind = state.PreviewText
			p.Text = body
		}
	}
	return p
}

func updateRoomPreviewFromTimelineLocked(st *state.Store, roomID id.RoomID) bool {
	r := st.Rooms[roomID]
	if r == nil || r.IsSpace {
		return false
	}
	tl := st.Timelines[roomID]
	if len(tl) == 0 {
		return false
	}
	last := tl[len(tl)-1]
	if last == nil {
		return false
	}
	r.Preview = BuildMessagePreview(last, st.Account.UserID, r.DMUserID != "")
	return r.Preview.HasContent()
}

func (s *Service) convertStateEvent(ev *database.Event) *state.Message {
	if ev == nil || ev.StateKey == nil {
		return nil
	}
	raw := ev.Content
	if ev.RedactedBy != "" {
		return nil
	}

	var kind state.StatusKind
	var target id.UserID
	var targetName string
	var value string
	var prevValue string
	var reason string

	switch ev.Type {
	case event.StateMember.Type:
		target = id.UserID(*ev.StateKey)
		membership := gjson.GetBytes(raw, "membership").Str
		prevMembership := gjson.GetBytes(ev.Unsigned, "prev_content.membership").Str
		displayName := strings.TrimSpace(gjson.GetBytes(raw, "displayname").Str)
		prevDisplayName := strings.TrimSpace(gjson.GetBytes(ev.Unsigned, "prev_content.displayname").Str)
		reason = strings.TrimSpace(gjson.GetBytes(raw, "reason").Str)
		switch membership {
		case "join":
			if prevMembership == "join" {
				if displayName == prevDisplayName {
					// Skip noisy avatar-only or no-op member profile updates.
					return nil
				}
				target = ""
				reason = ""
				switch {
				case displayName == "":
					kind = state.StatusDisplayNameRemoved
				case prevDisplayName == "":
					kind = state.StatusDisplayNameSet
					value = displayName
				default:
					kind = state.StatusDisplayNameChanged
					prevValue = prevDisplayName
					value = displayName
				}
			} else {
				target = ""
				kind = state.StatusMemberJoined
			}
		case "invite":
			kind = state.StatusMemberInvited
		case "leave":
			if ev.Sender == target {
				target = ""
				switch prevMembership {
				case "invite":
					kind = state.StatusMemberInviteRejected
				case "knock":
					kind = state.StatusMemberKnockRetracted
				default:
					kind = state.StatusMemberLeft
				}
			} else {
				switch prevMembership {
				case "ban":
					kind = state.StatusMemberUnbanned
				case "invite":
					kind = state.StatusMemberInviteWithdrawn
				default:
					kind = state.StatusMemberKicked
				}
			}
		case "ban":
			kind = state.StatusMemberBanned
		case "knock":
			target = ""
			kind = state.StatusMemberKnocked
		default:
			return nil
		}
		if target != "" {
			targetName = s.resolveMemberName(ev.RoomID, target)
			if targetName == string(target) && displayName != "" {
				targetName = displayName
			}
		}
	case event.StateCreate.Type:
		if gjson.GetBytes(raw, "type").Str == string(event.RoomTypeSpace) {
			kind = state.StatusSpaceCreated
		} else {
			kind = state.StatusRoomCreated
		}
	case event.StateRoomName.Type:
		name := strings.TrimSpace(gjson.GetBytes(raw, "name").Str)
		if name == "" {
			kind = state.StatusRoomNameRemoved
		} else {
			kind = state.StatusRoomNameChanged
			value = name
		}
	case event.StateTopic.Type:
		topic := strings.TrimSpace(gjson.GetBytes(raw, "topic").Str)
		if topic == "" {
			kind = state.StatusTopicRemoved
		} else {
			kind = state.StatusTopicChanged
			value = topic
		}
	case event.StateRoomAvatar.Type:
		if strings.TrimSpace(gjson.GetBytes(raw, "url").Str) == "" {
			kind = state.StatusAvatarRemoved
		} else {
			kind = state.StatusAvatarChanged
		}
	case event.StateEncryption.Type:
		kind = state.StatusEncryptionEnabled
	case event.StateJoinRules.Type:
		rule := strings.TrimSpace(gjson.GetBytes(raw, "join_rule").Str)
		if rule == "" {
			kind = state.StatusJoinRuleUpdated
		} else {
			kind = state.StatusJoinRuleChanged
			value = rule
		}
	case event.StateHistoryVisibility.Type:
		vis := strings.TrimSpace(gjson.GetBytes(raw, "history_visibility").Str)
		if vis == "" {
			kind = state.StatusHistoryVisUpdated
		} else {
			kind = state.StatusHistoryVisChanged
			value = vis
		}
	case event.StateGuestAccess.Type:
		if gjson.GetBytes(raw, "guest_access").Str == string(event.GuestAccessCanJoin) {
			kind = state.StatusGuestAccessAllowed
		} else {
			kind = state.StatusGuestAccessDisallowed
		}
	case event.StateCanonicalAlias.Type:
		alias := strings.TrimSpace(gjson.GetBytes(raw, "alias").Str)
		if alias == "" {
			kind = state.StatusCanonicalAliasRemoved
		} else {
			kind = state.StatusCanonicalAliasSet
			value = alias
		}
	case event.StatePowerLevels.Type:
		kind = state.StatusPowerLevelsUpdated
	case event.StatePinnedEvents.Type:
		kind = state.StatusPinnedEventsUpdated
	case event.StateTombstone.Type:
		kind = state.StatusRoomUpgraded
		value = strings.TrimSpace(gjson.GetBytes(raw, "body").Str)
	case event.StateServerACL.Type:
		kind = state.StatusServerACLUpdated
	case event.StateSpaceChild.Type:
		if gjson.GetBytes(raw, "via").IsArray() && len(gjson.GetBytes(raw, "via").Array()) > 0 {
			kind = state.StatusSpaceChildAdded
		} else {
			kind = state.StatusSpaceChildRemoved
		}
	case event.StateSpaceParent.Type:
		return nil
	default:
		kind = state.StatusGenericUpdated
		value = ev.Type
	}

	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	return &state.Message{
		EventID:          ev.ID,
		RowID:            ev.RowID,
		TimelineRowID:    ev.TimelineRowID,
		RoomID:           ev.RoomID,
		Sender:           ev.Sender,
		SenderName:       senderName,
		SenderAbbr:       state.AbbrFor(senderName),
		SenderAvatarMXC:  s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		SenderColorIdx:   state.ColorIndexFor(string(ev.Sender)),
		Timestamp:        ev.Timestamp.Time,
		IsStatus:         true,
		StatusKind:       kind,
		StatusTarget:     target,
		StatusTargetName: targetName,
		StatusValue:      value,
		StatusPrevValue:  prevValue,
		StatusReason:     reason,
	}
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

	if ev.StateKey != nil {
		return s.convertStateEvent(ev)
	}

	// Only render message-like events in the chat timeline.
	if evtType != event.EventMessage.Type && evtType != event.EventSticker.Type && evtType != event.EventEncrypted.Type {
		return nil
	}
	// Edits are merged onto their target event; skip standalone m.replace events.
	if ev.RelationType == event.RelReplace {
		return nil
	}

	sendErr := ev.SendError
	// hicli sets SendError = "not sent" on new local echoes and leaves it set
	// after a successful send, so it means neither pending nor failed. Only the
	// "~" local event ID prefix marks a message as still sending.
	if sendErr == "not sent" {
		sendErr = ""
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
		SendError:       sendErr,
		DecryptionError: ev.DecryptionError,
	}

	if msg.IsRedacted {
		redactor := id.UserID(gjson.GetBytes(ev.Unsigned, "redacted_because.sender").Str)
		reason := gjson.GetBytes(ev.Unsigned, "redacted_because.content.reason").Str
		if redactor == "" && ev.RedactedBy != "" {
			s.mu.Lock()
			redEv := s.eventCache.GetByID(ev.RedactedBy)
			s.mu.Unlock()
			if redEv == nil && s.client != nil && s.client.DB != nil {
				redEv, _ = s.client.DB.Event.GetByID(context.Background(), ev.RoomID, ev.RedactedBy)
			}
			if redEv != nil {
				redactor = redEv.Sender
				if reason == "" {
					reason = gjson.GetBytes(redEv.Content, "reason").Str
				}
			}
		}
		redactorName := ""
		if redactor != "" {
			redactorName = s.resolveMemberName(ev.RoomID, redactor)
		}
		msg.RedactedBySender = redactor
		msg.RedactedByName = redactorName
		msg.RedactedReason = reason
		return msg
	}
	if ev.DecryptionError != "" && len(ev.Decrypted) == 0 {
		return msg
	}

	msg.MsgType = gjson.GetBytes(raw, "msgtype").Str
	msg.IsSticker = evtType == event.EventSticker.Type
	rawBody := gjson.GetBytes(raw, "body").Str
	msg.Body = rawBody
	if gjson.GetBytes(raw, "format").Str == string(event.FormatHTML) {
		msg.FormattedBody = gjson.GetBytes(raw, "formatted_body").Str
	}
	msg.MediaFilename = gjson.GetBytes(raw, "filename").Str
	if urlStr := gjson.GetBytes(raw, "url").Str; urlStr != "" {
		msg.MediaMXC = id.ContentURIString(urlStr)
	}
	if fileRes := gjson.GetBytes(raw, "file"); fileRes.Exists() && fileRes.IsObject() {
		var encFile event.EncryptedFileInfo
		if err := json.Unmarshal([]byte(fileRes.Raw), &encFile); err == nil && encFile.URL != "" {
			msg.MediaFile = &encFile
			if msg.MediaMXC == "" {
				msg.MediaMXC = encFile.URL
			}
		}
	}
	msg.MediaMime = gjson.GetBytes(raw, "info.mimetype").Str
	msg.MediaWidth = int(gjson.GetBytes(raw, "info.w").Int())
	msg.MediaHeight = int(gjson.GetBytes(raw, "info.h").Int())
	msg.MediaSize = gjson.GetBytes(raw, "info.size").Int()

	// Reply reference + legacy reply fallback stripping (using hicli's GetReplyTo)
	if replyID := ev.GetReplyTo(); replyID != "" {
		if trimmed := event.TrimReplyFallbackText(rawBody); trimmed != "" {
			msg.Body = trimmed
		}
		if msg.FormattedBody != "" {
			msg.FormattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(msg.FormattedBody))
		}
		s.mu.Lock()
		targetEvt := s.eventCache.GetByID(replyID)
		s.mu.Unlock()
		if targetEvt != nil {
			msg.ReplyTo = s.buildReplyRefFromEvent(targetEvt)
		} else {
			fbSender, fbSnippet := parseReplyFallback(rawBody)
			ref := &state.ReplyRef{
				EventID:    replyID,
				Sender:     fbSender,
				SenderAbbr: "?",
				Snippet:    fbSnippet,
				ColorIndex: state.ColorIndexFor(string(replyID)),
				Resolved:   false,
			}
			if fbSender != "" {
				name := s.resolveMemberName(ev.RoomID, fbSender)
				ref.SenderName = name
				ref.SenderAbbr = state.AbbrFor(name)
				ref.SenderAvatarMXC = s.resolveMemberAvatar(ev.RoomID, fbSender)
				ref.ColorIndex = state.ColorIndexFor(string(fbSender))
			}
			msg.ReplyTo = ref
		}
	}

	// Pre-aggregated reaction counts
	msg.Reactions = convertEventReactions(ev)

	if ev.LastEditRowID != 0 {
		msg.IsEdited = true
		s.mu.Lock()
		editEv := s.eventCache.Get(ev.LastEditRowID)
		s.mu.Unlock()
		if editEv == nil && s.client != nil && s.client.DB != nil {
			editEv, _ = s.client.DB.Event.GetByRowID(context.Background(), ev.LastEditRowID)
		}
		if body, fmtBody, msgType, ok := extractEditNewContent(editEv); ok {
			msg.Body = body
			msg.FormattedBody = fmtBody
			if msgType != "" {
				msg.MsgType = msgType
			}
		}
		if editEv != nil && !editEv.Timestamp.Time.IsZero() {
			msg.EditedAt = editEv.Timestamp.Time
		}
	}

	if msg.Timestamp.IsZero() {
		msg.Timestamp = time.Now()
	}

	return msg
}

func (s *Service) applyReceiptsLocked(st *state.Store, roomID id.RoomID, receipts map[id.EventID][]*database.Receipt) {
	if len(receipts) == 0 {
		return
	}
	incoming := make([]state.Receipt, 0, len(receipts))
	for evtID, list := range receipts {
		for _, rc := range list {
			if rc == nil || rc.UserID == "" {
				continue
			}
			if rc.ThreadID != "" && rc.ThreadID != event.ReadReceiptThreadMain {
				continue
			}
			if rc.ReceiptType != "" && rc.ReceiptType != event.ReceiptTypeRead && rc.ReceiptType != event.ReceiptTypeReadPrivate {
				continue
			}
			targetEvtID := evtID
			if targetEvtID == "" {
				targetEvtID = rc.EventID
			}
			if targetEvtID == "" {
				continue
			}
			name := s.resolveMemberName(roomID, rc.UserID)
			incoming = append(incoming, state.Receipt{
				UserID:     rc.UserID,
				EventID:    targetEvtID,
				Timestamp:  rc.Timestamp.Time,
				Display:    name,
				Abbr:       state.AbbrFor(name),
				AvatarMXC:  s.resolveMemberAvatar(roomID, rc.UserID),
				ColorIndex: state.ColorIndexFor(string(rc.UserID)),
			})
		}
	}
	st.ApplyReceiptsLocked(roomID, incoming)
}

func (s *Service) buildReplyRefFromEvent(ev *database.Event) *state.ReplyRef {
	if ev == nil {
		return nil
	}
	raw := ev.Content
	evtType := ev.Type
	if ev.DecryptedType != "" {
		evtType = ev.DecryptedType
		raw = ev.Decrypted
	}
	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	msgType := gjson.GetBytes(raw, "msgtype").Str
	body := gjson.GetBytes(raw, "body").Str
	isSticker := evtType == event.EventSticker.Type
	isRedacted := ev.RedactedBy != ""
	return &state.ReplyRef{
		EventID:         ev.ID,
		Sender:          ev.Sender,
		SenderName:      senderName,
		SenderAbbr:      state.AbbrFor(senderName),
		SenderAvatarMXC: s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		Snippet:         cleanReplySnippet(body, isRedacted),
		MsgType:         msgType,
		IsSticker:       isSticker,
		IsRedacted:      isRedacted,
		ColorIndex:      state.ColorIndexFor(string(ev.Sender)),
		Resolved:        true,
	}
}

func cleanReplySnippet(body string, isRedacted bool) string {
	if isRedacted {
		return ""
	}
	clean := event.TrimReplyFallbackText(body)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	parts := strings.Split(clean, "\n")
	var nonEmpty []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	snippet := strings.Join(nonEmpty, " ")
	runes := []rune(snippet)
	if len(runes) > 140 {
		return string(runes[:140]) + "…"
	}
	return snippet
}

// parseReplyFallback extracts sender and snippet hints from a legacy Matrix
// reply fallback block (`> <@user:server> text`) while the target event loads.
func parseReplyFallback(rawBody string) (id.UserID, string) {
	if !strings.HasPrefix(rawBody, "> ") {
		return "", ""
	}
	lines := strings.Split(strings.ReplaceAll(rawBody, "\r\n", "\n"), "\n")
	var quoted []string
	for _, line := range lines {
		if !strings.HasPrefix(line, ">") {
			break
		}
		quoted = append(quoted, strings.TrimSpace(strings.TrimPrefix(line, ">")))
	}
	if len(quoted) == 0 {
		return "", ""
	}
	var sender id.UserID
	first := quoted[0]
	if strings.HasPrefix(first, "<") {
		if end := strings.IndexByte(first, '>'); end > 1 {
			candidate := first[1:end]
			if strings.HasPrefix(candidate, "@") && strings.Contains(candidate, ":") {
				sender = id.UserID(candidate)
			}
			quoted[0] = strings.TrimSpace(first[end+1:])
		}
	}
	var parts []string
	for _, q := range quoted {
		if q != "" {
			parts = append(parts, q)
		}
	}
	return sender, cleanReplySnippet(strings.Join(parts, " "), false)
}

// resolveTimelineRepliesLocked resolves any unresolved ReplyRef entries against
// messages already in the room's timeline or eventCache, returning event IDs
// that still need lookup via hicli.GetEvent.
func (s *Service) resolveTimelineRepliesLocked(st *state.Store, roomID id.RoomID) []id.EventID {
	var changed bool
	missing := s.resolveSliceRepliesLocked(st.Timelines[roomID], &changed)
	if changed {
		st.TimelineRev[roomID]++
	}
	return missing
}

func (s *Service) resolveSliceRepliesLocked(timeline []*state.Message, changedOut *bool) []id.EventID {
	if len(timeline) == 0 {
		return nil
	}
	byID := make(map[id.EventID]*state.Message, len(timeline))
	for _, m := range timeline {
		if m != nil && m.EventID != "" {
			byID[m.EventID] = m
		}
	}

	var missing []id.EventID
	seenMissing := make(map[id.EventID]struct{})
	changed := false

	for _, m := range timeline {
		if m == nil || m.ReplyTo == nil || m.ReplyTo.Resolved || m.ReplyTo.EventID == "" {
			continue
		}
		targetID := m.ReplyTo.EventID
		if target, ok := byID[targetID]; ok {
			m.ReplyTo = &state.ReplyRef{
				EventID:         target.EventID,
				Sender:          target.Sender,
				SenderName:      target.SenderName,
				SenderAbbr:      target.SenderAbbr,
				SenderAvatarMXC: target.SenderAvatarMXC,
				Snippet:         cleanReplySnippet(target.Body, target.IsRedacted),
				MsgType:         target.MsgType,
				IsSticker:       target.IsSticker,
				IsRedacted:      target.IsRedacted,
				ColorIndex:      target.SenderColorIdx,
				Resolved:        true,
			}
			changed = true
			continue
		}
		s.mu.Lock()
		ev := s.eventCache.GetByID(targetID)
		s.mu.Unlock()
		if ev != nil {
			m.ReplyTo = s.buildReplyRefFromEvent(ev)
			changed = true
			continue
		}
		if _, dup := seenMissing[targetID]; !dup {
			seenMissing[targetID] = struct{}{}
			missing = append(missing, targetID)
		}
	}
	if changedOut != nil {
		*changedOut = changed
	}
	return missing
}

// resolvePendingRepliesAsync fetches missing replied-to events via hicli.GetEvent
// (which checks local matrix.db first, then falls back to the homeserver).
func (s *Service) resolvePendingRepliesAsync(roomID id.RoomID, eventIDs []id.EventID) {
	if len(eventIDs) == 0 || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	var toFetch []id.EventID
	s.mu.Lock()
	for _, eid := range eventIDs {
		if eid == "" || s.replyFetching[eid] || s.replyMisses[eid] {
			continue
		}
		s.replyFetching[eid] = true
		toFetch = append(toFetch, eid)
	}
	s.mu.Unlock()
	if len(toFetch) == 0 {
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		resolved := make(map[id.EventID]*state.ReplyRef, len(toFetch))
		for _, eid := range toFetch {
			ev, err := s.client.GetEvent(ctx, roomID, eid)
			s.mu.Lock()
			delete(s.replyFetching, eid)
			if err != nil || ev == nil {
				if len(s.replyMisses) >= 512 {
					clear(s.replyMisses)
				}
				s.replyMisses[eid] = true
				s.mu.Unlock()
				continue
			}
			s.eventCache.Put(ev.RowID, ev)
			s.mu.Unlock()
			resolved[eid] = s.buildReplyRefFromEvent(ev)
		}
		if len(resolved) == 0 {
			return
		}

		updated := false
		s.store.WithLock(func(st *state.Store) {
			updated = st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
				changed := false
				for _, m := range msgs {
					if m != nil && m.ReplyTo != nil && !m.ReplyTo.Resolved {
						if ref, ok := resolved[m.ReplyTo.EventID]; ok {
							cp := *ref
							m.ReplyTo = &cp
							changed = true
						}
					}
				}
				return changed
			})
		})
		if updated {
			s.notify()
		}
	}()
}
