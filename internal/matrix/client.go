// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
)

// Service manages Matrix synchronization, encryption, and actions for the UI state.
type Service struct {
	dirs   config.Dirs
	log    zerolog.Logger
	store  *state.Store
	cache  *cache.Store
	sqlDB  *sql.DB
	client *hicli.HiClient

	media *MediaManager

	onChange func()

	mu           sync.Mutex
	loadedRooms  map[id.RoomID]bool
	paginating   map[id.RoomID]bool
	memberNames  map[id.RoomID]map[id.UserID]memberMeta
	powerLevels  map[id.RoomID]*event.PowerLevelsEventContent
	eventByRowID map[database.EventRowID]*database.Event
}

type memberMeta struct {
	DisplayName string
	AvatarMXC   id.ContentURIString
}

// NewService opens the local database and initializes the Matrix client.
func NewService(dirs config.Dirs, log zerolog.Logger, store *state.Store, cacheStore *cache.Store, onChange func()) (*Service, error) {
	dbPath := filepath.Join(dirs.Data, "matrix.db")
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)&_pragma=cache_size(-32000)", dbPath)
	sqlDB, err := sqlite.Open(dsn)
	if err != nil {
		return nil, fmt.Errorf("open matrix sqlite db: %w", err)
	}

	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("wrap dbutil db: %w", err)
	}
	rawDB.Log = dbutil.ZeroLogger(log.With().Str("component", "db").Logger())

	pickleKey, err := loadOrCreatePickleKey(filepath.Join(dirs.Data, "pickle.key"))
	if err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("pickle key: %w", err)
	}

	svc := &Service{
		dirs:         dirs,
		log:          log,
		store:        store,
		cache:        cacheStore,
		sqlDB:        sqlDB,
		onChange:     onChange,
		loadedRooms:  make(map[id.RoomID]bool),
		paginating:   make(map[id.RoomID]bool),
		memberNames:  make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:  make(map[id.RoomID]*event.PowerLevelsEventContent),
		eventByRowID: make(map[database.EventRowID]*database.Event),
	}

	hicli.DefaultInitialDeviceDisplayName = "Crychic Desktop"
	svc.client = hicli.New(
		rawDB,
		nil,
		log.With().Str("component", "matrix").Logger(),
		pickleKey,
		svc.handleEvent,
	)
	svc.client.InitialDeviceDisplayName = "Crychic Desktop"
	svc.client.Client.UserAgent = "Crychic/0.1.0 " + mautrix.DefaultUserAgent
	svc.media = NewMediaManager(svc.client, cacheStore)

	return svc, nil
}

func loadOrCreatePickleKey(path string) ([]byte, error) {
	if raw, err := os.ReadFile(path); err == nil && len(raw) >= 32 {
		if decoded, err := hex.DecodeString(strings.TrimSpace(string(raw))); err == nil && len(decoded) >= 32 {
			return decoded, nil
		}
		return raw[:32], nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	if err := os.WriteFile(path, []byte(hex.EncodeToString(key)), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// Media returns the async MXC media & avatar manager.
func (s *Service) Media() *MediaManager {
	return s.media
}

// LoadLocal performs fast, offline-only local database initialization before the
// first UI frame is drawn, so returning users open straight into their rooms
// without ever flashing the login screen.
func (s *Service) LoadLocal(ctx context.Context) error {
	if err := s.client.DB.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade client db: %w", err)
	}
	if err := s.client.CryptoStore.DB.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade crypto db: %w", err)
	}

	userID, err := s.client.DB.Account.GetFirstUserID(ctx)
	if err != nil {
		return fmt.Errorf("query stored account: %w", err)
	}
	if userID == "" {
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = true
			st.Account.LoggedIn = false
		})
		return nil
	}

	if err := s.client.Load(ctx, userID); err != nil {
		return fmt.Errorf("load account: %w", err)
	}

	// Populate account state immediately from local DB so frame 1 renders the workspace.
	if acc := s.client.Account; acc != nil {
		s.store.WithLock(func(st *state.Store) {
			st.Account.Initialized = true
			st.Account.LoggedIn = true
			st.Account.UserID = acc.UserID
			st.Account.DeviceID = acc.DeviceID
			st.Account.HomeserverURL = acc.HomeserverURL
			if acc.DisplayName != "" {
				st.Account.DisplayName = acc.DisplayName
			} else {
				st.Account.DisplayName = string(acc.UserID)
			}
			st.Account.AvatarMXC = acc.AvatarURL.CUString()
			// If we already have a sync token or local verification, open straight into the workspace.
			st.Account.Verified = s.client.VerificationState.IsVerified || acc.NextBatch != ""
		})
		s.loadInitialFromDB(ctx)
	}
	return nil
}

// Start begins network operations (server version check, verification check, live sync).
func (s *Service) Start(ctx context.Context) error {
	if err := s.client.Start(ctx); err != nil {
		s.log.Warn().Err(err).Msg("client start returned error (will retry when online)")
	}
	if s.client.IsLoggedIn() {
		go s.loadInitialFromDB(ctx)
	}
	return nil
}

func (s *Service) loadInitialFromDB(ctx context.Context) {
	for batch := range s.client.GetInitialSync(ctx, 64, 0) {
		s.applySyncComplete(batch)
	}
	// Select first room automatically if none selected.
	var firstRoom id.RoomID
	s.store.WithLock(func(st *state.Store) {
		if st.SelectedRoom == "" {
			for _, r := range st.Rooms {
				if !r.IsSpace {
					if firstRoom == "" || r.SortingTimestamp.After(st.Rooms[firstRoom].SortingTimestamp) {
						firstRoom = r.ID
					}
				}
			}
			st.SelectedRoom = firstRoom
		}
	})
	s.notify()
	if firstRoom != "" {
		go s.EnsureRoomLoaded(ctx, firstRoom)
	}
}

// Stop gracefully stops sync loops and closes the database.
func (s *Service) Stop() {
	if s.client != nil {
		s.client.Stop()
	}
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
	}
}

// Login authenticates with a Matrix homeserver using username + password.
func (s *Service) Login(ctx context.Context, homeserver, username, password string) error {
	hs := strings.TrimSpace(homeserver)
	if hs == "" && strings.HasPrefix(username, "@") {
		if _, domain, err := id.UserID(username).Parse(); err == nil && domain != "" {
			hs = domain
		}
	}
	if hs == "" {
		return errors.New("homeserver URL is required")
	}
	if !strings.HasPrefix(hs, "http://") && !strings.HasPrefix(hs, "https://") {
		if resp, err := mautrix.DiscoverClientAPI(ctx, hs); err == nil && resp != nil && resp.Homeserver.BaseURL != "" {
			hs = resp.Homeserver.BaseURL
		} else {
			hs = "https://" + hs
		}
	}

	if err := s.client.LoginPassword(ctx, hs, strings.TrimSpace(username), password); err != nil {
		return err
	}
	go s.loadInitialFromDB(context.Background())
	return nil
}

// Verify completes SSSS recovery key verification and starts sync.
func (s *Service) Verify(ctx context.Context, recoveryKey string) error {
	if err := s.client.Verify(ctx, strings.TrimSpace(recoveryKey)); err != nil {
		return err
	}
	go s.loadInitialFromDB(context.Background())
	return nil
}

// SkipVerification starts syncing without SSSS verification.
func (s *Service) SkipVerification() {
	if !s.client.IsSyncing() {
		go s.client.Sync()
	}
	s.store.WithLock(func(st *state.Store) {
		st.Account.Verified = true
	})
	s.notify()
}

// Logout clears the session and returns to the login screen.
func (s *Service) Logout(ctx context.Context) error {
	s.client.Stop()
	if s.client.Client != nil && s.client.Client.AccessToken != "" {
		_, _ = s.client.Client.Logout(ctx)
	}
	s.store.Clear()
	s.store.WithLock(func(st *state.Store) {
		st.Account = state.AccountState{Initialized: true}
	})
	s.notify()
	return nil
}

// EnsureRoomLoaded fetches initial timeline messages and room member state for roomID.
func (s *Service) EnsureRoomLoaded(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	s.mu.Lock()
	already := s.loadedRooms[roomID]
	s.loadedRooms[roomID] = true
	s.mu.Unlock()
	if already {
		return
	}

	// Fetch room state (members + power levels) and initial timeline in parallel.
	var wg sync.WaitGroup
	wg.Add(2)

	go func() {
		defer wg.Done()
		evts, err := s.client.GetRoomState(ctx, roomID, true, true, false)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch room state")
			return
		}
		s.ingestRoomState(roomID, evts)
		s.notify()
	}()

	go func() {
		defer wg.Done()
		resp, err := s.client.Paginate(ctx, roomID, 0, 50, false)
		if err != nil {
			s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("Failed to paginate room")
			return
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
	}()

	wg.Wait()
}

// PaginateOlder loads older messages above the current earliest timeline entry.
func (s *Service) PaginateOlder(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	s.mu.Lock()
	if s.paginating[roomID] {
		s.mu.Unlock()
		return
	}
	s.paginating[roomID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.paginating, roomID)
		s.mu.Unlock()
	}()

	var canPaginate bool
	var minTimelineID database.TimelineRowID
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			canPaginate = r.CanPaginate
		}
		for _, m := range st.Timelines[roomID] {
			if m.TimelineRowID > 0 && (minTimelineID == 0 || m.TimelineRowID < minTimelineID) {
				minTimelineID = m.TimelineRowID
			}
		}
	})
	if minTimelineID > 0 && !canPaginate {
		return
	}

	resp, err := s.client.Paginate(ctx, roomID, minTimelineID, 40, false)
	if err != nil {
		s.log.Debug().Err(err).Stringer("room_id", roomID).Msg("PaginateOlder failed")
		return
	}
	if s.ingestPagination(roomID, resp) {
		s.notify()
	}
}

// SendText sends a text/markdown message with optimistic UI insertion.
func (s *Service) SendText(ctx context.Context, roomID id.RoomID, text string, replyTo *state.ReplyRef) error {
	text = strings.TrimSpace(text)
	if text == "" || roomID == "" {
		return nil
	}

	var relatesTo *event.RelatesTo
	if replyTo != nil && replyTo.EventID != "" {
		relatesTo = &event.RelatesTo{
			InReplyTo: &event.InReplyTo{EventID: replyTo.EventID},
		}
	}

	content := &event.MessageEventContent{
		MsgType: event.MsgText,
		Body:    text,
	}
	evt, err := s.client.SendMessage(ctx, roomID, content, nil, text, relatesTo, nil, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// ToggleReaction sends or redacts an emoji reaction on an event.
func (s *Service) ToggleReaction(ctx context.Context, roomID id.RoomID, eventID id.EventID, emoji string) error {
	// Check if already reacted to redact instead.
	var ownReactionID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		for _, m := range st.Timelines[roomID] {
			if m.EventID == eventID {
				for _, r := range m.Reactions {
					if r.Key == emoji && r.Reacted {
						ownReactionID = r.OwnEventID
					}
				}
			}
		}
	})

	if ownReactionID != "" {
		_, err := s.client.Client.RedactEvent(ctx, roomID, ownReactionID)
		return err
	}

	content := &event.ReactionEventContent{
		RelatesTo: event.RelatesTo{
			Type:    event.RelAnnotation,
			EventID: eventID,
			Key:     emoji,
		},
	}
	_, err := s.client.Send(ctx, roomID, event.EventReaction, content, false, false)
	return err
}

// MarkRead sends a read receipt for the latest event in roomID.
func (s *Service) MarkRead(ctx context.Context, roomID id.RoomID, eventID id.EventID) {
	if roomID == "" || eventID == "" || !s.client.IsLoggedIn() {
		return
	}
	go func() {
		_ = s.client.MarkRead(ctx, roomID, eventID, event.ReceiptTypeRead, "")
	}()
}

// SetTyping updates the user's typing status in roomID.
func (s *Service) SetTyping(ctx context.Context, roomID id.RoomID, typing bool) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	var dur time.Duration
	if typing {
		dur = 15 * time.Second
	}
	go func() {
		_ = s.client.SetTyping(ctx, roomID, dur)
	}()
}

// JoinRoom joins a room by ID or #alias:server.
func (s *Service) JoinRoom(ctx context.Context, roomIDOrAlias string) (id.RoomID, error) {
	resp, err := s.client.Client.JoinRoom(ctx, strings.TrimSpace(roomIDOrAlias), nil)
	if err != nil {
		return "", err
	}
	return resp.RoomID, nil
}

// SearchLocal runs a fast local search across synced messages.
func (s *Service) SearchLocal(ctx context.Context, query string, roomID id.RoomID) ([]state.SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" {
		return nil, nil
	}

	var roomIDs []id.RoomID
	if roomID != "" {
		roomIDs = []id.RoomID{roomID}
	}
	resp, err := s.client.SearchLocal(ctx, &jsoncmd.SearchParams{
		SearchTerm: query,
		RoomIDs:    roomIDs,
		Limit:      50,
	})
	if err != nil {
		return nil, err
	}

	hits := make([]state.SearchHit, 0, len(resp.Events))
	s.store.WithRLock(func(st *state.Store) {
		for _, evt := range resp.Events {
			msg := s.convertEvent(evt)
			if msg == nil {
				continue
			}
			rname := string(evt.RoomID)
			if r, ok := st.Rooms[evt.RoomID]; ok && r.Name != "" {
				rname = r.Name
			}
			hits = append(hits, state.SearchHit{
				RoomID:     evt.RoomID,
				RoomName:   rname,
				EventID:    evt.ID,
				SenderName: msg.SenderName,
				Body:       msg.Body,
				Timestamp:  msg.Timestamp,
			})
		}
	})
	return hits, nil
}

func (s *Service) notify() {
	if s.onChange != nil {
		s.onChange()
	}
}
