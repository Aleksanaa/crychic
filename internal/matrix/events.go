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
		roots := make(map[id.EventID]struct{})
		for _, dbEvt := range evt.Events {
			s.ingestDecryptedEvent(evt.RoomID, dbEvt)
			if root := threadRootOf(dbEvt); root != "" {
				roots[root] = struct{}{}
			}
		}
		s.refreshTouchedThreads(context.Background(), map[id.RoomID]map[id.EventID]struct{}{evt.RoomID: roots})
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
		s.store.WithLock(func(st *state.Store) {
			st.Account.BlockInvites = false
			s.setRecentEmojiSyncedLocked(st, nil)
			st.Account.MediaPreview = state.MediaPreviewConfig{}
		})
		s.loadReadPositions(context.Background())
		s.loadRevealedMedia(context.Background())
	}

	pendingReplies := make(map[id.RoomID][]id.EventID)
	reactionTargets := make(map[id.RoomID]map[id.EventID]struct{})
	redactionTargets := make(map[id.RoomID]map[id.EventID]redactionInfo)
	editUpdates := make(map[id.RoomID][]*database.Event)
	missingPreviewRows := make(map[database.EventRowID]id.RoomID)
	pinnedUpdateRooms := make(map[id.RoomID]struct{})
	readMarkers := make(map[id.RoomID]id.EventID)
	threadRoots := make(map[id.RoomID]map[id.EventID]struct{})
	var unignored []id.UserID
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
				delete(s.joinRules, rid)
				delete(s.roomJoinRules, rid)
				delete(s.roomMediaPreview, rid)
				delete(s.canonicalAliases, rid)
			}
			s.mu.Unlock()
			for _, rid := range syncEvt.LeftRooms {
				delete(st.Rooms, rid)
				delete(st.SpaceEdges, rid)
				delete(st.SpaceHierarchy, rid)
				delete(st.Timelines, rid)
				delete(st.TimelineRev, rid)
				delete(st.FocusedTimelines, rid)
				delete(st.ThreadTimelines, rid)
				delete(st.Members, rid)
				delete(st.MembersRev, rid)
				delete(st.Typing, rid)
				delete(st.ReadPositions, rid)
				st.DropThreadsLocked(rid)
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
				addTarget(threadRoots, roomID, threadRootOf(ev))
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
						_, r.IsServerNotice = tags.Tags[event.RoomTagServerNotice]
					}
				}
			}
			if ad, ok := sr.AccountData[accountDataMediaPreviewConfig]; ok {
				s.mu.Lock()
				s.setRoomMediaPreviewLocked(roomID, ad)
				s.mu.Unlock()
			}
			if unreadData, ok := sr.AccountData[event.AccountDataMarkedUnread]; ok && unreadData != nil {
				var mu event.MarkedUnreadEventContent
				if err := json.Unmarshal(unreadData.Content, &mu); err == nil {
					if r, exists := st.Rooms[roomID]; exists {
						r.MarkedUnread = mu.Unread
					}
				}
			}
			if fr, ok := sr.AccountData[event.AccountDataFullyRead]; ok && fr != nil {
				var c event.FullyReadEventContent
				if err := json.Unmarshal(fr.Content, &c); err == nil && c.EventID != "" {
					readMarkers[roomID] = c.EventID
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
					if ev != nil && threadRootOf(ev) == "" {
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
			s.refreshRepliesToBatchLocked(st, roomID, sr.Events)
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

		applyInvitePermissionConfigLocked(st, syncEvt.AccountData)
		s.applyRecentEmojiLocked(st, syncEvt.AccountData)
		unignored = applyIgnoredUserListLocked(s, st, syncEvt.AccountData)
		applyMediaPreviewConfigLocked(st, syncEvt.AccountData)
		addedInvites, removedInvites = applyInvitesLocked(st, syncEvt)
		st.RebuildSpacesLocked()
	})

	if len(readMarkers) > 0 {
		s.adoptReadMarkers(readMarkers)
	}
	if len(unignored) > 0 {
		go s.revealUsers(context.Background(), unignored)
	}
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

	threadCtx := context.Background()
	for roomID, edits := range editUpdates {
		for _, ev := range edits {
			addTarget(threadRoots, roomID, s.threadRootOfEventID(threadCtx, roomID, ev.RelatesTo))
		}
	}
	for roomID, ids := range redactionTargets {
		for evtID := range ids {
			addTarget(threadRoots, roomID, s.threadRootOfEventID(threadCtx, roomID, evtID))
		}
	}
	s.refreshTouchedThreads(threadCtx, threadRoots)

	if len(reactionTargets) > 0 || len(redactionTargets) > 0 {
		s.applySyncReactionAndRedactionUpdates(reactionTargets, redactionTargets)
	}

	unreadRooms := make([]id.RoomID, 0, len(syncEvt.Rooms))
	for roomID := range syncEvt.Rooms {
		unreadRooms = append(unreadRooms, roomID)
	}
	s.refreshUnreadCounts(threadCtx, unreadRooms)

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
	// The room list previews only the main timeline, so a thread event gives
	// way to the newest main timeline message.
	for i, ev := range evts {
		if threadRootOf(ev) == "" {
			continue
		}
		evts[i] = nil
		rid, ok := missingPreviewRows[ev.RowID]
		if !ok {
			continue
		}
		mainRowID, err := latestMainMessageRowID(ctx, s.sqlDB, rid)
		if err != nil || mainRowID == 0 {
			continue
		}
		if main, err := s.client.DB.Event.GetByRowIDs(ctx, mainRowID); err == nil && len(main) == 1 {
			missingPreviewRows[mainRowID] = rid
			evts[i] = main[0]
		}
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
							msg.IsStatus = false
							msg.StatusKind = state.StatusNone
							msg.StatusTarget = ""
							msg.StatusTargetName = ""
							msg.StatusValue = ""
							msg.StatusPrevValue = ""
							msg.StatusReason = ""
							msg.IsEdited = false
							msg.RedactedBySender = info.sender
							msg.RedactedByName = redactorName
							msg.RedactedReason = info.reason
							msg.Body = ""
							msg.FormattedBody = ""
							msg.MediaMXC = ""
							msg.MediaFile = nil
							msg.MediaThumbMXC = ""
							msg.MediaThumbFile = nil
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
	if s.refreshThreadSummariesFor(context.Background(), roomID, resp.Events) {
		changed = true
	}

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

// ingestDecryptedEvent updates a newly decrypted event in whichever timeline
// already holds it. Detached /context events (TimelineRowID == 0) update only
// the focused timeline and never pollute the live timeline.
func (s *Service) ingestDecryptedEvent(roomID id.RoomID, ev *database.Event) {
	if ev == nil {
		return
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		// Drop any stale undecrypted placeholder when decryption reveals a
		// non-timeline event (such as m.call.candidates, reactions, or edits).
		if ev.ID == "" {
			return
		}
		s.store.WithLock(func(st *state.Store) {
			if ft := st.FocusedTimelines[roomID]; ft != nil {
				if idx := state.MessageIndexInSlice(ft.Messages, ev.ID); idx >= 0 {
					ft.Messages = append(ft.Messages[:idx], ft.Messages[idx+1:]...)
					ft.Rev++
				}
			}
			if idx := st.MessageIndexLocked(roomID, ev.ID); idx >= 0 {
				tl := st.Timelines[roomID]
				st.Timelines[roomID] = append(tl[:idx], tl[idx+1:]...)
				st.TimelineRev[roomID]++
				updateRoomPreviewFromTimelineLocked(st, roomID)
			}
		})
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
		if tt := st.ThreadTimelines[roomID]; tt != nil {
			if idx := state.MessageIndexInSlice(tt.Messages, msg.EventID); idx >= 0 {
				cp := cloneMessage(msg)
				state.PreserveResolvedMessageFields(tt.Messages[idx], cp)
				tt.Messages[idx] = cp
				tt.Rev++
			}
		}
		if ev.TimelineRowID == 0 && st.MessageIndexLocked(roomID, msg.EventID) < 0 {
			return
		}
		st.UpsertMessageLocked(roomID, msg)
		updateRoomPreviewFromTimelineLocked(st, roomID)
		if !msg.IsPending && msg.ThreadRoot == "" && st.Account.UserID != "" && msg.Sender == st.Account.UserID {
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
	if savePos, saveRead := s.upsertSingleEvent(roomID, ev); saveRead {
		s.SaveReadPositionAsync(roomID, savePos)
	}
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
			m.ReplyTo = state.ReplyRefFromMessage(target)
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

// refreshRepliesToBatchLocked rebuilds roomID's reply previews that point at
// an event in batch. hicli resends a message in the sync that edits or redacts
// it, so this keeps replies to messages outside the window current.
func (s *Service) refreshRepliesToBatchLocked(st *state.Store, roomID id.RoomID, batch []*database.Event) {
	targets := make(map[id.EventID]*database.Event, len(batch))
	for _, ev := range batch {
		if ev != nil && ev.StateKey == nil {
			targets[ev.ID] = ev
		}
	}
	if len(targets) == 0 {
		return
	}
	refs := make(map[id.EventID]*state.ReplyRef)
	st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
		changed := false
		for _, m := range msgs {
			if m == nil || m.ReplyTo == nil {
				continue
			}
			target := targets[m.ReplyTo.EventID]
			if target == nil {
				continue
			}
			ref, ok := refs[target.ID]
			if !ok {
				ref = s.buildReplyRefFromEvent(target)
				refs[target.ID] = ref
			}
			if *ref != *m.ReplyTo {
				cp := *ref
				m.ReplyTo = &cp
				changed = true
			}
		}
		return changed
	})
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
