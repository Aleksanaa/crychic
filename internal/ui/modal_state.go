// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/matrix"
	"crychic/internal/state"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"
)

// modalState holds the open state and targets of App dialogs.
type modalState struct {
	joinOpen          *core.Signal[bool]
	globalSearchOpen  *core.Signal[bool]
	globalSearchScope *core.Signal[globalSearchScope]
	joinTarget        *core.Signal[string]
	joinVia           joinVia
	settingsOpen      *core.Signal[bool]
	settingsTab       *core.Signal[string]
	downloadsOpen     *core.Signal[bool]
	deleteTarget      *core.Signal[*state.Message]
	forwardTarget     *core.Signal[*forwardRequest]
	leaveRoomTarget   *core.Signal[id.RoomID]
	blockInviteRoom   *core.Signal[id.RoomID]
	msgPropsData      *core.Signal[*matrix.MessageSource]
	sourceDoc         *core.Signal[*sourceDoc]
	// serverDetailsName is the remote server whose details are open.
	serverDetailsName *core.Signal[string]
	roomSourceTarget  *core.Signal[*roomSourceTarget]
	lightbox          *core.Signal[*lightboxTarget]
	detailsRoom       *core.Signal[id.RoomID]
	detailsData       *core.Signal[*matrix.RoomDetails]
	userDetailsID     *core.Signal[id.UserID]
	userDetailsData   *core.Signal[*matrix.UserDetails]
	saveEmojiTarget   *core.Signal[*saveEmojiTarget]
	pinnedOpen        *core.Signal[bool]
	inviteRoomTarget  *core.Signal[id.RoomID]
	modActionTarget   *core.Signal[*moderationTarget]
	bannedRoomTarget  *core.Signal[id.RoomID]
	reportTarget      *core.Signal[*reportTarget]
	roomKeysAction    *core.Signal[*roomKeysAction]
	ignoreTarget      *core.Signal[id.UserID]
	unignoringUser    *core.Signal[id.UserID]
}
