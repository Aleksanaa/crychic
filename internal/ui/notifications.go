// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"maps"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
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

func roomOfNotification(notificationID string) (id.RoomID, bool) {
	rid, ok := strings.CutPrefix(notificationID, roomNotificationPrefix)
	return id.RoomID(rid), ok && rid != ""
}

const notificationActionMarkRead = "mark-read"

// AcceptsNotification implements matrix.NotificationHandler.
func (a *App) AcceptsNotification(roomID id.RoomID, highlight bool) bool {
	var override config.RoomNotifyOverride
	if rooms := a.notifyRooms.Load(); rooms != nil {
		override = (*rooms)[string(roomID)]
	}
	return acceptsNotification(override, highlight)
}

func acceptsNotification(override config.RoomNotifyOverride, highlight bool) bool {
	switch override {
	case config.RoomNotifyOff:
		return false
	case config.RoomNotifyMentions:
		return highlight
	default:
		return true
	}
}

// OnNotification implements matrix.NotificationHandler.
func (a *App) OnNotification(n matrix.Notification) {
	a.postToRoot(func(cx *core.Scope) {
		prefs := a.prefsStore.Get().Notifications
		if !prefs.Enabled {
			return
		}
		if n.IsInvite {
			if a.isInviteFocused(cx, n.RoomID) {
				return
			}
		} else if (a.selectedInvite == nil || a.selectedInvite.Get() == "") && a.chatView.isChatFocused(cx, n.RoomID) {
			return
		}
		title, body := notificationText(locales.For(cx), n, prefs.ShowContent)
		_ = cx.ShowNotification(core.Notification{
			ID:     roomNotificationID(n.RoomID),
			Title:  title,
			Body:   body,
			Silent: !n.Sound || !prefs.Sound,
			Actions: []core.NotificationAction{
				{ID: notificationActionMarkRead, Title: locales.NotifActionMarkRead(cx)},
			},
		}, nil)
	})
}

func (a *App) isInviteFocused(cx *core.Scope, roomID id.RoomID) bool {
	if roomID == "" || a.selectedInvite == nil || a.selectedInvite.Get() != roomID {
		return false
	}
	if a.isCompact() && a.mobilePane != nil && a.mobilePane.Get() != "chat" {
		return false
	}
	if cx != nil {
		env := cx.Env()
		if env.Lifecycle() != core.LifecycleActive || env.Minimized() {
			return false
		}
	}
	return true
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

// syncDeviceNotifications reconciles this device's notification switch with
// the account data other clients see, once per signed-in device: the account
// data wins where it exists, and is created from the switch where it does
// not, which tells other clients that they can switch it.
func (a *App) syncDeviceNotifications(cx *core.Scope) {
	var synced id.DeviceID
	cx.Effect(func() {
		_ = a.rev.Get()
		if a.matrix == nil {
			return
		}
		var ready bool
		var deviceID id.DeviceID
		a.store.WithRLock(func(st *state.Store) {
			ready = st.Account.LoggedIn && st.Account.SyncStatus == "ok"
			deviceID = st.Account.DeviceID
		})
		if !ready || deviceID == "" || deviceID == synced {
			return
		}
		synced = deviceID
		silenced, known := a.matrix.DeviceNotificationsSilenced(context.Background())
		if known {
			a.OnDeviceNotificationsSilenced(silenced)
			return
		}
		enabled := a.prefsStore.Get().Notifications.Enabled
		go func() { _ = a.matrix.SetDeviceNotificationsSilenced(context.Background(), !enabled) }()
	})
}

// OnDeviceNotificationsSilenced implements matrix.NotificationHandler.
func (a *App) OnDeviceNotificationsSilenced(silenced bool) {
	a.postToRoot(func(*core.Scope) {
		next := a.prefsStore.Get().Notifications
		if next.Enabled == !silenced {
			return
		}
		next.Enabled = !silenced
		a.setNotificationPrefs(next)
	})
}

// setNotificationsEnabled turns this device's notifications on or off and
// tells other clients.
func (a *App) setNotificationsEnabled(cx *core.Scope, enabled bool) {
	next := a.prefsStore.Get().Notifications
	next.Enabled = enabled
	a.setNotificationPrefs(next)
	if a.matrix == nil {
		return
	}
	go func() {
		if err := a.matrix.SetDeviceNotificationsSilenced(context.Background(), !enabled); err != nil {
			cx.Post(func() { a.showToast(locales.SettingsNotifSyncFailed(cx, formatMatrixError(locales.For(cx), err))) })
		}
	}()
}

func (a *App) handleNotificationPresses(cx *core.Scope) {
	cx.OnNotificationPress(func(notificationID string) {
		if w := desktop.MainWindow(cx); w != nil {
			w.Focus()
		}
		if roomID, ok := roomOfNotification(notificationID); ok {
			var inv state.Invite
			var isInvite bool
			a.store.WithRLock(func(st *state.Store) {
				inv, isInvite = st.Invites[roomID]
			})
			if isInvite {
				if !inv.IsSpace {
					targetSpace := state.SpaceIDHome
					if inv.IsDirect {
						targetSpace = state.SpaceIDDMs
					}
					if a.selectedSpace.Get() != targetSpace {
						a.selectSpace(targetSpace)
					}
				}
				a.selectInvite(roomID)
				return
			}
			a.selectRoom(roomID)
		}
	})
	cx.OnNotificationAction(func(r core.NotificationResponse) {
		rid, ok := roomOfNotification(r.NotificationID)
		if !ok || r.ActionID != notificationActionMarkRead || a.matrix == nil {
			return
		}
		go func() {
			if err := a.matrix.SetRoomMarkedUnread(context.Background(), rid, false); err != nil {
				cx.Post(func() { a.showToast(locales.NotifMarkReadFailed(cx, formatMatrixError(locales.For(cx), err))) })
			}
		}()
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
func notificationText(msgs locales.Messages, n matrix.Notification, showContent bool) (title, body string) {
	title = n.RoomName
	if title == "" {
		title = string(n.RoomID)
	}
	if n.IsInvite {
		switch {
		case !showContent:
			return title, msgs.NotifNewInvitation()
		case n.IsDM:
			return title, msgs.NotifInviteDirect()
		case n.IsSpace:
			if n.Sender != "" {
				return title, msgs.NotifInviteSpaceFrom(n.Sender)
			}
			return title, msgs.NotifInviteSpace()
		case n.Sender != "":
			return title, msgs.NotifInviteRoomFrom(n.Sender)
		default:
			return title, msgs.NotifInviteRoom()
		}
	}
	if !showContent {
		return title, msgs.NotifNewMessage()
	}
	sender := n.Sender
	text := n.Text
	if n.Preview.Kind != state.PreviewNone {
		sender, text = formatMessagePreview(msgs, n.Preview)
	}
	switch {
	case n.Encrypted:
		body = msgs.NotifEncryptedMessage()
	case text == "":
		body = msgs.NotifNewMessage()
	default:
		body = text
	}
	if sender != "" {
		body = msgs.NotifSenderMessage(sender, body)
	}
	return title, body
}

// setNotificationPrefs replaces this device's notification settings. Rooms
// is shared with the sync goroutine and must not be changed afterwards.
func (a *App) setNotificationPrefs(next config.NotificationPrefs) {
	snap := a.prefsStore.Save(func(p *config.Preferences) {
		p.Notifications = next
	})
	rooms := snap.Notifications.Rooms
	a.notifyRooms.Store(&rooms)
	a.notifyPrefs.Set(snap.Notifications)
}

func (a *App) roomNotifyOverride(roomID id.RoomID) config.RoomNotifyOverride {
	return a.notifyPrefs.Get().Rooms[string(roomID)]
}

func (a *App) setRoomNotifyOverride(roomID id.RoomID, override config.RoomNotifyOverride) {
	next := a.prefsStore.Get().Notifications
	rooms := maps.Clone(next.Rooms)
	if override == config.RoomNotifyFollow {
		delete(rooms, string(roomID))
	} else {
		if rooms == nil {
			rooms = make(map[string]config.RoomNotifyOverride)
		}
		rooms[string(roomID)] = override
	}
	if len(rooms) == 0 {
		rooms = nil
	}
	next.Rooms = rooms
	a.setNotificationPrefs(next)
	if override == config.RoomNotifyOff {
		a.closeRoomNotification(roomID)
	}
}

// displayNotifyLevel is the level the room list shows for a room: its
// shared level, narrowed by this device's override.
func (a *App) displayNotifyLevel(roomID id.RoomID, shared state.RoomNotifyLevel) state.RoomNotifyLevel {
	switch a.roomNotifyOverride(roomID) {
	case config.RoomNotifyOff:
		return state.RoomNotifyMute
	case config.RoomNotifyMentions:
		if shared != state.RoomNotifyMute {
			return state.RoomNotifyMentions
		}
	}
	return shared
}

// showBadge keeps the app's icon showing how many unread messages mention
// the user, while this device announces notifications, leaving out rooms
// it keeps off.
func (a *App) showBadge(cx *core.Scope) {
	shown := -1
	cx.Effect(func() {
		_ = a.rev.Get()
		prefs := a.notifyPrefs.Get()
		count := 0
		if prefs.Enabled {
			a.store.WithRLock(func(st *state.Store) {
				for roomID, r := range st.Rooms {
					if !r.IsSpace && prefs.Rooms[string(roomID)] != config.RoomNotifyOff {
						count += r.UnreadHighlights
					}
				}
			})
		}
		if count != shown {
			shown = count
			cx.SetBadge(count)
		}
	})
}
