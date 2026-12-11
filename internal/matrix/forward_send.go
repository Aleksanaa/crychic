// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/tidwall/gjson"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// forwardKey is the key forwards are sent under: MSC4553's unstable prefix
// until the proposal is accepted. The MSC2723 key is never sent.
const forwardKey = "org.matrix.msc4553.forwarded"

// forwardKeyNames are all the keys a forward is read from, which forwarded
// content must not carry.
var forwardKeyNames = []string{"m.forwarded", "org.matrix.msc4553.forwarded", "com.famedly.app.forwarded"}

// forwardSource is everything a forward of one message is built from.
type forwardSource struct {
	// EvtType and Content are the message's type and content, decrypted.
	EvtType string
	Content json.RawMessage
	// NewContent is m.new_content of the message's latest edit, nil when it
	// has none.
	NewContent json.RawMessage
	// IsReply is whether the message is a reply, so its content may carry a
	// legacy reply fallback.
	IsReply bool

	EventID    id.EventID
	RoomID     id.RoomID
	RoomName   string
	RoomAvatar id.ContentURIString
	Sender     id.UserID
	OriginTS   int64
}

// newForwardObject is a forward object describing a message that is not
// itself a forward. Absent fields are left out.
type newForwardObject struct {
	EventID        id.EventID          `json:"event_id,omitempty"`
	RoomID         id.RoomID           `json:"room_id,omitempty"`
	RoomName       string              `json:"room_name,omitempty"`
	RoomAvatarURL  id.ContentURIString `json:"room_avatar_url,omitempty"`
	Sender         id.UserID           `json:"sender,omitempty"`
	OriginServerTS int64               `json:"origin_server_ts,omitempty"`
	Content        json.RawMessage     `json:"content"`
}

// builtForward is a forward ready to send, before its text fallback.
type builtForward struct {
	// EvtType is the type the forward is sent as.
	EvtType string
	// Inner is the forward object's content.
	Inner json.RawMessage
	// Top is the event's top-level content, holding the forward object.
	Top map[string]json.RawMessage
	// Attribution is the forward object's valid attribution fields.
	Attribution *state.Forward
	// Copied is whether the forward object was copied from a forward.
	Copied bool
}

// buildForward builds the forward of src as MSC4553 requires: a forward
// object copied unchanged from src when src is a forward, with only a
// missing or invalid content replaced, else one describing src. It reads
// nothing but src.
func buildForward(src forwardSource) (builtForward, error) {
	b := builtForward{EvtType: src.EvtType}
	obj, isFwd := findForward(src.Content)
	if isFwd {
		// Forwards cannot be edited, so edits of one are ignored.
		src.NewContent = nil
	}
	var fwd json.RawMessage
	switch {
	case isFwd && obj.hasContent && validForwardContent(src.EvtType, gjson.ParseBytes(obj.env.Content)):
		fwd, b.Inner = bytes.TrimSpace(obj.raw), obj.env.Content
	case isFwd:
		inner, err := originalContent(src)
		if err != nil {
			return b, err
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(obj.raw, &fields); err != nil {
			return b, err
		}
		fields["content"] = inner
		if fwd, err = marshalVerbatim(fields); err != nil {
			return b, err
		}
		b.Inner = inner
	default:
		inner, err := originalContent(src)
		if err != nil {
			return b, err
		}
		fwd, err = marshalVerbatim(newForwardObject{
			EventID:        src.EventID,
			RoomID:         src.RoomID,
			RoomName:       src.RoomName,
			RoomAvatarURL:  src.RoomAvatar,
			Sender:         src.Sender,
			OriginServerTS: src.OriginTS,
			Content:        inner,
		})
		if err != nil {
			return b, err
		}
		b.Inner = inner
	}
	if !validForwardContent(src.EvtType, gjson.ParseBytes(b.Inner)) {
		return b, ErrCannotForward
	}
	top, err := topLevel(b.Inner, fwd)
	if err != nil {
		return b, err
	}
	env, _ := decodeForwardEnvelope(fwd)
	b.Top, b.Attribution, b.Copied = top, env.attribution(), isFwd
	return b, nil
}

// originalContent is the content of src to forward: with its latest edit
// applied, without forward keys and without a legacy reply fallback, and
// otherwise unchanged. Content that needs none of these keeps its bytes.
func originalContent(src forwardSource) (json.RawMessage, error) {
	var content map[string]json.RawMessage
	if json.Unmarshal(src.Content, &content) != nil || content == nil {
		return nil, ErrCannotForward
	}
	changed := false
	if src.NewContent != nil {
		edited, err := applyEdit(content, src.NewContent)
		if err != nil {
			return nil, err
		}
		content, changed = edited, true
	}
	for _, k := range forwardKeyNames {
		if _, ok := content[k]; ok {
			delete(content, k)
			changed = true
		}
	}
	if src.IsReply {
		stripped, err := stripReplyFallback(content)
		if err != nil {
			return nil, err
		}
		changed = changed || stripped
	}
	if !changed {
		return bytes.TrimSpace(src.Content), nil
	}
	return marshalVerbatim(content)
}

// applyEdit is content replaced by newContent, an edit's m.new_content,
// keeping the m.relates_to of content as the spec requires.
func applyEdit(content map[string]json.RawMessage, newContent json.RawMessage) (map[string]json.RawMessage, error) {
	var edited map[string]json.RawMessage
	if json.Unmarshal(newContent, &edited) != nil || edited == nil {
		return nil, ErrCannotForward
	}
	delete(edited, "m.relates_to")
	if rel, ok := content["m.relates_to"]; ok {
		edited["m.relates_to"] = rel
	}
	return edited, nil
}

// stripReplyFallback removes a legacy reply fallback from the body and the
// HTML formatted_body of content, reporting whether there was one.
func stripReplyFallback(content map[string]json.RawMessage) (stripped bool, err error) {
	replace := func(key string, trim func(string) string) error {
		v, ok := forwardString(content[key])
		if !ok || trim(v) == v {
			return nil
		}
		raw, err := marshalVerbatim(trim(v))
		if err == nil {
			content[key], stripped = raw, true
		}
		return err
	}
	if err := replace("body", event.TrimReplyFallbackText); err != nil {
		return false, err
	}
	if format, _ := forwardString(content["format"]); format == string(event.FormatHTML) {
		if err := replace("formatted_body", event.TrimReplyFallbackHTML); err != nil {
			return false, err
		}
	}
	return stripped, nil
}

// topLevel is the top-level content of a forward of inner with forward
// object fwd: inner without its relations, mentions, edit and forward keys,
// with empty mentions of its own and fwd under forwardKey.
func topLevel(inner, fwd json.RawMessage) (map[string]json.RawMessage, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(inner, &top); err != nil {
		return nil, err
	}
	for _, k := range append([]string{"m.relates_to", "m.mentions", "m.new_content"}, forwardKeyNames...) {
		delete(top, k)
	}
	top["m.mentions"] = json.RawMessage(`{}`)
	top[forwardKey] = fwd
	return top, nil
}

// marshalVerbatim encodes v as JSON without escaping HTML characters, so
// that raw values it holds keep their bytes.
func marshalVerbatim(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n")), nil
}

// ForwardMessage forwards the message eventID in room from to room to, as
// MSC4553 describes, and shows its local echo. It returns ErrCannotForward
// when the message cannot be forwarded and ErrForwardTooLarge when the
// forward would not fit in an event.
func (s *Service) ForwardMessage(ctx context.Context, to, from id.RoomID, eventID id.EventID) error {
	fwd, err := s.prepareForward(ctx, to, from, eventID)
	if err != nil {
		return err
	}
	return s.sendForward(ctx, to, fwd)
}

// ForwardMessages forwards the messages events in room from to room to, in
// the order given. Every forward is built and checked before the first is
// sent, so a message that cannot be forwarded keeps all of them back.
func (s *Service) ForwardMessages(ctx context.Context, to, from id.RoomID, events []id.EventID) error {
	fwds := make([]preparedForward, 0, len(events))
	for _, eventID := range events {
		fwd, err := s.prepareForward(ctx, to, from, eventID)
		if err != nil {
			return err
		}
		fwds = append(fwds, fwd)
	}
	for _, fwd := range fwds {
		if err := s.sendForward(ctx, to, fwd); err != nil {
			return err
		}
	}
	return nil
}

// preparedForward is a forward ready to send.
type preparedForward struct {
	evtType event.Type
	content map[string]json.RawMessage
}

// prepareForward builds the forward of the message eventID in room from for
// room to, with its fallback, and checks that it fits in an event.
func (s *Service) prepareForward(ctx context.Context, to, from id.RoomID, eventID id.EventID) (preparedForward, error) {
	if s == nil || s.client == nil {
		return preparedForward{}, ErrClientUnavailable
	}
	src, err := s.loadForwardSource(ctx, from, eventID)
	if err != nil {
		return preparedForward{}, err
	}
	built, err := buildForward(src)
	if err != nil {
		return preparedForward{}, err
	}
	labels := forwardLabels{ActorName: s.forwardSenderName(to, built.Attribution)}
	if built.Copied {
		// The forward was sent by src.Sender, so its room is reachable
		// through the servers of those who saw it.
		labels.Via = forwardVia(built.Attribution, src.Sender)
	} else {
		labels.Via = roomVia(s.selfUserID(), src.Sender, s.roomMembersSnapshot(from))
	}
	if err := applyForwardFallback(built.EvtType, built.Top, built.Inner, built.Attribution, labels); err != nil {
		return preparedForward{}, err
	}
	evtType := event.Type{Type: built.EvtType, Class: event.MessageEventType}
	if err := checkForwardSize(s.IsRoomEncrypted(ctx, to), to, evtType, built.Top); err != nil {
		return preparedForward{}, err
	}
	return preparedForward{evtType: evtType, content: built.Top}, nil
}

// sendForward sends fwd to room to and shows its local echo.
func (s *Service) sendForward(ctx context.Context, to id.RoomID, fwd preparedForward) error {
	ev, err := s.client.Send(ctx, to, fwd.evtType, fwd.content, false, false)
	if err != nil {
		return err
	}
	if ev != nil {
		s.ingestSingleEvent(to, ev)
		s.notify()
	}
	return nil
}

// loadForwardSource reads what a forward of the message eventID in roomID
// is built from: the event, its latest edit and the room it is in.
func (s *Service) loadForwardSource(ctx context.Context, roomID id.RoomID, eventID id.EventID) (forwardSource, error) {
	s.mu.Lock()
	ev := s.eventCache.GetByID(eventID)
	s.mu.Unlock()
	if ev == nil && s.client != nil && s.client.DB != nil {
		ev, _ = s.client.DB.Event.GetByID(ctx, roomID, eventID)
	}
	if ev == nil || ev.RoomID != roomID {
		return forwardSource{}, ErrCannotForward
	}
	var room *database.Room
	if s.client != nil && s.client.DB != nil {
		room, _ = s.client.DB.Room.Get(ctx, roomID)
	}
	return forwardSourceOf(ev, s.lastEditOf(ev), room)
}

// forwardSourceOf is what a forward of ev is built from, with edit its
// latest edit and room the room it is in, each nil when unknown.
func forwardSourceOf(ev, edit *database.Event, room *database.Room) (forwardSource, error) {
	if strings.HasPrefix(string(ev.ID), "~") || ev.RedactedBy != "" || ev.StateKey != nil ||
		(ev.DecryptionError != "" && len(ev.Decrypted) == 0) {
		return forwardSource{}, ErrCannotForward
	}
	src := forwardSource{
		EvtType: ev.Type,
		Content: json.RawMessage(ev.Content),
		IsReply: ev.GetReplyTo() != "",
		EventID: ev.ID,
		RoomID:  ev.RoomID,
		Sender:  ev.Sender,
	}
	if !ev.Timestamp.IsZero() {
		src.OriginTS = ev.Timestamp.UnixMilli()
	}
	if ev.DecryptedType != "" {
		src.EvtType, src.Content = ev.DecryptedType, json.RawMessage(ev.Decrypted)
	}
	if src.EvtType != event.EventMessage.Type && src.EvtType != event.EventSticker.Type {
		return forwardSource{}, ErrCannotForward
	}
	if edit != nil {
		content := edit.Content
		if edit.DecryptedType != "" {
			content = edit.Decrypted
		}
		// An edit that cannot be decrypted shows the original, as on screen.
		var c struct {
			NewContent json.RawMessage `json:"m.new_content"`
		}
		if len(content) > 0 && json.Unmarshal(content, &c) == nil && len(c.NewContent) > 0 && string(c.NewContent) != "null" {
			src.NewContent = c.NewContent
		}
	}
	if room != nil {
		// A DM is about a person, not a place, so its name is left out
		// even when someone set one.
		isDM := room.DMUserID != nil && *room.DMUserID != ""
		if !isDM && room.NameQuality == database.NameQualityExplicit && room.Name != nil {
			src.RoomName = *room.Name
		}
		if room.ExplicitAvatar && room.Avatar != nil && !room.Avatar.IsEmpty() {
			src.RoomAvatar = room.Avatar.CUString()
		}
	}
	return src, nil
}

// CanSendEvent reports whether the logged-in user has power level to send
// message events of type evtType in roomID.
func (s *Service) CanSendEvent(ctx context.Context, roomID id.RoomID, evtType string) bool {
	if s == nil || s.client == nil || s.client.ClientStore == nil || roomID == "" {
		return false
	}
	self := s.selfUserID()
	if self == "" {
		return false
	}
	pl, err := s.client.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil || pl == nil {
		return false
	}
	return pl.GetUserLevel(self) >= pl.GetEventLevel(event.Type{Type: evtType, Class: event.MessageEventType})
}

// IsRoomReplaced reports whether roomID was upgraded or shut down with a
// tombstone, so new messages belong elsewhere.
func (s *Service) IsRoomReplaced(ctx context.Context, roomID id.RoomID) bool {
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" {
		return false
	}
	room, err := s.client.DB.Room.Get(ctx, roomID)
	return err == nil && room != nil && room.Tombstone != nil
}
