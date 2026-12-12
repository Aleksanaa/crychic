// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func (s *Service) deviceVerificationFromClientState(evt *jsoncmd.ClientState) state.DeviceVerificationStatus {
	if !evt.IsLoggedIn {
		return state.DeviceVerificationUnknown
	}
	if evt.IsVerified {
		return state.DeviceVerified
	}
	// A device signature can already be present while key backup or key transfer is pending.
	cached := s.cachedDeviceVerification(context.Background(), evt.UserID)
	if cached == state.DeviceVerified {
		return cached
	}
	if evt.VerificationState.StateChecked {
		if !evt.VerificationState.HasCrossSigning {
			return state.DeviceUnverified
		}
		return cached
	}
	return state.DeviceVerificationUnknown
}

func (s *Service) cachedDeviceVerification(ctx context.Context, userID id.UserID) state.DeviceVerificationStatus {
	if s.client == nil || s.client.Crypto.GetAccount() == nil {
		return state.DeviceVerificationUnknown
	}
	keys, err := s.client.CryptoStore.GetCrossSigningKeys(ctx, userID)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read local cross-signing keys")
		return state.DeviceVerificationUnknown
	}
	selfSigning := keys[id.XSUsageSelfSigning].Key
	if selfSigning == "" {
		return state.DeviceVerificationUnknown
	}
	verified, err := s.client.CryptoStore.IsKeySignedBy(ctx, userID, s.client.Crypto.GetAccount().SigningKey(), userID, selfSigning)
	if err != nil {
		s.log.Debug().Err(err).Msg("Failed to read local device signature")
		return state.DeviceVerificationUnknown
	}
	if verified {
		return state.DeviceVerified
	}
	return state.DeviceUnverified
}
