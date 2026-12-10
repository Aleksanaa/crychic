// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"errors"
	"slices"
	"sync"
	"time"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

// presenceSyncer also carries the idle state into the sync loop: mautrix reads
// Client.SyncPresence on the sync goroutine before every request, so it is only
// written from the callbacks that run on that goroutine.
type presenceSyncer struct {
	inner            mautrix.Syncer
	client           *mautrix.Client
	desired          func() event.Presence
	onPresence       func([]*event.Event)
	onDevicesChanged func([]id.UserID)
}

func (p *presenceSyncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	if p.client != nil && p.desired != nil {
		p.client.SyncPresence = p.desired()
	}
	if err := p.inner.ProcessResponse(ctx, resp, since); err != nil {
		return err
	}
	if resp != nil && len(resp.Presence.Events) > 0 && p.onPresence != nil {
		p.onPresence(resp.Presence.Events)
	}
	if resp != nil && len(resp.DeviceLists.Changed) > 0 && p.onDevicesChanged != nil {
		p.onDevicesChanged(slices.Clone(resp.DeviceLists.Changed))
	}
	return nil
}

func (p *presenceSyncer) OnFailedSync(res *mautrix.RespSync, err error) (time.Duration, error) {
	if p.client != nil && p.desired != nil {
		p.client.SyncPresence = p.desired()
	}
	return p.inner.OnFailedSync(res, err)
}

func (p *presenceSyncer) GetFilterJSON(userID id.UserID) *mautrix.Filter {
	f := p.inner.GetFilterJSON(userID)
	if f != nil && f.Room != nil && len(f.Room.NotRooms) == 0 {
		// Allow m.presence events on homeservers that support Matrix presence.
		f.Presence = nil
	}
	return f
}

func (s *Service) ingestPresence(evts []*event.Event) {
	if len(evts) == 0 {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil || evt.Sender == "" {
				continue
			}
			if evt.Content.Parsed == nil {
				_ = evt.Content.ParseRaw(event.EphemeralEventPresence)
			}
			pc := evt.Content.AsPresence()
			if pc == nil {
				continue
			}
			if applyPresenceLocked(st, evt.Sender, pc.Presence, pc.StatusMessage) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}

func mapMatrixPresence(p event.Presence) (state.PresenceState, bool) {
	switch p {
	case event.PresenceOnline:
		return state.PresenceOnline, true
	case event.PresenceUnavailable:
		return state.PresenceUnavailable, true
	case event.PresenceOffline:
		return state.PresenceOffline, true
	default:
		return state.PresenceUnknown, false
	}
}

func (s *Service) fetchInitialPresence(ctx context.Context) {
	if !s.client.IsLoggedIn() {
		return
	}
	var users []id.UserID
	selected := s.ActiveRoom()
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.UserID != "" {
			users = append(users, st.Account.UserID)
		}
		dmCount := 0
		for _, r := range st.Rooms {
			if r.DMUserID != "" && dmCount < 20 {
				users = append(users, r.DMUserID)
				dmCount++
			}
		}
	})
	s.fetchPresenceForUsers(ctx, users)
	if selected != "" {
		s.fetchRoomPresence(ctx, selected)
	}
}

func (s *Service) fetchRoomPresence(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	const maxPerRoom = 24
	seen := make(map[id.UserID]struct{}, maxPerRoom)
	users := make([]id.UserID, 0, maxPerRoom)
	add := func(uid id.UserID) {
		if uid == "" || len(users) >= maxPerRoom {
			return
		}
		if _, ok := seen[uid]; ok {
			return
		}
		seen[uid] = struct{}{}
		users = append(users, uid)
	}
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok && r.DMUserID != "" {
			add(r.DMUserID)
		}
		tl := st.Timelines[roomID]
		for i := len(tl) - 1; i >= 0 && len(users) < maxPerRoom; i-- {
			add(tl[i].Sender)
		}
		for _, m := range st.Members[roomID] {
			if len(users) >= maxPerRoom {
				break
			}
			add(m.UserID)
		}
	})
	s.fetchPresenceForUsers(ctx, users)
}

func (s *Service) fetchPresenceForUsers(ctx context.Context, users []id.UserID) {
	if len(users) == 0 || s.client == nil || s.client.Client == nil || !s.client.IsLoggedIn() {
		return
	}
	const presenceTTL = 5 * time.Minute
	now := time.Now()
	var todo []id.UserID

	s.mu.Lock()
	if s.presenceUnsupported {
		s.mu.Unlock()
		return
	}
	for _, uid := range users {
		if uid == "" || s.presenceInflight[uid] {
			continue
		}
		if ts, ok := s.presenceFetched[uid]; ok && now.Sub(ts) < presenceTTL {
			continue
		}
		s.presenceInflight[uid] = true
		todo = append(todo, uid)
	}
	s.mu.Unlock()

	if len(todo) == 0 {
		return
	}

	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var resMu sync.Mutex
	updates := make(map[id.UserID]*mautrix.RespPresence, len(todo))
	unsupported := false

	for _, uid := range todo {
		wg.Add(1)
		go func(u id.UserID) {
			defer wg.Done()
			defer func() {
				s.mu.Lock()
				delete(s.presenceInflight, u)
				s.presenceFetched[u] = time.Now()
				s.mu.Unlock()
			}()

			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}

			s.mu.Lock()
			skip := s.presenceUnsupported
			s.mu.Unlock()
			if skip {
				return
			}

			cli := s.client
			if cli == nil || !cli.IsLoggedIn() || cli.Client == nil || cli.Client.HomeserverURL == nil {
				return
			}

			reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			resp, err := cli.Client.GetPresence(reqCtx, u)
			cancel()
			if err != nil {
				var httpErr mautrix.HTTPError
				if errors.As(err, &httpErr) && httpErr.RespError != nil {
					if httpErr.RespError.ErrCode == mautrix.MUnrecognized.ErrCode ||
						(httpErr.Response != nil && (httpErr.Response.StatusCode == 404 || httpErr.Response.StatusCode == 405 || httpErr.Response.StatusCode == 501)) {
						resMu.Lock()
						unsupported = true
						resMu.Unlock()
						s.mu.Lock()
						s.presenceUnsupported = true
						s.mu.Unlock()
					}
				}
				return
			}
			if resp == nil {
				return
			}
			resMu.Lock()
			updates[u] = resp
			resMu.Unlock()
		}(uid)
	}
	wg.Wait()

	if unsupported || len(updates) == 0 {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for u, p := range updates {
			if applyPresenceLocked(st, u, p.Presence, p.StatusMsg) {
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
}
