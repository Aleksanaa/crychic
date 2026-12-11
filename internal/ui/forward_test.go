// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestForwardsAreNotEditable(t *testing.T) {
	self := id.UserID("@me:x.org")
	m := &state.Message{EventID: "$m", Sender: self, MsgType: string(event.MsgText), Body: "hi"}
	if !messageEditableBy(m, self) {
		t.Fatal("own text message must be editable")
	}
	m.Forward = &state.Forward{Sender: self}
	if messageEditableBy(m, self) {
		t.Fatal("own forward must not be editable, even of an own message")
	}
}
