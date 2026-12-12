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
	"path/filepath"
	"slices"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func readPickleKey(path string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(raw) == 32 {
		return raw, nil
	}
	decoded, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("invalid pickle key: expected 32 raw bytes or 64 hexadecimal digits")
	}
	return decoded, nil
}

const pickleKeySecret = "matrix-pickle-key"

func loadOrCreatePickleKey(path string, secrets SecretStore) ([]byte, error) {
	if secrets != nil {
		var err error
		secrets, err = secretsForProfile(filepath.Dir(path), secrets)
		if err != nil {
			return nil, err
		}
		if value, ok, err := secrets.Get(pickleKeySecret); err != nil {
			return nil, fmt.Errorf("read pickle key from secure storage: %w", err)
		} else if ok {
			key, err := hex.DecodeString(strings.TrimSpace(value))
			if err != nil || len(key) != 32 {
				return nil, errors.New("invalid secure pickle key: expected 64 hexadecimal digits")
			}
			if legacy, err := readPickleKey(path); err == nil {
				if !slices.Equal(legacy, key) {
					return nil, errors.New("legacy and secure pickle keys differ")
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
					return nil, err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			return key, nil
		}
	}

	key, err := readPickleKey(path)
	if err == nil {
		if secrets != nil {
			if err := secrets.Set(pickleKeySecret, hex.EncodeToString(key)); err != nil {
				return nil, fmt.Errorf("migrate pickle key to secure storage: %w", err)
			}
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("remove migrated pickle key: %w", err)
			}
		}
		return key, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}

	if secrets != nil {
		info, err := os.Stat(filepath.Join(filepath.Dir(path), "matrix.db"))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		if err == nil && info.Size() > 0 {
			return nil, errors.New("secure pickle key is missing for existing local data")
		}
	}
	key = make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if secrets != nil {
		if err := secrets.Set(pickleKeySecret, hex.EncodeToString(key)); err != nil {
			return nil, fmt.Errorf("create pickle key in secure storage: %w", err)
		}
		return key, nil
	}
	created, err := publishNewFile(path, []byte(hex.EncodeToString(key)))
	if err != nil {
		return nil, err
	}
	if !created {
		return readPickleKey(path)
	}
	return key, nil
}

// Media returns the async MXC media & avatar manager.
func (s *Service) Media() *MediaManager {
	return s.media
}

// LoadLocal restores the local session before the startup page opens the workspace.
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
		deviceVerification := s.cachedDeviceVerification(ctx, acc.UserID)
		s.store.WithLock(func(st *state.Store) {
			if deviceVerification == state.DeviceVerified {
				st.Account.DeviceVerification = deviceVerification
				st.Account.HasCrossSigning = true
			}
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
	favs, rooms := s.store.RoomsForSpace(s.ActiveSpace())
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
	if s.store != nil {
		s.store.SetHomeHidesSpaceRooms(ps.Get().HomeHideSpaceRooms)
	}
	ps.Subscribe(func(p config.Preferences) {
		s.applyHomeHidesSpaceRooms(p.HomeHideSpaceRooms)
		s.refreshPresence()
		if p.DisableTypingNotifications {
			s.clearActiveTyping()
		}
	})
}

func (s *Service) applyHomeHidesSpaceRooms(hide bool) {
	if s.store == nil {
		return
	}
	var changed bool
	s.store.WithRLock(func(st *state.Store) { changed = st.HomeHidesSpaceRooms != hide })
	if changed {
		s.store.SetHomeHidesSpaceRooms(hide)
		s.notify()
	}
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

// SetMediaMemoryLimits bounds the in-memory media cache to maxItems
// entries and maxBytes bytes.
func (s *Service) SetMediaMemoryLimits(maxItems int, maxBytes int64) {
	if s == nil {
		return
	}
	s.Media().SetMemoryLimits(maxItems, maxBytes)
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
	s.loadURLPreviews(ctx)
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
	curSpace := s.activeSpace
	s.mu.Unlock()

	// Restore the last selected space if it still exists. No room is opened.
	firstSpace := curSpace
	s.store.WithRLock(func(st *state.Store) {
		if slices.ContainsFunc(st.Spaces, func(sp state.Space) bool { return sp.ID == prefSpace }) {
			firstSpace = prefSpace
		}
	})
	if firstSpace == "" {
		firstSpace = state.SpaceIDHome
	}
	s.mu.Lock()
	if s.activeSpace == "" {
		s.activeSpace = firstSpace
	}
	s.mu.Unlock()
	s.notify()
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
