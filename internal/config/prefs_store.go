// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package config

import (
	"sync"
)

// AcceptsNotification reports whether a device-level room override allows a
// notification for a message; highlight indicates a mention.
func AcceptsNotification(override RoomNotifyOverride, highlight bool) bool {
	switch override {
	case RoomNotifyOff:
		return false
	case RoomNotifyMentions:
		return highlight
	default:
		return true
	}
}

// PrefsStore owns live Preferences with thread-safe reads, sequenced atomic
// persistence, and change subscriptions.
type PrefsStore struct {
	configDir string

	mu      sync.RWMutex
	prefs   Preferences
	seq     uint64
	nextSub uint64
	subs    map[uint64]func(Preferences)
	onErr   func(error)

	writeMu sync.Mutex
	written uint64
}

// NewPrefsStore initializes a preference store backed by configDir.
func NewPrefsStore(configDir string, initial Preferences) *PrefsStore {
	return &PrefsStore{
		configDir: configDir,
		prefs:     initial.Clone(),
		subs:      make(map[uint64]func(Preferences)),
	}
}

// SetErrorHandler registers a callback invoked when background persistence fails.
func (s *PrefsStore) SetErrorHandler(fn func(error)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onErr = fn
	s.mu.Unlock()
}

// Get returns a deep copy of the current preferences.
func (s *PrefsStore) Get() Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	s.mu.RLock()
	snap := s.prefs.Clone()
	s.mu.RUnlock()
	return snap
}

// Update mutates preferences in memory and notifies subscribers without
// scheduling a disk write (for high-frequency state such as window frames).
func (s *PrefsStore) Update(fn func(*Preferences)) Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	s.mu.Lock()
	if fn != nil {
		fn(&s.prefs)
	}
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	notifySubs(subs, snap)
	return snap
}

// Save mutates preferences, schedules a sequenced atomic write to disk, and
// notifies subscribers.
func (s *PrefsStore) Save(fn func(*Preferences)) Preferences {
	if s == nil {
		return DefaultPreferences()
	}
	s.mu.Lock()
	if fn != nil {
		fn(&s.prefs)
	}
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	go s.write(seq, snap)
	notifySubs(subs, snap)
	return snap
}

// Flush synchronously writes the latest preferences snapshot to disk.
func (s *PrefsStore) Flush() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	s.mu.Unlock()
	s.write(seq, snap)
}

// Subscribe registers fn to run on preference updates and returns an
// unsubscribe function.
func (s *PrefsStore) Subscribe(fn func(Preferences)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	s.mu.Lock()
	s.nextSub++
	id := s.nextSub
	s.subs[id] = fn
	s.mu.Unlock()
	return func() {
		s.mu.Lock()
		delete(s.subs, id)
		s.mu.Unlock()
	}
}

// AcceptsNotification reports whether this device announces a message in
// roomID under the stored per-room notification overrides.
func (s *PrefsStore) AcceptsNotification(roomID string, highlight bool) bool {
	if s == nil {
		return true
	}
	s.mu.RLock()
	var override RoomNotifyOverride
	if s.prefs.Notifications.Rooms != nil {
		override = s.prefs.Notifications.Rooms[roomID]
	}
	s.mu.RUnlock()
	return AcceptsNotification(override, highlight)
}

// SetNotificationsEnabled updates Notifications.Enabled and persists if it
// changed. It reports whether the value changed.
func (s *PrefsStore) SetNotificationsEnabled(enabled bool) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	if s.prefs.Notifications.Enabled == enabled {
		s.mu.Unlock()
		return false
	}
	s.prefs.Notifications.Enabled = enabled
	s.seq++
	seq := s.seq
	snap := s.prefs.Clone()
	subs := s.snapshotSubsLocked()
	s.mu.Unlock()
	go s.write(seq, snap)
	notifySubs(subs, snap)
	return true
}

func (s *PrefsStore) write(seq uint64, snap Preferences) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if seq <= s.written {
		return
	}
	s.written = seq
	if err := SavePreferences(s.configDir, snap); err != nil {
		s.mu.RLock()
		onErr := s.onErr
		s.mu.RUnlock()
		if onErr != nil {
			onErr(err)
		}
	}
}

func (s *PrefsStore) snapshotSubsLocked() []func(Preferences) {
	if len(s.subs) == 0 {
		return nil
	}
	out := make([]func(Preferences), 0, len(s.subs))
	for _, fn := range s.subs {
		out = append(out, fn)
	}
	return out
}

func notifySubs(subs []func(Preferences), snap Preferences) {
	for _, fn := range subs {
		fn(snap.Clone())
	}
}
