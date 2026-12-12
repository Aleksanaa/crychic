// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/ed25519"
	"fmt"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func (s *Service) ownTrustChain(ctx context.Context, client *hicli.HiClient, userID id.UserID) state.MatrixTrustChain {
	chain, err := readOwnTrustChain(ctx, client, userID)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to read Matrix trust chain")
	}
	return chain
}

func readOwnTrustChain(ctx context.Context, client *hicli.HiClient, userID id.UserID) (state.MatrixTrustChain, error) {
	if client == nil || userID == "" {
		return state.MatrixTrustChain{}, nil
	}
	account := client.Crypto.GetAccount()
	if account == nil {
		return state.MatrixTrustChain{}, nil
	}
	chain := state.MatrixTrustChain{DeviceKey: publicSigningKey(account.SigningKey())}
	store := client.CryptoStore
	err := store.DB.DoTxn(ctx, &dbutil.TxnOptions{ReadOnly: true}, func(ctx context.Context) error {
		keys, err := store.GetCrossSigningKeys(ctx, userID)
		if err != nil {
			return fmt.Errorf("read cross-signing keys: %w", err)
		}
		master := keys[id.XSUsageMaster]
		chain.MasterKey, chain.FirstMasterKey = publicSigningKey(master.Key), publicSigningKey(master.First)
		chain.SelfSigningKey = publicSigningKey(keys[id.XSUsageSelfSigning].Key)

		readLink := func(signer, subject id.Ed25519) (state.SignatureStatus, error) {
			if signer == "" || subject == "" {
				return state.SignatureUnknown, nil
			}
			valid, err := store.IsKeySignedBy(ctx, userID, subject, userID, signer)
			if err != nil {
				return state.SignatureUnknown, err
			}
			if valid {
				return state.SignatureValid, nil
			}
			return state.SignatureMissing, nil
		}
		if chain.SelfSigningSignature, err = readLink(chain.MasterKey, chain.SelfSigningKey); err != nil {
			return fmt.Errorf("read signature on self-signing key: %w", err)
		}
		if chain.DeviceSignature, err = readLink(chain.SelfSigningKey, chain.DeviceKey); err != nil {
			return fmt.Errorf("read signature on device key: %w", err)
		}
		if chain.MasterKeyDeviceSignature, err = readLink(chain.DeviceKey, chain.MasterKey); err != nil {
			return fmt.Errorf("read signature on master key: %w", err)
		}
		return nil
	})
	if err != nil {
		return state.MatrixTrustChain{DeviceKey: chain.DeviceKey}, err
	}
	chain.Loaded = true
	return chain, nil
}

func publicSigningKey(key id.Ed25519) id.Ed25519 {
	if len(key.Bytes()) == ed25519.PublicKeySize {
		return key
	}
	return ""
}

func (s *Service) refreshOwnTrustChain(ctx context.Context, client *hicli.HiClient, userID id.UserID) {
	chain, err := readOwnTrustChain(ctx, client, userID)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to refresh Matrix trust chain")
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		if !s.loggingOut.Load() && st.Account.UserID == userID &&
			st.Account.TrustChain.DeviceKey == chain.DeviceKey && st.Account.TrustChain != chain {
			st.Account.TrustChain = chain
			changed = true
		}
	})
	if changed {
		s.notify()
	}
}
