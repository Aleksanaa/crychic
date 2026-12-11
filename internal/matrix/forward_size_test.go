// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func forwardSizeContent(bodyLen int) map[string]json.RawMessage {
	body, _ := json.Marshal(strings.Repeat("a", bodyLen))
	return map[string]json.RawMessage{"msgtype": json.RawMessage(`"m.text"`), "body": body}
}

// pduSize is the size of an event with content as a server would store it,
// sender and timestamp at their longest, without the server's other fields.
func pduSize(t *testing.T, roomID id.RoomID, content map[string]json.RawMessage) int {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"type": event.EventMessage.Type, "room_id": roomID, "content": content,
		"sender": strings.Repeat("u", maxUserIDLength), "origin_server_ts": int64(9999999999999),
	})
	if err != nil {
		t.Fatal(err)
	}
	return len(raw)
}

func TestCheckForwardSizeUnencrypted(t *testing.T) {
	roomID := id.RoomID("!room:x.org")
	limit := maxPDUSize - pduOverhead
	fits := limit - pduSize(t, roomID, forwardSizeContent(0))
	if err := checkForwardSize(false, roomID, event.EventMessage, forwardSizeContent(fits)); err != nil {
		t.Fatalf("content just within the limit: %v", err)
	}
	if err := checkForwardSize(false, roomID, event.EventMessage, forwardSizeContent(fits+1)); !errors.Is(err, ErrForwardTooLarge) {
		t.Fatalf("content just over the limit: err = %v, want ErrForwardTooLarge", err)
	}
}

func TestCheckForwardSizeEncrypted(t *testing.T) {
	roomID := id.RoomID("!room:x.org")
	// Base64 grows the ciphertext by a third, so content that fits in an
	// unencrypted room can be too large for an encrypted one.
	if err := checkForwardSize(false, roomID, event.EventMessage, forwardSizeContent(46000)); err != nil {
		t.Fatalf("unencrypted: %v", err)
	}
	if err := checkForwardSize(true, roomID, event.EventMessage, forwardSizeContent(46000)); !errors.Is(err, ErrForwardTooLarge) {
		t.Fatalf("encrypted: err = %v, want ErrForwardTooLarge", err)
	}
	if err := checkForwardSize(true, roomID, event.EventMessage, forwardSizeContent(44000)); err != nil {
		t.Fatalf("encrypted within the limit: %v", err)
	}
}

func TestMegolmContentSize(t *testing.T) {
	// 16 bytes pad to 32, giving 1+6+1+1+32+8+64 = 113 bytes, 151 in base64.
	if got := megolmContentSize(16); got != 151 {
		t.Fatalf("size = %d, want 151", got)
	}
	if got := megolmContentSize(1000); got <= 1000*4/3 {
		t.Fatalf("size = %d, want more than the base64 of the plaintext", got)
	}
}
