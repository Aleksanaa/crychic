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
	TrustLabel  string
	Fingerprint string
}

// UserDeviceInfo summarizes an encryption device belonging to a Matrix user.
type UserDeviceInfo struct {
	DeviceID    id.DeviceID
	Name        string
	Fingerprint string
	Verified    bool
	TrustLabel  string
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
		return fmt.Errorf("client unavailable")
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
		return fmt.Errorf("client unavailable")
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
		return fmt.Errorf("client unavailable")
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

// GetOwnDevices lists the current account's devices merged with verification status.
func (s *Service) GetOwnDevices(ctx context.Context) ([]OwnDeviceInfo, error) {
	if s.client == nil || s.client.API == nil {
		return nil, fmt.Errorf("client unavailable")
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
	if resp.CurrentDevice != nil {
		encByID[resp.CurrentDevice.DeviceID] = resp.CurrentDevice
	}

	out := make([]OwnDeviceInfo, 0, len(resp.Devices))
	for _, d := range resp.Devices {
		info := OwnDeviceInfo{
			DeviceID:    d.DeviceID,
			DisplayName: strings.TrimSpace(d.DisplayName),
			LastSeenIP:  d.LastSeenIP,
			IsCurrent:   d.DeviceID == currentID,
			TrustLabel:  "Unverified",
		}
		if d.LastSeenTS > 0 {
			info.LastSeen = time.UnixMilli(d.LastSeenTS)
		}
		if info.DisplayName == "" {
			info.DisplayName = string(d.DeviceID)
		}
		if enc, ok := encByID[d.DeviceID]; ok && enc != nil {
			info.Fingerprint = enc.Fingerprint
			info.Verified, info.TrustLabel = formatTrustState(enc.Trust)
		}
		out = append(out, info)
	}

	// Put the current device first, then verified devices, then most recently seen.
	slices.SortFunc(out, func(a, b OwnDeviceInfo) int {
		if a.IsCurrent != b.IsCurrent {
			if a.IsCurrent {
				return -1
			}
			return 1
		}
		if a.Verified != b.Verified {
			if a.Verified {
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

// GetUserEncryptionInfo returns a user's cross-signing trust, master key, and device list.
func (s *Service) GetUserEncryptionInfo(ctx context.Context, userID id.UserID) (*UserEncryptionInfo, error) {
	if s.client == nil || s.client.API == nil || userID == "" {
		return nil, fmt.Errorf("client unavailable")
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
		return nil, fmt.Errorf("client unavailable")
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
		verified, label := formatTrustState(dev.Trust)
		info.Devices = append(info.Devices, UserDeviceInfo{
			DeviceID:    dev.DeviceID,
			Name:        name,
			Fingerprint: dev.Fingerprint,
			Verified:    verified,
			TrustLabel:  label,
		})
	}
	return info
}

func formatTrustState(t id.TrustState) (bool, string) {
	switch t {
	case id.TrustStateVerified:
		return true, "Verified"
	case id.TrustStateCrossSignedVerified:
		return true, "Verified"
	case id.TrustStateCrossSignedTOFU:
		return true, "Trusted (TOFU)"
	case id.TrustStateCrossSignedUntrusted:
		return false, "Key changed"
	case id.TrustStateBlacklisted:
		return false, "Blocked"
	default:
		return false, "Unverified"
	}
}
