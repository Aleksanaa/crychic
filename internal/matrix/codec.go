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
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/ptr"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

type redactionInfo struct {
	sender id.UserID
	reason string
}

// editContent is the part of an edit's m.new_content that replaces the
// target message's content.
type editContent struct {
	Body          string
	FormattedBody string
	MsgType       string
	LinkPreview   *state.LinkPreview
}

func extractEditNewContent(ev *database.Event) (editContent, bool) {
	if ev == nil {
		return editContent{}, false
	}
	raw := ev.Content
	if len(ev.Decrypted) > 0 {
		raw = ev.Decrypted
	}
	nc := gjson.GetBytes(raw, "m\\.new_content")
	if !nc.Exists() || !nc.IsObject() {
		return editContent{}, false
	}
	ec := editContent{
		Body:        nc.Get("body").Str,
		MsgType:     nc.Get("msgtype").Str,
		LinkPreview: parseBundledLinkPreview([]byte(nc.Raw)),
	}
	if nc.Get("format").Str == string(event.FormatHTML) {
		ec.FormattedBody = nc.Get("formatted_body").Str
	}
	return ec, true
}

// applyTo replaces msg's content with the edit's, including its link
// preview: an edit can add, change or drop the link.
func (ec editContent) applyTo(msg *state.Message) {
	msg.Body = ec.Body
	msg.FormattedBody = ec.FormattedBody
	if ec.MsgType != "" {
		msg.MsgType = ec.MsgType
	}
	msg.LinkPreview = ec.LinkPreview
	msg.PreviewURL = ""
	if msg.LinkPreview == nil {
		msg.PreviewURL = previewCandidateURL(msg.MsgType, msg.Body)
	}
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
		out.IsServerNotice = prev.IsServerNotice
		out.NotifyLevel = prev.NotifyLevel
		out.Preview = prev.Preview
		out.MemberCount = prev.MemberCount
		// hicli's counts ignore threads; refreshUnreadCounts keeps these.
		out.UnreadMessages = prev.UnreadMessages
		out.UnreadNotifs = prev.UnreadNotifs
		out.UnreadHighlights = prev.UnreadHighlights
		out.UnreadMainMessages = prev.UnreadMainMessages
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

// previewUserName is name, else uid's localpart, for a preview line.
func previewUserName(name string, uid id.UserID) string {
	name = strings.TrimSpace(name)
	if name == "" && uid != "" {
		name = strings.TrimPrefix(string(uid), "@")
		if colon := strings.IndexByte(name, ':'); colon > 0 {
			name = name[:colon]
		}
	}
	return name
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
	senderName := previewUserName(msg.SenderName, msg.Sender)
	p := state.MessagePreview{Forwarded: msg.Forward != nil}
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
	case msg.Location != nil:
		p.Kind = state.PreviewLocation
		p.Text = collapsePreviewSpaces(msg.Location.Description)
	case msg.MsgType == string(event.MsgEmote) && msg.Forward != nil:
		// A forwarded emote acts out its original sender, under whoever
		// forwarded it.
		p.Kind = state.PreviewEmote
		p.Text = collapsePreviewSpaces(msg.Body)
		p.EmoteActorName = previewUserName(msg.Forward.SenderName, msg.Forward.Sender)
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

func isTimelineCallEventType(evtType string) bool {
	switch evtType {
	case event.CallInvite.Type, event.CallAnswer.Type, event.CallHangup.Type, event.CallReject.Type:
		return true
	default:
		return false
	}
}

func isVideoCallInvite(raw []byte) bool {
	if sdp := gjson.GetBytes(raw, "offer.sdp").Str; sdp != "" {
		for _, line := range strings.Split(sdp, "\n") {
			line = strings.TrimSpace(strings.TrimRight(line, "\r"))
			if line == "m=video" || strings.HasPrefix(line, "m=video ") {
				return true
			}
		}
	}
	if meta := gjson.GetBytes(raw, "sdp_stream_metadata"); meta.Exists() && meta.IsObject() {
		isVideo := false
		meta.ForEach(func(_, val gjson.Result) bool {
			if !val.IsObject() {
				return true
			}
			if val.Get("purpose").Str == "m.screenshare" {
				isVideo = true
				return false
			}
			if vm := val.Get("video_muted"); vm.Exists() && vm.Type == gjson.False {
				isVideo = true
				return false
			}
			return true
		})
		if isVideo {
			return true
		}
	}
	return false
}

func callEventStatusKind(evtType string, raw []byte) state.StatusKind {
	switch evtType {
	case event.CallInvite.Type:
		if isVideoCallInvite(raw) {
			return state.StatusCallVideoInvite
		}
		return state.StatusCallVoiceInvite
	case event.CallAnswer.Type:
		return state.StatusCallAnswered
	case event.CallReject.Type:
		return state.StatusCallRejected
	case event.CallHangup.Type:
		switch gjson.GetBytes(raw, "reason").Str {
		case "", string(event.CallHangupUserHangup):
			return state.StatusCallEnded
		case string(event.CallHangupInviteTimeout):
			return state.StatusCallMissed
		case string(event.CallHangupICEFailed), "ice_timeout":
			return state.StatusCallConnectionFailed
		case "user_busy":
			return state.StatusCallBusy
		case string(event.CallHangupUserMediaFailed), string(event.CallHangupUnknownError):
			return state.StatusCallFailed
		default:
			return state.StatusCallEnded
		}
	default:
		return state.StatusNone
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
	if s.isIgnoredSender(ev.Sender) {
		return nil
	}

	// Only render message-like and VoIP call lifecycle events in the chat timeline.
	isCall := isTimelineCallEventType(evtType)
	if evtType != event.EventMessage.Type && evtType != event.EventSticker.Type && evtType != event.EventEncrypted.Type && !isCall {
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
		ThreadRoot:      threadRootOf(ev),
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
	msg.SenderDeviceInsecure = s.senderDeviceInsecure(ev)

	if isCall {
		msg.IsStatus = true
		msg.StatusKind = callEventStatusKind(evtType, raw)
		if msg.Timestamp.IsZero() {
			msg.Timestamp = time.Now()
		}
		return msg
	}

	// A forward renders the original message's content, so content fields
	// come from src. Relations stay those of the event itself.
	fw, src, forwarded := messageContent(evtType, raw)
	if fw != nil {
		fw.SenderName = s.forwardSenderName(ev.RoomID, fw)
		msg.Forward = fw
	}
	msg.MsgType = gjson.GetBytes(src, "msgtype").Str
	// A forward keeps the original event's type.
	msg.IsSticker = evtType == event.EventSticker.Type
	rawBody := gjson.GetBytes(raw, "body").Str
	body := gjson.GetBytes(src, "body").Str
	msg.Body = body
	if gjson.GetBytes(src, "format").Str == string(event.FormatHTML) {
		msg.FormattedBody = gjson.GetBytes(src, "formatted_body").Str
	}
	msg.MediaFilename = gjson.GetBytes(src, "filename").Str
	if urlStr := gjson.GetBytes(src, "url").Str; urlStr != "" {
		msg.MediaMXC = id.ContentURIString(urlStr)
	}
	if encFile := parseEncryptedFile(gjson.GetBytes(src, "file")); encFile != nil {
		msg.MediaFile = encFile
		if msg.MediaMXC == "" {
			msg.MediaMXC = encFile.URL
		}
	}
	msg.MediaMime = gjson.GetBytes(src, "info.mimetype").Str
	msg.MediaWidth = int(gjson.GetBytes(src, "info.w").Int())
	msg.MediaHeight = int(gjson.GetBytes(src, "info.h").Int())
	msg.MediaSize = gjson.GetBytes(src, "info.size").Int()
	if res := gjson.GetBytes(src, "info.is_animated"); res.IsBool() {
		animated := res.Bool()
		msg.MediaAnimated = &animated
	}
	msg.Location = parseLocation(src, msg.MsgType, body)
	msg.LinkPreview = parseBundledLinkPreview(src)
	msg.MediaDuration = time.Duration(gjson.GetBytes(src, "info.duration").Int()) * time.Millisecond
	msg.MediaThumbMXC = id.ContentURIString(gjson.GetBytes(src, "info.thumbnail_url").Str)
	if thumb := parseEncryptedFile(gjson.GetBytes(src, "info.thumbnail_file")); thumb != nil {
		msg.MediaThumbFile = thumb
		msg.MediaThumbMXC = thumb.URL
	}
	msg.MediaThumbMime = gjson.GetBytes(src, "info.thumbnail_info.mimetype").Str
	msg.ServerNotice = parseServerNotice(src, msg.MsgType)

	// Reply reference + legacy reply fallback stripping. Senders strip the
	// fallback from forwarded content, so only the event's own body has one.
	if inReplyTo := ev.GetReplyTo(); inReplyTo != "" && !forwarded {
		if trimmed := event.TrimReplyFallbackText(rawBody); trimmed != "" {
			msg.Body = trimmed
		}
		if msg.FormattedBody != "" {
			msg.FormattedBody = strings.TrimSpace(event.TrimReplyFallbackHTML(msg.FormattedBody))
		}
	}
	if replyID := replyTargetOf(ev); replyID != "" {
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

	if msg.LinkPreview == nil {
		msg.PreviewURL = previewCandidateURL(msg.MsgType, msg.Body)
	}

	// Pre-aggregated reaction counts
	msg.Reactions = convertEventReactions(ev)

	if ev.LastEditRowID != 0 && msg.AcceptsEdits() {
		msg.IsEdited = true
		editEv := s.lastEditOf(ev)
		if ec, ok := extractEditNewContent(editEv); ok {
			ec.applyTo(msg)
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

// parseEncryptedFile reads an E2EE file object such as content.file, or
// nil when res holds none.
func parseEncryptedFile(res gjson.Result) *event.EncryptedFileInfo {
	if !res.IsObject() {
		return nil
	}
	var encFile event.EncryptedFileInfo
	if err := json.Unmarshal([]byte(res.Raw), &encFile); err != nil || encFile.URL == "" {
		return nil
	}
	return &encFile
}

// lastEditOf returns the newest edit of ev, or nil when it has none or the
// edit cannot be loaded.
func (s *Service) lastEditOf(ev *database.Event) *database.Event {
	if ev.LastEditRowID == 0 {
		return nil
	}
	s.mu.Lock()
	editEv := s.eventCache.Get(ev.LastEditRowID)
	s.mu.Unlock()
	if editEv == nil && s.client != nil && s.client.DB != nil {
		editEv, _ = s.client.DB.Event.GetByRowID(context.Background(), ev.LastEditRowID)
	}
	return editEv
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
	fw, raw, _ := messageContent(evtType, raw)
	senderName := s.resolveMemberName(ev.RoomID, ev.Sender)
	msgType := gjson.GetBytes(raw, "msgtype").Str
	body := gjson.GetBytes(raw, "body").Str
	loc := parseLocation(raw, msgType, body)
	// Edits never apply to forwards, as in convertEvent.
	if ec, ok := extractEditNewContent(s.lastEditOf(ev)); ok && fw == nil {
		body = ec.Body
		if ec.MsgType != "" {
			msgType = ec.MsgType
		}
	}
	isSticker := evtType == event.EventSticker.Type
	isRedacted := ev.RedactedBy != ""
	snippet := state.ReplySnippet(body, isRedacted)
	if loc != nil {
		snippet = loc.Description
	}
	return &state.ReplyRef{
		EventID:         ev.ID,
		Sender:          ev.Sender,
		SenderName:      senderName,
		SenderAbbr:      state.AbbrFor(senderName),
		SenderAvatarMXC: s.resolveMemberAvatar(ev.RoomID, ev.Sender),
		Snippet:         snippet,
		MsgType:         msgType,
		IsSticker:       isSticker,
		IsRedacted:      isRedacted,
		ColorIndex:      state.ColorIndexFor(string(ev.Sender)),
		Resolved:        true,
	}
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
	return sender, state.ReplySnippet(strings.Join(parts, " "), false)
}

// upsertSingleEvent converts ev and writes it into the domain store,
// returning any updated own-message read position for the caller to persist.
func (s *Service) upsertSingleEvent(roomID id.RoomID, ev *database.Event) (state.ReadPosition, bool) {
	if ev == nil {
		return state.ReadPosition{}, false
	}
	msg := s.convertEvent(ev)
	if msg == nil {
		return state.ReadPosition{}, false
	}
	var savePos state.ReadPosition
	var saveRead bool
	s.store.WithLock(func(st *state.Store) {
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
	return savePos, saveRead
}
