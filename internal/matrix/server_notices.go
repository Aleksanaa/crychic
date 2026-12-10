// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"net/http"

	"github.com/tidwall/gjson"
	"maunium.net/go/mautrix"

	"crychic/internal/state"
)

const msgTypeServerNotice = "m.server_notice"

var mCannotLeaveServerNoticeRoom = mautrix.RespError{
	ErrCode:    "M_CANNOT_LEAVE_SERVER_NOTICE_ROOM",
	StatusCode: http.StatusForbidden,
}

// parseServerNotice reads an m.server_notice message. Whether the room is the
// server notices room is decided at render time, because its tag can arrive
// after the event.
func parseServerNotice(raw []byte, msgType string) *state.ServerNotice {
	if msgType != msgTypeServerNotice {
		return nil
	}
	return &state.ServerNotice{
		Type:         gjson.GetBytes(raw, "server_notice_type").Str,
		AdminContact: gjson.GetBytes(raw, "admin_contact").Str,
		LimitType:    gjson.GetBytes(raw, "limit_type").Str,
	}
}

func classifyLeaveError(err error) error {
	if errors.Is(err, mCannotLeaveServerNoticeRoom) {
		return ErrCannotLeaveServerNoticeRoom
	}
	return err
}
