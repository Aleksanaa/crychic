// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// reportRequest always sends "reason": the room and user report endpoints
// require the key even when blank, and mautrix.ReqReport omits it when empty.
type reportRequest struct {
	Reason string `json:"reason"`
}

// ReportEvent reports eventID in roomID to the homeserver administrators.
func (s *Service) ReportEvent(ctx context.Context, roomID id.RoomID, eventID id.EventID, reason string) error {
	if roomID == "" || eventID == "" {
		return ErrClientUnavailable
	}
	return s.report(ctx, reason, "rooms", roomID, "report", eventID)
}

// ReportRoom reports roomID to the homeserver administrators (MSC4151).
func (s *Service) ReportRoom(ctx context.Context, roomID id.RoomID, reason string) error {
	if roomID == "" {
		return ErrClientUnavailable
	}
	return s.report(ctx, reason, "rooms", roomID, "report")
}

// ReportUser reports userID to the homeserver administrators (MSC4260).
func (s *Service) ReportUser(ctx context.Context, userID id.UserID, reason string) error {
	if userID == "" {
		return ErrClientUnavailable
	}
	return s.report(ctx, reason, "users", userID, "report")
}

func (s *Service) report(ctx context.Context, reason string, path ...any) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	cli := s.client.Client
	_, err := cli.MakeRequest(ctx, http.MethodPost, cli.BuildClientURL(append([]any{"v3"}, path...)...), &reportRequest{Reason: strings.TrimSpace(reason)}, nil)
	return classifyReportError(err)
}

// classifyReportError maps an endpoint the homeserver does not implement to
// ErrReportUnsupported. A 404 with M_NOT_FOUND means the target is missing and
// passes through unchanged.
func classifyReportError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, mautrix.MUnrecognized) {
		return ErrReportUnsupported
	}
	var httpErr mautrix.HTTPError
	if errors.As(err, &httpErr) && httpErr.IsStatus(http.StatusNotFound) && (httpErr.RespError == nil || httpErr.RespError.ErrCode == "") {
		return ErrReportUnsupported
	}
	return err
}
