// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseServerNotice(t *testing.T) {
	raw := []byte(`{"msgtype":"m.server_notice","body":"Limit reached","server_notice_type":"m.server_notice.usage_limit_reached","admin_contact":"mailto:admin@example.org","limit_type":"monthly_active_user"}`)
	got := parseServerNotice(raw, "m.server_notice")
	want := state.ServerNotice{Type: "m.server_notice.usage_limit_reached", AdminContact: "mailto:admin@example.org", LimitType: "monthly_active_user"}
	if got == nil || *got != want {
		t.Fatalf("parseServerNotice = %+v, want %+v", got, want)
	}
	if got := parseServerNotice(raw, "m.text"); got != nil {
		t.Fatalf("non-notice msgtype parsed: %+v", got)
	}
}

func TestPinnedFromMessageKeepsServerNotice(t *testing.T) {
	notice := &state.ServerNotice{Type: "m.server_notice.usage_limit_reached", LimitType: "monthly_active_user"}
	pm := pinnedFromMessage(&state.Message{EventID: "$n", MsgType: "m.server_notice", Body: "Limit reached", ServerNotice: notice})
	if pm.ServerNotice != notice || pm.Body != "Limit reached" {
		t.Fatalf("pin = %+v", pm)
	}
	if pm := pinnedFromMessage(&state.Message{EventID: "$r", IsRedacted: true, ServerNotice: notice}); pm.ServerNotice != nil {
		t.Fatal("redacted notice kept as active")
	}
	if pm := pinnedFromMessage(&state.Message{EventID: "$t", MsgType: "m.text", Body: "hi"}); pm.ServerNotice != nil || pm.Body != "" {
		t.Fatalf("plain pin = %+v", pm)
	}
}

func TestServerNoticeTagFollowsSync(t *testing.T) {
	const roomID = id.RoomID("!notices:example.org")
	s := &Service{store: state.NewStore()}
	sync := func(tags string) {
		s.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
			roomID: {
				Meta: &database.Room{ID: roomID},
				AccountData: map[event.Type]*database.AccountData{
					event.AccountDataRoomTags: {Content: json.RawMessage(tags)},
				},
			},
		}})
	}
	isNotice := func() bool {
		var v bool
		s.store.WithRLock(func(st *state.Store) { v = st.Rooms[roomID].IsServerNotice })
		return v
	}

	sync(`{"tags":{"m.server_notice":{}}}`)
	if !isNotice() {
		t.Fatal("m.server_notice tag not detected")
	}
	s.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{
		roomID: {Meta: &database.Room{ID: roomID}},
	}})
	if !isNotice() {
		t.Fatal("room update without account data dropped the tag")
	}
	sync(`{"tags":{"m.favourite":{}}}`)
	if isNotice() {
		t.Fatal("removed m.server_notice tag still set")
	}
}

func TestCannotLeaveServerNoticeRoom(t *testing.T) {
	ctx := context.Background()
	hs := &fakeHomeserver{leaveCode: http.StatusForbidden, leaveErr: "M_CANNOT_LEAVE_SERVER_NOTICE_ROOM"}
	svc := newInviteService(t, hs)

	if err := svc.RejectInvite(ctx, "!r:example.org"); !errors.Is(err, ErrCannotLeaveServerNoticeRoom) {
		t.Fatalf("RejectInvite err = %v, want ErrCannotLeaveServerNoticeRoom", err)
	}
	svc.store.WithRLock(func(st *state.Store) {
		if _, ok := st.Invites["!r:example.org"]; !ok {
			t.Fatal("refused rejection removed the invite")
		}
	})
	if err := svc.LeaveRoom(ctx, "!r:example.org"); !errors.Is(err, ErrCannotLeaveServerNoticeRoom) {
		t.Fatalf("LeaveRoom err = %v, want ErrCannotLeaveServerNoticeRoom", err)
	}
}
