// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// accountDataBuilder turns the server's current content (nil when the event
// does not exist) into the content to write. write false skips the write.
type accountDataBuilder func(existing json.RawMessage) (content any, write bool, err error)

// updateAccountData reads global account data from the server rather than
// the sync cache, so keys written by other clients are preserved.
func (s *Service) updateAccountData(ctx context.Context, typ string, build accountDataBuilder) error {
	cli := s.client.Client
	var existing json.RawMessage
	if err := cli.GetAccountData(ctx, typ, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	content, write, err := build(existing)
	if err != nil || !write {
		return err
	}
	return cli.SetAccountData(ctx, typ, content)
}

// updateRoomAccountData is updateAccountData for room account data.
func (s *Service) updateRoomAccountData(ctx context.Context, roomID id.RoomID, typ string, build accountDataBuilder) error {
	cli := s.client.Client
	var existing json.RawMessage
	if err := cli.GetRoomAccountData(ctx, roomID, typ, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	content, write, err := build(existing)
	if err != nil || !write {
		return err
	}
	return cli.SetRoomAccountData(ctx, roomID, typ, content)
}
