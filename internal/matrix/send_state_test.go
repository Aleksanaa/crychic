// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestConvertEventSendState(t *testing.T) {
	rid := id.RoomID("!send:example.org")
	s := &Service{}
	conv := func(evID id.EventID, sendErr string) (pending bool, errText string) {
		t.Helper()
		msg := s.convertEvent(&database.Event{
			ID:            evID,
			TransactionID: "hicli-1",
			RoomID:        rid,
			Sender:        "@me:example.org",
			Type:          event.EventMessage.Type,
			Content:       []byte(`{"msgtype":"m.text","body":"hi"}`),
			SendError:     sendErr,
		})
		if msg == nil {
			t.Fatalf("convertEvent(%q, %q) returned nil", evID, sendErr)
		}
		return msg.IsPending, msg.SendError
	}

	if pending, errText := conv("~hicli-1", "not sent"); !pending || errText != "" {
		t.Fatalf("in-flight local echo: pending=%v err=%q, want pending without error", pending, errText)
	}
	// hicli's SendComplete for a successful send carries the server event ID
	// but still has SendError = "not sent".
	if pending, errText := conv("$sent", "not sent"); pending || errText != "" {
		t.Fatalf("sent event: pending=%v err=%q, want not pending without error", pending, errText)
	}
	if pending, errText := conv("~hicli-1", "network timeout"); !pending || errText != "network timeout" {
		t.Fatalf("failed local echo: pending=%v err=%q, want pending with error", pending, errText)
	}
}
