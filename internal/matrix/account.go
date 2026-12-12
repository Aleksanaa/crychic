// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// OwnDeviceInfo summarizes one of the current account's Matrix devices.
type OwnDeviceInfo struct {
	DeviceID    id.DeviceID
	DisplayName string
	LastSeenIP  string
	LastSeen    time.Time
	IsCurrent   bool
	Verified    bool
	TrustState  id.TrustState
	Fingerprint string
}

// UserDeviceInfo summarizes an encryption device belonging to a Matrix user.
type UserDeviceInfo struct {
	DeviceID    id.DeviceID
	Name        string
	Fingerprint string
	Verified    bool
	TrustState  id.TrustState
}

// UserEncryptionInfo summarizes a user's cross-signing, TOFU, and device verification status.
type UserEncryptionInfo struct {
	DevicesTracked bool
	MasterKey      string
	FirstMasterKey string
	UserTrusted    bool
	KeyChanged     bool
	Devices        []UserDeviceInfo
	Errors         []string
}

// SetOwnDisplayName updates the current account's global Matrix display name.
func (s *Service) SetOwnDisplayName(ctx context.Context, name string) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	trimmed := strings.TrimSpace(name)
	if err := s.client.Client.SetDisplayName(ctx, trimmed); err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		if trimmed != "" {
			st.Account.DisplayName = trimmed
		} else {
			st.Account.DisplayName = string(st.Account.UserID)
		}
	})
	s.notify()
	return nil
}

// SetOwnAvatar uploads an image file and sets it as the current account's Matrix avatar.
func (s *Service) SetOwnAvatar(ctx context.Context, filePath, filename, mimeHint string) error {
	if s.client == nil || s.client.Client == nil || s.media == nil {
		return ErrClientUnavailable
	}
	uploaded, err := s.media.UploadMedia(ctx, filePath, filename, mimeHint, false, nil)
	if err != nil {
		return fmt.Errorf("upload avatar: %w", err)
	}
	parsed, err := uploaded.MXC.Parse()
	if err != nil {
		return fmt.Errorf("parse uploaded avatar URI: %w", err)
	}
	if err := s.client.Client.SetAvatarURL(ctx, parsed); err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.AvatarMXC = uploaded.MXC
	})
	s.notify()
	return nil
}

// ClearOwnAvatar removes the current account's Matrix avatar.
func (s *Service) ClearOwnAvatar(ctx context.Context) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	if err := s.client.Client.SetAvatarURL(ctx, id.ContentURI{}); err != nil {
		return err
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.AvatarMXC = ""
	})
	s.notify()
	return nil
}

// GetOwnTimeZone fetches the current account's m.tz profile field from the
// homeserver, refreshing the local cache and state store.
func (s *Service) GetOwnTimeZone(ctx context.Context) (string, error) {
	if s == nil || s.client == nil || s.client.Client == nil {
		return "", ErrClientUnavailable
	}
	uid := s.ownUserID()
	if uid == "" {
		return "", ErrNotLoggedIn
	}
	return s.fetchUserTimeZone(ctx, uid)
}

// SetOwnTimeZone sets or clears the current account's m.tz profile field
// (MSC4175 / Matrix v1.16). Passing an empty or whitespace-only string removes
// the field via DELETE /profile/{userId}/m.tz.
func (s *Service) SetOwnTimeZone(ctx context.Context, tz string) error {
	if s == nil || s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	if s.client.Client.UserID == "" {
		return ErrNotLoggedIn
	}
	trimmed := strings.TrimSpace(tz)
	if trimmed == "" {
		if err := s.client.Client.DeleteProfileField(ctx, profileFieldTimeZone); err != nil {
			return classifyTimeZoneError(err)
		}
	} else {
		if _, ok := ParseTimeZone(trimmed); !ok {
			return ErrInvalidTimeZone
		}
		if err := s.client.Client.SetProfileField(ctx, profileFieldTimeZone, trimmed); err != nil {
			return classifyTimeZoneError(err)
		}
	}
	if uid := s.ownUserID(); uid != "" {
		s.storeCachedUserTimeZone(uid, trimmed)
	}
	if s.store != nil {
		s.store.WithLock(func(st *state.Store) {
			st.Account.TimeZone = trimmed
		})
	}
	s.notify()
	return nil
}

// GetOwnDevices lists the current account's devices merged with verification status.
func (s *Service) GetOwnDevices(ctx context.Context) ([]OwnDeviceInfo, error) {
	if s.client == nil || s.client.API == nil {
		return nil, ErrClientUnavailable
	}
	resp, err := s.client.API.GetOwnDevices(ctx)
	if err != nil {
		return nil, err
	}
	currentID := id.DeviceID("")
	if resp.CurrentDevice != nil {
		currentID = resp.CurrentDevice.DeviceID
	} else if s.client.Account != nil {
		currentID = s.client.Account.DeviceID
	}

	encByID := make(map[id.DeviceID]*jsoncmd.ProfileDevice)
	if resp.Encryption != nil {
		for _, dev := range resp.Encryption.Devices {
			if dev != nil {
				encByID[dev.DeviceID] = dev
			}
		}
	}
	currentTrust := id.TrustStateUnknownDevice
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.DeviceID == currentID {
			currentTrust = st.Account.TrustChain.DeviceTrust()
		}
	})

	out := make([]OwnDeviceInfo, 0, len(resp.Devices))
	for _, d := range resp.Devices {
		info := OwnDeviceInfo{
			DeviceID:    d.DeviceID,
			DisplayName: strings.TrimSpace(d.DisplayName),
			LastSeenIP:  d.LastSeenIP,
			IsCurrent:   d.DeviceID == currentID,
			TrustState:  id.TrustStateUnset,
		}
		if d.LastSeenTS > 0 {
			info.LastSeen = time.UnixMilli(d.LastSeenTS)
		}
		if info.DisplayName == "" {
			info.DisplayName = string(d.DeviceID)
		}
		if info.IsCurrent {
			info.TrustState = currentTrust
			info.Verified = isTrustedState(currentTrust)
			if resp.CurrentDevice != nil {
				info.Fingerprint = resp.CurrentDevice.Fingerprint
			}
		} else if enc := encByID[d.DeviceID]; enc != nil {
			info.Fingerprint = enc.Fingerprint
			info.TrustState = enc.Trust
			info.Verified = isTrustedState(enc.Trust)
		}
		out = append(out, info)
	}

	// Put the current device first, then the most recently seen.
	slices.SortFunc(out, func(a, b OwnDeviceInfo) int {
		if a.IsCurrent != b.IsCurrent {
			if a.IsCurrent {
				return -1
			}
			return 1
		}
		if !a.LastSeen.Equal(b.LastSeen) {
			if a.LastSeen.After(b.LastSeen) {
				return -1
			}
			return 1
		}
		return strings.Compare(string(a.DeviceID), string(b.DeviceID))
	})
	return out, nil
}

// RenameOwnDevice sets the display name of one of the current account's devices.
func (s *Service) RenameOwnDevice(ctx context.Context, deviceID id.DeviceID, name string) error {
	if s.client == nil || s.client.Client == nil {
		return ErrClientUnavailable
	}
	return s.client.Client.SetDeviceInfo(ctx, deviceID, &mautrix.ReqDeviceInfo{DisplayName: strings.TrimSpace(name)})
}

// GetUserEncryptionInfo returns a user's cross-signing trust, master key, and device list.
func (s *Service) GetUserEncryptionInfo(ctx context.Context, userID id.UserID) (*UserEncryptionInfo, error) {
	if s.client == nil || s.client.API == nil || userID == "" {
		return nil, ErrClientUnavailable
	}
	resp, err := s.client.API.GetProfileEncryptionInfo(ctx, &jsoncmd.GetProfileParams{UserID: userID})
	if err != nil {
		return nil, err
	}
	return convertProfileEncryptionInfo(resp), nil
}

// ResetUserMasterKeyTOFU accepts a user's updated master cross-signing key.
func (s *Service) ResetUserMasterKeyTOFU(ctx context.Context, userID id.UserID, masterKey string) (*UserEncryptionInfo, error) {
	if s.client == nil || s.client.API == nil || userID == "" || masterKey == "" {
		return nil, ErrClientUnavailable
	}
	resp, err := s.client.API.ResetMasterKeyTOFU(ctx, &jsoncmd.ResetMasterKeyTOFUParams{
		UserID:    userID,
		MasterKey: masterKey,
	})
	if err != nil {
		return nil, err
	}
	return convertProfileEncryptionInfo(resp), nil
}

func convertProfileEncryptionInfo(resp *jsoncmd.ProfileEncryptionInfo) *UserEncryptionInfo {
	if resp == nil {
		return nil
	}
	info := &UserEncryptionInfo{
		DevicesTracked: resp.DevicesTracked,
		MasterKey:      resp.MasterKey,
		FirstMasterKey: resp.FirstMasterKey,
		UserTrusted:    resp.UserTrusted,
		KeyChanged:     resp.MasterKey != "" && resp.FirstMasterKey != "" && resp.MasterKey != resp.FirstMasterKey,
		Errors:         resp.Errors,
	}
	for _, dev := range resp.Devices {
		if dev == nil {
			continue
		}
		name := strings.TrimSpace(dev.Name)
		if name == "" {
			name = string(dev.DeviceID)
		}
		info.Devices = append(info.Devices, UserDeviceInfo{
			DeviceID:    dev.DeviceID,
			Name:        name,
			Fingerprint: dev.Fingerprint,
			Verified:    isTrustedState(dev.Trust),
			TrustState:  dev.Trust,
		})
	}
	return info
}

func isTrustedState(t id.TrustState) bool {
	switch t {
	case id.TrustStateVerified, id.TrustStateCrossSignedVerified, id.TrustStateCrossSignedTOFU:
		return true
	default:
		return false
	}
}
