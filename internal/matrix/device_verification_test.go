// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

func TestDeviceVerificationFollowsOwnSignature(t *testing.T) {
	service, err := NewService(config.Dirs{Data: t.TempDir()}, zerolog.Nop(), state.NewStore(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(service.Stop)
	ctx := context.Background()
	if err := service.LoadLocal(ctx); err != nil {
		t.Fatal(err)
	}
	const userID id.UserID = "@alice:example.org"
	const selfSigning id.Ed25519 = "self-signing-test-key"
	cryptoStore := service.client.CryptoStore
	cryptoStore.AccountID = userID.String()
	if err := service.client.Crypto.Load(ctx); err != nil {
		t.Fatal(err)
	}
	if err := cryptoStore.PutCrossSigningKey(ctx, userID, id.XSUsageSelfSigning, selfSigning); err != nil {
		t.Fatal(err)
	}
	account := &jsoncmd.ClientState{IsLoggedIn: true, UserID: userID}
	if got := service.deviceVerificationFromClientState(account); got != state.DeviceVerificationUnknown {
		t.Fatalf("before verification check: got %v", got)
	}
	account.VerificationState = jsoncmd.VerificationState{StateChecked: true, HasCrossSigning: true}
	if got := service.deviceVerificationFromClientState(account); got != state.DeviceUnverified {
		t.Fatalf("unsigned device: got %v", got)
	}
	key := service.client.Crypto.GetAccount().SigningKey()
	if err := cryptoStore.PutSignature(ctx, userID, key, userID, selfSigning, "test-signature"); err != nil {
		t.Fatal(err)
	}
	if got := service.deviceVerificationFromClientState(account); got != state.DeviceVerified {
		t.Fatalf("signed device with backup still pending: got %v", got)
	}
}
