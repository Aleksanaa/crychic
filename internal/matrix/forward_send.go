// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"encoding/json"

	"github.com/tidwall/gjson"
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
