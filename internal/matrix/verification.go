// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/crypto/verificationhelper"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// toDevicePollFilter limits a /sync response to to-device events, device list
// changes and one-time key counts. Room IDs allow no wildcard, so an empty
// rooms list excludes all rooms; mautrix.RoomFilter would omit it.
const toDevicePollFilter = `{"presence":{"not_types":["*"]},"account_data":{"not_types":["*"]},"room":{"rooms":[]}}`

const (
	toDevicePollTimeout    = 30 * time.Second
	toDevicePollMaxBackoff = 30 * time.Second
)

// verifier owns the interactive verification helper and, while this device is
// unverified, the to-device poll that feeds it.
type verifier struct {
	helper *verificationhelper.VerificationHelper
	router *mautrix.DefaultSyncer

	pollMu     sync.Mutex
	pollCancel context.CancelFunc
	pollDone   chan struct{}
}

// initVerification creates the verification helper. It must run before any
// sync starts, because it briefly replaces the client's syncer.
func (s *Service) initVerification(ctx context.Context) error {
	v := &verifier{router: mautrix.NewDefaultSyncer()}
	v.helper = verificationhelper.NewVerificationHelper(s.client.Client, s.client.Crypto, nil, (*verificationCallbacks)(s), true, false, true)

	// The helper registers its handlers on client.Syncer, which hicli's syncer
	// does not support. Register them on a private router instead; hicli and the
	// to-device poll hand verification events to that router.
	syncer := s.client.Client.Syncer
	s.client.Client.Syncer = v.router
	err := v.helper.Init(ctx)
	s.client.Client.Syncer = syncer
	if err != nil {
		return fmt.Errorf("init verification helper: %w", err)
	}

	// Make hicli include unhandled to-device events in SyncComplete.
	s.client.ToDeviceInSync.Store(true)
	s.verifier = v
	return nil
}

func isVerificationEventType(t event.Type) bool {
	return strings.HasPrefix(t.Type, "m.key.verification.")
}

// routeToDevice passes one to-device verification event to the helper.
func (s *Service) routeToDevice(ctx context.Context, sender id.UserID, evtType event.Type, raw json.RawMessage) {
	if !isVerificationEventType(evtType) {
		return
	}
	evt, err := parseToDeviceEvent(sender, evtType, raw)
	if err != nil {
		s.log.Warn().Err(err).Str("event_type", evtType.Type).Msg("Dropping unparseable verification event")
		return
	}
	s.verifier.router.Dispatch(ctx, evt)
}

func parseToDeviceEvent(sender id.UserID, evtType event.Type, raw json.RawMessage) (*event.Event, error) {
	evtType.Class = event.ToDeviceEventType
	evt := &event.Event{
		Sender:  sender,
		Type:    evtType,
		Content: event.Content{VeryRaw: raw},
	}
	if err := evt.Content.ParseRaw(evtType); err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
		return nil, err
	}
	return evt, nil
}

// syncToDevicePollState starts the to-device poll while this device is logged
// in but unverified, and stops it otherwise. hicli does not sync before the
// device is verified, so without the poll no verification event would arrive.
func (s *Service) syncToDevicePollState() {
	vs := s.client.VerificationState
	if s.client.IsLoggedIn() && vs.StateChecked && !vs.IsVerified && !s.client.IsSyncing() {
		s.startToDevicePoll()
	} else {
		s.stopToDevicePoll()
	}
}

func (s *Service) startToDevicePoll() {
	v := s.verifier
	v.pollMu.Lock()
	defer v.pollMu.Unlock()
	if v.pollCancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(s.log.WithContext(context.Background()))
	done := make(chan struct{})
	v.pollCancel, v.pollDone = cancel, done
	go func() {
		defer close(done)
		s.runToDevicePoll(ctx)
	}()
}

// stopToDevicePoll stops the poll and waits for it to exit, so the caller can
// start hicli's sync without two consumers of the to-device stream.
func (s *Service) stopToDevicePoll() {
	v := s.verifier
	v.pollMu.Lock()
	defer v.pollMu.Unlock()
	if v.pollCancel == nil {
		return
	}
	v.pollCancel()
	<-v.pollDone
	v.pollCancel, v.pollDone = nil, nil
}

// runToDevicePoll long-polls /sync for to-device events only. The since token
// stays in memory: persisting it would make hicli's first real sync skip rooms.
func (s *Service) runToDevicePoll(ctx context.Context) {
	log := s.log.With().Str("component", "to_device_poll").Logger()
	log.Info().Msg("Polling to-device events while unverified")
	defer log.Info().Msg("Stopped polling to-device events")
	since := ""
	backoff := time.Second
	for ctx.Err() == nil {
		resp, err := s.client.Client.FullSyncRequest(ctx, mautrix.ReqSync{
			Timeout:     int(toDevicePollTimeout.Milliseconds()),
			Since:       since,
			FilterID:    toDevicePollFilter,
			SetPresence: event.PresenceOffline,
		})
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if errors.Is(err, mautrix.MUnknownToken) {
				log.Err(err).Msg("Access token rejected, stopping to-device poll")
				return
			}
			log.Warn().Err(err).Dur("retry_in", backoff).Msg("To-device poll failed")
			select {
			case <-ctx.Done():
				return
			case <-time.After(backoff):
			}
			backoff = min(backoff*2, toDevicePollMaxBackoff)
			continue
		}
		backoff = time.Second
		since = resp.NextBatch
		s.processPolledSync(ctx, resp)
	}
}

func (s *Service) processPolledSync(ctx context.Context, resp *mautrix.RespSync) {
	mach := s.client.Crypto
	mach.HandleDeviceLists(ctx, &resp.DeviceLists, "")
	for _, evt := range resp.ToDevice.Events {
		evt.Type.Class = event.ToDeviceEventType
		if err := evt.Content.ParseRaw(evt.Type); err != nil && !errors.Is(err, event.ErrContentAlreadyParsed) {
			continue
		}
		switch {
		case evt.Type == event.ToDeviceEncrypted:
			if decrypted := mach.HandleEncryptedEvent(ctx, evt); decrypted != nil {
				s.routeToDevice(ctx, decrypted.Sender, decrypted.Type, decrypted.Content.VeryRaw)
			}
		case isVerificationEventType(evt.Type):
			s.verifier.router.Dispatch(ctx, evt)
		default:
			mach.HandleToDeviceEvent(ctx, evt)
		}
	}
	mach.HandleOTKCounts(ctx, &resp.DeviceOTKCount)
	mach.MarkOlmHashSavePoint(ctx)
}

// StartSelfVerification asks the user's other devices to verify this device.
func (s *Service) StartSelfVerification(ctx context.Context) error {
	if s.client.Account == nil {
		return errors.New("not logged in")
	}
	if s.currentVerification().Active() {
		return errors.New("a verification is already in progress")
	}
	txnID, err := s.verifier.helper.StartVerification(ctx, s.client.Account.UserID)
	if err != nil {
		return err
	}
	s.setVerification(state.Verification{TxnID: txnID, Phase: state.VerificationWaiting})
	return nil
}

// AcceptVerification accepts the incoming verification request.
func (s *Service) AcceptVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationIncoming {
		return errors.New("no verification request to accept")
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationWaiting })
	if err := s.verifier.helper.AcceptVerification(ctx, v.TxnID); err != nil {
		s.updateVerification(v.TxnID, func(v *state.Verification) { v.Phase = state.VerificationIncoming })
		return err
	}
	return nil
}

// ConfirmVerification tells the other device that the emoji match.
func (s *Service) ConfirmVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationCompare {
		return errors.New("nothing to confirm")
	}
	if err := s.verifier.helper.ConfirmSAS(ctx, v.TxnID); err != nil {
		return err
	}
	// ConfirmSAS reports completion synchronously when the other device confirmed first.
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationCompare {
			v.Phase = state.VerificationConfirmed
		}
	})
	return nil
}

// StartEmojiVerification switches from the QR code to comparing emoji.
func (s *Service) StartEmojiVerification(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationShowQR || !v.EmojiAvailable {
		return errors.New("emoji comparison is not available")
	}
	if err := s.verifier.helper.StartSAS(ctx, v.TxnID); err != nil {
		return err
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationShowQR {
			v.Phase = state.VerificationWaiting
		}
	})
	return nil
}

// ConfirmQRScan tells the other device that it reported a successful scan.
func (s *Service) ConfirmQRScan(ctx context.Context) error {
	v := s.currentVerification()
	if v.Phase != state.VerificationConfirmScan {
		return errors.New("nothing to confirm")
	}
	if err := s.verifier.helper.ConfirmQRCodeScanned(ctx, v.TxnID); err != nil {
		return err
	}
	s.updateVerification(v.TxnID, func(v *state.Verification) {
		if v.Phase == state.VerificationConfirmScan {
			v.Phase = state.VerificationConfirmed
		}
	})
	return nil
}

// CancelVerification cancels the current verification. mismatch tells the
// other device that the emoji or the scan did not match.
func (s *Service) CancelVerification(ctx context.Context, mismatch bool) error {
	v := s.currentVerification()
	if !v.Active() {
		return nil
	}
	code, reason := event.VerificationCancelCodeUser, "The user cancelled the verification."
	switch {
	case mismatch && v.Phase == state.VerificationConfirmScan:
		code, reason = event.VerificationCancelCodeKeyMismatch, "The other device did not confirm the scan."
	case mismatch:
		code, reason = event.VerificationCancelCodeSASMismatch, "The emoji did not match."
	}
	s.setVerification(state.Verification{})
	err := s.verifier.helper.CancelVerification(ctx, v.TxnID, code, reason)
	if errors.Is(err, verificationhelper.ErrUnknownVerificationTransaction) {
		return nil
	}
	return err
}

// DismissVerification hides a cancelled verification.
func (s *Service) DismissVerification() {
	if s.currentVerification().Active() {
		return
	}
	s.setVerification(state.Verification{})
}

func (s *Service) currentVerification() state.Verification {
	var v state.Verification
	s.store.WithRLock(func(st *state.Store) { v = st.Verification })
	return v
}

func (s *Service) setVerification(v state.Verification) {
	s.store.WithLock(func(st *state.Store) { st.Verification = v })
	s.notify()
}

// updateVerification applies fn only if txnID is still the shown verification.
func (s *Service) updateVerification(txnID id.VerificationTransactionID, fn func(v *state.Verification)) bool {
	matched := false
	s.store.WithLock(func(st *state.Store) {
		if st.Verification.TxnID == txnID {
			fn(&st.Verification)
			matched = true
		}
	})
	if matched {
		s.notify()
	}
	return matched
}

// verificationCallbacks receives the helper's callbacks. The helper may hold
// its transaction lock while calling them, so they must never call back into
// the helper synchronously.
type verificationCallbacks Service

func (c *verificationCallbacks) svc() *Service { return (*Service)(c) }

func (c *verificationCallbacks) VerificationRequested(ctx context.Context, txnID id.VerificationTransactionID, from id.UserID, fromDevice id.DeviceID) {
	s := c.svc()
	if from != s.client.Account.UserID || s.currentVerification().Active() {
		// Only self-verification is supported, and only one at a time.
		go func() { _ = s.verifier.helper.DismissVerification(context.WithoutCancel(ctx), txnID) }()
		return
	}
	s.setVerification(state.Verification{
		TxnID:    txnID,
		Phase:    state.VerificationIncoming,
		Incoming: true,
		DeviceID: fromDevice,
	})
	go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, from, fromDevice)
}

func (c *verificationCallbacks) VerificationReady(ctx context.Context, txnID id.VerificationTransactionID, otherDeviceID id.DeviceID, supportsSAS, _ bool, qrCode *verificationhelper.QRCode) {
	s := c.svc()
	go s.resolveVerificationDeviceName(context.WithoutCancel(ctx), txnID, s.client.Account.UserID, otherDeviceID)
	if qrCode != nil {
		// Let the user scan, or switch to emoji with StartEmojiVerification.
		s.updateVerification(txnID, func(v *state.Verification) {
			v.Phase = state.VerificationShowQR
			v.DeviceID = otherDeviceID
			v.QRCode = qrCode.Bytes()
			v.EmojiAvailable = supportsSAS
		})
		return
	}
	// The ready event can arrive before StartSelfVerification has recorded the
	// transaction, so the SAS start below must not depend on this update.
	s.updateVerification(txnID, func(v *state.Verification) {
		v.Phase = state.VerificationWaiting
		v.DeviceID = otherDeviceID
	})
	if !supportsSAS {
		go func() {
			_ = s.verifier.helper.CancelVerification(context.WithoutCancel(ctx), txnID, event.VerificationCancelCodeUnknownMethod, "No common verification method.")
			s.updateVerification(txnID, func(v *state.Verification) {
				v.Phase = state.VerificationCancelled
				v.CancelReason = "The other device does not support emoji verification."
			})
		}()
		return
	}
	// Both sides may start SAS at once; the helper resolves that per spec.
	// StartSAS fails harmlessly when the other device started first.
	go func() {
		if err := s.verifier.helper.StartSAS(context.WithoutCancel(ctx), txnID); err != nil {
			s.log.Debug().Err(err).Msg("Not starting SAS")
		}
	}()
}

func (c *verificationCallbacks) QRCodeScanned(_ context.Context, txnID id.VerificationTransactionID) {
	c.svc().updateVerification(txnID, func(v *state.Verification) { v.Phase = state.VerificationConfirmScan })
}

func (c *verificationCallbacks) ShowSAS(_ context.Context, txnID id.VerificationTransactionID, emojis []rune, emojiDescriptions []string, decimals []int) {
	sas := make([]state.SASEmoji, len(emojis))
	for i, r := range emojis {
		sas[i] = state.SASEmoji{Emoji: string(r)}
		if i < len(emojiDescriptions) {
			sas[i].Description = emojiDescriptions[i]
		}
	}
	c.svc().updateVerification(txnID, func(v *state.Verification) {
		v.Phase = state.VerificationCompare
		v.Emojis = sas
		v.Decimals = decimals
	})
}

func (c *verificationCallbacks) VerificationCancelled(_ context.Context, txnID id.VerificationTransactionID, code event.VerificationCancelCode, _ string) {
	s := c.svc()
	if code == event.VerificationCancelCodeAccepted {
		// Another of the user's devices took over this request.
		s.updateVerification(txnID, func(v *state.Verification) { *v = state.Verification{} })
		return
	}
	s.updateVerification(txnID, func(v *state.Verification) {
		v.Phase = state.VerificationCancelled
		v.CancelReason = cancelReasonText(code)
	})
}

func (c *verificationCallbacks) VerificationDone(_ context.Context, txnID id.VerificationTransactionID, _ event.VerificationMethod) {
	s := c.svc()
	if s.client.VerificationState.IsVerified {
		s.updateVerification(txnID, func(v *state.Verification) { *v = state.Verification{} })
		return
	}
	if s.updateVerification(txnID, func(v *state.Verification) { v.Phase = state.VerificationFinishing }) {
		go s.finishSelfVerificationInto(txnID)
	}
}

func (s *Service) resolveVerificationDeviceName(ctx context.Context, txnID id.VerificationTransactionID, userID id.UserID, deviceID id.DeviceID) {
	if deviceID == "" {
		return
	}
	device, err := s.client.Crypto.GetOrFetchDevice(ctx, userID, deviceID)
	if err != nil || device == nil || device.Name == "" {
		return
	}
	s.updateVerification(txnID, func(v *state.Verification) {
		if v.DeviceID == deviceID {
			v.DeviceName = device.Name
		}
	})
}

func cancelReasonText(code event.VerificationCancelCode) string {
	switch code {
	case event.VerificationCancelCodeTimeout:
		return "The verification timed out."
	case event.VerificationCancelCodeSASMismatch, event.VerificationCancelCodeKeyMismatch, event.VerificationCancelCodeCommitmentMismatch:
		return "The devices did not match. Nothing was verified."
	case event.VerificationCancelCodeUser:
		return "The verification was cancelled."
	default:
		return "The verification could not be completed."
	}
}
