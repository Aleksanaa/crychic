// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"math"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// lightboxTarget holds the image currently open in the full-size preview dialog.
type lightboxTarget struct {
	EventID         id.EventID
	RoomID          id.RoomID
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

	scopeMu   sync.RWMutex
	rootCx    *core.Scope
	startOnce sync.Once
	onMount   func()

	// Reactive signals driving fine-grained UI updates
	themeMode         *core.Signal[config.ThemeMode]
	mediaCacheMB      *core.Signal[int]
	rev               *core.Signal[uint64]
	rawWidth          *core.Signal[float32]
	mobilePane        *core.Signal[string] // "rooms" or "chat" (used when logical width < 720)
	selectedSpace     *core.Signal[id.RoomID]
	selectedRoom      *core.Signal[id.RoomID]
	rightPane         *core.Signal[string] // inline right sidebar: "", "search", "members", "attachments"
	rightPopup        *core.Signal[string] // explicit narrow-window popup: "", "search", "members", "attachments"
	leftRoomWidth     *core.Signal[core.Points]
	rightSidebarWidth *core.Signal[core.Points]
	onlyUnread        *core.Signal[bool]
	sortAlpha         *core.Signal[bool]
	favCollapsed      *core.Signal[bool]
	roomCollapsed     *core.Signal[bool]
	memberQuery       *core.Signal[string]
	composerText      *core.Signal[string]
	replyTo           *core.Signal[*state.ReplyRef]
	toastText         *core.Signal[string]

	// Modals
	joinOpen        *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	downloadsOpen   *core.Signal[bool]
	lightbox        *core.Signal[*lightboxTarget]
	detailsRoom     *core.Signal[id.RoomID]
	detailsData     *core.Signal[*matrix.RoomDetails]
	userDetailsID   *core.Signal[id.UserID]
	userDetailsData *core.Signal[*matrix.UserDetails]

	toastMu    sync.Mutex
	toastTimer *time.Timer

	chatListRef      core.Ref
	highlightedEvent *core.Signal[id.EventID]
	highlightMu      sync.Mutex
	highlightTimer   *time.Timer

	readPosMu      sync.Mutex
	restoringRoom  id.RoomID
	restoreTimer   *time.Timer
	pendingReadPos map[id.RoomID]state.ReadPosition
	readSaveTimer  *time.Timer

	scrollMu         sync.Mutex
	scrollOffsetY    core.Points
	scrollContentH   core.Points
	scrollViewportH  core.Points
	chatAtBottom     bool
	scrollAnimCancel chan struct{}

	dlMu      sync.RWMutex
	downloads []downloadItem
	dlRev     *core.Signal[uint64]

	ulMu     sync.RWMutex
	uploads  []*pendingUpload
	ulNextID int
	ulRev    *core.Signal[uint64]
}

// NewApp constructs the UI controller.
func NewApp(dirs config.Dirs, prefs config.Preferences, store *state.Store, cacheStore *cache.Store) *App {
	return &App{
		dirs:         dirs,
		prefs:        prefs,
		store:        store,
		cache:        cacheStore,
		chatAtBottom: true,
	}
}

// BindMatrix attaches the Matrix service and optional startup callback once initialized.
func (a *App) BindMatrix(svc *matrix.Service, onMount func()) {
	a.matrix = svc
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
		a.showToast("Theme: Catppuccin Latte")
	} else {
		cx.SetAppearance(core.AppearanceDark)
		a.showToast("Theme: Catppuccin Mocha")
	}
	a.prefs.Theme = next
	a.savePrefs()
}

func (a *App) savePrefs() {
	snap := a.prefs.Clone()
	go func() { _ = config.SavePreferences(a.dirs.Config, snap) }()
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
	a.selectedSpace.Set(spaceID)
	a.prefs.LastSpace = string(spaceID)
	a.store.WithLock(func(st *state.Store) {
		st.SelectedSpace = spaceID
	})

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

func (a *App) selectRoom(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	prev := a.selectedRoom.Get()
	if prev != "" {
		a.flushReadPositions()
		draft := a.composerText.Get()
		a.store.WithLock(func(st *state.Store) {
			st.Drafts[prev] = draft
		})
	}

	var nextDraft string
	var latestEvtID id.EventID
	var unreadAfterRead int
	a.store.WithLock(func(st *state.Store) {
		st.SelectedRoom = roomID
		nextDraft = st.Drafts[roomID]
		unreadAfterRead, _ = st.UnreadCountAfterReadLocked(roomID)
		if unreadAfterRead == 0 {
			if r, ok := st.Rooms[roomID]; ok {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.MarkedUnread = false
			}
			if tl := st.Timelines[roomID]; len(tl) > 0 {
				latestEvtID = tl[len(tl)-1].EventID
			}
		}
		st.RebuildSpacesLocked()
	})

	if unreadAfterRead > 0 {
		a.beginRestoringRoom(roomID)
	} else {
		a.clearRestoringRoom()
	}
	a.cancelScrollAnimation()
	a.setChatAtBottom(unreadAfterRead < autoFollowMaxUnread)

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

func (a *App) highlightMessage(eventID id.EventID) {
	if eventID == "" || a.highlightedEvent == nil {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()

	setHighlight := func(eid id.EventID) {
		if a.highlightedEvent != nil {
			a.highlightedEvent.Set(eid)
		}
	}
	setHighlight(eventID)

	a.highlightMu.Lock()
	if a.highlightTimer != nil {
		a.highlightTimer.Stop()
	}
	a.highlightTimer = time.AfterFunc(1800*time.Millisecond, func() {
		if cx != nil {
			cx.Post(func() {
				if a.highlightedEvent != nil && a.highlightedEvent.Get() == eventID {
					a.highlightedEvent.Set("")
				}
			})
		}
	})
	a.highlightMu.Unlock()
}

func (a *App) jumpToMessage(roomID id.RoomID, eventID id.EventID) {
	if eventID == "" {
		return
	}
	if roomID == "" && a.selectedRoom != nil {
		roomID = a.selectedRoom.Get()
	}
	if roomID == "" {
		return
	}
	if a.selectedRoom != nil && a.selectedRoom.Get() != roomID {
		a.selectRoom(roomID)
	}
	if a.isCompact() && a.mobilePane != nil {
		a.mobilePane.Set("chat")
	}

	scrollIfPresent := func() bool {
		var idx = -1
		a.store.WithRLock(func(st *state.Store) {
			idx = st.MessageIndexLocked(roomID, eventID)
		})
		if idx < 0 {
			return false
		}
		a.clearRestoringRoom()
		a.cancelScrollAnimation()
		var lastIdx int
		a.store.WithRLock(func(st *state.Store) {
			lastIdx = len(st.Timelines[roomID]) - 1
		})
		a.setChatAtBottom(idx >= lastIdx)
		a.chatListRef.ScrollToIndexAt(idx, 0.4, 0, true)
		a.highlightMessage(eventID)
		return true
	}

	if scrollIfPresent() {
		return
	}
	if a.matrix == nil {
		a.showToast("Original message not loaded")
		return
	}

	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	go func() {
		found := a.matrix.LoadMessageContext(context.Background(), roomID, eventID)
		if cx == nil {
			return
		}
		cx.Post(func() {
			if found && a.selectedRoom != nil && a.selectedRoom.Get() == roomID {
				if scrollIfPresent() {
					return
				}
			}
			a.showToast("Original message not found in history")
		})
	}()
}

func (a *App) beginRestoringRoom(roomID id.RoomID) {
	a.readPosMu.Lock()
	a.restoringRoom = roomID
	if a.restoreTimer != nil {
		a.restoreTimer.Stop()
	}
	a.restoreTimer = time.AfterFunc(600*time.Millisecond, func() {
		a.readPosMu.Lock()
		if a.restoringRoom == roomID {
			a.restoringRoom = ""
		}
		a.readPosMu.Unlock()
	})
	a.readPosMu.Unlock()
}

func (a *App) isRestoringRoom(roomID id.RoomID) bool {
	a.readPosMu.Lock()
	defer a.readPosMu.Unlock()
	return a.restoringRoom != "" && a.restoringRoom == roomID
}

func (a *App) clearRestoringRoom() {
	a.readPosMu.Lock()
	a.restoringRoom = ""
	if a.restoreTimer != nil {
		a.restoreTimer.Stop()
		a.restoreTimer = nil
	}
	a.readPosMu.Unlock()
}

func (a *App) persistReadPosition(roomID id.RoomID, pos state.ReadPosition, immediate bool) {
	if a.matrix == nil || roomID == "" || pos.EventID == "" {
		return
	}
	a.readPosMu.Lock()
	if a.pendingReadPos == nil {
		a.pendingReadPos = make(map[id.RoomID]state.ReadPosition)
	}
	a.pendingReadPos[roomID] = pos
	if immediate {
		if a.readSaveTimer != nil {
			a.readSaveTimer.Stop()
			a.readSaveTimer = nil
		}
		batch := a.pendingReadPos
		a.pendingReadPos = nil
		a.readPosMu.Unlock()
		go a.writeReadPositionsBatch(batch)
		return
	}
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
	}
	a.readSaveTimer = time.AfterFunc(400*time.Millisecond, func() {
		a.flushReadPositions()
	})
	a.readPosMu.Unlock()
}

func (a *App) flushReadPositions() {
	if a.matrix == nil {
		return
	}
	a.readPosMu.Lock()
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
		a.readSaveTimer = nil
	}
	if len(a.pendingReadPos) == 0 {
		a.readPosMu.Unlock()
		return
	}
	batch := a.pendingReadPos
	a.pendingReadPos = nil
	a.readPosMu.Unlock()

	go a.writeReadPositionsBatch(batch)
}

// FlushReadPositions synchronously persists any pending debounced room read positions.
func (a *App) FlushReadPositions() {
	if a.matrix == nil {
		return
	}
	a.readPosMu.Lock()
	if a.readSaveTimer != nil {
		a.readSaveTimer.Stop()
		a.readSaveTimer = nil
	}
	batch := a.pendingReadPos
	a.pendingReadPos = nil
	a.readPosMu.Unlock()
	a.writeReadPositionsBatch(batch)
}

func (a *App) writeReadPositionsBatch(batch map[id.RoomID]state.ReadPosition) {
	if a.matrix == nil || len(batch) == 0 {
		return
	}
	ctx := context.Background()
	for rid, pos := range batch {
		_ = a.matrix.SaveReadPosition(ctx, rid, pos.EventID, pos.Timestamp)
	}
}

func (a *App) markRoomReadUpTo(roomID id.RoomID, msg *state.Message, atBottom bool) {
	if roomID == "" || msg == nil || msg.EventID == "" {
		return
	}
	var advanced bool
	var clearedUnread bool
	a.store.WithLock(func(st *state.Store) {
		advanced = st.AdvanceReadPositionLocked(roomID, msg)
		if atBottom {
			if r, ok := st.Rooms[roomID]; ok && (r.UnreadMessages > 0 || r.UnreadNotifs > 0 || r.MarkedUnread) {
				r.UnreadMessages = 0
				r.UnreadNotifs = 0
				r.MarkedUnread = false
				clearedUnread = true
				st.RebuildSpacesLocked()
			}
		}
	})
	if advanced || clearedUnread {
		if a.rev != nil {
			a.rev.Update(func(n uint64) uint64 { return n + 1 })
		}
	}
	if advanced {
		a.persistReadPosition(roomID, state.ReadPosition{
			EventID:   msg.EventID,
			Timestamp: msg.Timestamp,
		}, atBottom)
	}
	if atBottom && (advanced || clearedUnread) && a.matrix != nil {
		a.matrix.MarkRead(context.Background(), roomID, msg.EventID)
	}
}

const autoFollowMaxUnread = 8

// evalCubicBezier evaluates a unit cubic Bézier curve (0,0)-(c.X1,c.Y1)-(c.X2,c.Y2)-(1,1) at x = t.
func evalCubicBezier(c core.Curve, t float64) float64 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	x1, y1, x2, y2 := float64(c.X1), float64(c.Y1), float64(c.X2), float64(c.Y2)
	sampleX := func(u float64) float64 {
		inv := 1 - u
		return 3*inv*inv*u*x1 + 3*inv*u*u*x2 + u*u*u
	}
	sampleY := func(u float64) float64 {
		inv := 1 - u
		return 3*inv*inv*u*y1 + 3*inv*u*u*y2 + u*u*u
	}
	lo, hi := 0.0, 1.0
	for i := 0; i < 16; i++ {
		mid := (lo + hi) * 0.5
		if sampleX(mid) < t {
			lo = mid
		} else {
			hi = mid
		}
	}
	return sampleY((lo + hi) * 0.5)
}

func (a *App) isChatFocused(cx *core.Scope, roomID id.RoomID) bool {
	if roomID == "" || a.selectedRoom == nil || a.selectedRoom.Get() != roomID {
		return false
	}
	if a.isCompact() && a.mobilePane != nil && a.mobilePane.Get() != "chat" {
		return false
	}
	if cx != nil {
		env := cx.Env()
		if env.Lifecycle() != core.LifecycleActive || env.Minimized() {
			return false
		}
	}
	return true
}

func (a *App) updateScrollMetrics(ev core.ScrollEvent) {
	if ev.Stale {
		return
	}
	a.scrollMu.Lock()
	a.scrollOffsetY = ev.Offset.Y
	a.scrollContentH = ev.ContentSize.Height
	a.scrollViewportH = ev.Size.Height
	maxOffset := ev.ContentSize.Height - ev.Size.Height
	if maxOffset <= 0 {
		a.chatAtBottom = true
	} else {
		a.chatAtBottom = (maxOffset - ev.Offset.Y) <= 48
	}
	a.scrollMu.Unlock()
}

func (a *App) setChatAtBottom(atBottom bool) {
	a.scrollMu.Lock()
	a.chatAtBottom = atBottom
	a.scrollMu.Unlock()
}

func (a *App) isChatAtBottom() bool {
	a.scrollMu.Lock()
	defer a.scrollMu.Unlock()
	return a.chatAtBottom
}

func (a *App) cancelScrollAnimation() {
	a.scrollMu.Lock()
	if a.scrollAnimCancel != nil {
		close(a.scrollAnimCancel)
		a.scrollAnimCancel = nil
	}
	a.scrollMu.Unlock()
}

// animateScrollToBottom scrolls the chat list to the bottom using Crychic's
// non-linear snappyCurve easing, falling back to an instant jump when already
// at the bottom or when reduced motion is enabled.
func (a *App) animateScrollToBottom(cx *core.Scope) {
	a.cancelScrollAnimation()
	a.setChatAtBottom(true)

	// Always post animation frames on the persistent root scope so disposing a
	// transient child scope (like the new-messages pill's core.Show) never drops frames.
	a.scopeMu.RLock()
	postCx := a.rootCx
	a.scopeMu.RUnlock()
	if postCx == nil {
		postCx = cx
	}

	if postCx == nil || postCx.Env().ReduceMotion() {
		a.chatListRef.ScrollToEnd(false)
		return
	}

	a.scrollMu.Lock()
	startY := a.scrollOffsetY
	contentH := a.scrollContentH
	viewportH := a.scrollViewportH
	a.scrollMu.Unlock()

	if cb, ok := a.chatListRef.ContentBounds(); ok && cb.Size.Height > contentH {
		contentH = cb.Size.Height
	}
	if vb, ok := a.chatListRef.Bounds(); ok && vb.Size.Height > 0 {
		viewportH = vb.Size.Height
	}

	targetY := contentH - viewportH
	if targetY <= 0 || targetY-startY <= 1 {
		a.chatListRef.ScrollToEnd(true)
		return
	}

	a.scrollMu.Lock()
	cancel := make(chan struct{})
	a.scrollAnimCancel = cancel
	a.scrollMu.Unlock()

	const duration = 170 * time.Millisecond
	const frameStep = 16 * time.Millisecond
	startTime := time.Now()

	go func() {
		ticker := time.NewTicker(frameStep)
		defer ticker.Stop()
		for {
			select {
			case <-cancel:
				return
			case now := <-ticker.C:
				elapsed := now.Sub(startTime)
				t := float64(elapsed) / float64(duration)
				if t >= 1 {
					postCx.Post(func() {
						a.chatListRef.ScrollToEnd(false)
					})
					return
				}
				eased := evalCubicBezier(snappyCurve, t)
				y := startY + (targetY-startY)*core.Points(eased)
				postCx.Post(func() {
					a.chatListRef.ScrollTo(core.Point{Y: y}, false)
				})
			}
		}
	}()
}

func (a *App) scrollToBottomAndMarkRead(cx *core.Scope, roomID id.RoomID, animated bool) {
	if roomID == "" {
		return
	}
	a.clearRestoringRoom()
	if animated {
		a.animateScrollToBottom(cx)
	} else {
		a.cancelScrollAnimation()
		a.setChatAtBottom(true)
		a.chatListRef.ScrollToEnd(false)
	}
	var latest *state.Message
	a.store.WithRLock(func(st *state.Store) {
		if tl := st.Timelines[roomID]; len(tl) > 0 {
			latest = tl[len(tl)-1]
		}
	})
	if latest != nil {
		a.markRoomReadUpTo(roomID, latest, true)
	}
}

func (a *App) restoreRoomReadPosition(cx *core.Scope, roomID id.RoomID) {
	if roomID == "" {
		return
	}
	var count, lastReadIdx int
	var hasSaved bool
	var latest *state.Message
	a.store.WithRLock(func(st *state.Store) {
		tl := st.Timelines[roomID]
		if len(tl) == 0 {
			return
		}
		latest = tl[len(tl)-1]
		_, hasSaved = st.ReadPositions[roomID]
		count, lastReadIdx = st.UnreadCountAfterReadLocked(roomID)
	})
	if latest == nil {
		return
	}
	if count >= autoFollowMaxUnread && lastReadIdx >= 0 {
		a.beginRestoringRoom(roomID)
		a.setChatAtBottom(false)
		a.chatListRef.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		return
	}
	if count > 0 && count < autoFollowMaxUnread {
		if a.isChatFocused(cx, roomID) {
			a.scrollToBottomAndMarkRead(cx, roomID, true)
		} else if lastReadIdx >= 0 {
			a.beginRestoringRoom(roomID)
			a.setChatAtBottom(false)
			a.chatListRef.ScrollToIndexAt(lastReadIdx, 1.0, 0, false)
		}
		return
	}
	if count == 0 && !hasSaved && a.isChatFocused(cx, roomID) {
		a.markRoomReadUpTo(roomID, latest, true)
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
	base.SetScrollbarTheme(cx, nsui.ScrollbarTheme(cx))

	var initialSpace, initialRoom id.RoomID
	a.store.WithRLock(func(st *state.Store) {
		initialSpace = st.SelectedSpace
		initialRoom = st.SelectedRoom
	})
	if initialSpace == "" {
		initialSpace = state.SpaceIDHome
	}

	a.themeMode = core.NewSignal(cx, a.prefs.Theme)
	a.mediaCacheMB = core.NewSignal(cx, a.prefs.MediaCacheMB)
	a.rev = core.NewSignal(cx, uint64(1))
	a.rawWidth = core.NewSignal(cx, float32(a.prefs.WindowWidth))
	a.mobilePane = core.NewSignal(cx, "rooms")
	initialRightPane := ""
	if a.prefs.ShowMembers {
		initialRightPane = "members"
	}
	a.selectedSpace = core.NewSignal(cx, initialSpace)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.rightPane = core.NewSignal(cx, initialRightPane)
	a.rightPopup = core.NewSignal(cx, "")
	a.leftRoomWidth = core.NewSignal(cx, core.Points(a.prefs.LeftSidebarWidth))
	a.rightSidebarWidth = core.NewSignal(cx, core.Points(a.prefs.RightSidebarWidth))
	a.onlyUnread = core.NewSignal(cx, false)
	a.sortAlpha = core.NewSignal(cx, false)
	a.favCollapsed = core.NewSignal(cx, false)
	a.roomCollapsed = core.NewSignal(cx, false)
	a.memberQuery = core.NewSignal(cx, "")
	a.composerText = core.NewSignal(cx, "")
	a.replyTo = core.NewSignal[*state.ReplyRef](cx, nil)
	a.highlightedEvent = core.NewSignal[id.EventID](cx, "")
	a.toastText = core.NewSignal(cx, "")
	a.dlRev = core.NewSignal(cx, uint64(0))
	a.ulRev = core.NewSignal(cx, uint64(0))

	a.joinOpen = core.NewSignal(cx, false)
	a.settingsOpen = core.NewSignal(cx, false)
	a.downloadsOpen = core.NewSignal(cx, false)
	a.lightbox = core.NewSignal[*lightboxTarget](cx, nil)
	a.detailsRoom = core.NewSignal[id.RoomID](cx, "")
	a.detailsData = core.NewSignal[*matrix.RoomDetails](cx, nil)
	a.userDetailsID = core.NewSignal[id.UserID](cx, "")
	a.userDetailsData = core.NewSignal[*matrix.UserDetails](cx, nil)

	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()

	if a.onMount != nil {
		a.startOnce.Do(a.onMount)
	}

	return core.View{
		OnLayout: func(b core.Bounds) {
			if w := float32(b.Size.Width); w > 0 && w != a.rawWidth.Get() {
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
					a.userDetailsDialog(cx),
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
		"Resize room sidebar",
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
		"Resize right sidebar",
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
						Children: []core.Node{a.chatPane(cx)},
					},
				},
			}
		},
		// Medium & Wide desktop: adaptive resizable split panes
		Else: func(cx *core.Scope) core.Node {
			rightOpen := func() bool { return a.rightPane.Get() != "" && a.isWide() }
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
					a.chatPane(cx),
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
								return "Search Messages"
							case "attachments":
								return "Attachments"
							default:
								return "Members"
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
					a.adwIconButton(cx, lucide.X, "Close", nil, func() {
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

func (a *App) toastOverlay(cx *core.Scope) core.Node {
	return core.Show{
		When: func() bool { return a.toastText.Get() != "" },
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
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Background:   p.PopoverBG,
								BorderWidth:  1,
								BorderColor:  p.CardBorder,
								CornerRadius: 999,
								Padding:      edgesXY(18, 8),
								Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
							}
						},
						Children: []core.Node{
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
