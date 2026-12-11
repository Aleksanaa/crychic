// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

const (
	// maxPDUSize is the largest event, in bytes of canonical JSON, that
	// servers accept.
	maxPDUSize = 65536
	// pduOverhead is room left for the fields servers add to an event:
	// auth and prev events, hashes, signatures and unsigned data.
	pduOverhead = 4096
	// maxUserIDLength bounds the sender a server adds.
	maxUserIDLength = 255
	// megolmEnvelope bounds the fields of an m.room.encrypted event's
	// content other than its ciphertext: algorithm, sender key, session ID
	// and device ID.
	megolmEnvelope = 300
)

// checkForwardSize returns ErrForwardTooLarge unless an evtType event with
// content, sent to roomID, encrypted when encrypted is set, fits within the
// event size limit once the server has added its own fields. The estimate
// errs on the large side, since json.Marshal escapes more than is sent.
func checkForwardSize(encrypted bool, roomID id.RoomID, evtType event.Type, content map[string]json.RawMessage) error {
	raw, err := json.Marshal(content)
	if err != nil {
		return err
	}
	size := len(raw)
	if encrypted {
		size = megolmContentSize(len(`{"room_id":"","type":"","content":}`)+len(roomID)+len(evtType.Type)+size) + megolmEnvelope
		evtType = event.EventEncrypted
	}
	size += len(`{"type":"","room_id":"","sender":"","origin_server_ts":9999999999999,"content":}`) +
		len(evtType.Type) + len(roomID) + maxUserIDLength
	if size > maxPDUSize-pduOverhead {
		return ErrForwardTooLarge
	}
	return nil
}

// megolmContentSize is the length of the base64 ciphertext Megolm makes of
// plaintext bytes: a version byte, the message index, the AES-CBC padded
// ciphertext with its field tag and length, an 8-byte MAC and a 64-byte
// signature.
func megolmContentSize(plaintext int) int {
	const (
		version  = 1
		index    = 1 + 5 // field tag and varint
		mac      = 8
		sig      = 64
		cbcBlock = 16
	)
	cipher := (plaintext/cbcBlock + 1) * cbcBlock
	message := version + index + 1 + varintLen(cipher) + cipher + mac + sig
	return (message*4 + 2) / 3
}

// varintLen is the length of n as a protobuf varint.
func varintLen(n int) int {
	l := 1
	for n >= 0x80 {
		n >>= 7
		l++
	}
	return l
}
