// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// chatHost is the narrow UI contract chatView needs from the hosting shell.
type chatHost interface {
	chatStore() *state.Store
	// chatMatrix returns the bound Matrix service for homeserver-backed
	// operations, or nil in local-only mode.
	chatMatrix() *matrix.Service
	// chatLocalMatrix returns a service for local store writes even when no
	// service is bound; it is never nil when chatStore is non-nil.
	chatLocalMatrix() *matrix.Service
	chatRevSignal() *core.Signal[uint64]
	chatSelectedRoomSignal() *core.Signal[id.RoomID]
	chatInitialRoom() id.RoomID
	chatMobilePaneSignal() *core.Signal[string]
	chatRootScope() *core.Scope
	isCompact() bool
	showToast(msg string)
	navigateRoom(roomID id.RoomID)
	highlightMessage(eventID id.EventID)
	noteInput()
}

func (a *App) chatStore() *state.Store     { return a.store }
func (a *App) chatMatrix() *matrix.Service { return a.matrix }

func (a *App) chatLocalMatrix() *matrix.Service                { return a.localMatrix() }
func (a *App) chatRevSignal() *core.Signal[uint64]             { return a.rev }
func (a *App) chatSelectedRoomSignal() *core.Signal[id.RoomID] { return a.selectedRoom }
func (a *App) chatInitialRoom() id.RoomID                      { return a.initialRoom }
func (a *App) chatMobilePaneSignal() *core.Signal[string]      { return a.mobilePane }

func (a *App) chatRootScope() *core.Scope {
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()
	return cx
}

func (a *App) navigateSpace(spaceID id.RoomID) {
	if a.onSelectSpace != nil {
		a.onSelectSpace(spaceID)
	}
}

func (a *App) navigateRoom(roomID id.RoomID) {
	if a.onSelectRoom != nil {
		a.onSelectRoom(roomID)
	}
}

func (a *App) navigateInvite(roomID id.RoomID) {
	if a.onSelectInvite != nil {
		a.onSelectInvite(roomID)
	}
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
		if a.previewURLEnabled != nil {
			a.previewURLEnabled.Set(a.serverCapabilities().PreviewURLEnabled)
		}
		a.rev.Update(func(n uint64) uint64 { return n + 1 })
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

// setMediaMemory bounds the media cache in memory to mb megabytes and
// items items, at once and for later launches.
func (a *App) setMediaMemory(mb, items int) {
	mb = min(max(mb, config.MinMemoryCacheMB), config.MaxMemoryCacheMB)
	items = min(max(items, config.MinMemoryCacheItems), config.MaxMemoryCacheItems)
	if a.memoryCacheMB.Get() == mb && a.memoryCacheItems.Get() == items {
		return
	}
	a.memoryCacheMB.Set(mb)
	a.memoryCacheItems.Set(items)
	if a.matrix != nil {
		a.matrix.SetMediaMemoryLimits(items, int64(mb)<<20)
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.MemoryCacheMB, p.MemoryCacheItems = mb, items
	})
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
	if a.matrix != nil {
		a.matrix.SetMediaCacheMaxBytes(int64(next) * 1024 * 1024)
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.MediaCacheMB = next
	})
}

func (a *App) setAppearance(cx *core.Scope, mode config.AppearanceMode) {
	if a.appearance != nil {
		a.appearance.Set(mode)
	}
	cx.SetAppearance(coreAppearance(mode))
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		p.Appearance = mode
	})
}

func (a *App) setColorScheme(cx *core.Scope, scheme config.ColorSchemeID) {
	if a.colorScheme != nil {
		a.colorScheme.Set(scheme)
	}
	accent := config.AccentDefault
	if a.accentColor != nil {
		accent = a.accentColor.Get()
	}
	cx.SetTheme(BuildThemeFor(scheme, accent))
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		p.ColorScheme = scheme
	})
}

func (a *App) setAccentColor(cx *core.Scope, accent config.AccentChoice) {
	if a.accentColor != nil {
		a.accentColor.Set(accent)
	}
	scheme := config.SchemeCatppuccin
	if a.colorScheme != nil {
		scheme = a.colorScheme.Get()
	}
	cx.SetTheme(BuildThemeFor(scheme, accent))
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Theme = ""
		p.Accent = accent
	})
}

func (a *App) toggleTheme(cx *core.Scope) {
	next := config.AppearanceDark
	if a.isDark() {
		next = config.AppearanceLight
	}
	a.setAppearance(cx, next)
	if next == config.AppearanceLight {
		a.showToast(locales.AppearanceToastLight(cx))
	} else {
		a.showToast(locales.AppearanceToastDark(cx))
	}
}

func (a *App) setLanguage(cx *core.Scope, lang string) {
	if a.language != nil {
		a.language.Set(lang)
	}
	cx.SetLocale(lang)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.Language = lang
	})
}

func (a *App) toggleRightPane(pane string) {
	if pane != "thread" {
		a.closeThread()
	}
	if a.isWide() {
		if a.rightPane == nil {
			return
		}
		next := pane
		if a.rightPane.Get() == pane {
			next = ""
		}
		a.rightPane.Set(next)
		a.prefsStore.Save(func(p *config.Preferences) {
			p.ShowMembers = next == "members"
		})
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
	if pane != "thread" {
		a.closeThread()
	}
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

func (a *App) highlightMessage(eventID id.EventID) {
	if eventID == "" || a.highlightedEvent == nil {
		return
	}
	a.scopeMu.RLock()
	cx := a.rootCx
	a.scopeMu.RUnlock()

	a.highlightedEvent.Set(eventID)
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

// feedbackState holds the transient toast and message highlight.
type feedbackState struct {
	toastText        *core.Signal[string]
	toastMu          sync.Mutex
	toastTimer       *time.Timer
	highlightedEvent *core.Signal[id.EventID]
	highlightMu      sync.Mutex
	highlightTimer   *time.Timer
}
