// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

var (
	ErrRoomNameRequired      = errors.New("room name is required")
	ErrRoomCreationUncertain = errors.New("room creation outcome is unknown")
)

// CreateRoomOptions describes a group room. Public controls joining permission.
type CreateRoomOptions struct {
	Name      string
	Topic     string
	Public    bool
	Encrypted bool
}

// CreateRoom returns the created room ID. Room metadata arrives through sync.
func (s *Service) CreateRoom(ctx context.Context, options CreateRoomOptions) (id.RoomID, error) {
	if strings.TrimSpace(options.Name) == "" {
		return "", ErrRoomNameRequired
	}
	if s == nil || s.client == nil || s.client.API == nil || s.client.Client == nil {
		return "", ErrClientUnavailable
	}
	request := &mautrix.ReqCreateRoom{
		Name:       strings.TrimSpace(options.Name),
		Topic:      strings.TrimSpace(options.Topic),
		Preset:     "private_chat",
		Visibility: "private",
	}
	if options.Public {
		request.Preset = "public_chat"
	}
	if options.Encrypted {
		stateKey := ""
		request.InitialState = []*event.Event{{
			Type:     event.StateEncryption,
			StateKey: &stateKey,
			Content:  event.Content{Parsed: &event.EncryptionEventContent{Algorithm: id.AlgorithmMegolmV1}},
		}}
	}
	response, err := s.client.API.CreateRoom(ctx, request)
	if err != nil {
		var httpError mautrix.HTTPError
		if errors.As(err, &httpError) && httpError.RespError != nil && httpError.Response != nil {
			status := httpError.Response.StatusCode
			if status >= 400 && status < 500 && status != http.StatusRequestTimeout {
				return "", err
			}
		}
		return "", errors.Join(ErrRoomCreationUncertain, err)
	}
	if response == nil || response.RoomID == "" {
		return "", ErrRoomCreationUncertain
	}
	return response.RoomID, nil
}
