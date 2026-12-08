// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"sync"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"maunium.net/go/mautrix/pushrules"

	"crychic/internal/state"
)

// notificationDecryptWait is how long a notification for a message that is
// still encrypted waits for its keys before it shows without its text.
const notificationDecryptWait = 5 * time.Second

// Notification is the newest message in a room that the account's push rules
// ask this device to announce. Text is empty when the message has nothing to
// preview; Encrypted tells that it could not be decrypted in time.
type Notification struct {
	RoomID    id.RoomID
	RoomName  string
	IsDM      bool
	IsSpace   bool
	IsInvite  bool
	Sender    string
	Text      string
	Preview   state.MessagePreview
	Encrypted bool
	Sound     bool
}

// NotificationHandler receives notifications from sync, on background goroutines.
type NotificationHandler interface {
	// AcceptsNotification reports whether this device announces a message
	// in roomID; highlight tells that the message mentions the user.
	AcceptsNotification(roomID id.RoomID, highlight bool) bool
	OnNotification(Notification)
	OnNotificationsDismissed(roomID id.RoomID)
	// OnDeviceNotificationsSilenced tells that the account data, which other
	// clients can change, now silences this device's notifications or not.
	OnDeviceNotificationsSilenced(silenced bool)
}

// SetNotificationHandler sets where notifications go. Call it before Start.
func (s *Service) SetNotificationHandler(h NotificationHandler) {
	s.notifications.handler = h
}

// dispatchNotifications announces the newest notification this device
// accepts in each room of evt, playing a sound if any accepted one asks for
// it, and dismisses those of rooms that were read.
func (s *Service) dispatchNotifications(evt *jsoncmd.SyncComplete, addedInvites []state.Invite, removedInvites []id.RoomID) {
	handler := s.notifications.handler
	if handler == nil {
		return
	}
	for _, roomID := range removedInvites {
		s.notifications.dismiss(roomID)
	}
	if len(addedInvites) > 0 && !evt.ClearState && !evt.Catchup && evt.Since != nil && *evt.Since != "" {
		var rs *pushrules.PushRuleset
		if s.client != nil {
			rs = s.client.PushRules.Load()
		}
		if notify, sound := inviteNotifyAction(rs); notify {
			for _, inv := range addedInvites {
				s.notifications.show(Notification{
					RoomID:   inv.RoomID,
					RoomName: inv.Name,
					IsDM:     inv.IsDirect,
					IsSpace:  inv.IsSpace,
					IsInvite: true,
					Sender:   inv.InviterName,
					Sound:    sound,
				})
			}
		}
	}
	for roomID, sr := range evt.Rooms {
		if sr == nil {
			continue
		}
		if sr.DismissNotifications {
			s.notifications.dismiss(roomID)
			continue
		}
		var newest *jsoncmd.SyncNotification
		sound := false
		for _, sn := range sr.Notifications {
			if sn == nil || sn.Event == nil || !handler.AcceptsNotification(roomID, sn.Highlight) {
				continue
			}
			newest = sn
			sound = sound || sn.Sound
		}
		if newest == nil {
			continue
		}
		n := s.buildNotification(roomID, newest.Event)
		n.Sound = sound
		if n.Encrypted {
			s.notifications.hold(newest.RowID, n)
		} else {
			s.notifications.show(n)
		}
	}
}

// releaseDecryptedNotifications shows held notifications whose messages were
// decrypted. One that turns out to have nothing to preview, such as an edit,
// is dropped.
func (s *Service) releaseDecryptedNotifications(roomID id.RoomID, evts []*database.Event) {
	for _, ev := range evts {
		if ev == nil {
			continue
		}
		s.notifications.release(roomID, ev.RowID, func(n *Notification) bool {
			built := s.buildNotification(roomID, ev)
			if built.Encrypted || (!built.Preview.HasContent() && built.Text == "") {
				return false
			}
			built.Sound = n.Sound
			*n = built
			return true
		})
	}
}

// inviteNotifyAction checks the account's push rules for .m.rule.master and
// .m.rule.invite_for_me. When push rules are absent it follows Matrix's default
// invite rule (notify with sound).
func inviteNotifyAction(rs *pushrules.PushRuleset) (notify, sound bool) {
	if rs == nil {
		return true, true
	}
	for _, rule := range rs.Override {
		if rule != nil && rule.RuleID == ".m.rule.master" && rule.Enabled {
			return false, false
		}
	}
	for _, rule := range rs.Underride {
		if rule != nil && rule.RuleID == ".m.rule.invite_for_me" {
			if !rule.Enabled {
				return false, false
			}
			should := rule.Actions.Should()
			return should.Notify, should.PlaySound
		}
	}
	return true, true
}

func (s *Service) buildNotification(roomID id.RoomID, ev *database.Event) Notification {
	n := Notification{RoomID: roomID}
	var self id.UserID
	s.store.WithRLock(func(st *state.Store) {
		if r := st.Rooms[roomID]; r != nil {
			n.RoomName = r.Name
			n.IsDM = r.DMUserID != ""
		}
		self = st.Account.UserID
	})
	msg := s.convertEvent(ev)
	if msg == nil {
		return n
	}
	if (ev.Type == event.EventEncrypted.Type && ev.DecryptedType == "") || msg.DecryptionError != "" {
		n.Encrypted = true
		if !n.IsDM {
			n.Sender = msg.SenderName
		}
		return n
	}
	n.Preview = BuildMessagePreview(msg, self, n.IsDM)
	return n
}

type pendingNotification struct {
	rowID database.EventRowID
	n     Notification
	timer *time.Timer
}

// notificationQueue holds back notifications for messages that are still
// encrypted. It keeps at most one per room, and any newer notification or a
// dismissal of the room drops it, so a late decryption never brings back an
// older message.
type notificationQueue struct {
	handler NotificationHandler
	wait    time.Duration

	mu      sync.Mutex
	pending map[id.RoomID]*pendingNotification
}

func newNotificationQueue() *notificationQueue {
	return &notificationQueue{wait: notificationDecryptWait, pending: make(map[id.RoomID]*pendingNotification)}
}

func (q *notificationQueue) show(n Notification) {
	q.mu.Lock()
	q.dropLocked(n.RoomID)
	q.mu.Unlock()
	if q.handler != nil {
		q.handler.OnNotification(n)
	}
}

func (q *notificationQueue) hold(rowID database.EventRowID, n Notification) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.dropLocked(n.RoomID)
	p := &pendingNotification{rowID: rowID, n: n}
	p.timer = time.AfterFunc(q.wait, func() { q.release(n.RoomID, rowID, nil) })
	q.pending[n.RoomID] = p
}

// release shows the notification held for rowID in roomID, if it is still
// held, after update edits it; update returning false drops it instead.
func (q *notificationQueue) release(roomID id.RoomID, rowID database.EventRowID, update func(*Notification) bool) {
	q.mu.Lock()
	p := q.pending[roomID]
	if p == nil || p.rowID != rowID {
		q.mu.Unlock()
		return
	}
	delete(q.pending, roomID)
	p.timer.Stop()
	q.mu.Unlock()
	n := p.n
	if update != nil && !update(&n) {
		return
	}
	if q.handler != nil {
		q.handler.OnNotification(n)
	}
}

func (q *notificationQueue) dismiss(roomID id.RoomID) {
	q.mu.Lock()
	q.dropLocked(roomID)
	q.mu.Unlock()
	if q.handler != nil {
		q.handler.OnNotificationsDismissed(roomID)
	}
}

func (q *notificationQueue) dropLocked(roomID id.RoomID) {
	if p := q.pending[roomID]; p != nil {
		p.timer.Stop()
		delete(q.pending, roomID)
	}
}
