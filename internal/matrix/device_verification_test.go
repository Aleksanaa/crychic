// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"testing"

	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestOwnTrustChainOfflineAndAfterKeyRotation(t *testing.T) {
	service, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Stop)
	ctx := t.Context()
	if err := service.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	const userID id.UserID = "@alice:example.org"
	cryptoStore := service.client.CryptoStore
	cryptoStore.AccountID = userID.String()
	if err := service.client.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	read := func() state.MatrixTrustChain {
		t.Helper()
		chain, err := readOwnTrustChain(ctx, service.client, userID)
		if err != nil {
			t.Fatal(err)
		}
		return chain
	}
	key := func(seed byte) id.Ed25519 {
		private := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{seed}, ed25519.SeedSize))
		return id.Ed25519(base64.RawStdEncoding.EncodeToString(private.Public().(ed25519.PublicKey)))
	}
	put := func(usage id.CrossSigningUsage, key id.Ed25519) {
		t.Helper()
		if err := cryptoStore.PutCrossSigningKey(ctx, userID, usage, key); err != nil {
			t.Fatal(err)
		}
	}
	sign := func(signer, subject id.Ed25519) {
		t.Helper()
		if err := cryptoStore.PutSignature(ctx, userID, subject, userID, signer, "test-signature"); err != nil {
			t.Fatal(err)
		}
	}
	device := service.client.Crypto.GetAccount().SigningKey()
	master, selfSigning, rotated := key(1), key(2), key(3)
	if chain := read(); !chain.Loaded || chain.DeviceKey != device || chain.DeviceSignature != state.SignatureUnknown || chain.DeviceTrust() != id.TrustStateUnset {
		t.Fatalf("without cross-signing: %+v", chain)
	}
	put(id.XSUsageMaster, master)
	put(id.XSUsageSelfSigning, selfSigning)
	sign(selfSigning, device)
	if chain := read(); chain.SelfSigningSignature != state.SignatureMissing || chain.DeviceSignature != state.SignatureValid || chain.DeviceTrust() != id.TrustStateUnset {
		t.Fatalf("device signed but chain incomplete: %+v", chain)
	}
	sign(master, selfSigning)
	if chain := read(); chain.DeviceTrust() != id.TrustStateCrossSignedTOFU {
		t.Fatalf("first-seen key without a device signature on it: %+v", chain)
	}
	sign(device, master)
	if chain := read(); chain.SelfSigningSignature != state.SignatureValid || chain.DeviceTrust() != id.TrustStateCrossSignedVerified {
		t.Fatalf("valid chain: %+v", chain)
	}
	put(id.XSUsageMaster, rotated)
	sign(rotated, selfSigning)
	if chain := read(); !chain.MasterKeyChanged() || chain.FirstMasterKey != master || chain.MasterKeyDeviceSignature != state.SignatureMissing || chain.DeviceTrust() != id.TrustStateCrossSignedUntrusted {
		t.Fatalf("rotated master key pending confirmation: %+v", chain)
	}
	sign(device, rotated)
	if chain := read(); chain.MasterKeyDeviceSignature != state.SignatureValid || chain.DeviceTrust() != id.TrustStateCrossSignedVerified {
		t.Fatalf("new master key signed by this device: %+v", chain)
	}
}
