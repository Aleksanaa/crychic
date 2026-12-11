// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"math"
	"slices"
	"strings"
	"time"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// forwardKeys are the keys an MSC4553 forward is read from, in order of
// precedence. The MSC2723 key is only ever read, and carries no content.
var forwardKeys = []string{
	"m\\.forwarded",
	"org\\.matrix\\.msc4553\\.forwarded",
	"com\\.famedly\\.app\\.forwarded",
}

// parseForward reads the MSC4553 forward in message event content raw of type
// evtType. fw is nil unless raw is a forward. content is the original
// message's content, nil unless the forward carries a valid copy of it, in
// which case clients render it instead of raw.
func parseForward(evtType string, raw []byte) (fw *state.Forward, content []byte) {
	var obj gjson.Result
	for _, key := range forwardKeys {
		if res := gjson.GetBytes(raw, key); res.IsObject() {
			obj = res
			break
		}
	}
	if !obj.Exists() {
		return nil, nil
	}
	fw = forwardAttribution(obj)
	if c := obj.Get("content"); validForwardContent(evtType, c) {
		content = []byte(c.Raw)
	}
	return fw, content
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

// forwardAttribution reads the attribution fields of a forward object. Each
// field is optional, so one of the wrong type is dropped on its own.
func forwardAttribution(obj gjson.Result) *state.Forward {
	fw := &state.Forward{}
	if v := obj.Get("event_id"); v.Type == gjson.String && strings.HasPrefix(v.Str, "$") {
		fw.EventID = id.EventID(v.Str)
	}
	// Room IDs from room version 12 have no server part.
	if v := obj.Get("room_id"); v.Type == gjson.String && strings.HasPrefix(v.Str, "!") {
		fw.RoomID = id.RoomID(v.Str)
	}
	if v := obj.Get("room_name"); v.Type == gjson.String {
		fw.RoomName = collapsePreviewSpaces(v.Str)
	}
	if v := obj.Get("sender"); v.Type == gjson.String {
		if _, _, err := id.UserID(v.Str).Parse(); err == nil {
			fw.Sender = id.UserID(v.Str)
		}
	}
	if v := obj.Get("origin_server_ts"); v.Type == gjson.Number && v.Num > 0 && v.Num == math.Trunc(v.Num) {
		fw.OriginTS = time.UnixMilli(v.Int())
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

// ForwardVia lists servers that can lead to the room a forward came from:
// the room ID's own server, if it has one, then those of the original sender
// and of the forwarding user, who were both in it.
func ForwardVia(m *state.Message) []string {
	if m == nil || m.Forward == nil || m.Forward.RoomID == "" {
		return nil
	}
	var via []string
	add := func(server string) {
		if server != "" && !slices.Contains(via, server) {
			via = append(via, server)
		}
	}
	if _, server, ok := strings.Cut(string(m.Forward.RoomID), ":"); ok {
		add(server)
	}
	add(m.Forward.Sender.Homeserver())
	add(m.Sender.Homeserver())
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
