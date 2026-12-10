// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/config"
	"crychic/internal/state"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func loadOrCreatePickleKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil && len(raw) >= 32 {
		if decoded, err := hex.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(decoded) >= 32 {
			return decoded, nil
		}
		return raw[:32], nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// Media returns the async MXC media & avatar manager.
func (s *Service) Media() *MediaManager {
	return s.media
}

// LoadLocal performs fast, offline-only local database initialization before the
// first UI frame is drawn, so returning users open straight into their rooms
// without ever flashing the login screen.
func (s *Service) LoadLocal(ctx context.Context) error {
	if err := s.client.DB.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade client db: %w", err)
	}
	if err := s.client.CryptoStore.DB.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade crypto db: %w", err)
	}

	userID, err := s.client.DB.Account.GetFirstUserID(ctx)
	if err != nil {
		return fmt.Errorf("query stored account: %w", err)
	}
	if userID == "" {
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = true
			st.Account.LoggedIn = false
		})
		return nil
	}

	if err := s.client.Load(ctx, userID); err != nil {
		// hicli.Load fails inside loadPrivateKeys when the device was verified
		// by a client (e.g. Element X) that never shares m.cross_signing.master,
		// even though h.Account and h.Crypto are already loaded. Preload the
		// three stored secrets so Frame 1 opens straight into the workspace.
		if s.client.Account == nil || !s.hasLocalVerificationSecrets(ctx) {
			return fmt.Errorf("load account: %w", err)
		}
		s.preloadStoredCrossSigningSecrets(ctx)
		if s.client.Crypto.CrossSigningKeys == nil || s.client.KeyBackupKey == nil {
			return fmt.Errorf("load account: %w", err)
		}
	}

	// Populate account state immediately from local DB so frame 1 renders the workspace.
	if acc := s.client.Account; acc != nil {
		s.storeLocalAccount(acc)
		s.store.WithLock(func(st *state.Store) {
			// If we already have a sync token or local verification secrets, open straight into the workspace.
			st.Account.Verified = s.client.VerificationState.IsVerified || acc.NextBatch != "" || s.hasLocalVerificationSecrets(ctx)
		})
		s.loadInitialFromDB(ctx)
		s.prewarmVisibleAvatars(ctx)
	}
	return nil
}

// prewarmVisibleAvatars decodes already-cached account, space, visible room,
// and active room sender avatars from local cache.db into L1 RAM before frame 0 (zero network I/O).
func (s *Service) prewarmVisibleAvatars(ctx context.Context) {
	var mxcs []id.ContentURIString
	firstRoom := s.ActiveRoom()
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.AvatarMXC != "" {
			mxcs = append(mxcs, st.Account.AvatarMXC)
		}
		for _, sp := range st.Spaces {
			if sp.AvatarMXC != "" {
				mxcs = append(mxcs, sp.AvatarMXC)
			}
		}
	})
	if firstRoom != "" {
		if evts, err := s.client.GetRoomState(ctx, firstRoom, true, false, false); err == nil && len(evts) > 0 {
			s.ingestRoomState(firstRoom, evts)
		}
		s.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Timelines[firstRoom] {
				if m.SenderAvatarMXC != "" {
					mxcs = append(mxcs, m.SenderAvatarMXC)
				}
			}
		})
	}
	favs, rooms := s.store.RoomsForSpace(s.ActiveSpace(), false)
	for _, r := range favs {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	for _, r := range rooms {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	prewarmCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	s.media.PrewarmFromDisk(prewarmCtx, mxcs, 96)
}

// Start begins network operations (server version check, verification check, live sync).
func (s *Service) Start(ctx context.Context) error {
	s.seedInitialPresence()
	s.preloadStoredCrossSigningSecrets(ctx)
	if err := s.client.Start(ctx); err != nil {
		if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
			s.log.Warn().Err(err).Msg("Stored session token is no longer valid, logging out")
			return s.Logout(ctx)
		}
		if s.client.Account != nil && s.awaitingSecrets(ctx) {
			s.log.Info().Msg("Device is verified but its keys are missing, requesting them")
			go s.recoverMissingSecrets(context.WithoutCancel(ctx))
			return nil
		}
		s.log.Warn().Err(err).Msg("client start returned error (will retry when online)")
	}
	s.mu.Lock()
	loaded := s.initialLoaded
	s.mu.Unlock()
	if s.client.IsLoggedIn() {
		if !loaded {
			go s.loadInitialFromDB(ctx)
		}
		go s.fetchInitialPresence(ctx)
		go s.fetchServerCapabilities(ctx)
	}
	return nil
}

// SetPrefsStore attaches the shared runtime preferences store used for
// device-level notification policy, presence, and privacy settings. Call it before Start.
func (s *Service) SetPrefsStore(ps *config.PrefsStore) {
	s.prefs = ps
	s.seedInitialPresence()
	ps.Subscribe(func(p config.Preferences) {
		s.refreshPresence()
		if p.DisableTypingNotifications {
			s.clearActiveTyping()
		}
	})
}

// MediaCacheStats summarizes disk media cache usage.
type MediaCacheStats struct {
	MediaCount int64
	MediaBytes int64
}

// MediaCacheStats returns the current disk media cache entry count and size.
func (s *Service) MediaCacheStats(ctx context.Context) (MediaCacheStats, error) {
	if s == nil || s.cache == nil {
		return MediaCacheStats{}, nil
	}
	st, err := s.cache.Stats(ctx)
	if err != nil {
		return MediaCacheStats{}, err
	}
	return MediaCacheStats{MediaCount: st.MediaCount, MediaBytes: st.MediaBytes}, nil
}

// SetMediaCacheMaxBytes updates the disk media cache byte budget.
func (s *Service) SetMediaCacheMaxBytes(maxBytes int64) {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.SetMaxBytes(maxBytes)
}

// ClearMediaCache clears both the in-memory media cache and disk media cache.
func (s *Service) ClearMediaCache(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.media != nil {
		s.media.Clear()
	}
	if s.cache == nil {
		return nil
	}
	return s.cache.ClearMedia(ctx)
}

func (s *Service) loadInitialFromDB(ctx context.Context) {
	s.loadIgnoredUserList(ctx)
	// Local positions load first so synced read markers merge into them.
	s.loadReadPositions(ctx)
	for batch := range s.client.GetInitialSync(ctx, 64, 0) {
		s.applySyncComplete(batch)
	}
	s.loadInvitePermissionConfig(ctx)
	s.loadRecentEmoji(ctx)
	s.loadMediaPreviewConfig(ctx)
	s.loadRevealedMedia(ctx)
	go s.fetchServerCapabilities(ctx)
	s.mu.Lock()
	s.initialLoaded = true
	prefSpace := s.preferredSpace
	prefRoom := s.preferredRoom
	s.mu.Unlock()

	// Restore last selected space & room if still present, else fall back to most recent room.
	s.mu.Lock()
	curSpace := s.activeSpace
	curRoom := s.activeRoom
	s.mu.Unlock()

	var firstSpace, firstRoom id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		firstSpace = curSpace
		if slices.ContainsFunc(st.Spaces, func(sp state.Space) bool { return sp.ID == prefSpace }) {
			firstSpace = prefSpace
		}
		if firstSpace == "" {
			firstSpace = state.SpaceIDHome
		}
		firstRoom = curRoom
		if firstRoom == "" && prefRoom != "" {
			if r, ok := st.Rooms[prefRoom]; ok && !r.IsSpace {
				firstRoom = prefRoom
			}
		}
		if firstRoom == "" {
			for _, r := range st.Rooms {
				if !r.IsSpace {
					if firstRoom == "" || r.SortingTimestamp.After(st.Rooms[firstRoom].SortingTimestamp) {
						firstRoom = r.ID
					}
				}
			}
		}
	})
	s.mu.Lock()
	if s.activeSpace == "" {
		s.activeSpace = firstSpace
	}
	if s.activeRoom == "" && firstRoom != "" {
		s.activeRoom = firstRoom
	}
	s.mu.Unlock()
	s.notify()
	if firstRoom != "" {
		go s.EnsureRoomLoaded(ctx, firstRoom)
	}
}

// Stop gracefully flushes pending read positions, stops sync loops, and closes the database.
func (s *Service) Stop() {
	s.FlushReadPositions()
	s.flushRecentEmojiOnExit()
	s.stopToDevicePoll()
	if s.client != nil {
		s.publishOffline(context.Background())
		s.client.Stop()
	}
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
	}
}
