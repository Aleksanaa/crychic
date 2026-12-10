// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	mediaPreviewConfigType = "m.media_preview_config"
	mediaPreviewsKey       = "media_previews"
	inviteAvatarsKey       = "invite_avatars"
)

var accountDataMediaPreviewConfig = event.Type{
	Type:  mediaPreviewConfigType,
	Class: event.AccountDataEventType,
}

// parseMediaPreviewConfig reads one m.media_preview_config event. A property
// that is present with an unrecognised value parses as off, as Matrix v1.20
// requires, so later resolution only sees known values.
func parseMediaPreviewConfig(raw []byte) state.MediaPreviewConfig {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return state.MediaPreviewConfig{}
	}
	return state.MediaPreviewConfig{
		MediaPreviews: parseMediaPreviewValue(obj, mediaPreviewsKey, true),
		InviteAvatars: parseMediaPreviewValue(obj, inviteAvatarsKey, false),
	}
}

func parseMediaPreviewValue(obj map[string]json.RawMessage, key string, allowPrivate bool) state.MediaPreviewValue {
	raw, ok := obj[key]
	if !ok {
		return state.MediaPreviewUnset
	}
	var v string
	if json.Unmarshal(raw, &v) != nil {
		return state.MediaPreviewOff
	}
	switch state.MediaPreviewValue(v) {
	case state.MediaPreviewOn:
		return state.MediaPreviewOn
	case state.MediaPreviewPrivate:
		if allowPrivate {
			return state.MediaPreviewPrivate
		}
	}
	return state.MediaPreviewOff
}

// resolveMediaPreviewValue picks the room value, then the global value, then on.
func resolveMediaPreviewValue(room, global state.MediaPreviewValue) state.MediaPreviewValue {
	if room != state.MediaPreviewUnset {
		return room
	}
	if global != state.MediaPreviewUnset {
		return global
	}
	return state.MediaPreviewOn
}

// isPrivateJoinRule reports whether a room counts as private for media
// previews. A room without a known join rule counts as public.
func isPrivateJoinRule(rule event.JoinRule) bool {
	switch rule {
	case event.JoinRuleInvite, event.JoinRuleKnock, event.JoinRuleRestricted, event.JoinRuleKnockRestricted:
		return true
	}
	return false
}

func mediaPreviewsAllowed(v state.MediaPreviewValue, rule event.JoinRule) bool {
	switch v {
	case state.MediaPreviewOn:
		return true
	case state.MediaPreviewPrivate:
		return isPrivateJoinRule(rule)
	}
	return false
}

// buildMediaPreviewConfig sets or, for the unset value, removes key while
// keeping every other field of the existing content.
func buildMediaPreviewConfig(existing []byte, key string, v state.MediaPreviewValue) map[string]json.RawMessage {
	content := make(map[string]json.RawMessage)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]json.RawMessage)
		}
	}
	if v == state.MediaPreviewUnset {
		delete(content, key)
	} else {
		raw, _ := json.Marshal(string(v))
		content[key] = raw
	}
	return content
}

func applyMediaPreviewConfigLocked(st *state.Store, accountData map[event.Type]*database.AccountData) {
	ad, ok := accountData[accountDataMediaPreviewConfig]
	if !ok {
		return
	}
	var raw []byte
	if ad != nil {
		raw = ad.Content
	}
	st.Account.MediaPreview = parseMediaPreviewConfig(raw)
}

func (s *Service) loadMediaPreviewConfig(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	ad, err := s.client.DB.AccountData.GetGlobal(ctx, s.client.Account.UserID, accountDataMediaPreviewConfig)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read media preview config from local DB")
		return
	}
	var cfg state.MediaPreviewConfig
	if ad != nil {
		cfg = parseMediaPreviewConfig(ad.Content)
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.MediaPreview = cfg
	})
}

// setRoomMediaPreviewLocked records a room-level config from sync.
func (s *Service) setRoomMediaPreviewLocked(roomID id.RoomID, ad *database.AccountData) {
	var raw []byte
	if ad != nil {
		raw = ad.Content
	}
	if s.roomMediaPreview == nil {
		s.roomMediaPreview = make(map[id.RoomID]state.MediaPreviewConfig)
	}
	s.roomMediaPreview[roomID] = parseMediaPreviewConfig(raw)
}

// roomPreviewInputs returns the room-level config and the join rule of a
// joined room, reading the local database once for rooms sync has not
// reported yet.
func (s *Service) roomPreviewInputs(roomID id.RoomID) (state.MediaPreviewConfig, event.JoinRule) {
	s.mu.Lock()
	cfg, haveCfg := s.roomMediaPreview[roomID]
	rule, haveRule := s.joinRules[roomID]
	if !haveRule {
		rule, haveRule = s.roomJoinRules[roomID]
	}
	s.mu.Unlock()
	if haveCfg && haveRule {
		return cfg, rule
	}
	if s.client == nil || s.client.DB == nil || s.client.Account == nil {
		return cfg, rule
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if !haveCfg {
		ad, err := s.client.DB.AccountData.GetRoom(ctx, s.client.Account.UserID, roomID, accountDataMediaPreviewConfig)
		if err == nil {
			if ad != nil {
				cfg = parseMediaPreviewConfig(ad.Content)
			}
			s.mu.Lock()
			if _, ok := s.roomMediaPreview[roomID]; !ok {
				if s.roomMediaPreview == nil {
					s.roomMediaPreview = make(map[id.RoomID]state.MediaPreviewConfig)
				}
				s.roomMediaPreview[roomID] = cfg
			}
			s.mu.Unlock()
		}
	}
	if !haveRule {
		evt, err := s.client.DB.CurrentState.Get(ctx, roomID, event.StateJoinRules, "")
		if err == nil {
			if evt != nil {
				var c event.JoinRulesEventContent
				if json.Unmarshal(evt.Content, &c) == nil {
					rule = c.JoinRule
				}
			}
			s.mu.Lock()
			if _, ok := s.roomJoinRules[roomID]; !ok {
				if s.roomJoinRules == nil {
					s.roomJoinRules = make(map[id.RoomID]event.JoinRule)
				}
				s.roomJoinRules[roomID] = rule
			}
			s.mu.Unlock()
		}
	}
	return cfg, rule
}

func (s *Service) globalMediaPreview() state.MediaPreviewConfig {
	var cfg state.MediaPreviewConfig
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) { cfg = st.Account.MediaPreview })
	}
	return cfg
}

// ShouldShowMediaPreview reports whether media in a joined room may render
// and download without the user asking for it.
func (s *Service) ShouldShowMediaPreview(roomID id.RoomID) bool {
	room, rule := s.roomPreviewInputs(roomID)
	v := resolveMediaPreviewValue(room.MediaPreviews, s.globalMediaPreview().MediaPreviews)
	return mediaPreviewsAllowed(v, rule)
}

// ShouldShowInviteAvatars reports whether avatars of pending invites may
// render. Invited rooms have no room account data, so only the global
// config applies.
func (s *Service) ShouldShowInviteAvatars() bool {
	return resolveMediaPreviewValue(state.MediaPreviewUnset, s.globalMediaPreview().InviteAvatars) == state.MediaPreviewOn
}

// ShouldShowMedia reports whether one media event may render: either the
// user revealed it or the resolved config allows it.
func (s *Service) ShouldShowMedia(roomID id.RoomID, eventID id.EventID) bool {
	if eventID != "" {
		s.mu.Lock()
		_, revealed := s.revealedMedia[eventID]
		s.mu.Unlock()
		if revealed {
			return true
		}
	}
	return s.ShouldShowMediaPreview(roomID)
}

// RoomMediaPreview returns the room-level config as stored, unset fields included.
func (s *Service) RoomMediaPreview(roomID id.RoomID) state.MediaPreviewConfig {
	cfg, _ := s.roomPreviewInputs(roomID)
	return cfg
}

// RevealMedia shows one hidden media event and remembers the choice.
func (s *Service) RevealMedia(roomID id.RoomID, eventID id.EventID) {
	if eventID == "" {
		return
	}
	s.mu.Lock()
	if s.revealedMedia == nil {
		s.revealedMedia = make(map[id.EventID]struct{})
	}
	s.revealedMedia[eventID] = struct{}{}
	db := s.sqlDB
	s.mu.Unlock()
	s.notify()
	if db == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := saveRevealedMediaDB(ctx, db, roomID, eventID); err != nil {
			s.log.Warn().Err(err).Msg("Failed to save revealed media")
		}
	}()
}

// SetMediaPreviews writes media_previews to the global config.
func (s *Service) SetMediaPreviews(ctx context.Context, v state.MediaPreviewValue) error {
	return s.setGlobalMediaPreview(ctx, mediaPreviewsKey, v, func(cfg *state.MediaPreviewConfig) { cfg.MediaPreviews = v })
}

// SetInviteAvatars writes invite_avatars to the global config.
func (s *Service) SetInviteAvatars(ctx context.Context, v state.MediaPreviewValue) error {
	return s.setGlobalMediaPreview(ctx, inviteAvatarsKey, v, func(cfg *state.MediaPreviewConfig) { cfg.InviteAvatars = v })
}

func (s *Service) setGlobalMediaPreview(ctx context.Context, key string, v state.MediaPreviewValue, apply func(*state.MediaPreviewConfig)) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.mediaPreviewMu.Lock()
	defer s.mediaPreviewMu.Unlock()

	var existing json.RawMessage
	if err := s.client.Client.GetAccountData(ctx, mediaPreviewConfigType, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	if err := s.client.Client.SetAccountData(ctx, mediaPreviewConfigType, buildMediaPreviewConfig(existing, key, v)); err != nil {
		return err
	}
	if s.store != nil {
		s.store.WithLock(func(st *state.Store) { apply(&st.Account.MediaPreview) })
	}
	s.notify()
	return nil
}

// SetRoomMediaPreviews writes media_previews to the room-level config of
// roomID. The unset value removes the override so the global value applies.
func (s *Service) SetRoomMediaPreviews(ctx context.Context, roomID id.RoomID, v state.MediaPreviewValue) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.mediaPreviewMu.Lock()
	defer s.mediaPreviewMu.Unlock()

	var existing json.RawMessage
	if err := s.client.Client.GetRoomAccountData(ctx, roomID, mediaPreviewConfigType, &existing); err != nil && !errors.Is(err, mautrix.MNotFound) {
		return err
	}
	updated := buildMediaPreviewConfig(existing, mediaPreviewsKey, v)
	if err := s.client.Client.SetRoomAccountData(ctx, roomID, mediaPreviewConfigType, updated); err != nil {
		return err
	}
	raw, _ := json.Marshal(updated)
	s.mu.Lock()
	if s.roomMediaPreview == nil {
		s.roomMediaPreview = make(map[id.RoomID]state.MediaPreviewConfig)
	}
	s.roomMediaPreview[roomID] = parseMediaPreviewConfig(raw)
	s.mu.Unlock()
	s.notify()
	return nil
}

func ensureRevealedMediaSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return nil
	}
	_, err := db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS crychic_revealed_media (
			event_id    TEXT PRIMARY KEY,
			room_id     TEXT NOT NULL,
			revealed_at INTEGER NOT NULL
		);
	`)
	return err
}

func saveRevealedMediaDB(ctx context.Context, db *sql.DB, roomID id.RoomID, eventID id.EventID) error {
	_, err := db.ExecContext(ctx,
		`INSERT INTO crychic_revealed_media (event_id, room_id, revealed_at) VALUES (?, ?, ?)
		 ON CONFLICT(event_id) DO NOTHING`,
		string(eventID), string(roomID), time.Now().UnixMilli(),
	)
	return err
}

func loadRevealedMediaDB(ctx context.Context, db *sql.DB) (map[id.EventID]struct{}, error) {
	out := make(map[id.EventID]struct{})
	if db == nil {
		return out, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT event_id FROM crychic_revealed_media`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var evID string
		if err := rows.Scan(&evID); err != nil {
			return nil, err
		}
		out[id.EventID(evID)] = struct{}{}
	}
	return out, rows.Err()
}

func (s *Service) loadRevealedMedia(ctx context.Context) {
	revealed, err := loadRevealedMediaDB(ctx, s.sqlDB)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load revealed media")
		return
	}
	s.mu.Lock()
	s.revealedMedia = revealed
	s.mu.Unlock()
}
