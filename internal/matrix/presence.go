// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"net/http"
	"strings"
	"time"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/state"
)

// offlinePublishTimeout bounds the best-effort offline update on exit and
// logout, so a slow homeserver cannot hold them up.
const offlinePublishTimeout = 3 * time.Second

// presenceStatusRequest is the PUT /presence/{userId}/status body. Unlike
// mautrix.ReqPresence it always sends status_msg, because homeservers clear the
// status message when the field is missing.
type presenceStatusRequest struct {
	Presence  event.Presence `json:"presence"`
	StatusMsg string         `json:"status_msg"`
}

// presenceFor maps the presence preference and the user's idleness to the
// presence this device publishes.
func presenceFor(mode config.PresenceMode, idle bool) event.Presence {
	switch mode {
	case config.PresenceOnline:
		return event.PresenceOnline
	case config.PresenceAway:
		return event.PresenceUnavailable
	case config.PresenceOffline:
		return event.PresenceOffline
	}
	if idle {
		return event.PresenceUnavailable
	}
	return event.PresenceOnline
}

func (s *Service) desiredPresence() event.Presence {
	return presenceFor(s.prefs.Get().PresenceMode, s.idle.Load())
}

// seedInitialPresence aligns the client's first sync set_presence and
// lastPresence with the saved preference so startup does not issue a redundant
// PUT /presence before sync runs.
func (s *Service) seedInitialPresence() {
	initial := s.desiredPresence()
	s.lastPresence.Store(initial)
	if s.client != nil && s.client.Client != nil {
		s.client.Client.SyncPresence = initial
	}
}

// SetIdle reports whether the user has been away from the computer for the
// auto-away timeout. It only matters in the automatic presence mode.
func (s *Service) SetIdle(idle bool) {
	s.idle.Store(idle)
	s.refreshPresence()
}

// refreshPresence publishes the desired presence when it changed. The next
// sync request carries it too, but the explicit update shows it right away
// instead of after the current long poll ends.
func (s *Service) refreshPresence() {
	if s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return
	}
	next := s.desiredPresence()
	if prev := s.lastPresence.Swap(next); prev == next {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.publishPresence(ctx, "", nil); err != nil {
			s.log.Debug().Err(err).Str("presence", string(next)).Msg("Failed to publish presence")
		}
	}()
}

// publishOffline tells the homeserver this device went offline, before the
// client stops on exit or logout. It is best effort.
func (s *Service) publishOffline(ctx context.Context) {
	if !s.client.IsLoggedIn() {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, offlinePublishTimeout)
	defer cancel()
	if err := s.publishPresence(ctx, event.PresenceOffline, nil); err != nil {
		s.log.Debug().Err(err).Msg("Failed to publish offline presence")
	}
}

// SetOwnStatusMessage sets the account's presence status message; an empty or
// blank message clears it.
func (s *Service) SetOwnStatusMessage(ctx context.Context, msg string) error {
	msg = strings.TrimSpace(msg)
	return s.publishPresence(ctx, "", &msg)
}

// publishPresence sends presence, or the desired presence when it is empty,
// together with statusMsg, or with the status message the homeserver holds
// when statusMsg is nil, so presence changes never drop a status set from
// another client.
func (s *Service) publishPresence(ctx context.Context, presence event.Presence, statusMsg *string) error {
	if s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return ErrClientUnavailable
	}
	cli := s.client.Client
	s.presenceWriteMu.Lock()
	defer s.presenceWriteMu.Unlock()
	if statusMsg == nil {
		cur, err := cli.GetOwnPresence(ctx)
		if err != nil {
			return err
		}
		statusMsg = &cur.StatusMsg
	}
	if presence == "" {
		presence = s.desiredPresence()
	}
	req := presenceStatusRequest{Presence: presence, StatusMsg: *statusMsg}
	u := cli.BuildClientURL("v3", "presence", cli.UserID, "status")
	if _, err := cli.MakeRequest(ctx, http.MethodPut, u, req, nil); err != nil {
		return err
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		changed = applyPresenceLocked(st, cli.UserID, req.Presence, req.StatusMsg)
	})
	if changed {
		s.notify()
	}
	return nil
}

// applyPresenceLocked records a user's presence and status message, ignoring
// unknown presence values, and reports whether anything changed.
func applyPresenceLocked(st *state.Store, uid id.UserID, p event.Presence, statusMsg string) bool {
	next, ok := mapMatrixPresence(p)
	if !ok {
		return false
	}
	changed := false
	if st.Presence[uid] != next {
		st.Presence[uid] = next
		changed = true
	}
	if st.StatusMessages[uid] != statusMsg {
		if statusMsg == "" {
			delete(st.StatusMessages, uid)
		} else {
			st.StatusMessages[uid] = statusMsg
		}
		changed = true
	}
	return changed
}
