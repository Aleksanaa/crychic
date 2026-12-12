// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"

	"fmt"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"

	"crychic/internal/state"
)

const (
	// keyBackupType is the stable MSC4287 event: {"enabled": bool}.
	keyBackupType = "m.key_backup"
	// keyBackupDisabledType is the unstable form Element clients read and
	// write, with the sense reversed: {"disabled": bool}.
	keyBackupDisabledType = "m.org.matrix.custom.backup_disabled"

	keyBackupEnabledKey  = "enabled"
	keyBackupDisabledKey = "disabled"
)

var (
	accountDataKeyBackup = event.Type{
		Type:  keyBackupType,
		Class: event.AccountDataEventType,
	}
	accountDataKeyBackupDisabled = event.Type{
		Type:  keyBackupDisabledType,
		Class: event.AccountDataEventType,
	}
)

// keyBackupPrefs holds the choice each event records. The stable event wins;
// the unstable one only fills in when the stable one is unset.
type keyBackupPrefs struct {
	stable   state.KeyBackupPreference
	unstable state.KeyBackupPreference
}

func (p keyBackupPrefs) resolve() state.KeyBackupPreference {
	if p.stable != state.KeyBackupUnset {
		return p.stable
	}
	return p.unstable
}

// parseKeyBackupFlag reads the boolean at key. As MSC4287 requires, a missing
// event, a missing key, or a value that is not a boolean records no choice.
// invert maps true to off, for the unstable event.
func parseKeyBackupFlag(raw []byte, key string, invert bool) state.KeyBackupPreference {
	var obj map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &obj) != nil {
		return state.KeyBackupUnset
	}
	rawFlag, ok := obj[key]
	if !ok {
		return state.KeyBackupUnset
	}
	var flag bool
	if json.Unmarshal(rawFlag, &flag) != nil || string(rawFlag) == "null" {
		return state.KeyBackupUnset
	}
	if flag != invert {
		return state.KeyBackupOn
	}
	return state.KeyBackupOff
}

func parseKeyBackup(raw []byte) state.KeyBackupPreference {
	return parseKeyBackupFlag(raw, keyBackupEnabledKey, false)
}

func parseKeyBackupDisabled(raw []byte) state.KeyBackupPreference {
	return parseKeyBackupFlag(raw, keyBackupDisabledKey, true)
}

// buildKeyBackupFlag sets key to value, keeping every other field of the
// existing content.
func buildKeyBackupFlag(existing []byte, key string, value bool) map[string]json.RawMessage {
	content := make(map[string]json.RawMessage)
	if len(existing) > 0 {
		if err := json.Unmarshal(existing, &content); err != nil || content == nil {
			content = make(map[string]json.RawMessage)
		}
	}
	raw, _ := json.Marshal(value)
	content[key] = raw
	return content
}

func (p *keyBackupPrefs) set(typ event.Type, raw []byte) {
	switch typ {
	case accountDataKeyBackup:
		p.stable = parseKeyBackup(raw)
	case accountDataKeyBackupDisabled:
		p.unstable = parseKeyBackupDisabled(raw)
	}
}

// The caller holds the store lock, which guards s.keyBackupPrefs.
func (s *Service) setKeyBackupPrefLocked(st *state.Store, typ event.Type, raw []byte) {
	s.keyBackupPrefs.set(typ, raw)
	st.Account.KeyBackup = s.keyBackupPrefs.resolve()
}

// applyKeyBackupPrefLocked takes key backup choices from a sync batch. The
// choice is only recorded here; it never changes what this device does.
func (s *Service) applyKeyBackupPrefLocked(st *state.Store, accountData map[event.Type]*database.AccountData) {
	for _, typ := range []event.Type{accountDataKeyBackup, accountDataKeyBackupDisabled} {
		ad, ok := accountData[typ]
		if !ok {
			continue
		}
		var raw []byte
		if ad != nil {
			raw = ad.Content
		}
		s.setKeyBackupPrefLocked(st, typ, raw)
	}
}

func readKeyBackupPrefs(ctx context.Context, client *hicli.HiClient) (keyBackupPrefs, error) {
	var prefs keyBackupPrefs
	for _, typ := range []event.Type{accountDataKeyBackup, accountDataKeyBackupDisabled} {
		ad, err := client.DB.AccountData.GetGlobal(ctx, client.Account.UserID, typ)
		if err != nil {
			return keyBackupPrefs{}, fmt.Errorf("read %s from local DB: %w", typ.Type, err)
		}
		if ad != nil {
			prefs.set(typ, ad.Content)
		}
	}
	return prefs, nil
}

func (s *Service) loadKeyBackupPref(ctx context.Context) {
	if s.client == nil || s.client.DB == nil || s.client.Account == nil || s.client.Account.UserID == "" {
		return
	}
	prefs, err := readKeyBackupPrefs(ctx, s.client)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to load key backup choice")
		return
	}
	s.store.WithLock(func(st *state.Store) {
		s.keyBackupPrefs = prefs
		st.Account.KeyBackup = prefs.resolve()
	})
}

// The request queue starts before the first sync. Keep uploads paused until
// that sync has refreshed the account data, including any changes made offline.
type keyBackupUploadSyncer struct {
	mautrix.Syncer
	client *hicli.HiClient
	ready  bool
}

func (s *keyBackupUploadSyncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	if err := s.Syncer.ProcessResponse(ctx, resp, since); err != nil {
		return err
	}
	if s.ready {
		return nil
	}
	prefs, err := readKeyBackupPrefs(ctx, s.client)
	if err != nil {
		s.client.Log.Warn().Err(err).Msg("Key backup uploads remain paused until the account choice can be read")
		return nil
	}
	s.client.SetKeyBackupUploadEnabled(prefs.resolve() != state.KeyBackupOff)
	s.ready = true
	return nil
}

// SetKeyBackupPref records the user's key backup choice for the account
// (MSC4287), in the stable event and in the unstable one Element clients
// still read. It changes nothing about what this device backs up.
func (s *Service) SetKeyBackupPref(ctx context.Context, enabled bool) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	s.keyBackupPrefMu.Lock()
	defer s.keyBackupPrefMu.Unlock()

	var stable, unstable map[string]json.RawMessage
	stableErr := s.updateAccountData(ctx, keyBackupType, func(existing json.RawMessage) (any, bool, error) {
		stable = buildKeyBackupFlag(existing, keyBackupEnabledKey, enabled)
		return stable, true, nil
	})
	unstableErr := s.updateAccountData(ctx, keyBackupDisabledType, func(existing json.RawMessage) (any, bool, error) {
		unstable = buildKeyBackupFlag(existing, keyBackupDisabledKey, !enabled)
		return unstable, true, nil
	})
	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			if stableErr == nil {
				raw, _ := json.Marshal(stable)
				s.setKeyBackupPrefLocked(st, accountDataKeyBackup, raw)
			}
			if unstableErr == nil {
				raw, _ := json.Marshal(unstable)
				s.setKeyBackupPrefLocked(st, accountDataKeyBackupDisabled, raw)
			}
		})
	}
	s.notify()
	return errors.Join(stableErr, unstableErr)
}
