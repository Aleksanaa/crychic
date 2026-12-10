// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"time"

	"maunium.net/go/mautrix/id"
)

const typingTimeout = 15 * time.Second

// SetTyping updates the user's typing status in roomID.
func (s *Service) SetTyping(ctx context.Context, roomID id.RoomID, typing bool) {
	if s == nil || roomID == "" || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	if s.prefs.Get().DisableTypingNotifications {
		return
	}
	var dur time.Duration
	s.typingMu.Lock()
	if typing {
		dur = typingTimeout
		s.typingRoom = roomID
		s.typingUntil = time.Now().Add(typingTimeout)
	} else if s.typingRoom == roomID {
		s.typingRoom = ""
		s.typingUntil = time.Time{}
	}
	s.typingMu.Unlock()
	go func() {
		_ = s.client.SetTyping(ctx, roomID, dur)
	}()
}

// clearActiveTyping sends a single stop-typing notification if this client
// recently advertised typing in a room, then clears local tracking.
func (s *Service) clearActiveTyping() {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	s.typingMu.Lock()
	roomID := s.typingRoom
	active := roomID != "" && time.Now().Before(s.typingUntil)
	s.typingRoom = ""
	s.typingUntil = time.Time{}
	s.typingMu.Unlock()
	if !active {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = s.client.SetTyping(ctx, roomID, 0)
	}()
}
