// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"errors"
	"fmt"
	"net/http"

	"maunium.net/go/mautrix"
)

// Sentinel errors for common client-side failures that the UI localizes.
var (
	ErrClientUnavailable      = errors.New("client unavailable")
	ErrNoRoomSelected         = errors.New("no room selected")
	ErrCryptoStoreUnavailable = errors.New("encryption store unavailable")
	ErrAuthEnterHomeserver    = errors.New("enter a homeserver address")
	ErrAuthBrowserUnsupported = errors.New("homeserver does not support browser login")
	ErrAuthDeviceUnsupported  = errors.New("this homeserver does not support logging in with another device")
	ErrNotLoggedIn            = errors.New("not logged in")
	ErrVerifyInProgress       = errors.New("a verification is already in progress")
	ErrVerifyNoRequest        = errors.New("no verification request to accept")
	ErrVerifyNothingConfirm   = errors.New("nothing to confirm")
	ErrVerifyEmojiUnavailable = errors.New("emoji comparison is not available")
	ErrNotifyRulesNotLoaded   = errors.New("notification rules not loaded yet")
	ErrNotifyKeywordSlash     = errors.New("keywords cannot contain slashes")
	ErrReportUnsupported      = errors.New("this homeserver does not support this kind of report")
	ErrInviteBlocked          = errors.New("this user has blocked room invites")
	ErrInvalidTimeZone        = errors.New("invalid time zone")
	ErrTimeZoneUnsupported    = errors.New("this homeserver does not support profile time zones")
	ErrMediaTooLarge          = errors.New("file is larger than the media cache allows")
	ErrImageTooLarge          = errors.New("picture has too many pixels to show")
	ErrIgnoreSelf             = errors.New("you cannot ignore yourself")
	ErrDirectoryTimeout       = errors.New("the room directory did not respond")
	// ErrCannotLeaveServerNoticeRoom maps M_CANNOT_LEAVE_SERVER_NOTICE_ROOM.
	ErrCannotLeaveServerNoticeRoom = errors.New("the server notices room cannot be left")
	ErrJumpDateNoMessages          = errors.New("no messages found around this date")
	ErrJumpDateUnsupported         = errors.New("this homeserver does not support jumping to a date")
	// ErrCannotForward means a message is not one MSC4553 can forward: not
	// a message or sticker, still sending, redacted, undecryptable, or with
	// content invalid for its type.
	ErrCannotForward = errors.New("this message cannot be forwarded")
	// ErrForwardTooLarge means a forward would exceed the event size limit.
	ErrForwardTooLarge = errors.New("the forwarded message is too large to send")
)

// isEndpointUnsupported reports whether err means the homeserver does not
// implement the endpoint: M_UNRECOGNIZED, or a 404 without errcode from a
// reverse proxy or an old server. extraStatuses adds more bare statuses that
// mean the same thing for a particular endpoint.
func isEndpointUnsupported(err error, extraStatuses ...int) bool {
	if errors.Is(err, mautrix.MUnrecognized) {
		return true
	}
	var httpErr mautrix.HTTPError
	if !errors.As(err, &httpErr) || (httpErr.RespError != nil && httpErr.RespError.ErrCode != "") {
		return false
	}
	if httpErr.IsStatus(http.StatusNotFound) {
		return true
	}
	for _, status := range extraStatuses {
		if httpErr.IsStatus(status) {
			return true
		}
	}
	return false
}

// UploadTooLargeError reports a file over the upload size limit, detected
// before any bytes are sent.
type UploadTooLargeError struct {
	Size  int64
	Limit int64
}

func (e *UploadTooLargeError) Error() string {
	return fmt.Sprintf("file is %d bytes, over the %d byte upload limit", e.Size, e.Limit)
}

// AuthServerErrorKind classifies structured homeserver discovery errors.
type AuthServerErrorKind uint8

const (
	AuthServerUnreachable AuthServerErrorKind = iota + 1
	AuthServerNoLoginMethod
)

// AuthServerError wraps a homeserver-specific discovery failure with its server name.
type AuthServerError struct {
	Kind   AuthServerErrorKind
	Server string
	Err    error
}

func (e *AuthServerError) Error() string {
	switch e.Kind {
	case AuthServerUnreachable:
		if e.Err != nil {
			return fmt.Sprintf("could not reach %s: %v", e.Server, e.Err)
		}
		return fmt.Sprintf("could not reach %s", e.Server)
	case AuthServerNoLoginMethod:
		return fmt.Sprintf("%s does not advertise any supported login method", e.Server)
	default:
		if e.Err != nil {
			return e.Err.Error()
		}
		return e.Server
	}
}

func (e *AuthServerError) Unwrap() error { return e.Err }

// CommandErrorKind classifies structured slash-command errors.
type CommandErrorKind uint8

const (
	CmdErrUsage CommandErrorKind = iota + 1
	CmdErrUnknown
	CmdErrRawMsgJSON
)

// CommandError reports a slash command parsing or usage failure.
type CommandError struct {
	Kind CommandErrorKind
	Cmd  string
	Err  error
}

func (e *CommandError) Error() string {
	switch e.Kind {
	case CmdErrUsage:
		return fmt.Sprintf("usage: /%s", e.Cmd)
	case CmdErrUnknown:
		return fmt.Sprintf("unknown command /%s (use // to send a literal slash)", e.Cmd)
	case CmdErrRawMsgJSON:
		if e.Err != nil {
			return fmt.Sprintf("/rawmsg expects a JSON object: %v", e.Err)
		}
		return "/rawmsg expects a JSON object"
	default:
		if e.Err != nil {
			return e.Err.Error()
		}
		return e.Cmd
	}
}

func (e *CommandError) Unwrap() error { return e.Err }
