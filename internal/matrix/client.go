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
	"html"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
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
	prefs  *config.PrefsStore
	log    zerolog.Logger
	store  *state.Store
	cache  *cache.Store
	sqlDB  *sql.DB
	client *hicli.HiClient

	media    *MediaManager
	verifier *verifier

	onChange      func()
	notifications *notificationQueue

	// pushRulesMu serializes multi-request push rule writes so that two quick
	// changes to one room cannot interleave into a mixed rule set.
	pushRulesMu sync.Mutex

	readSaveMu       sync.Mutex
	pendingReadPos   map[id.RoomID]state.ReadPosition
	readSaveTimer    *time.Timer
	readSaveWG       sync.WaitGroup
	readSaveDebounce time.Duration

	mu                  sync.Mutex
	initialLoaded       bool
	preferredSpace      id.RoomID
	preferredRoom       id.RoomID
	activeSpace         id.RoomID
	activeRoom          id.RoomID
	loadedRooms         map[id.RoomID]bool
	paginating          map[id.RoomID]bool
	focusedPaginating   map[focusedPaginateKey]bool
	roomLRU             *roomLRU
	memberNames         map[id.RoomID]map[id.UserID]memberMeta
	powerLevels         map[id.RoomID]*event.PowerLevelsEventContent
	createEvents        map[id.RoomID]*event.Event
	eventCache          *eventLRU
	replyFetching       map[id.EventID]bool
	replyMisses         map[id.EventID]bool
	presenceFetched     map[id.UserID]time.Time
	presenceInflight    map[id.UserID]bool
	presenceUnsupported bool
}

type memberMeta struct {
	DisplayName string
	AvatarMXC   id.ContentURIString
	Membership  string
}

// NewService opens the local database and initializes the Matrix client.
func NewService(dirs config.Dirs, log zerolog.Logger, store *state.Store, cacheStore *cache.Store, onChange func()) (*Service, error) {
	svc := &Service{
		dirs:              dirs,
		log:               log,
		store:             store,
		cache:             cacheStore,
		onChange:          onChange,
		notifications:     newNotificationQueue(),
		loadedRooms:       make(map[id.RoomID]bool),
		paginating:        make(map[id.RoomID]bool),
		focusedPaginating: make(map[focusedPaginateKey]bool),
		roomLRU:           newRoomLRU(maxLoadedRoomsInMemory),
		memberNames:       make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:       make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents:      make(map[id.RoomID]*event.Event),
		eventCache:        newEventLRU(maxCachedEvents),
		replyFetching:     make(map[id.EventID]bool),
		replyMisses:       make(map[id.EventID]bool),
		presenceFetched:   make(map[id.UserID]time.Time),
		presenceInflight:  make(map[id.UserID]bool),
	}
	if err := svc.openClient(context.Background()); err != nil {
		return nil, err
	}
	return svc, nil
}

func (s *Service) openClient(ctx context.Context) error {
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", dbPath)
	sqlDB, err := sqlite.Open(dsn)
	if err != nil {
		return fmt.Errorf("open matrix sqlite db: %w", err)
	}

	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		_ = sqlDB.Close()
		return fmt.Errorf("wrap dbutil db: %w", err)
	}
	rawDB.Log = dbutil.ZeroLogger(s.log.With().Str("component", "db").Logger())

	pickleKey, err := loadOrCreatePickleKey(filepath.Join(s.dirs.Data, "pickle.key"))
	if err != nil {
		_ = sqlDB.Close()
		return fmt.Errorf("pickle key: %w", err)
	}

	s.sqlDB = sqlDB

	hicli.DefaultInitialDeviceDisplayName = "Crychic Desktop"
	s.client = hicli.New(
		rawDB,
		nil,
		s.log.With().Str("component", "matrix").Logger(),
		pickleKey,
		s.handleEvent,
	)
	s.client.InitialDeviceDisplayName = "Crychic Desktop"
	s.client.LogoutFunc = s.Logout
	s.client.Client.UserAgent = userAgent()
	s.client.Client.SyncPresence = event.PresenceOnline
	s.client.Client.Syncer = &presenceSyncer{
		inner:      s.client.Client.Syncer,
		onPresence: s.ingestPresence,
	}
	if err := s.initVerification(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return err
	}
	s.media = NewMediaManager(s.client, s.cache)
	if err := s.ensureReadPositionTable(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("init read positions table: %w", err)
	}
	return nil
}

type presenceSyncer struct {
	inner      mautrix.Syncer
	onPresence func([]*event.Event)
}

func (p *presenceSyncer) ProcessResponse(ctx context.Context, resp *mautrix.RespSync, since string) error {
	if err := p.inner.ProcessResponse(ctx, resp, since); err != nil {
		return err
	}
	if resp != nil && len(resp.Presence.Events) > 0 && p.onPresence != nil {
		p.onPresence(resp.Presence.Events)
	}
	return nil
}

func (p *presenceSyncer) OnFailedSync(res *mautrix.RespSync, err error) (time.Duration, error) {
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
			var next state.PresenceState
			switch pc.Presence {
			case event.PresenceOnline:
				next = state.PresenceOnline
			case event.PresenceUnavailable:
				next = state.PresenceUnavailable
			case event.PresenceOffline:
				next = state.PresenceOffline
			default:
				continue
			}
			if st.Presence[evt.Sender] != next {
				st.Presence[evt.Sender] = next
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
	updates := make(map[id.UserID]state.PresenceState, len(todo))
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
			if mapped, ok := mapMatrixPresence(resp.Presence); ok {
				resMu.Lock()
				updates[u] = mapped
				resMu.Unlock()
			}
		}(uid)
	}
	wg.Wait()

	if unsupported || len(updates) == 0 {
		return
	}
	changed := false
	s.store.WithLock(func(st *state.Store) {
		for u, p := range updates {
			if st.Presence[u] != p {
				st.Presence[u] = p
				changed = true
			}
		}
	})
	if changed {
		s.notify()
	}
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
		// hicli.Load fails inside loadPrivateKeys when the device was verified
		// by a client (e.g. Element X) that never shares m.cross_signing.master,
		// even though h.Account and h.Crypto are already loaded. Preload the
		// three stored secrets so Frame 1 opens straight into the workspace.
		if s.client.Account == nil || !s.hasLocalVerificationSecrets(ctx) {
			return fmt.Errorf("load account: %w", err)
		}
		s.preloadStoredCrossSigningSecrets(ctx)
		if s.client.Crypto.CrossSigningKeys == nil || s.client.KeyBackupKey == nil {
			return fmt.Errorf("load account: %w", err)
		}
	}

	// Populate account state immediately from local DB so frame 1 renders the workspace.
	if acc := s.client.Account; acc != nil {
		s.storeLocalAccount(acc)
		s.store.WithLock(func(st *state.Store) {
			// If we already have a sync token or local verification secrets, open straight into the workspace.
			st.Account.Verified = s.client.VerificationState.IsVerified || acc.NextBatch != "" || s.hasLocalVerificationSecrets(ctx)
		})
		s.loadInitialFromDB(ctx)
		s.prewarmVisibleAvatars(ctx)
	}
	return nil
}

// storeLocalAccount shows the stored account as logged in.
func (s *Service) storeLocalAccount(acc *database.Account) {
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
	})
}

// prewarmVisibleAvatars decodes already-cached account, space, visible room,
// and active room sender avatars from local cache.db into L1 RAM before frame 0 (zero network I/O).
func (s *Service) prewarmVisibleAvatars(ctx context.Context) {
	var mxcs []id.ContentURIString
	firstRoom := s.ActiveRoom()
	s.store.WithRLock(func(st *state.Store) {
		if st.Account.AvatarMXC != "" {
			mxcs = append(mxcs, st.Account.AvatarMXC)
		}
		for _, sp := range st.Spaces {
			if sp.AvatarMXC != "" {
				mxcs = append(mxcs, sp.AvatarMXC)
			}
		}
	})
	if firstRoom != "" {
		if evts, err := s.client.GetRoomState(ctx, firstRoom, true, false, false); err == nil && len(evts) > 0 {
			s.ingestRoomState(firstRoom, evts)
		}
		s.store.WithRLock(func(st *state.Store) {
			for _, m := range st.Timelines[firstRoom] {
				if m.SenderAvatarMXC != "" {
					mxcs = append(mxcs, m.SenderAvatarMXC)
				}
			}
		})
	}
	favs, rooms := s.store.RoomsForSpace(s.ActiveSpace(), false)
	for _, r := range favs {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	for _, r := range rooms {
		if r.AvatarMXC != "" {
			mxcs = append(mxcs, r.AvatarMXC)
		}
	}
	prewarmCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	s.media.PrewarmFromDisk(prewarmCtx, mxcs, 96)
}

// Start begins network operations (server version check, verification check, live sync).
func (s *Service) Start(ctx context.Context) error {
	s.preloadStoredCrossSigningSecrets(ctx)
	if err := s.client.Start(ctx); err != nil {
		if errors.Is(err, mautrix.MUnknownToken) || errors.Is(err, mautrix.ErrOAuthInvalidGrant) {
			s.log.Warn().Err(err).Msg("Stored session token is no longer valid, logging out")
			return s.Logout(ctx)
		}
		if s.client.Account != nil && s.awaitingSecrets(ctx) {
			s.log.Info().Msg("Device is verified but its keys are missing, requesting them")
			go s.recoverMissingSecrets(context.WithoutCancel(ctx))
			return nil
		}
		s.log.Warn().Err(err).Msg("client start returned error (will retry when online)")
	}
	s.mu.Lock()
	loaded := s.initialLoaded
	s.mu.Unlock()
	if s.client.IsLoggedIn() {
		if !loaded {
			go s.loadInitialFromDB(ctx)
		}
		go s.fetchInitialPresence(ctx)
	}
	return nil
}

// SetPrefsStore attaches the shared runtime preferences store used for
// device-level notification policy and MSC3890 sync. Call it before Start.
func (s *Service) SetPrefsStore(ps *config.PrefsStore) {
	s.prefs = ps
}

// MediaCacheStats summarizes disk media cache usage.
type MediaCacheStats struct {
	MediaCount int64
	MediaBytes int64
}

// MediaCacheStats returns the current disk media cache entry count and size.
func (s *Service) MediaCacheStats(ctx context.Context) (MediaCacheStats, error) {
	if s == nil || s.cache == nil {
		return MediaCacheStats{}, nil
	}
	st, err := s.cache.Stats(ctx)
	if err != nil {
		return MediaCacheStats{}, err
	}
	return MediaCacheStats{MediaCount: st.MediaCount, MediaBytes: st.MediaBytes}, nil
}

// SetMediaCacheMaxBytes updates the disk media cache byte budget.
func (s *Service) SetMediaCacheMaxBytes(maxBytes int64) {
	if s == nil || s.cache == nil {
		return
	}
	s.cache.SetMaxBytes(maxBytes)
}

// ClearMediaCache clears both the in-memory media cache and disk media cache.
func (s *Service) ClearMediaCache(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if s.media != nil {
		s.media.Clear()
	}
	if s.cache == nil {
		return nil
	}
	return s.cache.ClearMedia(ctx)
}

// SetActiveRoom records the room currently shown by the UI so background
// sync, avatar prewarming, presence fetches, and LRU eviction pin it without
// reading UI navigation state back from state.Store.
func (s *Service) SetActiveRoom(roomID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeRoom = roomID
	s.mu.Unlock()
}

// ActiveRoom returns the room currently pinned as active.
func (s *Service) ActiveRoom() id.RoomID {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	rid := s.activeRoom
	s.mu.Unlock()
	return rid
}

// SetActiveSpace records the rail space currently shown by the UI.
func (s *Service) SetActiveSpace(spaceID id.RoomID) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.activeSpace = spaceID
	s.mu.Unlock()
}

// ActiveSpace returns the rail space currently selected, defaulting to Home.
func (s *Service) ActiveSpace() id.RoomID {
	if s == nil {
		return state.SpaceIDHome
	}
	s.mu.Lock()
	sid := s.activeSpace
	s.mu.Unlock()
	if sid == "" {
		return state.SpaceIDHome
	}
	return sid
}

// InitialSelection returns the restored space and room resolved during local preload.
func (s *Service) InitialSelection() (spaceID, roomID id.RoomID) {
	if s == nil {
		return state.SpaceIDHome, ""
	}
	s.mu.Lock()
	spaceID, roomID = s.activeSpace, s.activeRoom
	s.mu.Unlock()
	if spaceID == "" {
		spaceID = state.SpaceIDHome
	}
	return spaceID, roomID
}

// SetPreferredSelection sets the space and room to restore when loading local state.
func (s *Service) SetPreferredSelection(spaceID, roomID id.RoomID) {
	s.mu.Lock()
	s.preferredSpace = spaceID
	s.preferredRoom = roomID
	s.mu.Unlock()
}

func (s *Service) loadInitialFromDB(ctx context.Context) {
	for batch := range s.client.GetInitialSync(ctx, 64, 0) {
		s.applySyncComplete(batch)
	}
	s.loadReadPositions(ctx)
	s.mu.Lock()
	s.initialLoaded = true
	prefSpace := s.preferredSpace
	prefRoom := s.preferredRoom
	s.mu.Unlock()

	// Restore last selected space & room if still present, else fall back to most recent room.
	s.mu.Lock()
	curSpace := s.activeSpace
	curRoom := s.activeRoom
	s.mu.Unlock()

	var firstSpace, firstRoom id.RoomID
	s.store.WithRLock(func(st *state.Store) {
		firstSpace = curSpace
		if slices.ContainsFunc(st.Spaces, func(sp state.Space) bool { return sp.ID == prefSpace }) {
			firstSpace = prefSpace
		}
		if firstSpace == "" {
			firstSpace = state.SpaceIDHome
		}
		firstRoom = curRoom
		if firstRoom == "" && prefRoom != "" {
			if r, ok := st.Rooms[prefRoom]; ok && !r.IsSpace {
				firstRoom = prefRoom
			}
		}
		if firstRoom == "" {
			for _, r := range st.Rooms {
				if !r.IsSpace {
					if firstRoom == "" || r.SortingTimestamp.After(st.Rooms[firstRoom].SortingTimestamp) {
						firstRoom = r.ID
					}
				}
			}
		}
	})
	s.mu.Lock()
	if s.activeSpace == "" {
		s.activeSpace = firstSpace
	}
	if s.activeRoom == "" && firstRoom != "" {
		s.activeRoom = firstRoom
	}
	s.mu.Unlock()
	s.notify()
	if firstRoom != "" {
		go s.EnsureRoomLoaded(ctx, firstRoom)
	}
}

// Stop gracefully flushes pending read positions, stops sync loops, and closes the database.
func (s *Service) Stop() {
	s.FlushReadPositions()
	s.stopToDevicePoll()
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
	s.DismissVerification()
	s.stopToDevicePoll()
	if err := s.discardUnverifiedSyncToken(ctx); err != nil {
		s.syncToDevicePollState()
		return err
	}
	if err := s.client.Verify(ctx, strings.TrimSpace(recoveryKey)); err != nil {
		s.syncToDevicePollState()
		return err
	}
	go s.loadInitialFromDB(context.Background())
	return nil
}

// Logout clears the session, wipes all in-memory and disk databases/caches,
// reinitializes a clean Matrix client, and returns to the login screen.
func (s *Service) Logout(ctx context.Context) error {
	s.discardPendingReadPositions()
	s.stopToDevicePoll()
	if s.client != nil {
		s.client.Stop()
		s.deleteDeviceNotificationSettings(ctx)
		revokeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if s.client.Account != nil && s.client.Account.RefreshToken != "" {
			_ = s.client.Client.OAuthRevokeToken(revokeCtx)
		} else if s.client.Client != nil && s.client.Client.AccessToken != "" {
			_, _ = s.client.Client.Logout(revokeCtx)
		}
		cancel()
	}
	if s.sqlDB != nil {
		_ = s.sqlDB.Close()
		s.sqlDB = nil
	}
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			s.log.Warn().Err(err).Str("path", p).Msg("Failed to remove matrix database file on logout")
		}
	}

	s.mu.Lock()
	s.initialLoaded = false
	s.preferredSpace = ""
	s.preferredRoom = ""
	s.activeSpace = ""
	s.activeRoom = ""
	s.mu.Unlock()
	s.clearMemoryCaches()
	if err := s.ClearMediaCache(ctx); err != nil {
		s.log.Warn().Err(err).Msg("Failed to clear media cache on logout")
	}

	if err := s.openClient(ctx); err != nil {
		s.log.Error().Err(err).Msg("Failed to reinitialize matrix client after logout")
	} else {
		if err := s.client.DB.Upgrade(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to upgrade fresh client db after logout")
		}
		if err := s.client.CryptoStore.DB.Upgrade(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to upgrade fresh crypto db after logout")
		}
		if err := s.client.Start(ctx); err != nil {
			s.log.Error().Err(err).Msg("Failed to start fresh client after logout")
		}
	}

	s.store.Clear()
	s.store.WithLock(func(st *state.Store) {
		st.Account = state.AccountState{Initialized: true}
		st.Verification = state.Verification{}
	})
	s.notify()
	return nil
}

func (s *Service) clearMemoryCaches() {
	s.mu.Lock()
	clear(s.loadedRooms)
	clear(s.paginating)
	s.roomLRU.Clear()
	clear(s.memberNames)
	clear(s.powerLevels)
	clear(s.createEvents)
	s.eventCache.Clear()
	clear(s.replyFetching)
	clear(s.replyMisses)
	clear(s.presenceFetched)
	clear(s.presenceInflight)
	s.presenceUnsupported = false
	s.mu.Unlock()
}

func (s *Service) evictInactiveRooms(roomIDs []id.RoomID) {
	if len(roomIDs) == 0 {
		return
	}
	s.mu.Lock()
	for _, rid := range roomIDs {
		delete(s.loadedRooms, rid)
		delete(s.memberNames, rid)
		delete(s.powerLevels, rid)
		delete(s.createEvents, rid)
	}
	s.mu.Unlock()

	active := s.ActiveRoom()
	s.store.WithLock(func(st *state.Store) {
		for _, rid := range roomIDs {
			if rid == active {
				continue
			}
			delete(st.Members, rid)
			st.MembersRev[rid]++
			trimTimelineHeadLocked(st, rid, maxInactiveTimelineMsgs)
		}
	})
}

// EnsureRoomLoaded hydrates room member state and timeline messages from hicli's
// local matrix.db first (instant, zero network wait), and only fetches the full
// member list from the server if hicli hasn't cached it yet (HasMemberList == false).
func (s *Service) EnsureRoomLoaded(ctx context.Context, roomID id.RoomID) {
	if roomID == "" || !s.client.IsLoggedIn() {
		return
	}
	s.mu.Lock()
	pinned := s.activeRoom
	evicted := s.roomLRU.Touch(roomID, pinned)
	already := s.loadedRooms[roomID]
	s.loadedRooms[roomID] = true
	s.mu.Unlock()

	if len(evicted) > 0 {
		s.evictInactiveRooms(evicted)
	}
	if already {
		go s.fetchRoomPresence(context.Background(), roomID)
		return
	}

	// 1. Read cached room state (members + power levels) synchronously from local matrix.db
	// so Paginate converts messages with real display names & avatars on the very first pass.
	if evts, err := s.client.GetRoomState(ctx, roomID, true, false, false); err == nil && len(evts) > 0 {
		s.ingestRoomState(roomID, evts)
		s.notify()
	}
	s.LoadRoomPinnedMessages(ctx, roomID)

	// 2. Paginate timeline (hicli serves from local matrix.db first) and, only if
	// hicli hasn't fetched this room's full member list yet, fetch members in parallel.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		resp, err := s.client.Paginate(ctx, roomID, 0, 50, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to paginate room")
			return
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
	}()

	if dbRoom, err := s.client.DB.Room.Get(ctx, roomID); err != nil || dbRoom == nil || !dbRoom.HasMemberList {
		wg.Add(1)
		go func() {
			defer wg.Done()
			evts, err := s.client.GetRoomState(ctx, roomID, true, true, false)
			if err != nil {
				s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to fetch room members")
				return
			}
			s.ingestRoomState(roomID, evts)
			s.notify()
		}()
	}

	wg.Wait()
	go s.fetchRoomPresence(context.Background(), roomID)
}

// earliestTimelineRowID returns the smallest non-zero TimelineRowID in msgs.
// Back-paginated messages in hicli use negative TimelineRowIDs, so both
// negative and positive values must be considered.
func earliestTimelineRowID(msgs []*state.Message) (database.TimelineRowID, bool) {
	var minID database.TimelineRowID
	var found bool
	for _, m := range msgs {
		if m != nil && m.TimelineRowID != 0 && (!found || m.TimelineRowID < minID) {
			minID = m.TimelineRowID
			found = true
		}
	}
	return minID, found
}

// nextPaginationCursor returns the smallest TimelineRowID among cursor and evts.
// Events the timeline does not render count too: hicli serves everything below
// the cursor from its local timeline before asking the server, so a cursor at
// the oldest rendered message would return the same unrendered events forever.
func nextPaginationCursor(cursor database.TimelineRowID, evts []*database.Event) database.TimelineRowID {
	for _, ev := range evts {
		if ev != nil && ev.TimelineRowID != 0 && (cursor == 0 || ev.TimelineRowID < cursor) {
			cursor = ev.TimelineRowID
		}
	}
	return cursor
}

// PaginateOlder loads older history until at least one older message is
// rendered or history is complete. The chat list asks again only once a new
// earliest message appears, so stopping earlier would stall it.
func (s *Service) PaginateOlder(ctx context.Context, roomID id.RoomID) error {
	if roomID == "" || !s.client.IsLoggedIn() {
		return nil
	}
	s.mu.Lock()
	if s.paginating[roomID] {
		s.mu.Unlock()
		return nil
	}
	s.paginating[roomID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.paginating, roomID)
		s.mu.Unlock()
	}()

	var reached bool
	var earliest database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			reached = r.HistoryStart == state.HistoryReached
		}
		earliest, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return nil
	}

	s.store.WithLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			r.LoadingOlder = true
		}
	})
	s.notify()

	defer func() {
		s.store.WithLock(func(st *state.Store) {
			if r, ok := st.Rooms[roomID]; ok {
				r.LoadingOlder = false
			}
		})
		s.notify()
	}()

	cursor := earliest
	for {
		resp, err := s.client.Paginate(ctx, roomID, cursor, 40, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("PaginateOlder failed")
			return err
		}
		s.ingestPagination(roomID, resp)
		var newEarliest database.TimelineRowID
		var newHasMin bool
		s.store.WithRLock(func(st *state.Store) {
			newEarliest, newHasMin = earliestTimelineRowID(st.Timelines[roomID])
		})
		if !resp.HasMore || (newHasMin && (!hasMin || newEarliest < earliest)) {
			return nil
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
}

// LoadMessageContext paginates older messages in roomID until targetEventID is
// present in the room's loaded timeline or no older history remains.
func (s *Service) LoadMessageContext(ctx context.Context, roomID id.RoomID, targetEventID id.EventID) bool {
	if s == nil || s.client == nil || !s.client.IsLoggedIn() || roomID == "" || targetEventID == "" {
		return false
	}

	targetLoaded := func() bool {
		var found bool
		s.store.WithRLock(func(st *state.Store) {
			found = st.MessageIndexLocked(roomID, targetEventID) >= 0
		})
		return found
	}
	if targetLoaded() {
		return true
	}
	var reached bool
	var cursor database.TimelineRowID
	var hasMin bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			reached = r.HistoryStart == state.HistoryReached
		}
		cursor, hasMin = earliestTimelineRowID(st.Timelines[roomID])
	})
	if hasMin && reached {
		return false
	}

	const maxPages = 12
	for page := 0; page < maxPages; page++ {
		resp, err := s.client.Paginate(ctx, roomID, cursor, 50, false)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Stringer("target_event_id", targetEventID).Msg("Failed to load message context")
			return false
		}
		if s.ingestPagination(roomID, resp) {
			s.notify()
		}
		if targetLoaded() {
			return true
		}
		if !resp.HasMore {
			return false
		}
		cursor = nextPaginationCursor(cursor, resp.Events)
	}
	return false
}

// SendText sends a text/markdown message with optimistic UI insertion.
// BuildTextContent constructs a Matrix m.text message payload, rendering
// Markdown to org.matrix.custom.html when formatted is true (and leaving plain
// messages unformatted if no Markdown syntax was present).
func BuildTextContent(text string, formatted bool) *event.MessageEventContent {
	return BuildTextContentWithEmotes(text, formatted, nil)
}

// BuildTextContentWithEmotes constructs a Matrix m.text message payload,
// rendering Markdown and expanding MSC2545 :shortcode: custom emojis into
// <img data-mx-emoticon .../> tags when formatted is true.
func BuildTextContentWithEmotes(text string, formatted bool, packs []state.CustomEmojiPack) *event.MessageEventContent {
	return BuildTextContentFull(text, formatted, packs, nil)
}

// BuildTextContentFull constructs a Matrix m.text message payload, rendering
// Markdown, expanding MSC2545 :shortcode: custom emojis, and converting
// @user:server mentions into matrix.to HTML pills + m.mentions.user_ids.
func BuildTextContentFull(text string, formatted bool, packs []state.CustomEmojiPack, members []state.Member) *event.MessageEventContent {
	if !formatted {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    text,
		}
	}
	emotes := CustomEmojiMap(packs)
	mdInput := text
	var replacements []emotePlaceholder
	if len(emotes) > 0 && strings.Contains(mdInput, ":") {
		var emoteReps []emotePlaceholder
		mdInput, emoteReps = protectCustomEmotesForMarkdown(mdInput, emotes)
		replacements = append(replacements, emoteReps...)
	}
	var mentioned []id.UserID
	if strings.Contains(mdInput, "@") {
		var mentionReps []emotePlaceholder
		mdInput, mentionReps, mentioned = protectUserMentionsForMarkdown(mdInput, members)
		replacements = append(replacements, mentionReps...)
	}
	if strings.Contains(mdInput, "#") && strings.Contains(mdInput, ":") {
		var roomReps []emotePlaceholder
		mdInput, roomReps = protectRoomMentionsForMarkdown(mdInput)
		replacements = append(replacements, roomReps...)
	}
	rendered := format.RenderMarkdown(mdInput, true, false)
	if rendered.MsgType == "" {
		rendered.MsgType = event.MsgText
	}
	rendered.Body = text
	if len(replacements) > 0 {
		if rendered.Format == event.FormatHTML && rendered.FormattedBody != "" {
			rendered.FormattedBody = restoreCustomEmotePlaceholders(rendered.FormattedBody, replacements)
		} else {
			escaped := strings.ReplaceAll(html.EscapeString(mdInput), "\n", "<br/>")
			rendered.Format = event.FormatHTML
			rendered.FormattedBody = restoreCustomEmotePlaceholders(escaped, replacements)
		}
	}
	if len(mentioned) > 0 {
		if rendered.Mentions == nil {
			rendered.Mentions = &event.Mentions{}
		}
		rendered.Mentions.UserIDs = append(rendered.Mentions.UserIDs, mentioned...)
	}
	return &rendered
}

func (s *Service) roomMembersSnapshot(roomID id.RoomID) []state.Member {
	if s == nil || roomID == "" {
		return nil
	}
	var out []state.Member
	s.store.WithRLock(func(st *state.Store) {
		if ms := st.Members[roomID]; len(ms) > 0 {
			out = append([]state.Member(nil), ms...)
		}
	})
	return out
}

// SendText sends a text message into a room (with Markdown formatting,
// MSC2545 custom emoji expansion, and @user mention links unless formatted is false).
func (s *Service) SendText(ctx context.Context, roomID id.RoomID, text string, replyTo *state.ReplyRef, formatted bool) error {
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

	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(text, ":") {
		packs = s.GetCustomEmojiPacks(ctx, roomID)
	}
	var members []state.Member
	if formatted && strings.Contains(text, "@") {
		members = s.roomMembersSnapshot(roomID)
	}
	content := BuildTextContentFull(text, formatted, packs, members)
	// Pass "" as the raw text argument so hicli.SendMessage preserves our
	// pre-built content.Body, content.Format, and content.FormattedBody instead
	// of re-rendering Markdown and overwriting them.
	evt, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, nil, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// SendSticker sends a Matrix m.sticker event to roomID, optionally replying to
// replyTo and attaching MSC4459 image source pack metadata when known.
func (s *Service) SendSticker(ctx context.Context, roomID id.RoomID, sticker state.CustomEmoji, sourcePack *ImageSourcePackRef, replyTo id.EventID) error {
	if s == nil || s.client == nil {
		return errors.New("not connected")
	}
	if roomID == "" || !strings.HasPrefix(string(sticker.URL), "mxc://") {
		return errors.New("invalid sticker")
	}
	body := strings.TrimSpace(sticker.Body)
	if body == "" {
		body = strings.TrimSpace(sticker.Shortcode)
	}
	if body == "" {
		body = "Sticker"
	}
	mimeType := strings.TrimSpace(sticker.MIME)
	if mimeType == "" {
		mimeType = "image/png"
	}
	w, h := sticker.Width, sticker.Height
	if (w <= 0 || h <= 0) && s.media != nil {
		if rgba := s.media.PeekImage(sticker.URL, 256); rgba != nil {
			w = rgba.Bounds().Dx()
			h = rgba.Bounds().Dy()
		}
	}
	if w <= 0 || h <= 0 {
		w, h = 256, 256
	}
	info := map[string]any{
		"mimetype": mimeType,
		"w":        w,
		"h":        h,
	}
	if sticker.Size > 0 {
		info["size"] = sticker.Size
	}
	payload := map[string]any{
		"body": body,
		"url":  string(sticker.URL),
		"info": info,
	}
	if replyTo != "" {
		payload["m.relates_to"] = map[string]any{
			"m.in_reply_to": map[string]any{
				"event_id": string(replyTo),
			},
		}
	}
	if sourcePack != nil && sourcePack.RoomID != "" {
		packMap := map[string]ImageSourcePackRef{string(sticker.URL): *sourcePack}
		payload["m.image_source_packs"] = packMap
		payload["com.beeper.msc4459.image_source_packs"] = packMap
	}
	ev, err := s.client.Send(ctx, roomID, event.EventSticker, payload, false, false)
	if err != nil {
		return err
	}
	if ev != nil {
		s.ingestSingleEvent(roomID, ev)
		s.notify()
	}
	return nil
}

// IsRoomEncrypted reports whether the room has encryption enabled according to
// hicli's local database (falling back to in-memory store state).
func (s *Service) IsRoomEncrypted(ctx context.Context, roomID id.RoomID) bool {
	if s.client != nil && s.client.DB != nil {
		if r, err := s.client.DB.Room.Get(ctx, roomID); err == nil && r != nil {
			return r.EncryptionEvent != nil
		}
	}
	var enc bool
	s.store.WithRLock(func(st *state.Store) {
		if r, ok := st.Rooms[roomID]; ok {
			enc = r.IsEncrypted
		}
	})
	return enc
}

// UploadMedia uploads a local file for the given room, encrypting it when the
// room is encrypted, and reports progress through onProgress.
func (s *Service) UploadMedia(
	ctx context.Context,
	roomID id.RoomID,
	filePath string,
	filename string,
	mimeHint string,
	onProgress func(sent, total int64),
) (*UploadedMedia, error) {
	if s.media == nil {
		return nil, errors.New("media manager unavailable")
	}
	encrypt := s.IsRoomEncrypted(ctx, roomID)
	return s.media.UploadMedia(ctx, filePath, filename, mimeHint, encrypt, onProgress)
}

// SendMedia sends a previously uploaded media message (with an optional
// caption and reply target) and ingests the optimistic event.
func (s *Service) SendMedia(
	ctx context.Context,
	roomID id.RoomID,
	content *event.MessageEventContent,
	caption string,
	replyTo *state.ReplyRef,
) error {
	if content == nil || roomID == "" {
		return nil
	}
	var relatesTo *event.RelatesTo
	if replyTo != nil && replyTo.EventID != "" {
		relatesTo = &event.RelatesTo{
			InReplyTo: &event.InReplyTo{EventID: replyTo.EventID},
		}
	}
	contentCopy := *content
	caption = strings.TrimSpace(caption)
	evt, err := s.client.SendMessage(ctx, roomID, &contentCopy, nil, caption, relatesTo, nil, nil)
	if err != nil {
		return err
	}
	if evt != nil {
		s.ingestSingleEvent(roomID, evt)
		s.notify()
	}
	return nil
}

// ToggleReaction sends or redacts an emoji reaction on an event, updating the
// local timeline state immediately so own reactions appear and disappear live.
func (s *Service) ToggleReaction(ctx context.Context, roomID id.RoomID, eventID id.EventID, emoji string) error {
	if roomID == "" || eventID == "" || emoji == "" {
		return nil
	}

	var reacted bool
	var ownReactionID id.EventID
	s.store.WithRLock(func(st *state.Store) {
		check := func(msgs []*state.Message) {
			for _, m := range msgs {
				if m != nil && m.EventID == eventID {
					for _, r := range m.Reactions {
						if r.Key == emoji && r.Reacted {
							reacted = true
							ownReactionID = r.OwnEventID
						}
					}
				}
			}
		}
		check(st.ActiveTimelineLocked(roomID))
		if !reacted && st.FocusedTimelines[roomID] != nil {
			check(st.Timelines[roomID])
		}
	})

	// If the local state holds a pending echo ID ("~...") or no ID yet, resolve
	// the authoritative server reaction event ID from hicli's local DB.
	if reacted && (ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~")) && s.client != nil && s.client.DB != nil {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil && ev != nil {
			if err := s.client.DB.Event.FillReactionCounts(ctx, roomID, []*database.Event{ev}); err == nil {
				for _, candidate := range ev.OwnReactions[emoji] {
					if candidate != "" && !strings.HasPrefix(string(candidate), "~") {
						ownReactionID = candidate
						break
					}
				}
			}
		}
	}

	if reacted {
		if ownReactionID == "" || strings.HasPrefix(string(ownReactionID), "~") {
			return errors.New("reaction is still sending")
		}
		if _, err := s.client.Client.RedactEvent(ctx, roomID, ownReactionID); err != nil {
			return err
		}
		s.store.WithLock(func(st *state.Store) {
			applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, "", -1)
		})
		s.notify()
		return nil
	}

	var payload any = &event.ReactionEventContent{
		RelatesTo: event.RelatesTo{
			Type:    event.RelAnnotation,
			EventID: eventID,
			Key:     emoji,
		},
	}
	if strings.HasPrefix(emoji, "mxc://") {
		if ref := s.findCustomEmojiSourcePack(ctx, roomID, id.ContentURIString(emoji)); ref != nil {
			packMap := map[string]ImageSourcePackRef{emoji: *ref}
			payload = map[string]any{
				"m.relates_to": map[string]any{
					"rel_type": string(event.RelAnnotation),
					"event_id": string(eventID),
					"key":      emoji,
				},
				"m.image_source_packs":                  packMap,
				"com.beeper.msc4459.image_source_packs": packMap,
			}
		}
	}
	sentEvt, err := s.client.Send(ctx, roomID, event.EventReaction, payload, false, false)
	if err != nil {
		return err
	}
	var ownID id.EventID
	if sentEvt != nil {
		ownID = sentEvt.ID
	}
	s.store.WithLock(func(st *state.Store) {
		applyLocalReactionDeltaLocked(st, roomID, eventID, emoji, ownID, +1)
	})
	s.notify()
	return nil
}

// CanRedactMessage reports whether the logged-in user can delete a message sent
// by sender in roomID (always true for own messages, or when the user's power
// level meets the room's redact threshold, defaulting to 50).
func (s *Service) CanRedactMessage(ctx context.Context, roomID id.RoomID, sender id.UserID) bool {
	if s == nil || roomID == "" {
		return false
	}
	self := s.selfUserID()
	if self == "" {
		return false
	}
	if sender != "" && sender == self {
		return true
	}
	if s.client == nil || s.client.ClientStore == nil {
		return false
	}
	pl, err := s.client.ClientStore.GetPowerLevels(ctx, roomID)
	if err != nil || pl == nil {
		return false
	}
	return pl.GetUserLevel(self) >= pl.Redact()
}

// RedactMessage deletes an event in roomID with an optional reason, updating
// local timeline state immediately so the verbose deletion notice appears live.
func (s *Service) RedactMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID, reason string) error {
	if roomID == "" || eventID == "" {
		return nil
	}
	if strings.HasPrefix(string(eventID), "~") {
		return errors.New("message is still sending")
	}
	reason = strings.TrimSpace(reason)
	var extra mautrix.ReqRedact
	if reason != "" {
		extra.Reason = reason
	}
	if _, err := s.client.Client.RedactEvent(ctx, roomID, eventID, extra); err != nil {
		return err
	}
	self := s.selfUserID()
	selfName := ""
	if self != "" {
		selfName = s.resolveMemberName(roomID, self)
	}
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if msg != nil && msg.EventID == eventID {
					msg.IsRedacted = true
					msg.IsEdited = false
					msg.RedactedBySender = self
					msg.RedactedByName = selfName
					msg.RedactedReason = reason
					msg.Body = ""
					msg.FormattedBody = ""
					msg.MediaMXC = ""
					msg.MediaFile = nil
					msg.Reactions = nil
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

// EditMessage sends an m.replace edit for targetEventID (with Markdown and
// custom emoji expansion when formatted is true) and updates local state live.
func (s *Service) EditMessage(ctx context.Context, roomID id.RoomID, targetEventID id.EventID, newText string, formatted bool) error {
	newText = strings.TrimSpace(newText)
	if roomID == "" || targetEventID == "" || newText == "" {
		return nil
	}
	if strings.HasPrefix(string(targetEventID), "~") {
		return errors.New("message is still sending")
	}
	var packs []state.CustomEmojiPack
	if formatted && strings.Contains(newText, ":") {
		packs = s.GetCustomEmojiPacks(ctx, roomID)
	}
	var members []state.Member
	if formatted && strings.Contains(newText, "@") {
		members = s.roomMembersSnapshot(roomID)
	}
	content := BuildTextContentFull(newText, formatted, packs, members)
	relatesTo := &event.RelatesTo{
		Type:    event.RelReplace,
		EventID: targetEventID,
	}
	if _, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, nil, nil); err != nil {
		return err
	}
	now := time.Now()
	s.store.WithLock(func(st *state.Store) {
		st.ForEachRoomTimelineLocked(roomID, func(msgs []*state.Message) bool {
			changed := false
			for _, msg := range msgs {
				if msg != nil && msg.EventID == targetEventID && !msg.IsRedacted {
					msg.Body = content.Body
					msg.FormattedBody = content.FormattedBody
					msg.IsEdited = true
					msg.EditedAt = now
					changed = true
				}
			}
			return changed
		})
	})
	s.notify()
	return nil
}

// ResendMessage retries sending a failed local event by its transaction ID,
// immediately transitioning the timeline row back to the "sending" state.
func (s *Service) ResendMessage(ctx context.Context, roomID id.RoomID, txnID string) error {
	if roomID == "" || txnID == "" || s.client == nil {
		return nil
	}
	s.store.WithLock(func(st *state.Store) {
		for _, msg := range st.Timelines[roomID] {
			if msg != nil && msg.TransactionID == txnID {
				msg.SendError = ""
				msg.IsPending = true
				st.TimelineRev[roomID]++
				break
			}
		}
	})
	s.notify()

	if _, err := s.client.Resend(ctx, txnID); err != nil {
		s.store.WithLock(func(st *state.Store) {
			for _, msg := range st.Timelines[roomID] {
				if msg != nil && msg.TransactionID == txnID {
					msg.SendError = err.Error()
					msg.IsPending = true
					st.TimelineRev[roomID]++
					break
				}
			}
		})
		s.notify()
		return err
	}
	return nil
}

// CancelFailedMessage discards a failed unsent local event from both hicli's
// database and the in-memory timeline.
func (s *Service) CancelFailedMessage(ctx context.Context, roomID id.RoomID, eventID id.EventID, txnID string) error {
	if roomID == "" || (eventID == "" && txnID == "") {
		return nil
	}
	if s.client != nil && s.client.DB != nil && txnID != "" {
		_, _ = s.client.DB.Exec(ctx, `DELETE FROM timeline WHERE event_rowid IN (SELECT rowid FROM event WHERE room_id = $1 AND transaction_id = $2 AND event_id LIKE '~%')`, roomID, txnID)
		_, _ = s.client.DB.Exec(ctx, `DELETE FROM event WHERE room_id = $1 AND transaction_id = $2 AND event_id LIKE '~%'`, roomID, txnID)
	}
	s.store.WithLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if len(tl) == 0 {
			return
		}
		out := tl[:0]
		removed := false
		for _, msg := range tl {
			if msg != nil && ((txnID != "" && msg.TransactionID == txnID) || (eventID != "" && msg.EventID == eventID)) {
				removed = true
				continue
			}
			out = append(out, msg)
		}
		if removed {
			st.Timelines[roomID] = out
			st.TimelineRev[roomID]++
		}
	})
	s.notify()
	return nil
}

// MarkRead sends a read receipt for the latest event in roomID.
func (s *Service) MarkRead(ctx context.Context, roomID id.RoomID, eventID id.EventID) {
	if roomID == "" || eventID == "" || !s.client.IsLoggedIn() {
		return
	}
	go func() {
		if err := s.client.MarkRead(ctx, roomID, eventID, event.ReceiptTypeRead, ""); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to send read receipt")
		}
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

// JoinRoom joins a room by ID or #alias:server, through the via servers when
// given.
func (s *Service) JoinRoom(ctx context.Context, roomIDOrAlias string, via []string) (id.RoomID, error) {
	resp, err := s.client.Client.JoinRoom(ctx, strings.TrimSpace(roomIDOrAlias), &mautrix.ReqJoinRoom{Via: via})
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
	return s.eventsToSearchHits(resp.Events), nil
}

// SearchServer runs a server-side search across unencrypted rooms on the homeserver.
func (s *Service) SearchServer(ctx context.Context, query string, roomID id.RoomID) ([]state.SearchHit, error) {
	query = strings.TrimSpace(query)
	if query == "" || s.client == nil || s.client.API == nil {
		return nil, nil
	}
	var roomIDs []id.RoomID
	if roomID != "" {
		roomIDs = []id.RoomID{roomID}
	}
	resp, err := s.client.API.SearchServer(ctx, &jsoncmd.SearchServerParams{
		SearchTerm: query,
		RoomIDs:    roomIDs,
		Limit:      50,
		SortByTime: true,
	})
	if err != nil {
		return nil, err
	}
	return s.eventsToSearchHits(resp.Events), nil
}

// GetRecentMentions returns recent synced messages mentioning the current user.
func (s *Service) GetRecentMentions(ctx context.Context) ([]state.SearchHit, error) {
	if s.client == nil {
		return nil, nil
	}
	var selfID id.UserID
	var displayName string
	s.store.WithRLock(func(st *state.Store) {
		selfID = st.Account.UserID
		displayName = strings.TrimSpace(st.Account.DisplayName)
	})
	if selfID == "" {
		return nil, nil
	}
	localpart, _, _ := selfID.Parse()
	terms := []string{string(selfID)}
	if localpart != "" && localpart != string(selfID) {
		terms = append(terms, localpart)
	}
	if displayName != "" && !strings.EqualFold(displayName, localpart) && !strings.EqualFold(displayName, string(selfID)) {
		terms = append(terms, displayName)
	}

	seen := make(map[id.EventID]bool)
	var hits []state.SearchHit
	for _, term := range terms {
		resp, err := s.client.SearchLocal(ctx, &jsoncmd.SearchParams{
			SearchTerm: term,
			Limit:      40,
		})
		if err != nil {
			continue
		}
		for _, evt := range resp.Events {
			if evt == nil || evt.Sender == selfID || seen[evt.ID] {
				continue
			}
			msg := s.convertEvent(evt)
			if msg == nil {
				continue
			}
			seen[evt.ID] = true
			rname := string(evt.RoomID)
			s.store.WithRLock(func(st *state.Store) {
				if r, ok := st.Rooms[evt.RoomID]; ok && r.Name != "" {
					rname = r.Name
				}
			})
			hits = append(hits, state.SearchHit{
				RoomID:     evt.RoomID,
				RoomName:   rname,
				EventID:    evt.ID,
				SenderName: msg.SenderName,
				Body:       msg.Body,
				Timestamp:  msg.Timestamp,
			})
		}
	}
	// Sort newest first.
	for i := 0; i < len(hits); i++ {
		for j := i + 1; j < len(hits); j++ {
			if hits[j].Timestamp.After(hits[i].Timestamp) {
				hits[i], hits[j] = hits[j], hits[i]
			}
		}
	}
	if len(hits) > 50 {
		hits = hits[:50]
	}
	return hits, nil
}

func (s *Service) eventsToSearchHits(evts []*database.Event) []state.SearchHit {
	hits := make([]state.SearchHit, 0, len(evts))
	s.store.WithRLock(func(st *state.Store) {
		for _, evt := range evts {
			if evt == nil {
				continue
			}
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
	return hits
}

func (s *Service) notify() {
	if s.onChange != nil {
		s.onChange()
	}
}
