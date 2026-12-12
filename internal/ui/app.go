// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"crychic/internal/uiprof"
)

// App coordinates Crychic's UI with the Matrix backend.
type App struct {
	dirs           config.Dirs
	prefsStore     *config.PrefsStore
	store          *state.Store
	matrix         *matrix.Service
	createRoomHook func(context.Context, matrix.CreateRoomOptions) (id.RoomID, error)
	prof           *uiprof.Recorder

	scopeMu sync.RWMutex
	rootCx  *core.Scope

	startupState *core.Signal[string]
	startupMode  string
	startupRetry func()

	initialRoom id.RoomID
	drafts      map[id.RoomID]string

	// Navigation hooks wired by App shell so lower UI modules never depend on shell methods.
	onSelectSpace  func(id.RoomID)
	onSelectRoom   func(id.RoomID)
	onSelectInvite func(id.RoomID)

	// Reactive signals driving fine-grained UI updates
	appearance                 *core.Signal[config.AppearanceMode]
	colorScheme                *core.Signal[config.ColorSchemeID]
	accentColor                *core.Signal[config.AccentChoice]
	language                   *core.Signal[string]
	mediaCacheMB               *core.Signal[int]
	memoryCacheMB              *core.Signal[int]
	memoryCacheItems           *core.Signal[int]
	notifyPrefs                *core.Signal[config.NotificationPrefs]
	recentReactions            *core.Signal[[]string]
	developerMode              *core.Signal[bool]
	showMessageProperties      *core.Signal[bool]
	presenceMode               *core.Signal[config.PresenceMode]
	autoAwayMinutes            *core.Signal[int]
	privateReadReceipts        *core.Signal[bool]
	disableTypingNotifications *core.Signal[bool]
	disableURLPreviews         *core.Signal[bool]
	urlPreviewsInEncrypted     *core.Signal[bool]
	previewURLEnabled          *core.Signal[bool]
	activity                   inputActivity
	rev                        *core.Signal[uint64]
	rawWidth                   *core.Signal[float32]
	mobilePane                 *core.Signal[string] // "rooms" or "chat" (used when logical width < 720)
	selectedSpace              *core.Signal[id.RoomID]
	selectedRoom               *core.Signal[id.RoomID]
	selectedInvite             *core.Signal[id.RoomID] // invite shown in place of the selected room
	rightPane                  *core.Signal[string]    // inline right sidebar: "", "search", "members", "attachments", "thread", "threads"
	rightPopup                 *core.Signal[string]    // explicit narrow-window popup: "", "search", "members", "attachments"
	leftRoomWidth              *core.Signal[core.Points]
	rightSidebarWidth          *core.Signal[core.Points]
	roomFilter                 *core.Signal[config.RoomFilter]
	roomSort                   *core.Signal[config.RoomSort]
	roomCollapsed              *core.Signal[bool]
	unjoinedCollapsed          *core.Signal[bool]
	lowPrioCollapsed           *core.Signal[bool]
	inviteCollapsed            *core.Signal[bool]
	// collapsedSubSpaces mirrors prefs.CollapsedSubSpaces.
	collapsedSubSpaces  *core.Signal[[]string]
	memberQuery         *core.Signal[string]
	composer            *composerState
	threadComposer      *composerState
	threadRoot          *core.Signal[id.EventID] // open thread of the selected room
	threadDrafts        map[composerTarget]string
	selectedMsgs        *core.Signal[map[id.EventID]bool]
	selectionActive     *core.Signal[bool]
	selectAnchor        id.EventID
	selectDownAnchor    id.EventID
	selectPendingAnchor id.EventID
	selectDragActive    bool
	selectDragValue     bool
	selectDragBase      map[id.EventID]bool
	selectScrollSpeed   core.Points
	selectScrollGen     uint64
	exportJob           *core.Signal[*messageExportJob]
	fileDragOver        *core.Signal[bool]

	dismissedPinMu  sync.Mutex
	dismissedPin    map[id.RoomID]id.EventID
	dismissedPinRev *core.Signal[uint64]

	roomNotifyPending map[id.RoomID]pendingRoomNotify
	roomNotifyRev     *core.Signal[uint64]

	// Optional hooks used in UI tests when a.matrix is nil.
	reactionDetailsFn      func(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails
	setRoomNotifyLevelFn   func(ctx context.Context, roomID id.RoomID, level state.RoomNotifyLevel) error
	roomSettingsHooks      *roomSettingsTestHooks
	acceptInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteFn         func(ctx context.Context, roomID id.RoomID) error
	rejectInviteAndBlockFn func(ctx context.Context, roomID id.RoomID) error
	setBlockInvitesFn      func(ctx context.Context, block bool) error
	ignoreUserFn           func(ctx context.Context, userID id.UserID) error
	unignoreUserFn         func(ctx context.Context, userID id.UserID) error
	mediaPreviewHook       mediaPreviewPolicy
	mutualRoomsFn          func(ctx context.Context, userID id.UserID) (*matrix.MutualRoomsResult, error)
	jumpToDateFn           func(ctx context.Context, roomID id.RoomID, day time.Time) (id.EventID, error)
	serverCapsFn           func() matrix.ServerCapabilities
	fetchServerInfoFn      func(ctx context.Context, serverName string) (matrix.ServerInfo, error)
	getRoomSourceFn        func(ctx context.Context, roomID id.RoomID) (*matrix.RoomSource, error)
	getUserTimeZoneFn      func(ctx context.Context, userID id.UserID) (string, error)
	getOwnTimeZoneFn       func(ctx context.Context) (string, error)
	setOwnTimeZoneFn       func(ctx context.Context, tz string) error
	detectSystemTimeZoneFn func() string
	nowFn                  func() time.Time
	forwardSendableFn      func(ctx context.Context, roomID id.RoomID, evtTypes []string) bool
	forwardMessagesFn      func(ctx context.Context, to, from id.RoomID, events []id.EventID) error

	chatView *chatView

	ownDevices        ownDevicesState
	getOwnDevicesFn   func(ctx context.Context) ([]matrix.OwnDeviceInfo, error)
	renameOwnDeviceFn func(ctx context.Context, deviceID id.DeviceID, name string) error
	// startDeviceVerificationFn replaces matrix.Service.StartSelfVerification in tests.
	startDeviceVerificationFn func(ctx context.Context) error
	accountManagementFn       func(ctx context.Context) (*matrix.AccountManagement, error)
	deleteOwnDevicesFn        func(ctx context.Context, deviceIDs []id.DeviceID, auth *matrix.DeviceAuth) error

	// botCommandsFn replaces matrix.Service.BotCommands in tests.
	botCommandsFn func(id.RoomID) []matrix.BotCommand

	// Optional hook used in tests to supply MSC2545 custom emoji packs without a live DB.
	customEmojiPacksFn func(id.RoomID) []state.CustomEmojiPack
	stickerPacksFn     func(id.RoomID) []state.CustomEmojiPack

	modalState
	transferState
	diagState
	feedbackState
	mediaState
}

func (a *App) now() time.Time {
	if a.nowFn != nil {
		return a.nowFn()
	}
	return time.Now()
}

func (a *App) detectSystemTimeZone() string {
	if a.detectSystemTimeZoneFn != nil {
		return a.detectSystemTimeZoneFn()
	}
	return matrix.DetectSystemTimeZone()
}

func (a *App) serverCapabilities() matrix.ServerCapabilities {
	if a.serverCapsFn != nil {
		return a.serverCapsFn()
	}
	if a.matrix == nil {
		return matrix.ServerCapabilities{}
	}
	return a.matrix.ServerCapabilities()
}

func (a *App) getUserTimeZone(ctx context.Context, userID id.UserID) (string, error) {
	if a.getUserTimeZoneFn != nil {
		return a.getUserTimeZoneFn(ctx, userID)
	}
	if a.matrix == nil {
		return "", matrix.ErrClientUnavailable
	}
	return a.matrix.GetUserTimeZone(ctx, userID)
}

func (a *App) getOwnTimeZone(ctx context.Context) (string, error) {
	if a.getOwnTimeZoneFn != nil {
		return a.getOwnTimeZoneFn(ctx)
	}
	if a.matrix == nil {
		return "", matrix.ErrClientUnavailable
	}
	return a.matrix.GetOwnTimeZone(ctx)
}

func (a *App) setOwnTimeZone(ctx context.Context, tz string) error {
	if a.setOwnTimeZoneFn != nil {
		return a.setOwnTimeZoneFn(ctx, tz)
	}
	if a.matrix == nil {
		return matrix.ErrClientUnavailable
	}
	return a.matrix.SetOwnTimeZone(ctx, tz)
}

// NewApp constructs the UI controller. prefsStore is the single owner of
// live preferences: the caller creates it once and shares it with matrix.
func NewApp(dirs config.Dirs, prefsStore *config.PrefsStore, store *state.Store) *App {
	a := &App{
		dirs:              dirs,
		prefsStore:        prefsStore,
		store:             store,
		drafts:            make(map[id.RoomID]string),
		roomNotifyPending: make(map[id.RoomID]pendingRoomNotify),
		startupMode:       "ready",
	}
	a.onSelectSpace = a.selectSpace
	a.onSelectRoom = a.selectRoom
	a.onSelectInvite = a.selectInvite
	a.chatView = newChatView(a)
	return a
}

// SetInitialRoom sets the room shown when Root mounts.
func (a *App) SetInitialRoom(roomID id.RoomID) {
	a.initialRoom = roomID
}

// SetProfiler attaches an optional UI flight recorder (nil disables tracing).
func (a *App) SetProfiler(p *uiprof.Recorder) {
	a.prof = p
	if a.chatView != nil {
		if a.chatView.prof != nil {
			a.chatView.prof.Close()
		}
		if p != nil {
			mon := newChatTraceMonitor(p)
			p.OnClose(mon.Close)
			a.chatView.prof = mon
		} else {
			a.chatView.prof = nil
		}
	}
}

// localMatrix returns the bound Matrix service, or a service sharing this
// App's store for local-only writes when none is bound. The returned service
// has no hicli client, so its mutating methods apply to the local store only.
func (a *App) localMatrix() *matrix.Service {
	if a.matrix != nil {
		return a.matrix
	}
	if a.store == nil {
		return nil
	}
	return matrix.NewLocalService(a.store)
}

// SetStartupRetry sets the action used by the startup error page.
func (a *App) SetStartupRetry(fn func()) {
	a.startupRetry = fn
}

// SetStartupLoading shows the startup loading page. It may run before Root.
func (a *App) SetStartupLoading() {
	a.startupMode = "loading"
	if a.startupState != nil {
		a.startupState.Set("loading")
	}
}

// SetStartupError shows the startup error page. It may run before Root.
func (a *App) SetStartupError() {
	a.startupMode = "error"
	if a.startupState != nil {
		a.startupState.Set("error")
	}
}

// SetStartupReady hands the UI to the normal login or workspace view.
func (a *App) SetStartupReady() {
	a.startupMode = "ready"
	if a.startupState != nil {
		a.startupState.Set("ready")
	}
}

// BindMatrix attaches the Matrix service once initialized.
func (a *App) BindMatrix(svc *matrix.Service) {
	a.matrix = svc
	if svc != nil {
		svc.SetNotificationHandler(a)
		if a.prefsStore != nil {
			p := a.prefsStore.Get()
			svc.SetMediaMemoryLimits(p.MemoryCacheItems, int64(p.MemoryCacheMB)<<20)
		}
		if a.selectedSpace != nil {
			a.selectedSpace.Set(svc.ActiveSpace())
		}
	}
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

// trackWindowFrame keeps the window's last normal frame and maximized state
// in PrefsStore for exit flush. Full screen is not restored, so a full screen
// window keeps the state it had before.
func (a *App) trackWindowFrame(cx *core.Scope) {
	cx.Effect(func() {
		frame, maximized := desktop.Frame(cx), desktop.Maximized(cx)
		if desktop.FullScreen(cx) || desktop.Minimized(cx) {
			return
		}
		a.prefsStore.Update(func(p *config.Preferences) {
			p.WindowMaximized = maximized
			if maximized || frame.Width <= 0 || frame.Height <= 0 {
				return
			}
			p.WindowWidth = int(math.Round(float64(frame.Width)))
			p.WindowHeight = int(math.Round(float64(frame.Height)))
			p.WindowPlaced = frame.Move
			if frame.Move {
				p.WindowX = int(math.Round(float64(frame.X)))
				p.WindowY = int(math.Round(float64(frame.Y)))
			}
		})
	})
}

func (a *App) selectSpace(spaceID id.RoomID) {
	prevSpace := a.selectedSpace.Get()
	a.prof.Record(uiprof.ActorUser, "user.select_space", string(a.selectedRoom.Get()), map[string]any{
		"from_space": string(prevSpace),
		"to_space":   string(spaceID),
	})
	a.selectedInvite.Set("")
	a.selectedSpace.Set(spaceID)
	if a.matrix != nil {
		a.matrix.SetActiveSpace(spaceID)
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.LastSpace = string(spaceID)
	})
	if a.isCompact() {
		a.mobilePane.Set("list")
	}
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
	a.prefsStore.Save(func(p *config.Preferences) {
		p.CollapsedSubSpaces = slices.Clone(list)
	})
}

func (a *App) setRoomsCollapsed(c bool) {
	a.roomCollapsed.Set(c)
	a.prefsStore.Save(func(p *config.Preferences) { p.RoomsCollapsed = c })
}

func (a *App) setLowPriorityCollapsed(c bool) {
	a.lowPrioCollapsed.Set(c)
	a.prefsStore.Save(func(p *config.Preferences) { p.LowPriorityCollapsed = c })
}

func (a *App) setNotJoinedCollapsed(c bool) {
	a.unjoinedCollapsed.Set(c)
	a.prefsStore.Save(func(p *config.Preferences) { p.NotJoinedExpanded = !c })
}

// deselectRoom leaves the open room, keeping its draft, so the main pane is blank.
func (a *App) deselectRoom() {
	prev := a.selectedRoom.Get()
	if prev == "" {
		return
	}
	a.prof.Record(uiprof.ActorUser, "user.deselect_room", string(prev), nil)
	a.closeThread()
	a.drafts[prev] = a.composer.text.Get()
	a.chatView.SnapshotAndLeaveRoom(prev, "")
	a.selectedRoom.Set("")
	a.composer.text.Set("")
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(nil)
	if a.rightPopup != nil && a.rightPopup.Get() != "" {
		a.rightPopup.Set("")
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
	if a.matrix != nil {
		a.matrix.SetActiveRoom("")
	}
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
	a.closeThread()
	if prev != "" {
		a.drafts[prev] = a.composer.text.Get()
	}
	a.chatView.SnapshotAndLeaveRoom(prev, roomID)

	nextDraft := a.drafts[roomID]
	if a.matrix == nil {
		if svc := a.localMatrix(); svc != nil {
			svc.MarkRoomEnteredRead(context.Background(), roomID)
		}
	}

	a.selectedRoom.Set(roomID)
	a.composer.text.Set(nextDraft)
	a.composer.replyTo.Set(nil)
	a.composer.editing.Set(nil)
	if a.rightPopup != nil && a.rightPopup.Get() != "" {
		a.rightPopup.Set("")
	}
	if a.isCompact() {
		a.mobilePane.Set("chat")
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })

	if a.matrix != nil {
		a.matrix.SetActiveRoom(roomID)
		a.matrix.MarkRoomEnteredRead(context.Background(), roomID)
		go a.matrix.EnsureRoomLoaded(context.Background(), roomID)
	}
}

// Root builds the root component tree once; signals drive all updates.
func (a *App) Root(cx *core.Scope) core.Node {
	prefs := a.prefsStore.Get()
	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()
	a.startupState = core.NewSignal(cx, a.startupMode)
	if a.startupMode == startupPending {
		cx.AfterFunc(startupProgressDelay, func() {
			if a.startupState.Get() == startupPending {
				a.SetStartupLoading()
			}
		})
	}
	a.initThemeSignals(cx, prefs)
	cx.SetTheme(BuildThemeFor(prefs.ColorScheme, prefs.Accent))
	cx.SetAppearance(coreAppearance(prefs.Appearance))
	if prefs.Language != "" {
		cx.SetLocale(prefs.Language)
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

	initialSpace, initialRoom := id.RoomID(state.SpaceIDHome), a.initialRoom
	if a.matrix != nil {
		initialSpace = a.matrix.ActiveSpace()
	}

	a.language = core.NewSignal(cx, prefs.Language)
	a.mediaCacheMB = core.NewSignal(cx, prefs.MediaCacheMB)
	a.memoryCacheMB = core.NewSignal(cx, prefs.MemoryCacheMB)
	a.memoryCacheItems = core.NewSignal(cx, prefs.MemoryCacheItems)
	a.notifyPrefs = core.NewSignalFunc(cx, prefs.Notifications, nil)
	a.roomNotifyRev = core.NewSignal(cx, uint64(0))
	a.recentReactions = core.NewSignalFunc(cx, prefs.RecentReactions, nil)
	a.developerMode = core.NewSignal(cx, prefs.DeveloperMode)
	a.showMessageProperties = core.NewSignal(cx, prefs.ShowMessageProperties)
	a.presenceMode = core.NewSignal(cx, prefs.PresenceMode)
	a.autoAwayMinutes = core.NewSignal(cx, prefs.AutoAwayMinutes)
	a.privateReadReceipts = core.NewSignal(cx, prefs.PrivateReadReceipts)
	a.disableTypingNotifications = core.NewSignal(cx, prefs.DisableTypingNotifications)
	a.disableURLPreviews = core.NewSignal(cx, prefs.DisableURLPreviews)
	a.urlPreviewsInEncrypted = core.NewSignal(cx, prefs.URLPreviewsInEncrypted)
	a.previewURLEnabled = core.NewSignal(cx, a.serverCapabilities().PreviewURLEnabled)
	a.rev = core.NewSignal(cx, uint64(1))
	a.rawWidth = core.NewSignal(cx, float32(prefs.WindowWidth))
	a.mobilePane = core.NewSignal(cx, "rooms")
	initialRightPane := ""
	if prefs.ShowMembers {
		initialRightPane = "members"
	}
	a.selectedSpace = core.NewSignal(cx, initialSpace)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.selectedInvite = core.NewSignal[id.RoomID](cx, "")
	a.rightPane = core.NewSignal(cx, initialRightPane)
	a.rightPopup = core.NewSignal(cx, "")
	a.leftRoomWidth = core.NewSignal(cx, core.Points(prefs.LeftSidebarWidth))
	a.rightSidebarWidth = core.NewSignal(cx, core.Points(prefs.RightSidebarWidth))
	a.roomFilter = core.NewSignal(cx, prefs.RoomFilter)
	a.roomSort = core.NewSignal(cx, prefs.RoomSort)
	a.roomCollapsed = core.NewSignal(cx, prefs.RoomsCollapsed)
	a.unjoinedCollapsed = core.NewSignal(cx, !prefs.NotJoinedExpanded)
	a.lowPrioCollapsed = core.NewSignal(cx, prefs.LowPriorityCollapsed)
	a.inviteCollapsed = core.NewSignal(cx, false)
	a.collapsedSubSpaces = core.NewSignalFunc(cx, slices.Clone(prefs.CollapsedSubSpaces), slices.Equal[[]string])
	a.memberQuery = core.NewSignal(cx, "")
	a.composer = newComposerState(cx)
	a.threadRoot = core.NewSignal[id.EventID](cx, "")
	a.threadComposer = newComposerState(cx)
	a.threadComposer.thread = a.threadRoot.Get
	a.threadDrafts = make(map[composerTarget]string)
	a.highlightedEvent = core.NewSignal[id.EventID](cx, "")
	a.selectedMsgs = core.NewSignalFunc(cx, map[id.EventID]bool(nil), nil)
	a.selectionActive = core.NewSignal(cx, false)
	cx.Effect(func() {
		_ = a.selectedRoom.Get()
		cx.Untrack(a.clearMessageSelection)
	})
	a.toastText = core.NewSignal(cx, "")
	a.exitReport = core.NewSignal(cx, a.exitReportAtStart)
	a.diagnosticsExporting = core.NewSignal(cx, false)
	initialDiagnostic := diagnosticOff
	if !a.diagnosticSince.IsZero() {
		initialDiagnostic = diagnosticOn
	}
	a.diagnosticState = core.NewSignal(cx, initialDiagnostic)
	// Diagnostic mode is a developer tool; its banner leads to the Development tab.
	if initialDiagnostic == diagnosticOn && !a.developerMode.GetUntracked() {
		a.setDeveloperMode(true)
	}
	a.dlRev = core.NewSignal(cx, uint64(0))
	a.ulRev = core.NewSignal(cx, uint64(0))

	a.createRoomOpen = core.NewSignal(cx, false)
	a.globalSearchOpen = core.NewSignal(cx, false)
	a.globalSearchScope = core.NewSignal(cx, globalSearchScopeRooms)
	a.settingsOpen = core.NewSignal(cx, false)
	a.settingsTab = core.NewSignal(cx, "profile")
	a.downloadsOpen = core.NewSignal(cx, false)
	a.deleteTarget = core.NewSignal[*state.Message](cx, nil)
	a.forwardTarget = core.NewSignal[*forwardRequest](cx, nil)
	a.leaveRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.blockInviteRoom = core.NewSignal[id.RoomID](cx, "")
	a.msgPropsData = core.NewSignal[*matrix.MessageSource](cx, nil)
	a.sourceDoc = core.NewSignal[*sourceDoc](cx, nil)
	a.licenseOpen = core.NewSignal(cx, false)
	a.serverDetailsName = core.NewSignal(cx, "")
	a.roomSourceTarget = core.NewSignal[*roomSourceTarget](cx, nil)
	a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
	a.exportJob = core.NewSignal[*messageExportJob](cx, nil)
	a.fileDragOver = core.NewSignal(cx, false)
	a.detailsRoom = core.NewSignal[id.RoomID](cx, "")
	a.detailsData = core.NewSignal[*matrix.RoomDetails](cx, nil)
	a.userDetailsID = core.NewSignal[id.UserID](cx, "")
	a.userDetailsData = core.NewSignal[*matrix.UserDetails](cx, nil)
	a.saveEmojiTarget = core.NewSignal[*saveEmojiTarget](cx, nil)
	a.pinnedOpen = core.NewSignal(cx, false)
	a.inviteRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.modActionTarget = core.NewSignal[*moderationTarget](cx, nil)
	a.bannedRoomTarget = core.NewSignal[id.RoomID](cx, "")
	a.reportTarget = core.NewSignal[*reportTarget](cx, nil)
	a.roomKeysAction = core.NewSignal[*roomKeysAction](cx, nil)
	a.ignoreTarget = core.NewSignal[id.UserID](cx, "")
	a.unignoringUser = core.NewSignal[id.UserID](cx, "")
	a.ownDevices = newOwnDevicesState(cx)
	a.dismissedPin = make(map[id.RoomID]id.EventID)
	a.dismissedPinRev = core.NewSignal[uint64](cx, 0)

	cx.Effect(func() {
		syncInputMenuTheme(a.palette())
	})

	windowTitle := core.NewMemo(cx, a.windowTitle)
	cx.Effect(func() {
		desktop.SetTitle(cx, windowTitle.Get())
	})
	// Decoded pictures share the media memory budget, so a pane of
	// animated stickers keeps the ones scrolled past.
	cx.Effect(func() {
		cx.SetImageCacheLimit(int64(a.memoryCacheMB.Get()) << 20)
	})
	a.trackWindowFrame(cx)
	a.subscribeNotificationPrefs(cx)
	a.handleNotificationPresses(cx)
	a.askNotificationPermission(cx)
	a.syncDeviceNotifications(cx)
	a.showBadge(cx)
	a.trackIdle(cx)

	a.prof.Record(uiprof.ActorUI, "startup.root_mounted", string(initialRoom), map[string]any{
		"initial_space": string(initialSpace),
		"initial_room":  string(initialRoom),
	})

	return core.View{
		// Passive observers for the auto-away fallback; they consume nothing.
		OnMouseMove: func(core.MouseEvent) { a.noteInput() },
		OnMouseDown: func(core.MouseButtonEvent) { a.noteInput() },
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
				OnFileDragEnter: func() {
					if a.selectedRoom.GetUntracked() != "" {
						a.fileDragOver.Set(true)
					}
				},
				OnFileDragLeave: func() {
					a.fileDragOver.Set(false)
				},
				OnFileDrop: func(uris []string) {
					a.fileDragOver.Set(false)
					if rid := a.selectedRoom.GetUntracked(); rid != "" {
						a.enqueueDroppedURIs(cx, composerTarget{Room: rid}, uris)
					}
				},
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
							if a.startupState.Get() != "ready" {
								return false
							}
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
							return core.Show{
								When: func() bool { return a.startupState.Get() == "ready" },
								Then: func(cx *core.Scope) core.Node { return a.loginView(cx) },
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return a.startupState.Get() != startupPending },
										Then: a.startupView,
									}
								},
							}
						},
					},
					a.searchDialog(cx),
					a.globalSearchDialog(cx),
					a.createRoomDialog(cx),
					a.settingsDialog(cx),
					a.roomKeysDialog(cx),
					a.deviceDetailsDialog(cx),
					a.deviceSignOutDialog(cx),
					a.membersDialog(cx),
					a.downloadsDialog(cx),
					a.attachmentsDialog(cx),
					a.threadsDialog(cx),
					a.detailsDialog(cx),
					a.roomSourceDialog(cx),
					a.pinnedMessagesDialog(cx),
					a.leaveRoomDialog(cx),
					a.blockInviterDialog(cx),
					a.inviteUserDialog(cx),
					a.moderationConfirmDialog(cx),
					a.ignoreUserConfirmDialog(cx),
					a.bannedMembersDialog(cx),
					a.reportDialog(cx),
					a.deleteMessageDialog(cx),
					a.forwardDialog(cx),
					a.messagePropertiesDialog(cx),
					a.sourceDialog(cx),
					a.licenseDialog(cx),
					a.saveCustomEmojiDialog(cx),
					a.userDetailsDialog(cx),
					a.serverDetailsDialog(cx),
					a.verificationDialog(cx),
					a.imageLightboxDialog(cx),
					a.messageExportOverlay(cx),
					a.toastOverlay(cx),
					a.diagnosticBanner(cx),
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
				a.prefsStore.Save(func(p *config.Preferences) {
					p.LeftSidebarWidth = int(math.Round(float64(next)))
				})
			}
		},
		func() {
			a.leftRoomWidth.Set(defaultLeftRoomWidth)
			a.prefsStore.Save(func(p *config.Preferences) {
				p.LeftSidebarWidth = int(defaultLeftRoomWidth)
			})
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
				a.prefsStore.Save(func(p *config.Preferences) {
					p.RightSidebarWidth = int(math.Round(float64(next)))
				})
			}
		},
		func() {
			rightResizing.Set(false)
			a.rightSidebarWidth.Set(defaultRightSidebarW)
			a.prefsStore.Save(func(p *config.Preferences) {
				p.RightSidebarWidth = int(defaultRightSidebarW)
			})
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
							case emojiRightPane:
								return locales.ChatEmojisStickers(cx)
							case "thread":
								return locales.ThreadTitle(cx)
							case "threads":
								return locales.ThreadsTitle(cx)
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
						if paneKind() == "thread" {
							a.closeThread()
							return
						}
						a.rightPane.Set("")
						a.prefsStore.Save(func(p *config.Preferences) {
							p.ShowMembers = false
						})
					}),
				},
			},
			// Active pane content
			core.Dynamic(func(cx *core.Scope) core.Node {
				switch paneKind() {
				case "search":
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: a.searchPaneBody(cx, a.selectedRoom.Get),
					}
				case emojiRightPane:
					return core.View{
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), Direction: core.Column},
						Children: []core.Node{a.emojiPaneBody(cx)},
					}
				case "thread":
					return a.threadPaneBody(cx)
				case "threads":
					return a.threadsPaneBody(cx)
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
