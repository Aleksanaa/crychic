// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

// Login authenticates with a Matrix homeserver using username + password.
func (s *Service) Login(ctx context.Context, homeserver, username, password string) error {
	hs := strings.TrimSpace(homeserver)
	if hs == "" && strings.HasPrefix(username, "@") {
		if _, domain, err := id.UserID(username).Parse(); err == nil && domain != "" {
			hs = domain
		}
	}
	if hs == "" {
		return errors.New("homeserver URL is required")
	}
	if !strings.HasPrefix(hs, "http://") && !strings.HasPrefix(hs, "https://") {
		if resp, err := mautrix.DiscoverClientAPI(ctx, hs); err == nil && resp != nil && resp.Homeserver.BaseURL != "" {
			hs = resp.Homeserver.BaseURL
		} else {
			hs = "https://" + hs
		}
	}

	if err := s.client.LoginPassword(ctx, hs, strings.TrimSpace(username), password); err != nil {
		return err
	}
	go s.loadInitialFromDB(context.Background())
	return nil
}

// Verify completes SSSS recovery key verification and starts sync.
func (s *Service) Verify(ctx context.Context, recoveryKey string) error {
	s.DismissVerification()
	s.stopToDevicePoll()
	if err := s.discardUnverifiedSyncToken(ctx); err != nil {
		s.syncToDevicePollState()
		return err
	}
	if err := s.client.Verify(ctx, strings.TrimSpace(recoveryKey)); err != nil {
		s.syncToDevicePollState()
		return err
	}
	go s.loadInitialFromDB(context.Background())
	return nil
}

// Logout clears the session, wipes all in-memory and disk databases/caches,
// reinitializes a clean Matrix client, and returns to the login screen.
func (s *Service) Logout(ctx context.Context) error {
	if !s.loggingOut.CompareAndSwap(false, true) {
		return nil
	}
	defer s.loggingOut.Store(false)
	s.discardPendingReadPositions()
	s.flushRecentEmojiOnExit()
	s.discardPendingRecentEmoji()
	s.stopToDevicePoll()
	if cli := s.client; cli != nil {
		s.publishOffline(ctx)
		cli.Stop()
		deleteDeviceNotificationSettings(ctx, cli, s.log)
		revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if cli.Account != nil && cli.Account.RefreshToken != "" {
			_ = cli.Client.OAuthRevokeToken(revokeCtx)
		} else if cli.Client != nil && cli.Client.AccessToken != "" {
			_, _ = cli.Client.Logout(revokeCtx)
		}
		cancel()
	}
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
		s.sqlDB = nil
	}
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn().Err(err).Str("path", p).Msg("Failed to remove matrix database file on logout")
		}
	}

	s.typingMu.Lock()
	s.typingRoom = ""
	s.typingUntil = time.Time{}
	s.typingMu.Unlock()

	s.mu.Lock()
	s.initialLoaded = false
	s.preferredSpace = ""
	s.preferredRoom = ""
	s.activeSpace = ""
	s.activeRoom = ""
	s.mu.Unlock()
	s.resetServerCapabilities()
	s.clearMemoryCaches()
	if err := s.ClearMediaCache(ctx); err != nil {
		s.log.Warn().Err(err).Msg("Failed to clear media cache on logout")
	}

	if err := s.openClient(ctx); err != nil {
		s.log.Error().Err(err).Msg("Failed to reinitialize matrix client after logout")
	} else {
		if err := s.client.CryptoStore.DB.Upgrade(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to upgrade fresh crypto db after logout")
		}
		if err := s.client.Start(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to start fresh client after logout")
		}
	}

	s.store.Clear()
	s.store.WithLock(func(st *state.Store) {
		st.Account = state.AccountState{Initialized: true}
		st.Verification = state.Verification{}
	})
	s.ignoredUsers.Store(nil)
	s.notify()
	return nil
}
