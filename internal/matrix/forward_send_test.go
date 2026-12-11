// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func mustBuildForward(t *testing.T, src forwardSource) builtForward {
	t.Helper()
	b, err := buildForward(src)
	if err != nil {
		t.Fatalf("buildForward: %v", err)
	}
	return b
}

func newTestForwardSource(evtType, content string) forwardSource {
	return forwardSource{
		EvtType:  evtType,
		Content:  json.RawMessage(content),
		EventID:  "$orig:x.org",
		RoomID:   "!src:x.org",
		Sender:   "@alice:x.org",
		OriginTS: 1722451200000,
	}
}

func TestBuildForwardCopiesContent(t *testing.T) {
	msg, sticker := event.EventMessage.Type, event.EventSticker.Type
	for _, tc := range []struct{ name, evtType, content string }{
		{"text", msg, `{"msgtype":"m.text","body":"a <b> & c","format":"org.matrix.custom.html","formatted_body":"a &lt;b&gt; &amp; c"}`},
		{"emote", msg, `{"msgtype":"m.emote","body":"waves"}`},
		{"image", msg, `{"msgtype":"m.image","body":"a.png","url":"mxc://x.org/a","info":{"w":10,"h":20,"mimetype":"image/png"}}`},
		{"file", msg, `{"msgtype":"m.file","body":"a.pdf","file":{"url":"mxc://x.org/enc","key":{"k":"a"},"iv":"b","hashes":{"sha256":"c"},"v":"v2"}}`},
		{"location", msg, `{"msgtype":"m.location","body":"here","geo_uri":"geo:1,2"}`},
		{"sticker", sticker, `{"body":"cat","info":{"mimetype":"image/png"},"url":"mxc://x.org/cat"}`},
		{"unknown fields and big numbers", msg, `{"msgtype":"m.text","body":"x","org.example":{"n":12345678901234567890,"f":1.50}}`},
	} {
		b := mustBuildForward(t, newTestForwardSource(tc.evtType, tc.content))
		if string(b.Inner) != tc.content {
			t.Errorf("%s: content = %s, want %s", tc.name, b.Inner, tc.content)
		}
		if b.EvtType != tc.evtType || b.Copied {
			t.Errorf("%s: type = %q, copied = %v", tc.name, b.EvtType, b.Copied)
		}
	}
}

func TestBuildForwardObject(t *testing.T) {
	src := newTestForwardSource(event.EventMessage.Type, `{"msgtype":"m.text","body":"hi"}`)
	src.RoomName = "Meeting Announcements"
	src.RoomAvatar = "mxc://x.org/avatar"
	b := mustBuildForward(t, src)
	want := `{"event_id":"$orig:x.org","room_id":"!src:x.org","room_name":"Meeting Announcements",` +
		`"room_avatar_url":"mxc://x.org/avatar","sender":"@alice:x.org","origin_server_ts":1722451200000,` +
		`"content":{"msgtype":"m.text","body":"hi"}}`
	if got := string(b.Top[forwardKey]); got != want {
		t.Fatalf("forward object = %s, want %s", got, want)
	}
	if b.Attribution == nil || b.Attribution.Sender != "@alice:x.org" || b.Attribution.RoomName != "Meeting Announcements" {
		t.Fatalf("attribution = %+v", b.Attribution)
	}

	// Absent metadata is left out rather than sent empty.
	b = mustBuildForward(t, forwardSource{EvtType: event.EventMessage.Type, Content: json.RawMessage(`{"msgtype":"m.text","body":"hi"}`)})
	if got := string(b.Top[forwardKey]); got != `{"content":{"msgtype":"m.text","body":"hi"}}` {
		t.Fatalf("forward object = %s, want only content", got)
	}
}

func TestBuildForwardTopLevel(t *testing.T) {
	src := newTestForwardSource(event.EventMessage.Type, `{"msgtype":"m.text","body":"hi",`+
		`"m.relates_to":{"rel_type":"m.thread","event_id":"$root:x.org"},"m.mentions":{"user_ids":["@bob:x.org"]},`+
		`"m.new_content":{"msgtype":"m.text","body":"stale"}}`)
	b := mustBuildForward(t, src)
	for _, k := range []string{"m.relates_to", "m.new_content", "m.forwarded", "com.famedly.app.forwarded"} {
		if _, ok := b.Top[k]; ok {
			t.Errorf("top level has %s", k)
		}
	}
	if got := string(b.Top["m.mentions"]); got != `{}` {
		t.Errorf("top-level mentions = %s, want {}", got)
	}
	if got := string(b.Top["body"]); got != `"hi"` {
		t.Errorf("top-level body = %s", got)
	}
	// Relations and mentions stay inside the content, which receivers ignore.
	var inner map[string]json.RawMessage
	if err := json.Unmarshal(b.Inner, &inner); err != nil || inner["m.relates_to"] == nil || inner["m.mentions"] == nil {
		t.Fatalf("content = %s, want its relation and mentions kept", b.Inner)
	}
}

func TestBuildForwardAppliesEdit(t *testing.T) {
	src := newTestForwardSource(event.EventMessage.Type,
		`{"msgtype":"m.text","body":"> <@bob:x.org> q\n\nold","m.relates_to":{"m.in_reply_to":{"event_id":"$q:x.org"}}}`)
	src.IsReply = true
	src.NewContent = json.RawMessage(`{"msgtype":"m.notice","body":"new","org.example":true,"m.relates_to":{"rel_type":"m.replace"}}`)
	b := mustBuildForward(t, src)
	want := `{"m.relates_to":{"m.in_reply_to":{"event_id":"$q:x.org"}},"msgtype":"m.notice","body":"new","org.example":true}`
	if !jsonEqual(t, b.Inner, want) {
		t.Fatalf("content = %s, want %s", b.Inner, want)
	}
}

func TestBuildForwardStripsReplyFallback(t *testing.T) {
	src := newTestForwardSource(event.EventMessage.Type, `{"msgtype":"m.text",`+
		`"body":"> <@bob:x.org> question\n\nanswer","format":"org.matrix.custom.html",`+
		`"formatted_body":"<mx-reply><blockquote>question</blockquote></mx-reply>answer",`+
		`"m.relates_to":{"m.in_reply_to":{"event_id":"$q:x.org"}}}`)
	src.IsReply = true
	b := mustBuildForward(t, src)
	var c struct {
		Body          string `json:"body"`
		FormattedBody string `json:"formatted_body"`
	}
	if err := json.Unmarshal(b.Inner, &c); err != nil || c.Body != "answer" || c.FormattedBody != "answer" {
		t.Fatalf("content = %s, want the fallback stripped", b.Inner)
	}

	// Content that only looks like a fallback is kept when the message is
	// not a reply.
	src.IsReply = false
	if b := mustBuildForward(t, src); string(b.Inner) != string(src.Content) {
		t.Fatalf("content = %s, want it unchanged", b.Inner)
	}
}

func TestBuildForwardCopiesForwardObject(t *testing.T) {
	const obj = `{"sender":"@alice:x.org","room_id":"!orig:x.org","event_id":"$orig:x.org","org.example":[1,2],` +
		`"content":{"msgtype":"m.emote","body":"waves"}}`
	for _, key := range forwardKeyNames[:2] {
		src := newTestForwardSource(event.EventMessage.Type, `{"msgtype":"m.text","body":"fallback","`+key+`":`+obj+`}`)
		src.Sender = "@bob:x.org"
		src.NewContent = json.RawMessage(`{"msgtype":"m.text","body":"edit of a forward"}`)
		b := mustBuildForward(t, src)
		if got := string(b.Top[forwardKey]); got != obj {
			t.Errorf("%s: forward object = %s, want %s", key, got, obj)
		}
		if string(b.Inner) != `{"msgtype":"m.emote","body":"waves"}` || !b.Copied {
			t.Errorf("%s: content = %s, copied = %v", key, b.Inner, b.Copied)
		}
		if b.Attribution.Sender != "@alice:x.org" {
			t.Errorf("%s: attribution = %+v, want the original sender", key, b.Attribution)
		}
		if _, ok := b.Top["m.forwarded"]; ok {
			t.Errorf("%s: forward sent under the stable key", key)
		}
	}
}

func TestBuildForwardReplacesInvalidContent(t *testing.T) {
	for _, tc := range []struct{ name, key, obj string }{
		{"missing", "m.forwarded", `{"sender":42,"room_name":"Room"}`},
		{"invalid", "org.matrix.msc4553.forwarded", `{"sender":42,"room_name":"Room","content":{"msgtype":"m.text"}}`},
		{"famedly", "com.famedly.app.forwarded", `{"sender":42,"room_name":"Room","content":{"msgtype":"m.text","body":"x"}}`},
	} {
		src := newTestForwardSource(event.EventMessage.Type,
			`{"msgtype":"m.text","body":"fallback","`+tc.key+`":`+tc.obj+`}`)
		src.NewContent = json.RawMessage(`{"msgtype":"m.text","body":"edit of a forward"}`)
		b := mustBuildForward(t, src)
		want := `{"content":{"msgtype":"m.text","body":"fallback"},"room_name":"Room","sender":42}`
		if got := string(b.Top[forwardKey]); !jsonEqual(t, json.RawMessage(got), want) {
			t.Errorf("%s: forward object = %s, want %s", tc.name, got, want)
		}
		if b.Attribution.Sender != "" || b.Attribution.RoomName != "Room" {
			t.Errorf("%s: attribution = %+v, want the bad sender dropped", tc.name, b.Attribution)
		}
		if _, ok := b.Top[tc.key]; ok && tc.key != forwardKey {
			t.Errorf("%s: top level keeps %s", tc.name, tc.key)
		}
	}
}

func TestBuildForwardRejectsInvalidContent(t *testing.T) {
	for _, tc := range []struct{ name, evtType, content string }{
		{"no body", event.EventMessage.Type, `{"msgtype":"m.text"}`},
		{"image without media", event.EventMessage.Type, `{"msgtype":"m.image","body":"a.png"}`},
		{"other event type", "m.reaction", `{"msgtype":"m.text","body":"x"}`},
		{"not an object", event.EventMessage.Type, `"x"`},
	} {
		if _, err := buildForward(newTestForwardSource(tc.evtType, tc.content)); !errors.Is(err, ErrCannotForward) {
			t.Errorf("%s: err = %v, want ErrCannotForward", tc.name, err)
		}
	}
	src := newTestForwardSource(event.EventMessage.Type, `{"msgtype":"m.text","body":"x"}`)
	src.NewContent = json.RawMessage(`null`)
	if _, err := buildForward(src); !errors.Is(err, ErrCannotForward) {
		t.Errorf("null edit: err = %v, want ErrCannotForward", err)
	}
}

func TestBuildForwardRoundTrip(t *testing.T) {
	for _, content := range []string{
		`{"msgtype":"m.text","body":"hi"}`,
		`{"msgtype":"m.text","body":"fallback","m.forwarded":{"content":{"msgtype":"m.notice","body":"orig"}}}`,
	} {
		b := mustBuildForward(t, newTestForwardSource(event.EventMessage.Type, content))
		raw, err := marshalVerbatim(b.Top)
		if err != nil {
			t.Fatal(err)
		}
		fw, got := parseForward(b.EvtType, raw)
		if fw == nil || string(got) != string(b.Inner) {
			t.Fatalf("parsed forward = %+v, content = %s, want %s", fw, got, b.Inner)
		}
	}
}

func jsonEqual(t *testing.T, got json.RawMessage, want string) bool {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(got, &a); err != nil {
		t.Fatalf("got %s: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &b); err != nil {
		t.Fatalf("want %s: %v", want, err)
	}
	ga, _ := json.Marshal(a)
	gb, _ := json.Marshal(b)
	return string(ga) == string(gb)
}

func TestForwardSourceOf(t *testing.T) {
	name, avatar := "Meeting Announcements", id.MustParseContentURI("mxc://x.org/avatar")
	room := &database.Room{Name: &name, NameQuality: database.NameQualityExplicit, Avatar: &avatar, ExplicitAvatar: true}
	ev := &database.Event{
		ID: "$orig:x.org", RoomID: "!src:x.org", Sender: "@alice:x.org", Type: event.EventEncrypted.Type,
		Timestamp:     jsontime.UM(time.UnixMilli(1722451200000)),
		Content:       []byte(`{"algorithm":"m.megolm.v1.aes-sha2"}`),
		DecryptedType: event.EventMessage.Type,
		Decrypted:     []byte(`{"msgtype":"m.text","body":"hi","m.relates_to":{"m.in_reply_to":{"event_id":"$q:x.org"}}}`),
	}
	edit := &database.Event{Type: event.EventEncrypted.Type, DecryptedType: event.EventMessage.Type,
		Decrypted: []byte(`{"m.new_content":{"msgtype":"m.text","body":"hi!"}}`)}
	src, err := forwardSourceOf(ev, edit, room)
	if err != nil {
		t.Fatal(err)
	}
	if src.EvtType != event.EventMessage.Type || string(src.Content) != string(ev.Decrypted) {
		t.Errorf("type = %q, content = %s, want the decrypted ones", src.EvtType, src.Content)
	}
	if !src.IsReply || string(src.NewContent) != `{"msgtype":"m.text","body":"hi!"}` {
		t.Errorf("reply = %v, new content = %s", src.IsReply, src.NewContent)
	}
	if src.RoomName != name || src.RoomAvatar != "mxc://x.org/avatar" || src.OriginTS != 1722451200000 || src.Sender != "@alice:x.org" {
		t.Errorf("source = %+v", src)
	}

	// A computed name and avatar describe the user's view, not the room.
	room.NameQuality, room.ExplicitAvatar = database.NameQualityParticipants, false
	if src, _ := forwardSourceOf(ev, &database.Event{DecryptionError: "no session"}, room); src.RoomName != "" || src.RoomAvatar != "" || src.NewContent != nil {
		t.Errorf("source = %+v, want no room name, avatar or undecryptable edit", src)
	}

	dm := id.UserID("@alice:x.org")
	room.NameQuality, room.DMUserID = database.NameQualityExplicit, &dm
	if src, _ := forwardSourceOf(ev, nil, room); src.RoomName != "" || src.RoomID != "!src:x.org" || src.EventID != "$orig:x.org" {
		t.Errorf("source = %+v, want a DM's link without its name", src)
	}
}

func TestForwardSourceOfRejects(t *testing.T) {
	sk := ""
	msg := func(f func(*database.Event)) *database.Event {
		ev := &database.Event{ID: "$e", RoomID: "!r", Type: event.EventMessage.Type, Content: []byte(`{"msgtype":"m.text","body":"x"}`)}
		f(ev)
		return ev
	}
	for name, ev := range map[string]*database.Event{
		"local echo":    msg(func(ev *database.Event) { ev.ID = "~txn" }),
		"redacted":      msg(func(ev *database.Event) { ev.RedactedBy = "$r" }),
		"state":         msg(func(ev *database.Event) { ev.StateKey = &sk }),
		"undecryptable": msg(func(ev *database.Event) { ev.Type, ev.DecryptionError = event.EventEncrypted.Type, "no session" }),
		"reaction":      msg(func(ev *database.Event) { ev.Type = event.EventReaction.Type }),
	} {
		if _, err := forwardSourceOf(ev, nil, nil); !errors.Is(err, ErrCannotForward) {
			t.Errorf("%s: err = %v, want ErrCannotForward", name, err)
		}
	}
}

func TestLoadForwardSourceFromCache(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	s.eventCache.Put(1, &database.Event{RowID: 1, ID: "$e", RoomID: rid, Sender: "@alice:x.org", Type: event.EventSticker.Type,
		Content: []byte(`{"body":"cat","info":{},"url":"mxc://x.org/cat"}`)})
	src, err := s.loadForwardSource(context.Background(), rid, "$e")
	if err != nil || src.EvtType != event.EventSticker.Type || src.EventID != "$e" {
		t.Fatalf("source = %+v, err = %v", src, err)
	}
	if _, err := s.loadForwardSource(context.Background(), "!other:x.org", "$e"); !errors.Is(err, ErrCannotForward) {
		t.Fatalf("event from another room: err = %v, want ErrCannotForward", err)
	}
}
