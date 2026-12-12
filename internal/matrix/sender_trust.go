// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"slices"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// sendKeysMinTrust withholds room keys (m.unverified) from devices their owner
// has not cross-signed, per MSC4153. Devices signed by a changed identity are
// still cross-signed and keep receiving keys.
const sendKeysMinTrust = id.TrustStateCrossSignedUntrusted

// senderDeviceInsecure reports whether an encrypted event was sent from a
// device its owner has not cross-signed (MSC4153).
func (s *Service) senderDeviceInsecure(ev *database.Event) bool {
	if ev.Type != event.EventEncrypted.Type || ev.MegolmSessionID == "" || len(ev.Decrypted) == 0 ||
		s.client == nil || s.client.Crypto == nil {
		return false
	}
	s.mu.Lock()
	insecure, ok := s.senderInsecure.get(ev.Sender, ev.MegolmSessionID)
	s.mu.Unlock()
	if ok {
		return insecure
	}
	// FIXME: gomuks hicli drops Mautrix.TrustState in decryptEvent, so the
	// sender device trust is resolved again here from the inbound session. The
	// proper fix is upstream storing the trust state with the decrypted event.
	trust, ok := resolveSessionTrust(context.Background(), s.client.Crypto, ev.RoomID, ev.MegolmSessionID, ev.Sender)
	if !ok {
		return false
	}
	insecure = insecureSenderTrust(trust)
	s.mu.Lock()
	s.senderInsecure.put(ev.Sender, ev.MegolmSessionID, insecure)
	s.mu.Unlock()
	return insecure
}

// senderTrustCache is indexed by sender so a device list change drops only
// that user's sessions.
type senderTrustCache map[id.UserID]map[id.SessionID]bool

func (c senderTrustCache) get(sender id.UserID, sessionID id.SessionID) (insecure, ok bool) {
	insecure, ok = c[sender][sessionID]
	return insecure, ok
}

func (c senderTrustCache) put(sender id.UserID, sessionID id.SessionID, insecure bool) {
	sessions := c[sender]
	if sessions == nil {
		sessions = make(map[id.SessionID]bool)
		c[sender] = sessions
	}
	sessions[sessionID] = insecure
}

func (c senderTrustCache) invalidate(users []id.UserID) {
	for _, u := range users {
		delete(c, u)
	}
}

// refreshSenderTrust re-evaluates loaded messages from users whose device
// lists changed. hicli only marks those users outdated during sync and fetches
// their keys later, so the keys are fetched first; otherwise the stale trust
// would be cached again.
func (s *Service) refreshSenderTrust(ctx context.Context, users []id.UserID) {
	client := s.client
	if client == nil || client.DB == nil {
		return
	}
	if err := client.FetchKeysForOutdatedUsers(ctx); err != nil {
		s.log.Warn().Err(err).Msg("Failed to fetch changed device lists")
	}
	if ownUser := s.selfUserID(); ownUser != "" && slices.Contains(users, ownUser) {
		s.refreshOwnTrustChain(ctx, client, ownUser)
	}
	s.mu.Lock()
	s.senderInsecure.invalidate(users)
	s.mu.Unlock()

	affected := make(map[id.UserID]bool, len(users))
	for _, u := range users {
		affected[u] = true
	}
	var rowIDs []database.EventRowID
	rooms := make(map[id.RoomID]bool)
	collect := func(roomID id.RoomID, msgs []*state.Message) {
		for _, m := range msgs {
			if affected[m.Sender] && m.RowID != 0 && !m.IsRedacted {
				rowIDs = append(rowIDs, m.RowID)
				rooms[roomID] = true
			}
		}
	}
	s.store.WithRLock(func(st *state.Store) {
		for roomID, msgs := range st.Timelines {
			collect(roomID, msgs)
		}
		for roomID, ft := range st.FocusedTimelines {
			if ft != nil {
				collect(roomID, ft.Messages)
			}
		}
	})
	if len(rowIDs) == 0 {
		return
	}
	evts, err := s.client.DB.Event.GetByRowIDs(ctx, rowIDs...)
	if err != nil {
		s.log.Warn().Err(err).Msg("Failed to load events for sender trust refresh")
		return
	}
	next := make(map[database.EventRowID]bool, len(evts))
	for _, ev := range evts {
		next[ev.RowID] = s.senderDeviceInsecure(ev)
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for roomID := range rooms {
			if st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
				return applySenderInsecure(msgs, next)
			}) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}

func applySenderInsecure(msgs []*state.Message, next map[database.EventRowID]bool) bool {
	changed := false
	for _, m := range msgs {
		if v, ok := next[m.RowID]; ok && m.SenderDeviceInsecure != v {
			m.SenderDeviceInsecure = v
			changed = true
		}
	}
	return changed
}

// resolveSessionTrust mirrors OlmMachine.DecryptMegolmEvent's trust
// resolution. ok is false when the session or sending device is unknown, so
// the result is not cached before the device list arrives.
func resolveSessionTrust(ctx context.Context, mach *crypto.OlmMachine, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) (trust id.TrustState, ok bool) {
	sess, err := mach.CryptoStore.GetGroupSession(ctx, roomID, sessionID)
	if err != nil || sess == nil {
		return id.TrustStateUnset, false
	}
	if sess.KeySource == id.KeySourceBackup || sess.KeySource == id.KeySourceImport {
		return id.TrustStateBackup, true
	}
	senderKey, forwarded := sessionOriginKey(sess)
	if own := mach.OwnIdentity(); !forwarded && own != nil && senderKey == own.IdentityKey && sess.SigningKey == own.SigningKey {
		return id.TrustStateVerified, true
	}
	device, err := mach.CryptoStore.FindDeviceByKey(ctx, sender, senderKey)
	if err != nil || device == nil {
		return id.TrustStateUnset, false
	}
	if !forwarded && device.SigningKey != sess.SigningKey {
		return id.TrustStateDeviceKeyMismatch, true
	}
	trust, err = mach.ResolveTrustContext(ctx, device)
	if err != nil {
		return id.TrustStateUnset, false
	}
	return trust, true
}

// sessionOriginKey returns the identity key of the device that created the
// session, following the forwarding chain to its last hop.
func sessionOriginKey(sess *crypto.InboundGroupSession) (id.SenderKey, bool) {
	chain := sess.ForwardingChains
	if len(chain) == 0 || (len(chain) == 1 && chain[0] == sess.SenderKey.String()) {
		return sess.SenderKey, false
	}
	return id.SenderKey(chain[len(chain)-1]), true
}

// insecureSenderTrust treats key-backup sessions as secure: their trust
// level only says the key came from backup, not anything about the sender.
func insecureSenderTrust(t id.TrustState) bool {
	return t != id.TrustStateBackup && t < sendKeysMinTrust
}
