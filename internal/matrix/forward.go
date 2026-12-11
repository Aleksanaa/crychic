// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// forwardKeys are the keys an MSC4553 forward is read from, in order of
// precedence. Each field is raw so that a key whose value is not an object
// is skipped without failing the others.
type forwardKeys struct {
	Stable   json.RawMessage `json:"m.forwarded"`
	Unstable json.RawMessage `json:"org.matrix.msc4553.forwarded"`
	// Famedly is the MSC2723 key, which is only ever read and carries no
	// content, only attribution.
	Famedly json.RawMessage `json:"com.famedly.app.forwarded"`
}

// forwardObject is the forward object a message event is read from: the
// value of its first forward key that holds an object.
type forwardObject struct {
	raw json.RawMessage
	env forwardEnvelope
	// hasContent is whether the key may carry the original content, which
	// the MSC2723 key never does.
	hasContent bool
}

func (k forwardKeys) candidates() []forwardObject {
	return []forwardObject{
		{raw: k.Stable, hasContent: true},
		{raw: k.Unstable, hasContent: true},
		{raw: k.Famedly, hasContent: false},
	}
}

// forwardEnvelope is an MSC4553 forward object. Every field is optional and
// kept raw, so one of the wrong type is dropped on its own instead of
// failing the whole forward.
type forwardEnvelope struct {
	Content        json.RawMessage `json:"content"`
	EventID        json.RawMessage `json:"event_id"`
	RoomID         json.RawMessage `json:"room_id"`
	RoomName       json.RawMessage `json:"room_name"`
	Sender         json.RawMessage `json:"sender"`
	OriginServerTS json.RawMessage `json:"origin_server_ts"`
}

// findForward finds the forward object in message event content raw, ok
// only when raw is a forward.
func findForward(raw []byte) (obj forwardObject, ok bool) {
	var keys forwardKeys
	if json.Unmarshal(raw, &keys) != nil {
		return obj, false
	}
	for _, c := range keys.candidates() {
		if c.env, ok = decodeForwardEnvelope(c.raw); ok {
			return c, true
		}
	}
	return obj, false
}

// parseForward reads the MSC4553 forward in message event content raw of type
// evtType. fw is nil unless raw is a forward. content is the original
// message's content, nil unless the forward carries a valid copy of it, in
// which case clients render it instead of raw.
func parseForward(evtType string, raw []byte) (fw *state.Forward, content []byte) {
	obj, ok := findForward(raw)
	if !ok {
		return nil, nil
	}
	if obj.hasContent && validForwardContent(evtType, gjson.ParseBytes(obj.env.Content)) {
		content = obj.env.Content
	}
	return obj.env.attribution(), content
}

// decodeForwardEnvelope decodes value, a forward key's value, ok only when it
// is a JSON object.
func decodeForwardEnvelope(value json.RawMessage) (env forwardEnvelope, ok bool) {
	value = bytes.TrimSpace(value)
	if len(value) == 0 || value[0] != '{' {
		return env, false
	}
	return env, json.Unmarshal(value, &env) == nil
}

// messageContent is the content a message event renders, with its forward
// attribution: a forward's valid copy of the original content, else raw
// itself. forwarded reports which of the two src is.
func messageContent(evtType string, raw []byte) (fw *state.Forward, src []byte, forwarded bool) {
	fw, content := parseForward(evtType, raw)
	if content != nil {
		return fw, content, true
	}
	return fw, raw, false
}

// forwardString decodes v as a JSON string, ok only when it is one; null is
// not.
func forwardString(v json.RawMessage) (string, bool) {
	var s string
	if len(v) == 0 || v[0] != '"' || json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

// attribution reads the forward's attribution fields, each validated on its
// own.
func (env forwardEnvelope) attribution() *state.Forward {
	fw := &state.Forward{}
	if v, ok := forwardString(env.EventID); ok && strings.HasPrefix(v, "$") {
		fw.EventID = id.EventID(v)
	}
	// Room IDs from room version 12 have no server part.
	if v, ok := forwardString(env.RoomID); ok && strings.HasPrefix(v, "!") {
		fw.RoomID = id.RoomID(v)
	}
	if v, ok := forwardString(env.RoomName); ok {
		fw.RoomName = collapsePreviewSpaces(v)
	}
	if v, ok := forwardString(env.Sender); ok {
		if _, _, err := id.UserID(v).Parse(); err == nil {
			fw.Sender = id.UserID(v)
		}
	}
	var ts int64
	if len(env.OriginServerTS) > 0 && json.Unmarshal(env.OriginServerTS, &ts) == nil && ts > 0 {
		fw.OriginTS = time.UnixMilli(ts)
	}
	return fw
}

// validForwardContent reports whether content meets the content requirements
// of evtType, the enclosing event's (decrypted) type, as MSC4553 requires
// before a client renders it.
func validForwardContent(evtType string, content gjson.Result) bool {
	if !content.IsObject() || content.Get("body").Type != gjson.String {
		return false
	}
	hasMedia := content.Get("url").Type == gjson.String || parseEncryptedFile(content.Get("file")) != nil
	switch evtType {
	case event.EventSticker.Type:
		return content.Get("info").IsObject() && hasMedia
	case event.EventMessage.Type:
		msgType := content.Get("msgtype")
		if msgType.Type != gjson.String || msgType.Str == "" {
			return false
		}
		switch event.MessageType(msgType.Str) {
		case event.MsgImage, event.MsgVideo, event.MsgAudio, event.MsgFile:
			return hasMedia
		case event.MsgLocation:
			return content.Get("geo_uri").Type == gjson.String
		default:
			return true
		}
	default:
		return false
	}
}

// ForwardVia lists servers that can lead to the room the forward m came
// from.
func ForwardVia(m *state.Message) []string {
	if m == nil {
		return nil
	}
	return forwardVia(m.Forward, m.Sender)
}

// forwardVia lists servers that can lead to the room forward fw came from:
// the room ID's own server, if it has one, then those of the original sender
// and of forwarder, the user who forwarded it, who were both in it.
func forwardVia(fw *state.Forward, forwarder id.UserID) []string {
	if fw == nil || fw.RoomID == "" {
		return nil
	}
	var via []string
	add := func(server string) {
		if server != "" && !slices.Contains(via, server) {
			via = append(via, server)
		}
	}
	if _, server, ok := strings.Cut(string(fw.RoomID), ":"); ok {
		add(server)
	}
	add(fw.Sender.Homeserver())
	add(forwarder.Homeserver())
	return via
}

// forwardSenderName is fw.Sender's display name in the room the forward came
// from, else in roomID, where it was forwarded to. It is empty when neither
// room knows one.
func (s *Service) forwardSenderName(roomID id.RoomID, fw *state.Forward) string {
	if fw.Sender == "" {
		return ""
	}
	for _, rid := range []id.RoomID{fw.RoomID, roomID} {
		if rid == "" {
			continue
		}
		if name := s.resolveMemberName(rid, fw.Sender); name != string(fw.Sender) {
			return name
		}
	}
	return ""
}
