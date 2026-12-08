// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func TestParseToDeviceVerificationRequest(t *testing.T) {
	raw := []byte(`{"transaction_id":"txn1","from_device":"PHONE","methods":["m.sas.v1"],"timestamp":1}`)
	evt, err := parseToDeviceEvent("@me:example.org", event.Type{Type: "m.key.verification.request"}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if evt.Type != event.ToDeviceVerificationRequest {
		t.Fatalf("type = %v, want to-device verification request", evt.Type)
	}
	req := evt.Content.AsVerificationRequest()
	if req.TransactionID != "txn1" || req.FromDevice != "PHONE" {
		t.Fatalf("parsed request = %+v", req)
	}
}

func TestVerificationCallbacksOnlyTouchShownTransaction(t *testing.T) {
	s := &Service{store: state.NewStore()}
	cb := (*verificationCallbacks)(s)
	ctx := context.Background()
	const shown, other = id.VerificationTransactionID("shown"), id.VerificationTransactionID("other")
	s.setVerification(state.Verification{TxnID: shown, Phase: state.VerificationWaiting})

	cb.ShowSAS(ctx, other, []rune{'🐶'}, []string{"Dog"}, nil)
	if v := s.currentVerification(); v.Phase != state.VerificationWaiting || len(v.Emojis) != 0 {
		t.Fatalf("unrelated transaction changed state: %+v", v)
	}

	cb.ShowSAS(ctx, shown, []rune{'🐶', '🔑'}, []string{"Dog", "Key"}, []int{1, 2, 3})
	v := s.currentVerification()
	if v.Phase != state.VerificationCompare || len(v.Emojis) != 2 || v.Emojis[1] != (state.SASEmoji{Emoji: "🔑", Description: "Key"}) {
		t.Fatalf("after ShowSAS: %+v", v)
	}

	cb.VerificationCancelled(ctx, shown, event.VerificationCancelCodeTimeout, "")
	if v := s.currentVerification(); v.Phase != state.VerificationCancelled || v.CancelKind != state.VerifyCancelTimeout {
		t.Fatalf("after timeout: %+v", v)
	}
}

func TestVerificationAcceptedElsewhereClearsState(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationIncoming, Incoming: true})
	(*verificationCallbacks)(s).VerificationCancelled(context.Background(), "t", event.VerificationCancelCodeAccepted, "")
	if v := s.currentVerification(); v.Phase != state.VerificationIdle {
		t.Fatalf("request accepted on another device should disappear, got %+v", v)
	}
}

func TestToDevicePollFilterExcludesAllRooms(t *testing.T) {
	var f mautrix.Filter
	if err := json.Unmarshal([]byte(toDevicePollFilter), &f); err != nil {
		t.Fatal(err)
	}
	if f.Room == nil || f.Room.Rooms == nil || len(f.Room.Rooms) != 0 {
		t.Fatalf("room filter must list no rooms: %+v", f.Room)
	}
	// Servers validate room IDs in the room filter and reject wildcards.
	if len(f.Room.NotRooms) != 0 {
		t.Fatalf("room filter must not use not_rooms: %v", f.Room.NotRooms)
	}
}

func TestCrossSigningSecretAcceptsUnpaddedBase64(t *testing.T) {
	key, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	other, err := olm.NewPKSigning()
	if err != nil {
		t.Fatal(err)
	}
	matches := matchesSigningKey(key.PublicKey())
	for name, secret := range map[string]string{
		"padded":   base64.StdEncoding.EncodeToString(key.Seed()),
		"unpadded": base64.RawStdEncoding.EncodeToString(key.Seed()),
	} {
		seed, err := decodeSecret(secret)
		if err != nil || !matches(seed) {
			t.Fatalf("%s seed for the published key was rejected: %v", name, err)
		}
	}
	if matchesSigningKey(other.PublicKey())(key.Seed()) {
		t.Fatal("seed for a different key was accepted")
	}
	if _, err := decodeSecret("not base64!"); err == nil {
		t.Fatal("malformed secret was accepted")
	}
}

func TestQRCodeScannedAsksForConfirmation(t *testing.T) {
	s := &Service{store: state.NewStore()}
	s.setVerification(state.Verification{TxnID: "t", Phase: state.VerificationShowQR, QRCode: []byte("MATRIX")})
	(*verificationCallbacks)(s).QRCodeScanned(context.Background(), "t")
	if v := s.currentVerification(); v.Phase != state.VerificationConfirmScan {
		t.Fatalf("after scan: %+v", v)
	}
}
