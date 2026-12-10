// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestConvertCallEvents(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	s := &Service{
		memberNames: map[id.RoomID]map[id.UserID]memberMeta{
			rid: {
				"@alice:example.org": {DisplayName: "Alice", Membership: "join"},
				"@bob:example.org":   {DisplayName: "Bob", Membership: "join"},
			},
		},
	}

	cases := []struct {
		name      string
		evtType   string
		decrypted bool
		content   string
		wantKind  state.StatusKind
	}{
		{
			name:    "voice invite",
			evtType: event.CallInvite.Type,
			content: `{"call_id":"c1","lifetime":60000,"offer":{"type":"offer","sdp":"v=0
m=audio 9 UDP/TLS/RTP/SAVPF 111
"}}`,
			wantKind: state.StatusCallVoiceInvite,
		},
		{
			name:    "video invite via sdp",
			evtType: event.CallInvite.Type,
			content: `{"call_id":"c2","lifetime":60000,"offer":{"type":"offer","sdp":"v=0
m=audio 9 UDP/TLS/RTP/SAVPF 111
m=video 9 UDP/TLS/RTP/SAVPF 96
"}}`,
			wantKind: state.StatusCallVideoInvite,
		},
		{
			name:    "video invite via sdp_stream_metadata",
			evtType: event.CallInvite.Type,
			content: `{"call_id":"c3","lifetime":60000,"offer":{"type":"offer","sdp":"v=0
m=audio 9 UDP
"},"sdp_stream_metadata":{"s1":{"purpose":"m.usermedia","video_muted":false}}}`,
			wantKind: state.StatusCallVideoInvite,
		},
		{
			name:    "video invite via screenshare metadata",
			evtType: event.CallInvite.Type,
			content: `{"call_id":"c4","lifetime":60000,"offer":{"type":"offer","sdp":"v=0
"},"sdp_stream_metadata":{"s1":{"purpose":"m.screenshare"}}}`,
			wantKind: state.StatusCallVideoInvite,
		},
		{
			name:      "decrypted call answer",
			evtType:   event.CallAnswer.Type,
			decrypted: true,
			content: `{"call_id":"c1","answer":{"type":"answer","sdp":"v=0
"}}`,
			wantKind: state.StatusCallAnswered,
		},
		{
			name:     "call reject",
			evtType:  event.CallReject.Type,
			content:  `{"call_id":"c1","version":"1"}`,
			wantKind: state.StatusCallRejected,
		},
		{
			name:     "hangup missing reason treated as user_hangup",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1"}`,
			wantKind: state.StatusCallEnded,
		},
		{
			name:     "hangup user_hangup",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"user_hangup"}`,
			wantKind: state.StatusCallEnded,
		},
		{
			name:     "hangup invite_timeout",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"invite_timeout"}`,
			wantKind: state.StatusCallMissed,
		},
		{
			name:     "hangup ice_failed",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"ice_failed"}`,
			wantKind: state.StatusCallConnectionFailed,
		},
		{
			name:     "hangup ice_timeout",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"ice_timeout"}`,
			wantKind: state.StatusCallConnectionFailed,
		},
		{
			name:     "hangup user_busy",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"user_busy"}`,
			wantKind: state.StatusCallBusy,
		},
		{
			name:     "hangup user_media_failed",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"user_media_failed"}`,
			wantKind: state.StatusCallFailed,
		},
		{
			name:     "hangup unknown_error",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"unknown_error"}`,
			wantKind: state.StatusCallFailed,
		},
		{
			name:     "hangup unknown custom reason falls back to ended",
			evtType:  event.CallHangup.Type,
			content:  `{"call_id":"c1","reason":"future_reason"}`,
			wantKind: state.StatusCallEnded,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ev := &database.Event{
				ID:        id.EventID("$evt_" + tc.name),
				RoomID:    rid,
				Sender:    "@alice:example.org",
				Timestamp: jsontime.UM(time.Unix(1700000000, 0)),
			}
			if tc.decrypted {
				ev.Type = event.EventEncrypted.Type
				ev.DecryptedType = tc.evtType
				ev.Decrypted = []byte(tc.content)
			} else {
				ev.Type = tc.evtType
				ev.Content = []byte(tc.content)
			}
			msg := s.convertEvent(ev)
			if msg == nil {
				t.Fatalf("convertEvent returned nil, want status %v", tc.wantKind)
			}
			if !msg.IsStatus || msg.StatusKind != tc.wantKind {
				t.Fatalf("got IsStatus=%v StatusKind=%v, want true/%v", msg.IsStatus, msg.StatusKind, tc.wantKind)
			}
			if !msg.StatusKind.IsCall() {
				t.Fatalf("expected StatusKind %v to report IsCall() = true", msg.StatusKind)
			}
			preview := BuildMessagePreview(msg, "@bob:example.org", true)
			if preview.Kind != state.PreviewStatus || preview.Status != msg {
				t.Fatalf("unexpected room preview for call event: %+v", preview)
			}
		})
	}
}

func TestIgnoreCallSignalingEvents(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	s := &Service{}
	ignored := []string{
		event.CallCandidates.Type,
		event.CallNegotiate.Type,
		event.CallSelectAnswer.Type,
		"m.call.sdp_stream_metadata_changed",
	}
	for _, evtType := range ignored {
		plain := s.convertEvent(&database.Event{
			ID:      id.EventID("$plain_" + evtType),
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Type:    evtType,
			Content: []byte(`{"call_id":"c1"}`),
		})
		if plain != nil {
			t.Fatalf("expected %s to be ignored, got %+v", evtType, plain)
		}
		enc := s.convertEvent(&database.Event{
			ID:            id.EventID("$enc_" + evtType),
			RoomID:        rid,
			Sender:        "@alice:example.org",
			Type:          event.EventEncrypted.Type,
			DecryptedType: evtType,
			Decrypted:     []byte(`{"call_id":"c1"}`),
		})
		if enc != nil {
			t.Fatalf("expected decrypted %s to be ignored, got %+v", evtType, enc)
		}
	}
}

func TestRedactedCallEventAndDecryptedSignalingCleanup(t *testing.T) {
	rid := id.RoomID("!call:example.org")
	st := state.NewStore()
	s := &Service{
		store: st,
		memberNames: map[id.RoomID]map[id.UserID]memberMeta{
			rid: {
				"@alice:example.org": {DisplayName: "Alice", Membership: "join"},
			},
		},
	}

	// Redacted call invite renders as a redacted message, not a call status event.
	redacted := s.convertEvent(&database.Event{
		ID:         "$redacted_call",
		RoomID:     rid,
		Sender:     "@alice:example.org",
		Type:       event.CallInvite.Type,
		RedactedBy: "$red",
		Unsigned:   []byte(`{"redacted_because":{"sender":"@alice:example.org"}}`),
	})
	if redacted == nil || !redacted.IsRedacted || redacted.IsStatus {
		t.Fatalf("unexpected redacted call event: %+v", redacted)
	}

	// Undecrypted placeholder in timeline is removed when decryption yields m.call.candidates.
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Call Room"}
		s.Timelines[rid] = []*state.Message{
			{EventID: "$cand1", RoomID: rid, Sender: "@alice:example.org", DecryptionError: "waiting"},
		}
	})
	s.ingestDecryptedEvent(rid, &database.Event{
		ID:            "$cand1",
		RoomID:        rid,
		Sender:        "@alice:example.org",
		Type:          event.EventEncrypted.Type,
		DecryptedType: event.CallCandidates.Type,
		Decrypted:     []byte(`{"call_id":"c1","candidates":[]}`),
	})
	st.WithRLock(func(s *state.Store) {
		if len(s.Timelines[rid]) != 0 {
			t.Fatalf("expected decrypted m.call.candidates placeholder to be removed, got %d messages", len(s.Timelines[rid]))
		}
	})
}
