// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"github.com/rs/zerolog"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/applog"
	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

// lightboxTarget holds the image currently open in the full-size preview dialog.
type lightboxTarget struct {
	EventID         id.EventID
	RoomID          id.RoomID
	UploadID        int    // > 0 when previewing a pending composer image upload
	LocalPath       string // local file path when previewing a pending upload
	MXC             id.ContentURIString
	EncFile         *event.EncryptedFileInfo
	Caption         string
	Filename        string
	MIME            string
	Size            int64
	Width           int
	Height          int
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	SenderColorIdx  int
	Timestamp       time.Time
}

func lightboxTargetFromUpload(u pendingUpload) *lightboxTarget {
	if u.Path == "" {
		return nil
	}
	return &lightboxTarget{
		RoomID:    u.RoomID,
		UploadID:  u.ID,
		LocalPath: u.Path,
		Caption:   u.Filename,
		Filename:  u.Filename,
		MIME:      u.MIME,
		Size:      u.Size,
	}
}

func lightboxTargetFromMessage(m *state.Message) *lightboxTarget {
	if m == nil {
		return nil
	}
	return &lightboxTarget{
		EventID:         m.EventID,
		RoomID:          m.RoomID,
		MXC:             m.MediaMXC,
		EncFile:         m.MediaFile,
		Caption:         m.Body,
		Filename:        m.MediaFilename,
		MIME:            m.MediaMime,
		Size:            m.MediaSize,
		Width:           m.MediaWidth,
		Height:          m.MediaHeight,
		Sender:          m.Sender,
		SenderName:      m.SenderName,
		SenderAbbr:      m.SenderAbbr,
		SenderAvatarMXC: m.SenderAvatarMXC,
		SenderColorIdx:  m.SenderColorIdx,
		Timestamp:       m.Timestamp,
	}
}

// App coordinates Crychic's UI with the Matrix backend.
type App struct {
	dirs   config.Dirs
	prefs  config.Preferences
	store  *state.Store
	cache  *cache.Store
	matrix *matrix.Service
	prof   *uiprof.Recorder

	// prefsSeq numbers prefs snapshots so a slow write never replaces a newer one.
	prefsSeq     uint64
	prefsWriteMu sync.Mutex
	prefsWritten uint64

	// notifyRooms is prefs.Notifications.Rooms for the sync goroutine.
	notifyRooms atomic.Pointer[map[string]config.RoomNotifyOverride]

	scopeMu   sync.RWMutex
	rootCx    *core.Scope
	startOnce sync.Once
	onMount   func()

	// Reactive signals driving fine-grained UI updates
	themeMode         *core.Signal[config.ThemeMode]
	language          *core.Signal[string]
	mediaCacheMB      *core.Signal[int]
	notifyPrefs       *core.Signal[config.NotificationPrefs]
	rev               *core.Signal[uint64]
	rawWidth          *core.Signal[float32]
	mobilePane        *core.Signal[string] // "rooms" or "chat" (used when logical width < 720)
	selectedSpace     *core.Signal[id.RoomID]
	selectedRoom      *core.Signal[id.RoomID]
	selectedInvite    *core.Signal[id.RoomID] // invite shown in place of the selected room
	rightPane         *core.Signal[string]    // inline right sidebar: "", "search", "members", "attachments"
	rightPopup        *core.Signal[string]    // explicit narrow-window popup: "", "search", "members", "attachments"
	leftRoomWidth     *core.Signal[core.Points]
	rightSidebarWidth *core.Signal[core.Points]
	onlyUnread        *core.Signal[bool]
	sortAlpha         *core.Signal[bool]
	favCollapsed      *core.Signal[bool]
	roomCollapsed     *core.Signal[bool]
	lowPrioCollapsed  *core.Signal[bool]
	inviteCollapsed   *core.Signal[bool]
	// collapsedSubSpaces mirrors prefs.CollapsedSubSpaces.
	collapsedSubSpaces *core.Signal[[]string]
	memberQuery        *core.Signal[string]
	composerText       *core.Signal[string]
	replyTo            *core.Signal[*state.ReplyRef]
	editingMsg         *core.Signal[*state.EditRef]
	toastText          *core.Signal[string]

	// Modals
	joinOpen         *core.Signal[bool]
	joinTarget       *core.Signal[string]
	joinVia          joinVia
	settingsOpen     *core.Signal[bool]
	settingsTab      *core.Signal[string]
	downloadsOpen    *core.Signal[bool]
	deleteTarget     *core.Signal[*state.Message]
	leaveRoomTarget  *core.Signal[id.RoomID]
	blockInviteRoom  *core.Signal[id.RoomID]
	msgPropsData     *core.Signal[*matrix.MessageSource]
	lightbox         *core.Signal[*lightboxTarget]
	detailsRoom      *core.Signal[id.RoomID]
	detailsData      *core.Signal[*matrix.RoomDetails]
	userDetailsID    *core.Signal[id.UserID]
	userDetailsData  *core.Signal[*matrix.UserDetails]
	saveEmojiTarget  *core.Signal[*saveEmojiTarget]
	pinnedOpen       *core.Signal[bool]
	inviteRoomTarget *core.Signal[id.RoomID]
	modActionTarget  *core.Signal[*moderationTarget]
	bannedRoomTarget *core.Signal[id.RoomID]

	dismissedPinMu  sync.Mutex
	dismissedPin    map[id.RoomID]id.EventID
	dismissedPinRev *core.Signal[uint64]

	// Optional hooks used in UI tests when a.matrix is nil.
	reactionDetailsFn      func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails
	acceptInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteAndBlockFn func(ctx context.Context, roomID id.RoomID) error

	toastMu    sync.Mutex
	toastTimer *time.Timer

	// exitReport is what the last launch left when it crashed or was killed,
	// until the user saves or dismisses it. Transient toasts cover its toast.
	exitReport           *core.Signal[*applog.ExitReport]
	exitReportAtStart    *applog.ExitReport
	exitReportSaving     bool
	startupCrashes       []applog.Crash
	diagnosticsExporting *core.Signal[bool]

	chatScroll       *chatScrollController
	highlightedEvent *core.Signal[id.EventID]
	highlightMu      sync.Mutex
	highlightTimer   *time.Timer

	dlMu      sync.RWMutex
	downloads []downloadItem
	dlRev     *core.Signal[uint64]

	ulMu     sync.RWMutex
	uploads  []*pendingUpload
	ulNextID int
	ulRev    *core.Signal[uint64]

	// Optional hook used in tests to supply MSC2545 custom emoji packs without a live DB.
	customEmojiPacksFn func(id.RoomID) []state.CustomEmojiPack
	stickerPacksFn     func(id.RoomID) []state.CustomEmojiPack
}

// NewApp constructs the UI controller.
func NewApp(dirs config.Dirs, prefs config.Preferences, store *state.Store, cacheStore *cache.Store) *App {
	a := &App{
		dirs:  dirs,
		prefs: prefs,
		store: store,
		cache: cacheStore,
	}
	a.chatScroll = newChatScrollController(a)
	rooms := prefs.Notifications.Rooms
	a.notifyRooms.Store(&rooms)
	return a
}

// SetProfiler attaches an optional UI flight recorder (nil disables tracing).
func (a *App) SetProfiler(p *uiprof.Recorder) {
	a.prof = p
	if a.chatScroll != nil {
		a.chatScroll.prof = p
		if a.chatScroll.vlist != nil {
			a.chatScroll.vlist.prof = p
		}
	}
}

// BindMatrix attaches the Matrix service and optional startup callback once initialized.
func (a *App) BindMatrix(svc *matrix.Service, onMount func()) {
	a.matrix = svc
	if svc != nil {
		svc.SetNotificationHandler(a)
	}
	a.onMount = onMount
}

// NotifyStateChanged schedules a coalesced UI update on the main thread.
func (a *App) NotifyStateChanged() {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx == nil || a.rev == nil {
		return
	}
	cx.Post(func() {
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
		a.store.WithRLock(func(st *state.Store) {
			if st.SelectedRoom != "" && a.selectedRoom.Get() == "" {
				if st.SelectedSpace != "" {
					a.selectedSpace.Set(st.SelectedSpace)
				}
				a.selectedRoom.Set(st.SelectedRoom)
			}
		})
	})
}

const appTitle = "Crychic"

// windowTitle names the app, followed by the room the window shows if any.
func (a *App) windowTitle() string {
	_ = a.rev.Get()
	roomID := a.selectedRoom.Get()
	if a.isCompact() && a.mobilePane.Get() != "chat" {
		return appTitle
	}
	title := appTitle
	a.store.WithRLock(func(st *state.Store) {
		if !st.Account.LoggedIn || !st.Account.Verified {
			return
		}
		if inv, ok := st.Invites[a.selectedInvite.Get()]; ok {
			title = appTitle + " - " + inv.Name
			return
		}
		if r, ok := st.Rooms[roomID]; ok && r.Name != "" {
			title = appTitle + " - " + r.Name
		}
	})
	return title
}

func (a *App) logicalWidth() float32 {
	if a.rawWidth == nil {
		return 0
	}
	w := a.rawWidth.Get()
	if w <= 0 {
		return 0
	}
	return w
}

func (a *App) isCompact() bool {
	w := a.logicalWidth()
	return w > 0 && w < 720
}

func (a *App) isWide() bool {
	w := a.logicalWidth()
	return w == 0 || w >= 1080
}

func (a *App) setMediaCacheMB(next int) {
	if next < 128 {
		next = 128
	}
	if next > 8192 {
		next = 8192
	}
	if a.mediaCacheMB.Get() == next {
		return
	}
	a.mediaCacheMB.Set(next)
	a.prefs.MediaCacheMB = next
	if a.cache != nil {
		a.cache.SetMaxBytes(int64(next) * 1024 * 1024)
	}
	a.savePrefs()
}

func (a *App) palette() Palette {
	return PaletteFor(a.themeMode.Get())
}

func (a *App) toggleTheme(cx *core.Scope) {
	next := config.ThemeLatte
	if a.themeMode.Get() == config.ThemeLatte {
		next = config.ThemeMocha
	}
	a.themeMode.Set(next)
	if next == config.ThemeLatte {
		cx.SetAppearance(core.AppearanceLight)
		a.showToast(locales.ThemeToastLatte(cx))
	} else {
		cx.SetAppearance(core.AppearanceDark)
		a.showToast(locales.ThemeToastMocha(cx))
	}
	a.prefs.Theme = next
	a.savePrefs()
}

func (a *App) setLanguage(cx *core.Scope, lang string) {
	if a.language != nil {
		a.language.Set(lang)
	}
	cx.SetLocale(lang)
	a.prefs.Language = lang
	a.savePrefs()
}

// languageDisplayName names lang in itself, or "Follow system" in the active language for "".
func (a *App) languageDisplayName(cx *core.Scope, lang string) string {
	if lang == "" {
		return locales.LanguageSystem(cx)
	}
	return locales.In(lang).LanguageName()
}

// spaceDisplayName returns the localized label for virtual spaces and the raw
// Matrix room name for real spaces.
func (a *App) spaceDisplayName(cx *core.Scope, sp state.Space) string {
	switch sp.Kind {
	case state.SpaceHome:
		return locales.SpaceHome(cx)
	case state.SpaceDMs:
		return locales.SpaceDMs(cx)
	default:
		return sp.Name
	}
}

func (a *App) savePrefs() {
	a.prefsSeq++
	go a.writePrefs(a.prefsSeq, a.prefs.Clone())
}

// FlushPreferences writes the preferences, the window frame included, before
// the process exits. Call it after nsgo.Run returns.
func (a *App) FlushPreferences() {
	a.prefsSeq++
	a.writePrefs(a.prefsSeq, a.prefs.Clone())
}

func (a *App) writePrefs(seq uint64, snap config.Preferences) {
	a.prefsWriteMu.Lock()
	defer a.prefsWriteMu.Unlock()
	if seq <= a.prefsWritten {
		return
	}
	a.prefsWritten = seq
	if err := config.SavePreferences(a.dirs.Config, snap); err != nil {
		zerolog.Ctx(context.Background()).Warn().Err(err).Msg("Failed to save preferences")
	}
}

// trackWindowFrame keeps the window's last normal frame and maximized state
// in prefs for FlushPreferences. Full screen is not restored, so a full screen
// window keeps the state it had before.
func (a *App) trackWindowFrame(cx *core.Scope) {
	cx.Effect(func() {
		frame, maximized := desktop.Frame(cx), desktop.Maximized(cx)
		if desktop.FullScreen(cx) || desktop.Minimized(cx) {
			return
		}
		a.prefs.WindowMaximized = maximized
		if maximized || frame.Width <= 0 || frame.Height <= 0 {
			return
		}
		a.prefs.WindowWidth = int(math.Round(float64(frame.Width)))
		a.prefs.WindowHeight = int(math.Round(float64(frame.Height)))
		a.prefs.WindowPlaced = frame.Move
		if frame.Move {
			a.prefs.WindowX = int(math.Round(float64(frame.X)))
			a.prefs.WindowY = int(math.Round(float64(frame.Y)))
		}
	})
}

func (a *App) toggleRightPane(pane string) {
	if a.isWide() {
		if a.rightPane == nil {
			return
		}
		next := pane
		if a.rightPane.Get() == pane {
			next = ""
		}
		a.rightPane.Set(next)
		a.prefs.ShowMembers = next == "members"
		a.savePrefs()
		return
	}
	if a.rightPopup == nil {
		return
	}
	next := pane
	if a.rightPopup.Get() == pane {
		next = ""
	}
	a.rightPopup.Set(next)
}

func (a *App) openRightPane(pane string) {
	if a.isWide() {
		if a.rightPane != nil {
			a.rightPane.Set(pane)
		}
		return
	}
	if a.rightPopup != nil {
		a.rightPopup.Set(pane)
	}
}

func (a *App) isRightPaneActive(pane string) bool {
	if a.isWide() {
		return a.rightPane != nil && a.rightPane.Get() == pane
	}
	return a.rightPopup != nil && a.rightPopup.Get() == pane
}

func (a *App) selectSpace(spaceID id.RoomID) {
	prevSpace := a.selectedSpace.Get()
	a.prof.Record(uiprof.ActorUser, "user.select_space", string(a.selectedRoom.Get()), map[string]any{
		"from_space": string(prevSpace),
		"to_space":   string(spaceID),
	})
	a.store.WithLock(func(st *state.Store) {
		st.SelectedSpace = spaceID
	})
	a.selectedInvite.Set("")
	a.selectedSpace.Set(spaceID)
	a.prefs.LastSpace = string(spaceID)

	// In compact/mobile view, switching spaces shows that space's room list
	// instead of pushing straight into the chat view.
	if a.isCompact() {
		a.mobilePane.Set("list")
		a.savePrefs()
		return
	}

	// Restore the last opened room in this space if it still belongs to the space.
	allFavs, allRooms := a.store.RoomsForSelectedSpace(false)
	if remembered := id.RoomID(a.prefs.LastSpaceRooms[string(spaceID)]); remembered != "" {
		found := false
		for _, r := range allFavs {
			if r.ID == remembered {
				found = true
				break
			}
		}
		if !found {
			for _, r := range allRooms {
				if r.ID == remembered {
					found = true
					break
				}
			}
		}
		if found {
			a.selectRoom(remembered)
			return
		}
	}

	favs, rooms := a.store.RoomsForSelectedSpace(a.onlyUnread.Get())
	if len(rooms) > 0 {
		a.selectRoom(rooms[0].ID)
		return
	}
	if len(favs) > 0 {
		a.selectRoom(favs[0].ID)
		return
	}
	a.savePrefs()
}

// setSubSpaceCollapsed collapses or expands a sub-space group in the room
// sidebar and remembers the choice across restarts.
func (a *App) setSubSpaceCollapsed(spaceID id.RoomID, collapsed bool) {
	list := slices.DeleteFunc(slices.Clone(a.collapsedSubSpaces.Get()), func(s string) bool { return s == string(spaceID) })
	if collapsed {
		list = append(list, string(spaceID))
		slices.Sort(list)
	}
	a.collapsedSubSpaces.Set(list)
	a.prefs.CollapsedSubSpaces = slices.Clone(list)
	a.savePrefs()
}

func (a *App) selectRoom(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	a.selectedInvite.Set("")
	a.closeRoomNotification(roomID)
	prev := a.selectedRoom.Get()
	a.prof.Record(uiprof.ActorUser, "user.select_room", string(roomID), map[string]any{
		"from_room": string(prev),
		"to_room":   string(roomID),
	})
	if prev == roomID {
		if a.isCompact() {
			a.mobilePane.Set("chat")
		}
		return
	}
	if prev != "" {
		draft := a.composerText.Get()
		a.store.WithLock(func(st *state.Store) {
			st.Drafts[prev] = draft
		})
	}
	a.chatScroll.SnapshotAndLeaveRoom(prev, roomID)

	var nextDraft string
	var latestEvtID id.EventID
	var unreadAfterRead int
	var hasScrollAnchor bool
	a.store.WithLock(func(st *state.Store) {
		st.SelectedRoom = roomID
		nextDraft = st.Drafts[roomID]
		hasScrollAnchor = st.ReadPositions[roomID].ScrollAnchorID != ""
		unreadAfterRead, _ = st.UnreadCountAfterReadLocked(roomID)
		if unreadAfterRead == 0 && !hasScrollAnchor {
			if r, ok := st.Rooms[roomID]; ok {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.UnreadHighlights = 0
				r.MarkedUnread = false
			}
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latestEvtID = tl[len(tl)-1].EventID
			}
		}
		st.RebuildSpacesLocked()
	})

	a.selectedRoom.Set(roomID)
	curSpace := a.selectedSpace.Get()
	if curSpace == "" {
		curSpace = state.SpaceIDHome
	}
	a.prefs.LastSpace = string(curSpace)
	a.prefs.LastRoom = string(roomID)
	if a.prefs.LastSpaceRooms == nil {
		a.prefs.LastSpaceRooms = make(map[string]string)
	}
	a.prefs.LastSpaceRooms[string(curSpace)] = string(roomID)
	a.savePrefs()
	a.composerText.Set(nextDraft)
	a.replyTo.Set(nil)
	a.editingMsg.Set(nil)
	if a.rightPopup != nil && a.rightPopup.Get() != "" {
		a.rightPopup.Set("")
	}
	if a.isCompact() {
		a.mobilePane.Set("chat")
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })

	if a.matrix != nil {
		go a.matrix.EnsureRoomLoaded(context.Background(), roomID)
		if unreadAfterRead == 0 && latestEvtID != "" {
			a.matrix.MarkRead(context.Background(), roomID, latestEvtID)
		}
	}
}

func (a *App) showToast(msg string) {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	if cx == nil || a.toastText == nil {
		return
	}
	cx.Post(func() {
		a.toastText.Set(msg)
	})
	a.toastMu.Lock()
	if a.toastTimer != nil {
		a.toastTimer.Stop()
	}
	a.toastTimer = time.AfterFunc(2600*time.Millisecond, func() {
		cx.Post(func() {
			if a.toastText.Get() == msg {
				a.toastText.Set("")
			}
		})
	})
	a.toastMu.Unlock()
}

// Root builds the root component tree once; signals drive all updates.
func (a *App) Root(cx *core.Scope) core.Node {
	cx.SetTheme(BuildTheme())
	if a.prefs.Theme == config.ThemeLatte {
		cx.SetAppearance(core.AppearanceLight)
	} else {
		cx.SetAppearance(core.AppearanceDark)
	}
	if a.prefs.Language != "" {
		cx.SetLocale(a.prefs.Language)
	}
	sbTheme := nsui.ScrollbarTheme(cx)
	sbTheme.Mode = base.ScrollbarHover
	if sbTheme.Vertical != nil {
		sbTheme.Vertical.Style.Width = core.Pt(12)
	}
	if sbTheme.Horizontal != nil {
		sbTheme.Horizontal.Style.Height = core.Pt(12)
	}
	base.SetScrollbarTheme(cx, sbTheme)

	var initialSpace, initialRoom id.RoomID
	a.store.WithRLock(func(st *state.Store) {
		initialSpace = st.SelectedSpace
		initialRoom = st.SelectedRoom
	})
	if initialSpace == "" {
		initialSpace = state.SpaceIDHome
	}

	a.themeMode = core.NewSignal(cx, a.prefs.Theme)
	a.language = core.NewSignal(cx, a.prefs.Language)
	a.mediaCacheMB = core.NewSignal(cx, a.prefs.MediaCacheMB)
	a.notifyPrefs = core.NewSignalFunc(cx, a.prefs.Notifications, nil)
	a.rev = core.NewSignal(cx, uint64(1))
	a.rawWidth = core.NewSignal(cx, float32(a.prefs.WindowWidth))
	a.mobilePane = core.NewSignal(cx, "rooms")
	initialRightPane := ""
	if a.prefs.ShowMembers {
		initialRightPane = "members"
	}
	a.selectedSpace = core.NewSignal(cx, initialSpace)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.selectedInvite = core.NewSignal[id.RoomID](cx, "")
	a.rightPane = core.NewSignal(cx, initialRightPane)
	a.rightPopup = core.NewSignal(cx, "")
	a.leftRoomWidth = core.NewSignal(cx, core.Points(a.prefs.LeftSidebarWidth))
	a.rightSidebarWidth = core.NewSignal(cx, core.Points(a.prefs.RightSidebarWidth))
	a.onlyUnread = core.NewSignal(cx, false)
	a.sortAlpha = core.NewSignal(cx, false)
	a.favCollapsed = core.NewSignal(cx, false)
	a.roomCollapsed = core.NewSignal(cx, false)
	a.lowPrioCollapsed = core.NewSignal(cx, false)
	a.inviteCollapsed = core.NewSignal(cx, false)
	a.collapsedSubSpaces = core.NewSignalFunc(cx, slices.Clone(a.prefs.CollapsedSubSpaces), slices.Equal[[]string])
	a.memberQuery = core.NewSignal(cx, "")
	a.composerText = core.NewSignal(cx, "")
	a.replyTo = core.NewSignal[*state.ReplyRef](cx, nil)
	a.editingMsg = core.NewSignal[*state.EditRef](cx, nil)
	a.highlightedEvent = core.NewSignal[id.EventID](cx, "")
	a.toastText = core.NewSignal(cx, "")
	a.exitReport = core.NewSignal(cx, a.exitReportAtStart)
	a.diagnosticsExporting = core.NewSignal(cx, false)
	a.dlRev = core.NewSignal(cx, uint64(0))
	a.ulRev = core.NewSignal(cx, uint64(0))

	a.joinOpen = core.NewSignal(cx, false)
	a.joinTarget = core.NewSignal(cx, "")
	a.settingsOpen = core.NewSignal(cx, false)
	a.settingsTab = core.NewSignal(cx, "profile")
	a.downloadsOpen = core.NewSignal(cx, false)
	a.deleteTarget = core.NewSignal[*state.Message](cx, nil)
	a.leaveRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.blockInviteRoom = core.NewSignal[id.RoomID](cx, "")
	a.msgPropsData = core.NewSignal[*matrix.MessageSource](cx, nil)
	a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
	a.detailsRoom = core.NewSignal[id.RoomID](cx, "")
	a.detailsData = core.NewSignal[*matrix.RoomDetails](cx, nil)
	a.userDetailsID = core.NewSignal[id.UserID](cx, "")
	a.userDetailsData = core.NewSignal[*matrix.UserDetails](cx, nil)
	a.saveEmojiTarget = core.NewSignal[*saveEmojiTarget](cx, nil)
	a.pinnedOpen = core.NewSignal(cx, false)
	a.inviteRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.modActionTarget = core.NewSignal[*moderationTarget](cx, nil)
	a.bannedRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.dismissedPin = make(map[id.RoomID]id.EventID)
	a.dismissedPinRev = core.NewSignal[uint64](cx, 0)

	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()

	cx.Effect(func() {
		syncInputMenuTheme(a.palette())
	})

	windowTitle := core.NewMemo(cx, a.windowTitle)
	cx.Effect(func() {
		desktop.SetTitle(cx, windowTitle.Get())
	})
	a.trackWindowFrame(cx)
	a.handleNotificationPresses(cx)
	a.askNotificationPermission(cx)
	a.syncDeviceNotifications(cx)
	a.showBadge(cx)

	a.prof.Record(uiprof.ActorUI, "startup.root_mounted", string(initialRoom), map[string]any{
		"initial_space": string(initialSpace),
		"initial_room":  string(initialRoom),
	})

	if a.onMount != nil {
		a.startOnce.Do(a.onMount)
	}

	return core.View{
		OnLayout: func(b core.Bounds) {
			if w := float32(b.Size.Width); w > 0 && w != a.rawWidth.Get() {
				a.prof.Record(uiprof.ActorUser, "user.window_resize", string(a.selectedRoom.Get()), map[string]any{
					"w": float32(b.Size.Width),
					"h": float32(b.Size.Height),
				})
				a.rawWidth.Set(w)
				if a.isWide() && a.rightPopup != nil && a.rightPopup.Get() != "" {
					a.rightPopup.Set("")
				}
			}
		},
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				FlexGrow:   1,
				Width:      core.Pct(100),
				Height:     core.Pct(100),
				Overflow:   core.Hidden,
				Background: p.ViewBG,
			}
		},
		Children: []core.Node{
			// Root application surface (1:1 pixel coordinates for crisp Pango
			// rendering and exact text-selection / context-menu hit testing).
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:      core.Pct(100),
						Height:     core.Pct(100),
						Background: p.ViewBG,
						Color:      p.Text,
						FontSize:   14,
					}
				},
				Children: []core.Node{
					core.Show{
						When: func() bool {
							_ = a.rev.Get()
							var loggedIn, verified bool
							a.store.WithRLock(func(st *state.Store) {
								loggedIn = st.Account.LoggedIn
								verified = st.Account.Verified
							})
							return loggedIn && verified
						},
						Then: func(cx *core.Scope) core.Node {
							return a.workspaceView(cx)
						},
						Else: func(cx *core.Scope) core.Node {
							return a.loginView(cx)
						},
					},
					a.joinRoomDialog(cx),
					a.searchDialog(cx),
					a.settingsDialog(cx),
					a.membersDialog(cx),
					a.downloadsDialog(cx),
					a.attachmentsDialog(cx),
					a.detailsDialog(cx),
					a.pinnedMessagesDialog(cx),
					a.leaveRoomDialog(cx),
					a.blockInviterDialog(cx),
					a.inviteUserDialog(cx),
					a.moderationConfirmDialog(cx),
					a.bannedMembersDialog(cx),
					a.deleteMessageDialog(cx),
					a.messagePropertiesDialog(cx),
					a.saveCustomEmojiDialog(cx),
					a.userDetailsDialog(cx),
					a.verificationDialog(cx),
					a.imageLightboxDialog(cx),
					a.toastOverlay(cx),
				},
			},
		},
	}
}

const (
	spaceRailWidth       core.Points = 60
	defaultLeftRoomWidth core.Points = 256
	minLeftRoomWidth     core.Points = 180
	maxLeftRoomWidth     core.Points = 420
	defaultRightSidebarW core.Points = 318
	minRightSidebarW     core.Points = 240
	maxRightSidebarW     core.Points = 520
	minChatPaneWidth     core.Points = 320
)

func (a *App) clampedLeftRoomWidth() core.Points {
	w := defaultLeftRoomWidth
	if a.leftRoomWidth != nil {
		w = a.leftRoomWidth.Get()
	}
	if w < minLeftRoomWidth {
		w = minLeftRoomWidth
	}
	if w > maxLeftRoomWidth {
		w = maxLeftRoomWidth
	}
	if avail := core.Points(a.logicalWidth()); avail > 0 {
		reserve := spaceRailWidth + minChatPaneWidth
		if a.rightPane != nil && a.rightPane.Get() != "" && a.isWide() {
			rw := defaultRightSidebarW
			if a.rightSidebarWidth != nil {
				rw = a.rightSidebarWidth.Get()
			}
			reserve += rw
		}
		if maxFit := avail - reserve; maxFit >= minLeftRoomWidth && w > maxFit {
			w = maxFit
		}
	}
	return w
}

func (a *App) clampedRightSidebarWidth() core.Points {
	w := defaultRightSidebarW
	if a.rightSidebarWidth != nil {
		w = a.rightSidebarWidth.Get()
	}
	if w < minRightSidebarW {
		w = minRightSidebarW
	}
	if w > maxRightSidebarW {
		w = maxRightSidebarW
	}
	if avail := core.Points(a.logicalWidth()); avail > 0 {
		lw := defaultLeftRoomWidth
		if a.leftRoomWidth != nil {
			lw = a.leftRoomWidth.Get()
		}
		reserve := spaceRailWidth + lw + minChatPaneWidth
		if maxFit := avail - reserve; maxFit >= minRightSidebarW && w > maxFit {
			w = maxFit
		}
	}
	return w
}

func (a *App) sidebarResizeHandle(
	cx *core.Scope,
	label string,
	getStart func() core.Points,
	onResize func(start, delta core.Points, commit bool),
	onReset func(),
) core.Node {
	var start core.Points
	hovered := core.NewSignal(cx, base.HandleIdle)
	return base.ResizeHandle{
		Label:         label,
		Thickness:     6,
		OnStateChange: hovered.Set,
		OnDragStart:   func() { start = getStart() },
		OnDragMove:    func(d core.Points) { onResize(start, d, false) },
		OnDragEnd:     func(d core.Points) { onResize(start, d, true) },
		OnDoublePress: onReset,
		StyleFunc: func() core.Style {
			p := a.palette()
			w := core.Points(1)
			bg := p.Hairline
			if st := hovered.Get(); st == base.HandleHovered || st == base.HandleDragging {
				w = 2
				bg = p.Surface2
			}
			return core.Style{
				Width:      core.Pt(w),
				Height:     core.Pct(100),
				Background: bg,
			}
		},
	}
}

func (a *App) workspaceView(cx *core.Scope) core.Node {
	leftShell := func(cx *core.Scope, fullWidth bool) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				st := core.Style{
					Direction:  core.Column,
					Background: p.SidebarBG,
				}
				if fullWidth {
					st.FlexGrow = 1
					st.Width = core.Pct(100)
				} else {
					st.Width = core.Pt(spaceRailWidth + a.clampedLeftRoomWidth())
					st.FlexShrink = core.NoShrink
				}
				return st
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						FlexGrow:  1,
						Direction: core.Row,
						MinHeight: core.Pt(0),
					},
					Children: []core.Node{
						a.spaceRail(cx),
						a.roomSidebar(cx),
					},
				},
				a.userBar(cx),
			},
		}
	}

	leftHandle := a.sidebarResizeHandle(
		cx,
		locales.AppResizeRoomSidebar(cx),
		func() core.Points { return a.clampedLeftRoomWidth() },
		func(start, delta core.Points, commit bool) {
			next := start + delta
			if next < minLeftRoomWidth {
				next = minLeftRoomWidth
			}
			if next > maxLeftRoomWidth {
				next = maxLeftRoomWidth
			}
			a.leftRoomWidth.Set(next)
			if commit {
				a.prefs.LeftSidebarWidth = int(math.Round(float64(next)))
				a.savePrefs()
			}
		},
		func() {
			a.leftRoomWidth.Set(defaultLeftRoomWidth)
			a.prefs.LeftSidebarWidth = int(defaultLeftRoomWidth)
			a.savePrefs()
		},
	)

	rightResizing := core.NewSignal(cx, false)
	lastRightPane := core.NewSignal(cx, "members")
	cx.Effect(func() {
		if p := a.rightPane.Get(); p != "" {
			lastRightPane.Set(p)
		}
	})

	rightHandle := a.sidebarResizeHandle(
		cx,
		locales.AppResizeRightSidebar(cx),
		func() core.Points { return a.clampedRightSidebarWidth() },
		func(start, delta core.Points, commit bool) {
			rightResizing.Set(!commit)
			next := start - delta
			if next < minRightSidebarW {
				next = minRightSidebarW
			}
			if next > maxRightSidebarW {
				next = maxRightSidebarW
			}
			a.rightSidebarWidth.Set(next)
			if commit {
				a.prefs.RightSidebarWidth = int(math.Round(float64(next)))
				a.savePrefs()
			}
		},
		func() {
			rightResizing.Set(false)
			a.rightSidebarWidth.Set(defaultRightSidebarW)
			a.prefs.RightSidebarWidth = int(defaultRightSidebarW)
			a.savePrefs()
		},
	)

	return core.Show{
		When: a.isCompact,
		// Compact (phone / narrow window): animated push/pop navigation (no resize handles)
		Then: func(cx *core.Scope) core.Node {
			navTransition := core.Transition{
				Duration:   240 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionTransform | core.TransitionOpacity,
			}
			return core.View{
				Style: core.Style{
					FlexGrow: 1,
					Width:    core.Pct(100),
					Height:   core.Pct(100),
					Position: core.Relative,
					Overflow: core.Hidden,
				},
				Children: []core.Node{
					// Room list layer (subtle parallax shift when conversation pushes over it)
					core.View{
						StyleFunc: func() core.Style {
							inChat := a.mobilePane.Get() == "chat"
							tx := core.Points(0)
							op := core.Alpha(1)
							pe := core.PointerEventsAuto
							if inChat {
								w := cx.Env().Window().Width
								if w <= 0 {
									w = 480
								}
								tx = -w * 0.28
								op = core.Alpha(0.6)
								pe = core.PointerEventsNone
							}
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Width:         core.Pct(100),
								Height:        core.Pct(100),
								Opacity:       op,
								PointerEvents: pe,
								Transform:     core.Transform{TranslateX: tx},
								Transition:    navTransition,
							}
						},
						Children: []core.Node{leftShell(cx, true)},
					},
					// Conversation layer (slides in from the right edge)
					core.View{
						StyleFunc: func() core.Style {
							inChat := a.mobilePane.Get() == "chat"
							tx := core.Points(0)
							op := core.Alpha(1)
							pe := core.PointerEventsAuto
							if !inChat {
								w := cx.Env().Window().Width
								if w <= 0 {
									w = 480
								}
								tx = w
								op = core.Alpha(0.95)
								pe = core.PointerEventsNone
							}
							return core.Style{
								Position:      core.Absolute,
								Left:          core.Pt(0),
								Top:           core.Pt(0),
								Width:         core.Pct(100),
								Height:        core.Pct(100),
								Opacity:       op,
								PointerEvents: pe,
								Background:    a.palette().ViewBG,
								Transform:     core.Transform{TranslateX: tx},
								Transition:    navTransition,
							}
						},
						Children: []core.Node{a.mainPane(cx)},
					},
				},
			}
		},
		// Medium & Wide desktop: adaptive resizable split panes
		Else: func(cx *core.Scope) core.Node {
			rightOpen := func() bool { return a.rightPane.Get() != "" && a.isWide() && a.selectedInvite.Get() == "" }
			return core.View{
				Style: core.Style{
					FlexGrow:  1,
					Direction: core.Row,
					Width:     core.Pct(100),
					Height:    core.Pct(100),
				},
				Children: []core.Node{
					leftShell(cx, false),
					leftHandle,
					a.mainPane(cx),
					core.Show{
						When: rightOpen,
						Then: func(cx *core.Scope) core.Node {
							return rightHandle
						},
					},
					core.View{
						StyleFunc: func() core.Style {
							open := rightOpen()
							w := core.Points(0)
							tx := core.Points(24)
							op := core.Alpha(0)
							pe := core.PointerEventsNone
							if open {
								w = a.clampedRightSidebarWidth()
								tx = 0
								op = core.Alpha(1)
								pe = core.PointerEventsAuto
							}
							var tr core.Transition
							if !rightResizing.Get() {
								tr = core.Transition{
									Duration:   220 * time.Millisecond,
									Easing:     snappyCurve,
									Properties: core.TransitionLayout | core.TransitionOpacity | core.TransitionTransform,
								}
							}
							return core.Style{
								Width:         core.Pt(w),
								FlexShrink:    core.NoShrink,
								Height:        core.Pct(100),
								Overflow:      core.Hidden,
								Opacity:       op,
								PointerEvents: pe,
								Transform:     core.Transform{TranslateX: tx},
								Transition:    tr,
							}
						},
						Children: []core.Node{
							a.rightSidebar(cx, lastRightPane),
						},
					},
				},
			}
		},
	}
}

// rightSidebar renders Search, Members, or Attachments inline on wide windows.
func (a *App) rightSidebar(cx *core.Scope, activePane *core.Signal[string]) core.Node {
	paneKind := func() string {
		if p := a.rightPane.Get(); p != "" {
			return p
		}
		return activePane.Get()
	}
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:      core.Pt(a.clampedRightSidebarWidth()),
				FlexShrink: core.NoShrink,
				Height:     core.Pct(100),
				Direction:  core.Column,
				Background: p.SidebarBG,
			}
		},
		Children: []core.Node{
			// Unified 48pt sidebar header aligned with the chat header
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 8},
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							switch paneKind() {
							case "search":
								return locales.ModalSearchTitle(cx)
							case "attachments":
								return locales.AttachTitle(cx)
							default:
								return locales.MembersTitle(cx)
							}
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					a.adwCloseButton(cx, func() {
						a.rightPane.Set("")
						a.prefs.ShowMembers = false
						a.savePrefs()
					}),
				},
			},
			// Active pane content
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch paneKind() {
				case "search":
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.searchPaneBody(cx),
					}
				case "attachments":
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.attachmentsPaneBody(cx, func() core.Points {
							h := (a.clampedRightSidebarWidth() - 36) / 3
							if h < 64 {
								return 64
							}
							return h
						}),
					}
				default:
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.memberListChildren(cx, true),
					}
				}
			}),
		},
	}
}

func (a *App) toastOverlay(root *core.Scope) core.Node {
	pill := func(pointer core.PointerEvents, padding core.Edges, children []core.Node) core.Node {
		return core.View{
			PointerEvents: pointer,
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Background:   p.PopoverBG,
					BorderWidth:  1,
					BorderColor:  p.CardBorder,
					CornerRadius: 999,
					Padding:      padding,
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          12,
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
				}
			},
			Children: children,
		}
	}
	return core.Show{
		When: func() bool { return a.toastText.Get() != "" || a.exitReport.Get() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				PointerEvents: core.PointerEventsNone,
				Style: core.Style{
					Position:       core.Absolute,
					Bottom:         core.Pt(28),
					Left:           core.Pt(0),
					Right:          core.Pt(0),
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				Children: []core.Node{
					core.Show{
						When: func() bool { return a.toastText.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return pill(core.PointerEventsNone, edgesXY(18, 8), []core.Node{
								core.Text{
									ContentFunc: func() string { return a.toastText.Get() },
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											Color:      p.Text,
											FontSize:   13,
											FontWeight: core.FontWeightMedium,
										}
									},
								},
							})
						},
						Else: func(cx *core.Scope) core.Node {
							return pill(core.PointerEventsOn, core.Edges{Left: 18, Right: 6, Top: 6, Bottom: 6}, a.exitReportToast(root))
						},
					},
				},
			}
		},
	}
}

func (a *App) tooltip(text string) core.Node {
	if text == "" {
		return nil
	}
	return a.tooltipBubble(text, nil)
}

func (a *App) tooltipFunc(text func() string) core.Node {
	if text == nil {
		return nil
	}
	return a.tooltipBubble("", text)
}

func (a *App) tooltipBubble(text string, textFunc func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				CornerRadius: 6,
				BorderCurve:  core.BorderCurveContinuous,
				Padding:      core.Symmetric(4, 8),
				MaxWidth:     core.Pt(280),
				Shadows: []core.BoxShadow{
					{Offset: core.Point{Y: 2}, Blur: 8, Color: p.ShadowColor},
				},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:     text,
				ContentFunc: textFunc,
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Color:      p.Text,
						FontSize:   12,
						FontWeight: core.FontWeightMedium,
					}
				},
			},
		},
	}
}
