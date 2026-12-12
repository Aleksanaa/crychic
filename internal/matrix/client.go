// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/liustack/sqlite"
	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"golang.org/x/sync/singleflight"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/state"
)

// Service manages Matrix synchronization, encryption, and actions for the UI state.
type Service struct {
	dirs    config.Dirs
	prefs   *config.PrefsStore
	log     zerolog.Logger
	store   *state.Store
	cache   *cache.Store
	sqlDB   *sql.DB
	client  *hicli.HiClient
	secrets SecretStore

	localCredentialProtection atomic.Uint32
	homeserverTLS             atomic.Pointer[homeserverTLSObserver]

	media    *MediaManager
	verifier *verifier

	onChange        func()
	onSessionState  func(raw any)
	onSessionReload func(ctx context.Context)
	notifications   *notificationQueue

	// pushRulesMu serializes multi-request push rule writes so that two quick
	// changes to one room cannot interleave into a mixed rule set.
	pushRulesMu  sync.Mutex
	invitePermMu sync.Mutex
	ignoreMu     sync.Mutex
	// ignoredUsers is read by convertEvent, which also runs under the store lock.
	ignoredUsers   atomic.Pointer[map[id.UserID]struct{}]
	mediaPreviewMu sync.Mutex
	// keyBackupPrefMu serializes key backup choice writes; keyBackupPrefs is
	// guarded by the store lock.
	keyBackupPrefMu sync.Mutex
	keyBackupPrefs  keyBackupPrefs

	readSaveMu        sync.Mutex
	pendingReadPos    map[id.RoomID]state.ReadPosition
	readSaveDebouncer *debouncer
	readSaveWG        sync.WaitGroup
	readSaveDebounce  time.Duration

	// recentEmojiWriteMu serializes m.recent_emoji writes; recentEmojiMu guards
	// the fields below and is taken inside the store lock when both are held.
	recentEmojiWriteMu   sync.Mutex
	recentEmojiMu        sync.Mutex
	recentEmojiSynced    recentEmojiContent
	recentEmojiPending   []string
	recentEmojiInflight  []string
	recentEmojiDebouncer *debouncer
	recentEmojiDebounce  time.Duration

	idle            atomic.Bool
	presenceWriteMu sync.Mutex
	// loggingOut makes Logout single-flight. A second caller returns at once
	// instead of waiting, because hicli calls Logout via LogoutFunc from inside
	// the sync that the running Logout is stopping.
	loggingOut atomic.Bool
	// lastPresence holds the event.Presence last published for the idle and preference state.
	lastPresence atomic.Value

	typingMu    sync.Mutex
	typingRoom  id.RoomID
	typingUntil time.Time

	mu                sync.Mutex
	initialLoaded     bool
	preferredSpace    id.RoomID
	activeSpace       id.RoomID
	activeRoom        id.RoomID
	loadedRooms       map[id.RoomID]bool
	paginating        map[id.RoomID]bool
	focusedPaginating map[focusedPaginateKey]bool
	roomLRU           *roomLRU
	memberNames       map[id.RoomID]map[id.UserID]memberMeta
	powerLevels       map[id.RoomID]*event.PowerLevelsEventContent
	createEvents      map[id.RoomID]*event.Event
	botCommands       botCommandCache
	joinRules         map[id.RoomID]event.JoinRule
	roomJoinRules     map[id.RoomID]event.JoinRule
	roomMediaPreview  map[id.RoomID]state.MediaPreviewConfig
	revealedMedia     map[id.EventID]struct{}
	canonicalAliases  map[id.RoomID]event.CanonicalAliasEventContent
	eventCache        *eventLRU
	replyFetching     map[id.EventID]bool
	replyMisses       map[id.EventID]bool
	presenceFetched   map[id.UserID]time.Time
	// sentReceipts holds the last receipt sent per room, thread and type.
	sentReceipts           map[receiptKey]id.EventID
	presenceInflight       map[id.UserID]bool
	presenceUnsupported    bool
	spaceHierarchyFetched  map[id.RoomID]time.Time
	spaceHierarchyInflight map[id.RoomID]bool
	serverCaps             ServerCapabilities
	senderInsecure         senderTrustCache
	userProfiles           *lruCache[id.UserID, string]
	// linkPreviews holds nil for URLs known to have no preview.
	linkPreviews     *lruCache[string, *state.LinkPreview]
	linkPreviewGroup singleflight.Group
	// rehostedPreviewImages maps server preview images to our uploads.
	rehostedPreviewImages *lruCache[rehostKey, rehostedImage]
}

// SecretStore keeps small application secrets in the platform's protected store.
type SecretStore interface {
	Get(account string) (string, bool, error)
	Set(account, value string) error
	Delete(account string) error
}

// NewService opens the local database and initializes the Matrix client.
func NewService(dirs config.Dirs, log zerolog.Logger, store *state.Store, cacheStore *cache.Store, onChange func(), secrets ...SecretStore) (*Service, error) {
	svc := &Service{
		dirs:                   dirs,
		log:                    log,
		store:                  store,
		cache:                  cacheStore,
		onChange:               onChange,
		notifications:          newNotificationQueue(),
		loadedRooms:            make(map[id.RoomID]bool),
		paginating:             make(map[id.RoomID]bool),
		focusedPaginating:      make(map[focusedPaginateKey]bool),
		roomLRU:                newRoomLRU(maxLoadedRoomsInMemory),
		memberNames:            make(map[id.RoomID]map[id.UserID]memberMeta),
		powerLevels:            make(map[id.RoomID]*event.PowerLevelsEventContent),
		createEvents:           make(map[id.RoomID]*event.Event),
		botCommands:            make(botCommandCache),
		joinRules:              make(map[id.RoomID]event.JoinRule),
		canonicalAliases:       make(map[id.RoomID]event.CanonicalAliasEventContent),
		eventCache:             newEventLRU(maxCachedEvents),
		replyFetching:          make(map[id.EventID]bool),
		replyMisses:            make(map[id.EventID]bool),
		presenceFetched:        make(map[id.UserID]time.Time),
		sentReceipts:           make(map[receiptKey]id.EventID),
		presenceInflight:       make(map[id.UserID]bool),
		spaceHierarchyFetched:  make(map[id.RoomID]time.Time),
		spaceHierarchyInflight: make(map[id.RoomID]bool),
		serverCaps:             defaultServerCapabilities(),
		senderInsecure:         make(senderTrustCache),
		userProfiles:           newTTLCache[id.UserID, string](userProfileCacheMax, userProfileCacheTTL),
		linkPreviews:           newTTLCache[string, *state.LinkPreview](linkPreviewCacheMax, linkPreviewCacheTTL),
	}
	svc.readSaveDebouncer = newDebouncer(&svc.readSaveMu)
	svc.recentEmojiDebouncer = newDebouncer(&svc.recentEmojiMu)
	svc.onSessionState = svc.handleEvent
	svc.onSessionReload = svc.loadInitialFromDB
	if len(secrets) > 0 {
		svc.secrets = secrets[0]
	}
	if err := svc.openClient(context.Background(), svc.secrets); err != nil {
		return nil, err
	}
	return svc, nil
}

// NewLocalService returns a client-less Service sharing store, for local
// view-state writes (read position, scroll anchor, focused timeline, failed
// send dismissal) when no homeserver service is bound.
func NewLocalService(store *state.Store) *Service {
	return &Service{store: store}
}

func (s *Service) openClient(ctx context.Context, secrets SecretStore) error {
	s.localCredentialProtection.Store(uint32(LocalCredentialProtectionUnknown))
	s.homeserverTLS.Store(nil)
	pickleKey, err := loadOrCreatePickleKey(filepath.Join(s.dirs.Data, "pickle.key"), secrets)
	if err != nil {
		return fmt.Errorf("pickle key: %w", err)
	}
	dbPath := filepath.Join(s.dirs.Data, "matrix.db")
	dsn := fmt.Sprintf("file:%s?_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", dbPath)
	sqlDB, err := sqlite.Open(dsn, searchTextFunction())
	if err != nil {
		return fmt.Errorf("open matrix sqlite db: %w", err)
	}

	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		_ = sqlDB.Close()
		return fmt.Errorf("wrap dbutil db: %w", err)
	}
	rawDB.Log = dbutil.ZeroLogger(s.log.With().Str("component", "db").Logger())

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
	s.client.Crypto.SendKeysMinTrust = sendKeysMinTrust
	s.client.LogoutFunc = s.Logout
	s.client.Client.UserAgent = userAgent()
	s.observeHomeserverTLS(s.client.Client)
	s.seedInitialPresence()
	s.client.SetKeyBackupUploadEnabled(false)
	s.client.Client.Syncer = &presenceSyncer{
		inner: &keyBackupUploadSyncer{
			Syncer: s.client.Client.Syncer,
			client: s.client,
		},
		client:     s.client.Client,
		desired:    s.desiredPresence,
		onPresence: s.ingestPresence,
		onDevicesChanged: func(users []id.UserID) {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
				defer cancel()
				s.refreshSenderTrust(ctx, users)
			}()
		},
	}
	if err := s.initVerification(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return err
	}
	s.media = NewMediaManager(&hicliSession{svc: s}, s.cache)
	if err := s.ensureReadPositionTable(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("init read positions table: %w", err)
	}
	if err := ensureRevealedMediaSchema(ctx, s.sqlDB); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("init revealed media table: %w", err)
	}
	if err := ensureURLPreviewSchema(ctx, s.sqlDB); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("init link preview table: %w", err)
	}
	// The search index's triggers sit on gomuks' event table, so they must
	// exist before the first sync.
	if err := s.client.DB.Upgrade(ctx); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("upgrade client db: %w", err)
	}
	protection := LocalCredentialProtectionDisabled
	if secrets != nil {
		if err := s.client.DB.Account.EncryptTokens(ctx, pickleKey); err != nil {
			_ = sqlDB.Close()
			s.sqlDB = nil
			return fmt.Errorf("protect account tokens: %w", err)
		}
		protection = LocalCredentialProtectionSystemStorage
	}
	if err := ensureSearchIndex(ctx, sqlDB); err != nil {
		_ = sqlDB.Close()
		s.sqlDB = nil
		return fmt.Errorf("init search index: %w", err)
	}
	s.localCredentialProtection.Store(uint32(protection))
	return nil
}
