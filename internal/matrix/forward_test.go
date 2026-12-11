// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"slices"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseForwardKeyOrder(t *testing.T) {
	msgType := event.EventMessage.Type
	for _, tc := range []struct {
		name, raw  string
		wantFw     bool
		wantSender id.UserID
	}{
		{"none", `{"msgtype":"m.text","body":"x"}`, false, ""},
		{"stable", `{"m.forwarded":{"sender":"@a:x.org"}}`, true, "@a:x.org"},
		{"unstable", `{"org.matrix.msc4553.forwarded":{"sender":"@b:x.org"}}`, true, "@b:x.org"},
		{"famedly", `{"com.famedly.app.forwarded":{"sender":"@c:x.org"}}`, true, "@c:x.org"},
		{"stable wins without mixing", `{"m.forwarded":{},"org.matrix.msc4553.forwarded":{"sender":"@b:x.org"}}`, true, ""},
		{"non-object skipped", `{"m.forwarded":"no","org.matrix.msc4553.forwarded":{"sender":"@b:x.org"}}`, true, "@b:x.org"},
		{"only non-objects", `{"m.forwarded":null,"org.matrix.msc4553.forwarded":[],"com.famedly.app.forwarded":1}`, false, ""},
	} {
		fw, _ := parseForward(msgType, []byte(tc.raw))
		if (fw != nil) != tc.wantFw {
			t.Fatalf("%s: forward = %+v, want present=%v", tc.name, fw, tc.wantFw)
		}
		if fw != nil && fw.Sender != tc.wantSender {
			t.Fatalf("%s: sender = %q, want %q", tc.name, fw.Sender, tc.wantSender)
		}
	}
}

func TestParseForwardAttribution(t *testing.T) {
	fw, _ := parseForward(event.EventMessage.Type, []byte(`{"m.forwarded":{
		"event_id":"$orig:x.org","room_id":"!v12room","room_name":"  Meeting\n Announcements ",
		"sender":"@alice:x.org","origin_server_ts":1722451200000}}`))
	want := state.Forward{
		EventID:  "$orig:x.org",
		RoomID:   "!v12room",
		RoomName: "Meeting Announcements",
		Sender:   "@alice:x.org",
		OriginTS: time.UnixMilli(1722451200000),
	}
	if fw == nil || *fw != want {
		t.Fatalf("forward = %+v, want %+v", fw, want)
	}

	// Each field of the wrong type is dropped on its own.
	fw, _ = parseForward(event.EventMessage.Type, []byte(`{"m.forwarded":{
		"event_id":"orig","room_id":42,"room_name":["x"],"sender":"alice",
		"origin_server_ts":1.5}}`))
	if fw == nil || *fw != (state.Forward{}) {
		t.Fatalf("forward = %+v, want only the forward itself", fw)
	}
	fw, _ = parseForward(event.EventMessage.Type, []byte(`{"m.forwarded":{
		"event_id":null,"room_id":null,"room_name":null,"sender":null,"origin_server_ts":null}}`))
	if fw == nil || *fw != (state.Forward{}) {
		t.Fatalf("forward = %+v, want null fields dropped", fw)
	}
	fw, _ = parseForward(event.EventMessage.Type, []byte(`{"m.forwarded":{"sender":"@alice:x.org","origin_server_ts":-1}}`))
	if fw == nil || fw.Sender != "@alice:x.org" || !fw.OriginTS.IsZero() {
		t.Fatalf("forward = %+v, want the sender without the bad timestamp", fw)
	}
}

func TestParseForwardFamedlyCarriesNoContent(t *testing.T) {
	fw, content := parseForward(event.EventMessage.Type, []byte(`{"msgtype":"m.text","body":"fallback",
		"com.famedly.app.forwarded":{"sender":"@a:x.org","content":{"msgtype":"m.text","body":"original"}}}`))
	if fw == nil || fw.Sender != "@a:x.org" || content != nil {
		t.Fatalf("forward = %+v, content = %s, want attribution without content", fw, content)
	}
}

func TestValidForwardContent(t *testing.T) {
	msg, sticker := event.EventMessage.Type, event.EventSticker.Type
	encFile := `{"url":"mxc://x.org/enc","key":{"kty":"oct","alg":"A256CTR","ext":true,"k":"a","key_ops":["encrypt","decrypt"]},"iv":"b","hashes":{"sha256":"c"},"v":"v2"}`
	for _, tc := range []struct {
		name, evtType, content string
		want                   bool
	}{
		{"text", msg, `{"msgtype":"m.text","body":"hi"}`, true},
		{"empty body", msg, `{"msgtype":"m.text","body":""}`, true},
		{"unknown msgtype", msg, `{"msgtype":"org.example.custom","body":"hi"}`, true},
		{"missing body", msg, `{"msgtype":"m.text"}`, false},
		{"body not a string", msg, `{"msgtype":"m.text","body":1}`, false},
		{"missing msgtype", msg, `{"body":"hi"}`, false},
		{"empty msgtype", msg, `{"msgtype":"","body":"hi"}`, false},
		{"not an object", msg, `"hi"`, false},
		{"absent", msg, ``, false},
		{"image with url", msg, `{"msgtype":"m.image","body":"a.png","url":"mxc://x.org/a"}`, true},
		{"image with file", msg, `{"msgtype":"m.image","body":"a.png","file":` + encFile + `}`, true},
		{"image without media", msg, `{"msgtype":"m.image","body":"a.png"}`, false},
		{"file with bad file", msg, `{"msgtype":"m.file","body":"a.pdf","file":{}}`, false},
		{"location", msg, `{"msgtype":"m.location","body":"here","geo_uri":"geo:1,2"}`, true},
		{"location without geo_uri", msg, `{"msgtype":"m.location","body":"here"}`, false},
		{"sticker", sticker, `{"body":"cat","info":{},"url":"mxc://x.org/cat"}`, true},
		{"sticker without info", sticker, `{"body":"cat","url":"mxc://x.org/cat"}`, false},
		{"sticker without media", sticker, `{"body":"cat","info":{}}`, false},
		{"other event type", "m.reaction", `{"msgtype":"m.text","body":"hi"}`, false},
	} {
		if got := validForwardContent(tc.evtType, gjson.Parse(tc.content)); got != tc.want {
			t.Errorf("%s: valid = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func newForwardTestService(rid id.RoomID) *Service {
	return &Service{
		eventCache:  newEventLRU(8),
		memberNames: map[id.RoomID]map[id.UserID]memberMeta{rid: {"@alice:x.org": {DisplayName: "Alice"}}},
	}
}

func TestConvertEventForwardRendersContent(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"Forwarded from @alice:x.org\nSender waves",
			"m.forwarded":{"sender":"@alice:x.org","room_id":"!src:x.org","event_id":"$orig:x.org",
				"content":{"msgtype":"m.emote","body":"waves","format":"org.matrix.custom.html","formatted_body":"<b>waves</b>"}}}`),
	})
	if msg == nil || msg.Forward == nil {
		t.Fatalf("convertEvent = %+v, want a forward", msg)
	}
	if msg.Body != "waves" || msg.FormattedBody != "<b>waves</b>" || msg.MsgType != string(event.MsgEmote) {
		t.Fatalf("body = %q, html = %q, msgtype = %q, want the forwarded content", msg.Body, msg.FormattedBody, msg.MsgType)
	}
	if msg.Sender != "@bob:x.org" || msg.Forward.Sender != "@alice:x.org" {
		t.Fatalf("sender = %q, forward sender = %q", msg.Sender, msg.Forward.Sender)
	}
	// The source room is not loaded, so the name comes from this room.
	if msg.Forward.SenderName != "Alice" {
		t.Fatalf("forward sender name = %q, want Alice", msg.Forward.SenderName)
	}
}

func TestConvertEventForwardInvalidContentRendersFallback(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"Forwarded message\nhi","com.famedly.app.forwarded":{"sender":"@carol:x.org"}}`),
	})
	if msg == nil || msg.Forward == nil || msg.Forward.Sender != "@carol:x.org" {
		t.Fatalf("convertEvent = %+v, want a forward from carol", msg)
	}
	if msg.Body != "Forwarded message\nhi" {
		t.Fatalf("body = %q, want the event's own body", msg.Body)
	}
	if msg.Forward.SenderName != "" {
		t.Fatalf("forward sender name = %q, want none for an unknown user", msg.Forward.SenderName)
	}
}

func TestConvertEventForwardMedia(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventSticker.Type,
		Content: []byte(`{"body":"cat","info":{},"url":"mxc://x.org/top","m.forwarded":{
			"content":{"body":"A waving cat","info":{"mimetype":"image/png","w":64,"h":32},
				"file":{"url":"mxc://x.org/enc","key":{"kty":"oct","alg":"A256CTR","ext":true,"k":"a","key_ops":["encrypt","decrypt"]},"iv":"b","hashes":{"sha256":"c"},"v":"v2"}}}}`),
	})
	if msg == nil || msg.Forward == nil || !msg.IsSticker {
		t.Fatalf("convertEvent = %+v, want a forwarded sticker", msg)
	}
	if msg.MediaFile == nil || msg.MediaMXC != "mxc://x.org/enc" || msg.MediaMime != "image/png" || msg.MediaWidth != 64 {
		t.Fatalf("media = %q %+v %q %d, want the forwarded media", msg.MediaMXC, msg.MediaFile, msg.MediaMime, msg.MediaWidth)
	}
}

func TestConvertEventForwardIgnoresNestedRelations(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"fallback","m.forwarded":{"content":{
			"msgtype":"m.text","body":"> <@x:x.org> quoted\n\nhi",
			"m.relates_to":{"rel_type":"m.thread","event_id":"$root","m.in_reply_to":{"event_id":"$parent"}},
			"m.mentions":{"user_ids":["@me:x.org"]}}}}`),
	})
	if msg == nil || msg.Forward == nil {
		t.Fatalf("convertEvent = %+v, want a forward", msg)
	}
	if msg.ReplyTo != nil || msg.ThreadRoot != "" {
		t.Fatalf("reply = %+v, thread = %q, want relations of the forward itself only", msg.ReplyTo, msg.ThreadRoot)
	}
	if msg.Body != "> <@x:x.org> quoted\n\nhi" {
		t.Fatalf("body = %q, want the forwarded body untouched", msg.Body)
	}
}

func TestConvertEventForwardKeepsItsOwnReply(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	msg := s.convertEvent(&database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		RelatesTo: "$parent", RelationType: "",
		Content: []byte(`{"msgtype":"m.text","body":"> <@x:x.org> quoted\n\nfallback",
			"m.relates_to":{"m.in_reply_to":{"event_id":"$parent"}},
			"m.forwarded":{"content":{"msgtype":"m.text","body":"> not a reply fallback\n\nhi"}}}`),
	})
	if msg == nil || msg.ReplyTo == nil || msg.ReplyTo.EventID != "$parent" {
		t.Fatalf("convertEvent = %+v, want a reply to $parent", msg)
	}
	if msg.Body != "> not a reply fallback\n\nhi" {
		t.Fatalf("body = %q, want the forwarded body untouched", msg.Body)
	}
}

func TestReplyToForwardShowsForwardedContent(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	s.eventCache.Put(1, &database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"Forwarded message\nhi","m.forwarded":{"content":{"msgtype":"m.text","body":"hi"}}}`),
	})
	msg := s.convertEvent(&database.Event{
		RowID: 2, ID: "$re", RoomID: rid, Sender: "@alice:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"re","m.relates_to":{"m.in_reply_to":{"event_id":"$fwd"}}}`),
	})
	if msg == nil || msg.ReplyTo == nil {
		t.Fatalf("convertEvent = %+v, want a reply", msg)
	}
	if msg.ReplyTo.Snippet != "hi" || msg.ReplyTo.Sender != "@bob:x.org" {
		t.Fatalf("reply = %+v, want the forwarded text by the forwarding user", msg.ReplyTo)
	}
}

func TestRedactionClearsForward(t *testing.T) {
	m := &state.Message{Forward: &state.Forward{Sender: "@alice:x.org"}}
	m.MarkRedacted("@bob:x.org", "Bob", "")
	if m.Forward != nil {
		t.Fatal("a redacted forward must lose its attribution, as on reload")
	}
}

func TestForwardVia(t *testing.T) {
	for _, tc := range []struct {
		name string
		m    *state.Message
		want []string
	}{
		{"not a forward", &state.Message{Sender: "@bob:b.org"}, nil},
		{"no room", &state.Message{Sender: "@bob:b.org", Forward: &state.Forward{Sender: "@alice:a.org"}}, nil},
		{"all servers", &state.Message{Sender: "@bob:b.org", Forward: &state.Forward{RoomID: "!r:r.org", Sender: "@alice:a.org"}}, []string{"r.org", "a.org", "b.org"}},
		{"v12 room, deduped", &state.Message{Sender: "@bob:a.org", Forward: &state.Forward{RoomID: "!opaque", Sender: "@alice:a.org"}}, []string{"a.org"}},
	} {
		if got := ForwardVia(tc.m); !slices.Equal(got, tc.want) {
			t.Errorf("%s: via = %v, want %v", tc.name, got, tc.want)
		}
	}
}

const forwardEditJSON = `{"msgtype":"m.text","body":"* after","m.new_content":{"msgtype":"m.text","body":"after"},"m.relates_to":{"rel_type":"m.replace","event_id":"$fwd"}}`

func forwardEvent(rid id.RoomID) *database.Event {
	return &database.Event{
		RowID: 1, ID: "$fwd", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"Forwarded message\nhi","m.forwarded":{"content":{"msgtype":"m.text","body":"hi"}}}`),
	}
}

func TestForwardIgnoresEditsOnLoad(t *testing.T) {
	rid := id.RoomID("!fwd:x.org")
	s := newForwardTestService(rid)
	s.eventCache.Put(2, &database.Event{
		RowID: 2, ID: "$edit", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		RelatesTo: "$fwd", RelationType: event.RelReplace, Content: []byte(forwardEditJSON),
	})
	fwd := forwardEvent(rid)
	fwd.LastEditRowID = 2
	s.eventCache.Put(1, fwd)

	msg := s.convertEvent(fwd)
	if msg == nil || msg.Body != "hi" || msg.IsEdited {
		t.Fatalf("convertEvent = %+v, want the unedited forward", msg)
	}
	reply := s.convertEvent(&database.Event{
		RowID: 3, ID: "$re", RoomID: rid, Sender: "@alice:x.org", Type: event.EventMessage.Type,
		Content: []byte(`{"msgtype":"m.text","body":"re","m.relates_to":{"m.in_reply_to":{"event_id":"$fwd"}}}`),
	})
	if reply == nil || reply.ReplyTo == nil || reply.ReplyTo.Snippet != "hi" {
		t.Fatalf("reply = %+v, want the unedited forward quoted", reply)
	}
}

func TestForwardIgnoresLiveEdits(t *testing.T) {
	rid := id.RoomID("!fwd-sync:x.org")
	st := state.NewStore()
	svc := &Service{
		store:        st,
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents: make(map[id.RoomID]*event.Event),
		eventCache:   newEventLRU(64),
		loadedRooms:  make(map[id.RoomID]bool),
		roomLRU:      newRoomLRU(16),
	}
	fwd := svc.convertEvent(forwardEvent(rid))
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Test"}
		s.UpsertMessageLocked(rid, fwd)
	})
	svc.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{rid: {Events: []*database.Event{{
		RowID: 2, ID: "$edit", RoomID: rid, Sender: "@bob:x.org", Type: event.EventMessage.Type,
		RelatesTo: "$fwd", RelationType: event.RelReplace, Content: []byte(forwardEditJSON),
	}}}}})
	var got state.Message
	st.WithRLock(func(s *state.Store) { got = *s.Timelines[rid][0] })
	if got.Body != "hi" || got.IsEdited {
		t.Fatalf("forward after a live edit = %q edited=%v, want it unchanged", got.Body, got.IsEdited)
	}
}

func TestBuildMessagePreviewForwardedEmote(t *testing.T) {
	self := id.UserID("@me:x.org")
	m := &state.Message{
		Sender: "@bob:x.org", SenderName: "Bob", MsgType: string(event.MsgEmote), Body: "waves",
		Forward: &state.Forward{Sender: "@alice:x.org", SenderName: "Alice"},
	}
	p := BuildMessagePreview(m, self, false)
	if p.Kind != state.PreviewEmote || !p.Forwarded || p.SenderName != "Bob" || p.EmoteActorName != "Alice" || p.Text != "waves" {
		t.Fatalf("preview = %+v, want Bob's forward of Alice's emote", p)
	}
	m.Forward.SenderName = ""
	if p := BuildMessagePreview(m, self, false); p.EmoteActorName != "alice" {
		t.Fatalf("actor without a name = %q, want the localpart", p.EmoteActorName)
	}
	m.Forward.Sender = ""
	if p := BuildMessagePreview(m, self, true); p.EmoteActorName != "" || p.SenderName != "" || !p.Forwarded {
		t.Fatalf("DM preview without sender = %+v, want no actor and no sender", p)
	}
	m.Sender = self
	if p := BuildMessagePreview(m, self, false); !p.SenderSelf {
		t.Fatalf("own forward preview = %+v, want SenderSelf", p)
	}
	m.Forward = nil
	m.Sender = "@bob:x.org"
	if p := BuildMessagePreview(m, self, false); p.Forwarded || p.SenderName != "" || p.EmoteActorName != "Bob" {
		t.Fatalf("own emote preview = %+v, want Bob as the actor", p)
	}
}
