// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// roomNotificationPrefix starts the ID of a room's notification. Each room
// has one, which its newest message replaces, and a press opens the room,
// also when it starts the app.
const roomNotificationPrefix = "room:"

func roomNotificationID(roomID id.RoomID) string {
	return roomNotificationPrefix + string(roomID)
}

// OnNotification implements matrix.NotificationHandler.
func (a *App) OnNotification(n matrix.Notification) {
	a.postToRoot(func(cx *core.Scope) {
		prefs := a.prefs.Notifications
		if !prefs.Enabled || a.chatScroll.isChatFocused(cx, n.RoomID) {
			return
		}
		title, body := notificationText(n, prefs.ShowContent)
		_ = cx.ShowNotification(core.Notification{
			ID:     roomNotificationID(n.RoomID),
			Title:  title,
			Body:   body,
			Silent: !n.Sound || !prefs.Sound,
		}, nil)
	})
}

// OnNotificationsDismissed implements matrix.NotificationHandler.
func (a *App) OnNotificationsDismissed(roomID id.RoomID) {
	a.postToRoot(func(cx *core.Scope) { cx.CloseNotification(roomNotificationID(roomID)) })
}

func (a *App) closeRoomNotification(roomID id.RoomID) {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx != nil {
		cx.CloseNotification(roomNotificationID(roomID))
	}
}

// askNotificationPermission asks for the system permission once this run is
// logged in and synced, so the prompt comes with the chat behind it, unless
// the user turned notifications off here or the system already answered.
func (a *App) askNotificationPermission(cx *core.Scope) {
	asked := false
	cx.Effect(func() {
		_ = a.rev.Get()
		if asked || !a.notifyPrefs.Get().Enabled {
			return
		}
		var ready bool
		a.store.WithRLock(func(st *state.Store) {
			ready = st.Account.LoggedIn && st.Account.SyncStatus == "ok"
		})
		if !ready {
			return
		}
		asked = true
		cx.NotificationPermission(func(p core.NotificationPermission) {
			if p == core.NotificationsNotAsked {
				cx.RequestNotificationPermission(nil)
			}
		})
	})
}

func (a *App) handleNotificationPresses(cx *core.Scope) {
	cx.OnNotificationPress(func(notificationID string) {
		if rid, ok := strings.CutPrefix(notificationID, roomNotificationPrefix); ok {
			a.selectRoom(id.RoomID(rid))
		}
	})
}

func (a *App) postToRoot(fn func(cx *core.Scope)) {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx != nil {
		cx.Post(func() { fn(cx) })
	}
}

// notificationText is a notification's title and body: the room, then the
// message with its sender outside DMs, unless content is hidden.
func notificationText(n matrix.Notification, showContent bool) (title, body string) {
	title = n.RoomName
	if title == "" {
		title = string(n.RoomID)
	}
	switch {
	case !showContent:
		return title, "New message"
	case n.Encrypted:
		body = "Encrypted message"
	case n.Text == "":
		body = "New message"
	default:
		body = n.Text
	}
	if n.Sender != "" {
		body = n.Sender + ": " + body
	}
	return title, body
}

func (a *App) setNotificationPrefs(next config.NotificationPrefs) {
	a.prefs.Notifications = next
	a.notifyPrefs.Set(next)
	a.savePrefs()
}
