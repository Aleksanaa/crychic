// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"strings"

	"maunium.net/go/mautrix"
)

// mediaSession is the narrow slice of the authenticated Matrix session that
// MediaManager needs: the current homeserver base URL and access token for
// media downloads, and media upload. The token rotates at runtime, so
// Session must query it live rather than snapshot it at construction.
type mediaSession interface {
	Session() (baseURL, token string, ok bool)
	UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error)
}

// hicliSession adapts Service to mediaSession. A separate type (rather than
// methods on Service) keeps the session UploadMedia signature from colliding
// with Service.UploadMedia, which uploads a local file for a room.
type hicliSession struct {
	svc *Service
}

func (h *hicliSession) Session() (baseURL, token string, ok bool) {
	s := h.svc
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return "", "", false
	}
	cli := s.client.Client
	if cli.HomeserverURL == nil || cli.AccessToken == "" {
		return "", "", false
	}
	return strings.TrimRight(cli.HomeserverURL.String(), "/"), cli.AccessToken, true
}

func (h *hicliSession) UploadMedia(ctx context.Context, req *mautrix.ReqUploadMedia) (*mautrix.RespMediaUpload, error) {
	s := h.svc
	if s == nil || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return nil, ErrNotLoggedIn
	}
	return s.client.Client.UploadMedia(ctx, *req)
}
