// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// JumpToDate opens a focused timeline at the first rendered message on or
// after local midnight of day (in day's location). When the room has nothing
// after that moment, it lands on the last message before the end of that day
// instead, so a day newer than the room's history still reaches its newest
// message. Returns the event ID the timeline is focused on.
func (s *Service) JumpToDate(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return "", ErrClientUnavailable
	}
	if !s.client.IsLoggedIn() {
		return "", ErrNotLoggedIn
	}
	if roomID == "" {
		return "", ErrNoRoomSelected
	}
	start := time.Date(day.Year(), day.Month(), day.Day(), 0, 0, 0, 0, day.Location())
	target, err := s.timestampToEvent(ctx, roomID, start, mautrix.DirectionForward)
	if errors.Is(err, ErrJumpDateNoMessages) {
		target, err = s.timestampToEvent(ctx, roomID, start.AddDate(0, 0, 1).Add(-time.Millisecond), mautrix.DirectionBackward)
	}
	if err != nil {
		return "", err
	}
	resolved, err := s.focusEvent(ctx, roomID, target, true)
	if errors.Is(err, errFocusTargetNotRendered) {
		return "", ErrJumpDateNoMessages
	}
	return resolved, err
}

func (s *Service) timestampToEvent(ctx context.Context, roomID id.RoomID, ts time.Time, dir mautrix.Direction) (id.EventID, error) {
	resp, err := s.client.Client.TimestampToEvent(ctx, roomID, ts, dir)
	if err != nil {
		return "", classifyJumpDateError(err)
	}
	if resp == nil || resp.EventID == "" {
		return "", ErrJumpDateNoMessages
	}
	return resp.EventID, nil
}

// classifyJumpDateError separates M_NOT_FOUND (no event in that direction)
// from an endpoint the homeserver does not implement (M_UNRECOGNIZED or a
// bare 404). Other homeserver errors pass through.
func classifyJumpDateError(err error) error {
	switch {
	case errors.Is(err, mautrix.MNotFound):
		return ErrJumpDateNoMessages
	case errors.Is(err, mautrix.MUnrecognized):
		return ErrJumpDateUnsupported
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusNotFound) && (httpErr.RespError == nil || httpErr.RespError.ErrCode == "") {
		return ErrJumpDateUnsupported
	}
	return err
}
