// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"errors"
	"strings"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// SendText sends a text message into a room (with Markdown formatting,
// MSC2545 custom emoji expansion, and @user mention links unless formatted is false).
func (s *Service) SendText(ctx context.Context, roomID id.RoomID, text string, replyTo *state.ReplyRef, formatted bool) error {
	text = strings.TrimSpace(text)
	if text == "" || roomID == "" {
		return nil
	}

	relatesTo, mentions := replyRelation(replyTo)

	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(text, ":") {
		packs = s.GetCustomEmojiPacks(ctx, roomID)
	}
	var members []state.Member
	if formatted && strings.Contains(text, "@") {
		members = s.roomMembersSnapshot(roomID)
	}
	content := BuildTextContentFull(text, formatted, packs, members)
	// Pass "" as the raw text argument so hicli.SendMessage preserves our
	// pre-built content.Body, content.Format, and content.FormattedBody instead
	// of re-rendering Markdown and overwriting them.
	evt, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, mentions, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// SendSticker sends a Matrix m.sticker event to roomID, optionally replying to
// replyTo (mentioning its sender) and attaching MSC4459 image source pack metadata when known.
func (s *Service) SendSticker(ctx context.Context, roomID id.RoomID, sticker state.CustomEmoji, sourcePack *ImageSourcePackRef, replyTo *state.ReplyRef) error {
	if s == nil || s.client == nil {
		return errors.New("not connected")
	}
	if roomID == "" || !strings.HasPrefix(string(sticker.URL), "mxc://") {
		return errors.New("invalid sticker")
	}
	body := strings.TrimSpace(sticker.Body)
	if body == "" {
		body = strings.TrimSpace(sticker.Shortcode)
	}
	if body == "" {
		body = "Sticker"
	}
	mimeType := strings.TrimSpace(sticker.MIME)
	if mimeType == "" {
		mimeType = "image/png"
	}
	w, h := sticker.Width, sticker.Height
	if w <= 0 || h <= 0 {
		w, h = 256, 256
	}
	info := map[string]any{
		"mimetype": mimeType,
		"w":        w,
		"h":        h,
	}
	if sticker.Size > 0 {
		info["size"] = sticker.Size
	}
	payload := map[string]any{
		"body": body,
		"url":  string(sticker.URL),
		"info": info,
	}
	if relatesTo, mentions := replyRelation(replyTo); relatesTo != nil {
		payload["m.relates_to"] = relatesTo
		if mentions != nil && s.client.Account != nil && replyTo.Sender != s.client.Account.UserID {
			payload["m.mentions"] = mentions
		}
	}
	if sourcePack != nil && sourcePack.RoomID != "" {
		packMap := map[string]ImageSourcePackRef{string(sticker.URL): *sourcePack}
		payload["m.image_source_packs"] = packMap
		payload["com.beeper.msc4459.image_source_packs"] = packMap
	}
	ev, err := s.client.Send(ctx, roomID, event.EventSticker, payload, false, false)
	if err != nil {
		return err
	}
	if ev != nil {
		s.ingestSingleEvent(roomID, ev)
		s.notify()
	}
	return nil
}

// IsRoomEncrypted reports whether the room has encryption enabled according to
// hicli's local database (falling back to in-memory store state).
func (s *Service) IsRoomEncrypted(ctx context.Context, roomID id.RoomID) bool {
	if s.client != nil && s.client.DB != nil {
		if r, err := s.client.DB.Room.Get(ctx, roomID); err == nil && r != nil {
			return r.EncryptionEvent != nil
		}
	}
	var enc bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			enc = r.IsEncrypted
		}
	})
	return enc
}

// UploadMedia uploads a local file for the given room, encrypting it when the
// room is encrypted, and reports progress through onProgress.
func (s *Service) UploadMedia(
	ctx context.Context,
	roomID id.RoomID,
	filePath string,
	filename string,
	mimeHint string,
	onProgress func(sent, total int64),
) (*UploadedMedia, error) {
	if s.media == nil {
		return nil, errors.New("media manager unavailable")
	}
	encrypt := s.IsRoomEncrypted(ctx, roomID)
	return s.media.UploadMedia(ctx, filePath, filename, mimeHint, encrypt, onProgress)
}

// SendMedia sends a previously uploaded media message (with an optional
// caption and reply target) and ingests the optimistic event.
func (s *Service) SendMedia(
	ctx context.Context,
	roomID id.RoomID,
	media *UploadedMedia,
	caption string,
	replyTo *state.ReplyRef,
) error {
	if media == nil || media.Content == nil || roomID == "" {
		return nil
	}
	relatesTo, mentions := replyRelation(replyTo)
	contentCopy := *media.Content
	caption = strings.TrimSpace(caption)
	evt, err := s.client.SendMessage(ctx, roomID, &contentCopy, media.Extra, caption, relatesTo, mentions, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// ToggleReaction sends or redacts an emoji reaction on an event, updating the
// local timeline state immediately so own reactions appear and disappear live.
func (s *Service) ToggleReaction(ctx context.Context, roomID id.RoomID, eventID id.EventID, emoji string) error {
	if roomID == "" || eventID == "" || emoji == "" {
		return nil
	}

	var reacted bool
	var ownReactionID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		check := func(msgs []*state.Message) {
			for _, m := range msgs {
				if m != nil && m.EventID == eventID {
					for _, r := range m.Reactions {
						if r.Key == emoji && r.Reacted {
							reacted = true
							ownReactionID = r.OwnEventID
						}
					}
				}
			}
		}
		check(st.ActiveTimelineLocked(roomID))
		if !reacted && st.FocusedTimelines[roomID] != nil {
			check(st.Timelines[roomID])
		}
	})

	// If the local state holds a pending echo ID ("~...") or no ID yet, resolve
	// the authoritative server reaction event ID from hicli's local DB.
	if reacted && (ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~")) && s.client != nil && s.client.DB != nil {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil && ev != nil {
			if err := s.client.DB.Event.FillReactionCounts(ctx, roomID, []*database.Event{ev}); err == nil {
				for _, candidate := range ev.OwnReactions[emoji] {
					if candidate != "" && !strings.HasPrefix(string(candidate), "~") {
						ownReactionID = candidate
						break
					}
				}
			}
		}
	}

	if reacted {
		if ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~") {
			return errors.New("reaction is still sending")
		}
		if _, err := s.client.Client.RedactEvent(ctx, roomID, ownReactionID); err != nil {
			return err
		}
		s.store.WithLock(func(st *state.Store) {
			applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, "", -1)
		})
		s.notify()
		return nil
	}

	var payload any = &event.ReactionEventContent{
		RelatesTo: event.RelatesTo{
			Type:    event.RelAnnotation,
			EventID: eventID,
			Key:     emoji,
		},
	}
	if strings.HasPrefix(emoji, "mxc://") {
		if ref := s.findCustomEmojiSourcePack(ctx, roomID, id.ContentURIString(emoji)); ref != nil {
			packMap := map[string]ImageSourcePackRef{emoji: *ref}
			payload = map[string]any{
				"m.relates_to": map[string]any{
					"rel_type": string(event.RelAnnotation),
					"event_id": string(eventID),
					"key":      emoji,
				},
				"m.image_source_packs":                  packMap,
				"com.beeper.msc4459.image_source_packs": packMap,
			}
		}
	}
	sentEvt, err := s.client.Send(ctx, roomID, event.EventReaction, payload, false, false)
	if err != nil {
		return err
	}
	var ownID id.EventID
	if sentEvt != nil {
		ownID = sentEvt.ID
	}
	s.store.WithLock(func(st *state.Store) {
		applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, ownID, +1)
	})
	s.notify()
	return nil
}

// CanRedactMessage reports whether the logged-in user can delete a message sent
// by sender in roomID (always true for own messages, or when the user's power
// level meets the room's redact threshold, defaulting to 50).
func (s *Service) CanRedactMessage(ctx context.Context, roomID id.RoomID, sender id.UserID) bool {
	if s == nil || roomID == "" {
		return false
	}
	self := s.selfUserID()
	if self == "" {
		return false
	}
	if sender != "" && sender == self {
		return true
	}
	if s.client == nil || s.client.ClientStore == nil {
		return false
	}
	pl, err := s.client.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil || pl == nil {
		return false
	}
	return pl.GetUserLevel(self) >= pl.Redact()
}

// RedactMessage deletes an event in roomID with an optional reason, updating
// local timeline state immediately so the verbose deletion notice appears live.
func (s *Service) RedactMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID, reason string) error {
	if roomID == "" || eventID == "" {
		return nil
	}
	if strings.HasPrefix(string(eventID), "~") {
		return errors.New("message is still sending")
	}
	reason = strings.TrimSpace(reason)
	var extra mautrix.ReqRedact
	if reason != "" {
		extra.Reason = reason
	}
	if _, err := s.client.Client.RedactEvent(ctx, roomID, eventID, extra); err != nil {
		return err
	}
	self := s.selfUserID()
	selfName := ""
	if self != "" {
		selfName = s.resolveMemberName(roomID, self)
	}
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if msg != nil && msg.EventID == eventID {
					msg.IsRedacted = true
					msg.IsStatus = false
					msg.StatusKind = state.StatusNone
					msg.StatusTarget = ""
					msg.StatusTargetName = ""
					msg.StatusValue = ""
					msg.StatusPrevValue = ""
					msg.StatusReason = ""
					msg.IsEdited = false
					msg.RedactedBySender = self
					msg.RedactedByName = selfName
					msg.RedactedReason = reason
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
			return changed
		})
	})
	s.notify()
	return nil
}

// EditMessage sends an m.replace edit for targetEventID (with Markdown and
// custom emoji expansion when formatted is true) and updates local state live.
func (s *Service) EditMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, newText string, formatted bool) error {
	newText = strings.TrimSpace(newText)
	if roomID == "" || targetEventID == "" || newText == "" {
		return nil
	}
	if strings.HasPrefix(string(targetEventID), "~") {
		return errors.New("message is still sending")
	}
	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(newText, ":") {
		packs = s.GetCustomEmojiPacks(ctx, roomID)
	}
	var members []state.Member
	if formatted && strings.Contains(newText, "@") {
		members = s.roomMembersSnapshot(roomID)
	}
	content := BuildTextContentFull(newText, formatted, packs, members)
	relatesTo := &event.RelatesTo{
		Type:    event.RelReplace,
		EventID: targetEventID,
	}
	if _, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, nil, nil); err != nil {
		return err
	}
	now := time.Now()
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if msg != nil && msg.EventID == targetEventID && !msg.IsRedacted {
					msg.Body = content.Body
					msg.FormattedBody = content.FormattedBody
					msg.IsEdited = true
					msg.EditedAt = now
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

// ResendMessage retries sending a failed local event by its transaction ID,
// immediately transitioning the timeline row back to the "sending" state.
func (s *Service) ResendMessage(ctx context.Context, roomID id.RoomID, txnID string) error {
	if roomID == "" || txnID == "" || s.client == nil {
		return nil
	}
	s.store.WithLock(func(st *state.Store) {
		for _, msg := range st.Timelines[roomID] {
			if msg != nil && msg.TransactionID == txnID {
				msg.SendError = ""
				msg.IsPending = true
				st.TimelineRev[roomID]++
				break
			}
		}
	})
	s.notify()

	if _, err := s.client.Resend(ctx, txnID); err != nil {
		s.store.WithLock(func(st *state.Store) {
			for _, msg := range st.Timelines[roomID] {
				if msg != nil && msg.TransactionID == txnID {
					msg.SendError = err.Error()
					msg.IsPending = true
					st.TimelineRev[roomID]++
					break
				}
			}
		})
		s.notify()
		return err
	}
	return nil
}

// CancelFailedMessage discards a failed unsent local event from both hicli's
// database and the in-memory timeline.
func (s *Service) CancelFailedMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID, txnID string) error {
	if roomID == "" || (eventID == "" && txnID == "") {
		return nil
	}
	if s.client != nil && s.client.DB != nil && txnID != "" {
		_, _ = s.client.DB.Exec(ctx, `DELETE FROM timeline WHERE event_rowid IN (SELECT rowid FROM event WHERE room_id = $1 AND transaction_id = $2 AND event_id LIKE '~%')`, roomID, txnID)
		_, _ = s.client.DB.Exec(ctx, `DELETE FROM event WHERE room_id = $1 AND transaction_id = $2 AND event_id LIKE '~%'`, roomID, txnID)
	}
	s.store.WithLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if len(tl) == 0 {
			return
		}
		out := tl[:0]
		removed := false
		for _, msg := range tl {
			if msg != nil && ((txnID != "" && msg.TransactionID == txnID) || (eventID != "" && msg.EventID == eventID)) {
				removed = true
				continue
			}
			out = append(out, msg)
		}
		if removed {
			st.Timelines[roomID] = out
			st.TimelineRev[roomID]++
		}
	})
	s.notify()
	return nil
}
