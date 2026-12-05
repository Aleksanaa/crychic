// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/cache"
	"crychic/internal/config"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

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
	themeMode     *core.Signal[config.ThemeMode]
	rev           *core.Signal[uint64]
	selectedSpace *core.Signal[id.RoomID]
	selectedRoom  *core.Signal[id.RoomID]
	showMembers   *core.Signal[bool]
	onlyUnread    *core.Signal[bool]
	favCollapsed  *core.Signal[bool]
	roomCollapsed *core.Signal[bool]
	memberQuery   *core.Signal[string]
	composerText  *core.Signal[string]
	replyTo       *core.Signal[*state.ReplyRef]
	toastText     *core.Signal[string]

	// Modals
	joinOpen     *core.Signal[bool]
	searchOpen   *core.Signal[bool]
	settingsOpen *core.Signal[bool]

	toastMu    sync.Mutex
	toastTimer *time.Timer
}

// NewApp constructs the UI controller.
func NewApp(dirs config.Dirs, prefs config.Preferences, store *state.Store, cacheStore *cache.Store) *App {
	return &App{
		dirs:  dirs,
		prefs: prefs,
		store: store,
		cache: cacheStore,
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
				a.selectedRoom.Set(st.SelectedRoom)
			}
		})
	})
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
	go func(p config.Preferences) { _ = config.SavePreferences(a.dirs.Config, p) }(a.prefs)
}

func (a *App) selectSpace(spaceID id.RoomID) {
	a.selectedSpace.Set(spaceID)
	a.store.WithLock(func(st *state.Store) {
		st.SelectedSpace = spaceID
	})
	favs, rooms := a.store.RoomsForSelectedSpace(a.onlyUnread.Get())
	if len(rooms) > 0 {
		a.selectRoom(rooms[0].ID)
	} else if len(favs) > 0 {
		a.selectRoom(favs[0].ID)
	}
}

func (a *App) selectRoom(roomID id.RoomID) {
	if roomID == "" {
		return
	}
	prev := a.selectedRoom.Get()
	if prev != "" {
		draft := a.composerText.Get()
		a.store.WithLock(func(st *state.Store) {
			st.Drafts[prev] = draft
		})
	}

	var nextDraft string
	var latestEvtID id.EventID
	a.store.WithLock(func(st *state.Store) {
		st.SelectedRoom = roomID
		nextDraft = st.Drafts[roomID]
		if r, ok := st.Rooms[roomID]; ok {
			r.UnreadMessages = 0
			r.UnreadNotifs = 0
			r.MarkedUnread = false
		}
		if tl := st.Timelines[roomID]; len(tl) > 0 {
			latestEvtID = tl[len(tl)-1].EventID
		}
		st.RebuildSpacesLocked()
	})

	a.selectedRoom.Set(roomID)
	a.composerText.Set(nextDraft)
	a.replyTo.Set(nil)
	a.rev.Update(func(n uint64) uint64 { return n + 1 })

	if a.matrix != nil {
		go a.matrix.EnsureRoomLoaded(context.Background(), roomID)
		if latestEvtID != "" {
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

	var initialRoom id.RoomID
	a.store.WithRLock(func(st *state.Store) {
		initialRoom = st.SelectedRoom
	})

	a.themeMode = core.NewSignal(cx, a.prefs.Theme)
	a.rev = core.NewSignal(cx, uint64(1))
	a.selectedSpace = core.NewSignal(cx, state.SpaceIDHome)
	a.selectedRoom = core.NewSignal(cx, initialRoom)
	a.showMembers = core.NewSignal(cx, a.prefs.ShowMembers)
	a.onlyUnread = core.NewSignal(cx, false)
	a.favCollapsed = core.NewSignal(cx, false)
	a.roomCollapsed = core.NewSignal(cx, false)
	a.memberQuery = core.NewSignal(cx, "")
	a.composerText = core.NewSignal(cx, "")
	a.replyTo = core.NewSignal[*state.ReplyRef](cx, nil)
	a.toastText = core.NewSignal(cx, "")

	a.joinOpen = core.NewSignal(cx, false)
	a.searchOpen = core.NewSignal(cx, false)
	a.settingsOpen = core.NewSignal(cx, false)

	a.scopeMu.Lock()
	a.rootCx = cx
	a.scopeMu.Unlock()

	if a.onMount != nil {
		a.startOnce.Do(a.onMount)
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				FlexGrow:   1,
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
			a.toastOverlay(cx),
		},
	}
}

func (a *App) workspaceView(cx *core.Scope) core.Node {
	return core.View{
		Style: core.Style{
			FlexGrow:  1,
			Direction: core.Row,
			Width:     core.Pct(100),
			Height:    core.Pct(100),
		},
		Children: []core.Node{
			// Left Shell: [Space Rail | Room Sidebar] above shared User Bar
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Width:       core.Pt(324),
						Direction:   core.Column,
						Background:  p.SidebarBG,
						Borders:     core.Edges{Right: 1},
						BorderColor: p.Hairline,
					}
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
			},
			// Center Chat Pane
			a.chatPane(cx),
			// Right Member Sidebar (toggleable)
			core.Show{
				When: func() bool { return a.showMembers.Get() },
				Then: func(cx *core.Scope) core.Node {
					return a.memberSidebar(cx)
				},
			},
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
