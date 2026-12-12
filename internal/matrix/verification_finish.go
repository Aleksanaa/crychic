// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/crypto/backup"
	"maunium.net/go/mautrix/crypto/olm"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	secretRequestTimeout    = time.Minute
	masterSecretGracePeriod = 3 * time.Second
)

// publicOnlySigningKey satisfies olm.PKSigning for the master cross-signing key
// when the verifying device (such as Element X) only shares self-signing,
// user-signing, and megolm backup secrets.
type publicOnlySigningKey struct {
	pub id.Ed25519
}

func (k publicOnlySigningKey) Seed() []byte          { return nil }
func (k publicOnlySigningKey) PublicKey() id.Ed25519 { return k.pub }
func (k publicOnlySigningKey) Sign([]byte) ([]byte, error) {
	return nil, errors.New("master private key not available on this device")
}
func (k publicOnlySigningKey) SignJSON(any) (string, error) {
	return "", errors.New("master private key not available on this device")
}

// finishSelfVerificationInto runs finishSelfVerification and reports the
// result on the verification txnID.
func (s *Service) finishSelfVerificationInto(txnID id.VerificationTransactionID) {
	err := s.finishSelfVerification(s.log.WithContext(context.Background()))
	s.updateVerification(txnID, func(v *state.Verification) {
		if err != nil {
			s.log.Err(err).Msg("Failed to finish self-verification")
			v.Phase = state.VerificationCancelled
			v.CancelKind = state.VerifyCancelKeyTransfer
			return
		}
		*v = state.Verification{}
	})
}

// awaitingSecrets reports whether another device has verified this one but
// its keys never arrived. hicli cannot start in that state: it trusts the
// device and then fails to load the missing keys.
func (s *Service) awaitingSecrets(ctx context.Context) bool {
	mach := s.client.Crypto
	pubkeys, err := mach.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return false
	}
	signed, err := s.client.CryptoStore.IsKeySignedBy(ctx, s.client.Account.UserID, mach.OwnIdentity().SigningKey, s.client.Account.UserID, pubkeys.SelfSigningKey)
	if err != nil || !signed {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := s.client.CryptoStore.GetSecret(ctx, name); err == nil && secret == "" {
			return true
		}
	}
	return false
}

// recoverMissingSecrets fetches the keys of a device that was verified before
// its keys arrived. The user's other devices already trust it, so no new
// verification is needed. On failure the login page offers to verify again.
func (s *Service) recoverMissingSecrets(ctx context.Context) {
	if s.currentVerification().Active() {
		return
	}
	defaultKeyID, _ := s.client.Crypto.SSSS.GetDefaultKeyID(ctx)
	s.client.VerificationState = jsoncmd.VerificationState{
		HasCrossSigning: true,
		HasSSSS:         defaultKeyID != "",
		StateChecked:    true,
	}
	s.storeLocalAccount(s.client.Account)
	chain := s.ownTrustChain(ctx, s.client, s.client.Account.UserID)
	s.store.WithLock(func(st *state.Store) {
		st.Account.Verified = false
		st.Account.TrustChain = chain
		st.Account.VerificationChecked = true
		st.Account.HasCrossSigning = true
		st.Account.HasSSSS = defaultKeyID != ""
	})
	s.setVerification(state.Verification{Phase: state.VerificationFinishing})
	// Other devices answer key requests over to-device messages.
	s.syncToDevicePollState()
	s.finishSelfVerificationInto("")
}

// finishSelfVerification fetches this device's keys from the user's other
// devices, then starts syncing.
func (s *Service) finishSelfVerification(ctx context.Context) error {
	mach := s.client.Crypto
	pubkeys, err := mach.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil {
		return fmt.Errorf("get own cross-signing public keys: %w", err)
	} else if pubkeys == nil {
		return errors.New("account has no cross-signing keys")
	}

	seeds, backupKeyBytes, err := s.requestSecrets(ctx, pubkeys)
	if err != nil {
		return err
	}
	if err = s.importCrossSigningSecrets(pubkeys, seeds, backupKeyBytes); err != nil {
		return fmt.Errorf("import cross-signing keys: %w", err)
	}
	// Signing locally means hicli's verification check below does not depend
	// on when the other device's signature for us reaches this device.
	if err = mach.SignOwnDevice(ctx, mach.OwnIdentity()); err != nil {
		return fmt.Errorf("sign own device: %w", err)
	}
	s.refreshOwnTrustChain(ctx, s.client, mach.Client.UserID)
	return s.startVerifiedSession(ctx)
}

func (s *Service) importCrossSigningSecrets(pubkeys *crypto.CrossSigningPublicKeysCache, seeds crypto.CrossSigningSeeds, backupKeyBytes []byte) error {
	mach := s.client.Crypto
	if len(seeds.MasterKey) > 0 {
		if err := mach.ImportCrossSigningKeys(seeds); err != nil {
			return err
		}
	} else {
		ssk, err := olm.NewPKSigningFromSeed(seeds.SelfSigningKey)
		if err != nil {
			return fmt.Errorf("decode self-signing key: %w", err)
		}
		usk, err := olm.NewPKSigningFromSeed(seeds.UserSigningKey)
		if err != nil {
			return fmt.Errorf("decode user-signing key: %w", err)
		}
		mach.CrossSigningKeys = &crypto.CrossSigningKeysCache{
			MasterKey:      publicOnlySigningKey{pub: pubkeys.MasterKey},
			SelfSigningKey: ssk,
			UserSigningKey: usk,
		}
	}
	if len(backupKeyBytes) > 0 {
		key, err := backup.MegolmBackupKeyFromBytes(backupKeyBytes)
		if err != nil {
			return fmt.Errorf("parse megolm backup key: %w", err)
		}
		s.client.KeyBackupKey = key
	}
	return nil
}

// hasLocalVerificationSecrets reports whether the three essential secrets
// needed for a verified session are already present in the local crypto store.
func (s *Service) hasLocalVerificationSecrets(ctx context.Context) bool {
	if s.client == nil || s.client.CryptoStore == nil {
		return false
	}
	for _, name := range []id.Secret{id.SecretXSSelfSigning, id.SecretXSUserSigning, id.SecretMegolmBackupV1} {
		if secret, err := s.client.CryptoStore.GetSecret(ctx, name); err != nil || secret == "" {
			return false
		}
	}
	return true
}

// preloadStoredCrossSigningSecrets loads self-signing, user-signing, and megolm
// backup secrets into hicli when the device was verified by a client that does
// not share m.cross_signing.master (so hicli.Start does not fail looking for it).
func (s *Service) preloadStoredCrossSigningSecrets(ctx context.Context) {
	if s.client == nil || s.client.Account == nil || s.client.Crypto == nil {
		return
	}
	if s.client.Crypto.CrossSigningKeys != nil && s.client.KeyBackupKey != nil {
		return
	}
	if master, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSMaster); err == nil && master != "" {
		// All four secrets are present; let hicli load them normally.
		return
	}
	sskRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSSelfSigning)
	if err != nil || sskRaw == "" {
		return
	}
	uskRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretXSUserSigning)
	if err != nil || uskRaw == "" {
		return
	}
	backupRaw, err := s.client.CryptoStore.GetSecret(ctx, id.SecretMegolmBackupV1)
	if err != nil || backupRaw == "" {
		return
	}
	ssk, err := decodeSecret(sskRaw)
	if err != nil {
		return
	}
	usk, err := decodeSecret(uskRaw)
	if err != nil {
		return
	}
	backupBytes, err := decodeSecret(backupRaw)
	if err != nil {
		return
	}
	pubkeys, err := s.client.Crypto.GetOwnCrossSigningPublicKeys(ctx)
	if err != nil || pubkeys == nil {
		return
	}
	if err := s.importCrossSigningSecrets(pubkeys, crypto.CrossSigningSeeds{
		SelfSigningKey: ssk,
		UserSigningKey: usk,
	}, backupBytes); err != nil {
		s.log.Warn().Err(err).Msg("Failed to preload stored cross-signing secrets")
	}
}

// wantedSecret is one secret to fetch from the user's other devices.
type wantedSecret struct {
	name  id.Secret
	valid func(data []byte) bool
	value []byte
}

// requestSecrets fetches the secrets hicli needs and stores them in the
// crypto store. m.cross_signing.master is requested opportunistically with a
// short grace period after the essential secrets arrive, because many modern
// Matrix clients never share the master private key.
func (s *Service) requestSecrets(ctx context.Context, pubkeys *crypto.CrossSigningPublicKeysCache) (crypto.CrossSigningSeeds, []byte, error) {
	master := &wantedSecret{name: id.SecretXSMaster, valid: matchesSigningKey(pubkeys.MasterKey)}
	selfSigning := &wantedSecret{name: id.SecretXSSelfSigning, valid: matchesSigningKey(pubkeys.SelfSigningKey)}
	userSigning := &wantedSecret{name: id.SecretXSUserSigning, valid: matchesSigningKey(pubkeys.UserSigningKey)}
	megolmBackup := &wantedSecret{name: id.SecretMegolmBackupV1, valid: isMegolmBackupKey}
	required := []*wantedSecret{selfSigning, userSigning, megolmBackup}

	masterCtx, cancelMaster := context.WithCancel(ctx)
	defer cancelMaster()
	masterDone := make(chan struct{})
	go func() {
		defer close(masterDone)
		_ = s.requestSecret(masterCtx, master)
	}()

	var wg sync.WaitGroup
	errs := make([]error, len(required))
	for i, ws := range required {
		wg.Go(func() { errs[i] = s.requestSecret(ctx, ws) })
	}
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		cancelMaster()
		<-masterDone
		return crypto.CrossSigningSeeds{}, nil, err
	}

	select {
	case <-masterDone:
	case <-time.After(masterSecretGracePeriod):
		cancelMaster()
		<-masterDone
	case <-ctx.Done():
		cancelMaster()
		<-masterDone
	}

	if len(master.value) == 0 {
		s.log.Info().Msg("Proceeding without m.cross_signing.master (not shared by verifying device)")
	}
	return crypto.CrossSigningSeeds{
		MasterKey:      master.value,
		SelfSigningKey: selfSigning.value,
		UserSigningKey: userSigning.value,
	}, megolmBackup.value, nil
}

func (s *Service) requestSecret(ctx context.Context, ws *wantedSecret) error {
	log := s.log.With().Stringer("secret", ws.name).Logger()
	err := s.client.Crypto.GetOrRequestSecret(ctx, ws.name, func(secret string) (bool, error) {
		data, err := decodeSecret(secret)
		if err != nil || !ws.valid(data) {
			log.Warn().Msg("Ignoring secret that does not match the account's keys")
			return false, nil
		}
		ws.value = data
		return true, nil
	}, secretRequestTimeout)
	if err != nil {
		return fmt.Errorf("request secret %s: %w", ws.name, err)
	}
	// Other clients may send the secret unpadded; hicli reads it as padded base64.
	if err = s.client.CryptoStore.PutSecret(ctx, ws.name, base64.StdEncoding.EncodeToString(ws.value)); err != nil {
		return fmt.Errorf("store secret %s: %w", ws.name, err)
	}
	log.Info().Msg("Received secret")
	return nil
}

// decodeSecret decodes base64 with or without padding.
func decodeSecret(secret string) ([]byte, error) {
	return base64.RawStdEncoding.DecodeString(strings.TrimRight(secret, "="))
}

func matchesSigningKey(want id.Ed25519) func(seed []byte) bool {
	return func(seed []byte) bool {
		key, err := olm.NewPKSigningFromSeed(seed)
		return err == nil && key.PublicKey() == want
	}
}

func isMegolmBackupKey(data []byte) bool {
	_, err := backup.MegolmBackupKeyFromBytes(data)
	return err == nil
}

// startVerifiedSession re-runs hicli's startup, which loads the keys and
// starts syncing.
func (s *Service) startVerifiedSession(ctx context.Context) error {
	s.stopToDevicePoll()
	if err := s.discardUnverifiedSyncToken(ctx); err != nil {
		s.syncToDevicePollState()
		return err
	}
	if err := s.client.Start(ctx); err != nil {
		s.syncToDevicePollState()
		return fmt.Errorf("restart session: %w", err)
	}
	if !s.client.VerificationState.IsVerified {
		s.syncToDevicePollState()
		return errors.New("device still unverified after loading secrets")
	}
	if s.onSessionReload != nil {
		go s.onSessionReload(context.Background())
	}
	return nil
}

// discardUnverifiedSyncToken forces the next sync to be a full one. A token
// saved while unverified comes from a sync without rooms.
func (s *Service) discardUnverifiedSyncToken(ctx context.Context) error {
	acc := s.client.Account
	if acc == nil || acc.NextBatch == "" || s.client.VerificationState.IsVerified || s.client.IsSyncing() {
		return nil
	}
	s.log.Info().Msg("Discarding sync token saved while unverified")
	if err := s.client.DB.Account.PutNextBatch(ctx, acc.UserID, ""); err != nil {
		return fmt.Errorf("clear sync token: %w", err)
	}
	acc.NextBatch = ""
	return nil
}
