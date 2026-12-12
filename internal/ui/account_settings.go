// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// timeZoneStatusWidth fits the widest 12-hour preview, "12:30 PM · UTC+12:45",
// at 11.5pt, and stays fixed so errors replacing the preview never resize the input.
const timeZoneStatusWidth = 140

func (a *App) setDeveloperMode(on bool) {
	if a.developerMode == nil {
		return
	}
	a.developerMode.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.DeveloperMode = on
	})
}

func (a *App) setShowMessageProperties(on bool) {
	if a.showMessageProperties == nil {
		return
	}
	a.showMessageProperties.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.ShowMessageProperties = on
	})
}

func (a *App) canShowMessageProperties() bool {
	return a.developerMode != nil && a.developerMode.Get() &&
		a.showMessageProperties != nil && a.showMessageProperties.Get()
}

func (a *App) setPrivateReadReceipts(on bool) {
	if a.privateReadReceipts == nil {
		return
	}
	a.privateReadReceipts.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.PrivateReadReceipts = on
	})
}

func (a *App) setSendTypingNotifications(on bool) {
	if a.disableTypingNotifications == nil {
		return
	}
	a.disableTypingNotifications.Set(!on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.DisableTypingNotifications = !on
	})
}

func (a *App) setURLPreviews(on bool) {
	if a.disableURLPreviews == nil {
		return
	}
	a.disableURLPreviews.Set(!on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.DisableURLPreviews = !on
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func (a *App) setURLPreviewsInEncrypted(on bool) {
	if a.urlPreviewsInEncrypted == nil {
		return
	}
	a.urlPreviewsInEncrypted.Set(on)
	a.prefsStore.Save(func(p *config.Preferences) {
		p.URLPreviewsInEncrypted = on
	})
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
}

func (a *App) openSettingsTab(tab string) {
	switch tab {
	case "", "profile":
	case "general":
		tab = "appearance"
	}
	if a.settingsTab != nil {
		a.settingsTab.Set(tab)
	}
	if a.settingsOpen != nil {
		a.settingsOpen.Set(true)
	}
}

type cacheStatsSnapshot struct {
	status uint8 // 0=calculating, 1=unavailable, 2=ready
	count  int
	bytes  int64
}

type settingsSection struct {
	key   string
	label func(*core.Scope) string
	icon  func() *core.SVG
	page  func(*settingsState, *core.Scope) core.Node
	// developer sections are listed only in developer mode.
	developer bool
}

var settingsSections = []settingsSection{
	{key: "profile", label: locales.SettingsTabProfile, icon: lucide.User, page: func(s *settingsState, cx *core.Scope) core.Node { return s.profilePage(cx) }},
	{key: "appearance", label: locales.SettingsTabAppearance, icon: lucide.Palette, page: func(s *settingsState, cx *core.Scope) core.Node { return s.appearancePage(cx) }},
	{key: "notifications", label: locales.SettingsTabNotifications, icon: lucide.Bell, page: func(s *settingsState, cx *core.Scope) core.Node { return s.notificationsPage(cx) }},
	{key: "privacy", label: locales.SettingsTabPrivacy, icon: lucide.Shield, page: func(s *settingsState, cx *core.Scope) core.Node { return s.privacyPage(cx) }},
	{key: "storage", label: locales.SettingsTabStorage, icon: lucide.HardDrive, page: func(s *settingsState, cx *core.Scope) core.Node { return s.storagePage(cx) }},
	{key: "devices", label: locales.SettingsTabDevices, icon: lucide.Laptop, page: func(s *settingsState, cx *core.Scope) core.Node { return s.devicesPage(cx) }},
	{key: "server", label: locales.SettingsTabServer, icon: lucide.Server, page: func(s *settingsState, cx *core.Scope) core.Node { return s.app.serverInfoPage(cx, s.serverView) }, developer: true},
	{key: "development", label: locales.SettingsTabDevelopment, icon: lucide.Code, page: func(s *settingsState, cx *core.Scope) core.Node { return s.developmentPage(cx) }, developer: true},
	{key: "about", label: locales.SettingsTabAbout, icon: lucide.Info, page: func(s *settingsState, cx *core.Scope) core.Node { return s.aboutPage(cx) }},
}

// settingsState holds the signals and helpers shared by every settings tab.
// One instance is created per settingsDialog call, so closing and reopening
// the dialog resets all tab-local editing state.
type settingsState struct {
	app *App
	cx  *core.Scope

	// versionTaps counts taps on the About Version row in the current
	// sequence; lastVersionTap is when the latest one landed.
	versionTaps    int
	lastVersionTap time.Time

	cacheStats           *core.Signal[cacheStatsSnapshot]
	editingName          *core.Signal[bool]
	displayNameInput     *core.Signal[string]
	savingName           *core.Signal[bool]
	statusInput          *core.Signal[string]
	savingStatus         *core.Signal[bool]
	timeZoneInput        *core.Signal[string]
	savingTimeZone       *core.Signal[bool]
	timeZoneErr          *core.Signal[string]
	timeZoneDirty        bool
	uploadingAvatar      *core.Signal[bool]
	savingBlockInvites   *core.Signal[bool]
	pendingBlockInvites  *core.Signal[*bool]
	serverView           *serverInfoView
	confirmLogout        *core.Signal[bool]
	compactShowPage      *core.Signal[bool]
	matrixEncryptionOpen *core.Signal[bool]
}

func newSettingsState(cx *core.Scope, a *App) *settingsState {
	s := &settingsState{
		app:                  a,
		cx:                   cx,
		cacheStats:           core.NewSignal(cx, cacheStatsSnapshot{}),
		editingName:          core.NewSignal(cx, false),
		displayNameInput:     core.NewSignal(cx, ""),
		savingName:           core.NewSignal(cx, false),
		statusInput:          core.NewSignal(cx, ""),
		savingStatus:         core.NewSignal(cx, false),
		timeZoneInput:        core.NewSignal(cx, ""),
		savingTimeZone:       core.NewSignal(cx, false),
		timeZoneErr:          core.NewSignal(cx, ""),
		uploadingAvatar:      core.NewSignal(cx, false),
		savingBlockInvites:   core.NewSignal(cx, false),
		pendingBlockInvites:  core.NewSignal[*bool](cx, nil),
		serverView:           newServerInfoView(cx),
		confirmLogout:        core.NewSignal(cx, false),
		compactShowPage:      core.NewSignal(cx, false),
		matrixEncryptionOpen: core.NewSignal(cx, false),
	}
	return s
}

func (s *settingsState) cacheInfoText() string {
	st := s.cacheStats.Get()
	switch st.status {
	case 1:
		return locales.CommonUnavailable(s.cx)
	case 2:
		sizeMiB := fmt.Sprintf("%.2f", float64(st.bytes)/(1024*1024))
		return locales.SettingsStorageCacheSummary(s.cx, st.count, sizeMiB)
	default:
		return locales.CommonCalculating(s.cx)
	}
}
func (s *settingsState) accountSnapshot() state.AccountState {
	_ = s.app.rev.Get()
	var acc state.AccountState
	s.app.store.WithRLock(func(st *state.Store) { acc = st.Account })
	return acc
}

func (s *settingsState) blockInvitesValue() bool {
	if p := s.pendingBlockInvites.Get(); p != nil {
		return *p
	}
	return s.accountSnapshot().BlockInvites
}

func (s *settingsState) setBlockInvites(on bool) {
	if s.savingBlockInvites.Get() {
		return
	}
	fn := s.app.setBlockInvitesFn
	if fn == nil {
		if s.app.matrix == nil {
			return
		}
		fn = s.app.matrix.SetBlockInvites
	}
	want := on
	s.pendingBlockInvites.Set(&want)
	s.savingBlockInvites.Set(true)
	go func() {
		err := fn(context.Background(), want)
		s.cx.Post(func() {
			s.savingBlockInvites.Set(false)
			s.pendingBlockInvites.Set(nil)
			if err != nil {
				s.app.showToast(locales.SettingsPrivacyBlockInvitesFailed(s.cx, formatMatrixError(locales.For(s.cx), err)))
			}
		})
	}()
}

func (s *settingsState) serverCaps() matrix.ServerCapabilities {
	_ = s.app.rev.Get()
	return s.app.serverCapabilities()
}

func (s *settingsState) activeSection() string {
	sec := s.app.settingsTab.Get()
	if sec == "general" {
		sec = "appearance"
	}
	for _, def := range settingsSections {
		if def.key == sec && (!def.developer || s.app.developerMode.Get()) {
			return sec
		}
	}
	return "profile"
}

func (s *settingsState) refreshStats() {
	if s.app.matrix == nil {
		s.cacheStats.Set(cacheStatsSnapshot{status: 1})
		return
	}
	go func() {
		st, err := s.app.matrix.MediaCacheStats(context.Background())
		s.cx.Post(func() {
			if err != nil {
				s.cacheStats.Set(cacheStatsSnapshot{status: 1})
				return
			}
			s.cacheStats.Set(cacheStatsSnapshot{status: 2, count: int(st.MediaCount), bytes: st.MediaBytes})
		})
	}()
}

func (s *settingsState) ownStatus() string {
	_ = s.app.rev.Get()
	var msg string
	s.app.store.WithRLock(func(st *state.Store) { msg = st.StatusMessages[st.Account.UserID] })
	return msg
}

func (s *settingsState) ownTimeZone() string {
	tz := s.accountSnapshot().TimeZone
	if _, ok := matrix.ParseTimeZone(tz); !ok {
		return ""
	}
	return tz
}

func (s *settingsState) syncProfileInputs() {
	var name, status, tz string
	s.app.store.WithRLock(func(st *state.Store) {
		name = st.Account.DisplayName
		status = st.StatusMessages[st.Account.UserID]
		if _, ok := matrix.ParseTimeZone(st.Account.TimeZone); ok {
			tz = st.Account.TimeZone
		}
	})
	s.displayNameInput.Set(name)
	s.statusInput.Set(status)
	s.timeZoneInput.Set(tz)
	s.timeZoneErr.Set("")
	s.timeZoneDirty = false
}

func (s *settingsState) refreshOwnTimeZone() {
	if s.app.matrix == nil && s.app.getOwnTimeZoneFn == nil {
		return
	}
	go func() {
		tz, err := s.app.getOwnTimeZone(context.Background())
		s.cx.Post(func() {
			if err != nil || !s.app.settingsOpen.GetUntracked() || s.timeZoneDirty || s.savingTimeZone.GetUntracked() {
				return
			}
			if _, ok := matrix.ParseTimeZone(tz); !ok {
				tz = ""
			}
			s.timeZoneInput.Set(tz)
		})
	}()
}

func (s *settingsState) refreshDevices() {
	s.app.refreshOwnDevices(s.cx)
}

func (s *settingsState) startEditName() {
	if !s.serverCaps().CanSetDisplayName {
		return
	}
	s.syncProfileInputs()
	s.editingName.Set(true)
}

func (s *settingsState) cancelEditName() {
	s.editingName.Set(false)
	s.syncProfileInputs()
}

func (s *settingsState) hasNameChanges() bool {
	cur := s.accountSnapshot().DisplayName
	next := strings.TrimSpace(s.displayNameInput.Get())
	return next != cur
}

func (s *settingsState) saveDisplayName() {
	if s.savingName.Get() || s.app.matrix == nil {
		return
	}
	next := strings.TrimSpace(s.displayNameInput.Get())
	if next == s.accountSnapshot().DisplayName {
		s.editingName.Set(false)
		return
	}
	s.savingName.Set(true)
	go func() {
		err := s.app.matrix.SetOwnDisplayName(context.Background(), next)
		s.cx.Post(func() {
			s.savingName.Set(false)
			if err != nil {
				s.app.showToast(locales.SettingsUpdateNameFailed(s.cx, formatMatrixError(locales.For(s.cx), err)))
				return
			}
			s.editingName.Set(false)
			s.app.showToast(locales.SettingsNameUpdated(s.cx))
		})
	}()
}

func (s *settingsState) saveStatus(next string) {
	if s.savingStatus.Get() || s.app.matrix == nil {
		return
	}
	next = strings.TrimSpace(next)
	if next == s.ownStatus() {
		s.statusInput.Set(next)
		return
	}
	s.savingStatus.Set(true)
	go func() {
		err := s.app.matrix.SetOwnStatusMessage(context.Background(), next)
		s.cx.Post(func() {
			s.savingStatus.Set(false)
			if err != nil {
				s.app.showToast(locales.SettingsUpdateStatusFailed(s.cx, formatMatrixError(locales.For(s.cx), err)))
				return
			}
			s.statusInput.Set(next)
			if next == "" {
				s.app.showToast(locales.SettingsStatusCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsStatusUpdated(s.cx))
			}
		})
	}()
}

func (s *settingsState) saveTimeZone(raw string) {
	if s.savingTimeZone.Get() || (s.app.matrix == nil && s.app.setOwnTimeZoneFn == nil) {
		return
	}
	next := strings.TrimSpace(raw)
	if next != "" {
		if _, ok := matrix.ParseTimeZone(next); !ok {
			s.timeZoneErr.Set(locales.ErrInvalidTimeZone(s.cx))
			return
		}
	}
	s.timeZoneErr.Set("")
	if next == s.ownTimeZone() {
		s.timeZoneInput.Set(next)
		s.timeZoneDirty = false
		return
	}
	s.savingTimeZone.Set(true)
	go func() {
		err := s.app.setOwnTimeZone(context.Background(), next)
		s.cx.Post(func() {
			s.savingTimeZone.Set(false)
			if err != nil {
				s.timeZoneErr.Set(formatMatrixError(locales.For(s.cx), err))
				return
			}
			s.timeZoneInput.Set(next)
			s.timeZoneErr.Set("")
			s.timeZoneDirty = false
			if next == "" {
				s.app.showToast(locales.SettingsTimeZoneCleared(s.cx))
			} else {
				s.app.showToast(locales.SettingsTimeZoneUpdated(s.cx))
			}
		})
	}()
}

func (s *settingsState) useSystemTimeZone() {
	sysTZ := s.app.detectSystemTimeZone()
	if sysTZ == "" {
		return
	}
	s.timeZoneDirty = true
	s.timeZoneInput.Set(sysTZ)
	s.saveTimeZone(sysTZ)
}

func (s *settingsState) presenceModeOption(label func() string, mode config.PresenceMode) adwToggleOption {
	return adwToggleOption{
		LabelFunc: label,
		Active:    func() bool { return s.app.presenceMode.Get() == mode },
		OnPress:   func() { s.app.setPresencePrefs(mode, s.app.autoAwayMinutes.Get()) },
	}
}

func (s *settingsState) pickAvatar() {
	if s.uploadingAvatar.Get() || !s.serverCaps().CanSetAvatar {
		return
	}
	s.cx.PickFiles(core.PickFilesOptions{
		Multiple: false,
		Title:    locales.SettingsChooseAvatarTitle(s.cx),
		Button:   locales.CommonSelect(s.cx),
	}, func(files []core.File, err error) {
		if err != nil || len(files) == 0 || files[0].Path == "" {
			return
		}
		f := files[0]
		s.uploadingAvatar.Set(true)
		go func() {
			uErr := s.app.matrix.SetOwnAvatar(context.Background(), f.Path, f.Name, f.MIME)
			s.cx.Post(func() {
				s.uploadingAvatar.Set(false)
				if uErr != nil {
					s.app.showToast(locales.SettingsUpdateAvatarFailed(s.cx, formatMatrixError(locales.For(s.cx), uErr)))
					return
				}
				s.app.showToast(locales.SettingsAvatarUpdated(s.cx))
			})
		}()
	})
}

func (s *settingsState) clearAvatar() {
	if s.uploadingAvatar.Get() || s.app.matrix == nil {
		return
	}
	s.uploadingAvatar.Set(true)
	go func() {
		err := s.app.matrix.ClearOwnAvatar(context.Background())
		s.cx.Post(func() {
			s.uploadingAvatar.Set(false)
			if err != nil {
				s.app.showToast(locales.SettingsRemoveAvatarFailed(s.cx, formatMatrixError(locales.For(s.cx), err)))
				return
			}
			s.app.showToast(locales.SettingsAvatarRemoved(s.cx))
		})
	}()
}

func (s *settingsState) formatCacheLimit(mb int) string {
	if mb >= 1024 && mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func (s *settingsState) installEffects() {
	s.cx.Effect(func() {
		if !s.app.settingsOpen.Get() {
			return
		}
		// Only opening settings resets and refetches; switching tabs must not
		// discard drafts or refetch the profile.
		s.cx.Untrack(func() {
			s.editingName.Set(false)
			s.confirmLogout.Set(false)
			s.compactShowPage.Set(false)
			s.matrixEncryptionOpen.Set(false)
			s.syncProfileInputs()
			s.refreshOwnTimeZone()
			s.refreshStats()
			if s.activeSection() == "devices" && s.app.ownDevices.list.GetUntracked() == nil {
				s.refreshDevices()
			}
		})
	})

	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() && s.activeSection() == "devices" && s.app.ownDevices.list.GetUntracked() == nil {
			s.refreshDevices()
		}
	})

	s.cx.Effect(func() {
		if s.app.settingsOpen.Get() && s.activeSection() == "server" {
			s.app.refreshServerInfo(s.cx, s.serverView)
		}
	})
}

func (s *settingsState) buildSidebar(cx *core.Scope, compact bool) core.Node {
	syncDotColor := func(p Palette) core.Color {
		switch s.accountSnapshot().SyncStatus {
		case "waiting":
			return p.Yellow
		case "erroring", "permanently-failed":
			return p.Red
		default:
			return p.Green
		}
	}

	navNodes := make([]core.Node, 0, len(settingsSections))
	for _, it := range settingsSections {
		item := it
		var nav core.Node = core.View{
			OnPress: func(core.PressEvent) { s.selectSection(item.key) },
			StyleFunc: func() core.Style {
				p := s.app.palette()
				selected := !compact && s.activeSection() == item.key
				bg := core.Transparent
				var hover *core.Style
				if selected {
					bg = p.ActiveBG
				} else {
					hover = &core.Style{Background: p.HoverBG}
				}
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          10,
					Height:       core.Pt(36),
					Padding:      edgesXY(10, 0),
					CornerRadius: 8,
					Background:   bg,
					Hover:        hover,
				}
			},
			Children: []core.Node{
				core.Icon{
					SVG: item.icon(),
					StyleFunc: func() core.Style {
						p := s.app.palette()
						c := p.Subtext1
						if !compact && s.activeSection() == item.key {
							c = p.Text
						}
						return core.Style{FontSize: 16, Color: c, FlexShrink: core.NoShrink}
					},
				},
				core.Text{
					ContentFunc: func() string { return item.label(s.cx) },
					MaxLines:    1,
					StyleFunc: func() core.Style {
						p := s.app.palette()
						c := p.Subtext1
						w := core.FontWeightMedium
						if !compact && s.activeSection() == item.key {
							c = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							FlexBasis:  core.Pt(0),
							MinWidth:   core.Pt(0),
							FontSize:   13.5,
							FontWeight: w,
							Color:      c,
						}
					},
				},
				core.Show{
					When: func() bool { return compact },
					Then: func(cx *core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.ChevronRight(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: s.app.palette().Overlay1, FlexShrink: core.NoShrink}
							},
						}
					},
				},
			},
		}
		if item.developer {
			row := nav
			nav = core.Show{When: s.app.developerMode.Get, Then: func(*core.Scope) core.Node { return row }}
		}
		navNodes = append(navNodes, nav)
	}

	var w core.Length
	if !compact {
		w = core.Pt(208)
	} else {
		w = core.Pct(100)
	}

	topPad := core.Points(12)
	rightPad := core.Points(10)
	if compact {
		topPad = 14
		rightPad = 14
	}

	return core.View{
		StyleFunc: func() core.Style {
			p := s.app.palette()
			st := core.Style{
				Width:      w,
				FlexShrink: core.NoShrink,
				Direction:  core.Column,
				Background: p.SidebarBG,
				Padding:    core.Edges{Left: 10, Top: topPad, Right: rightPad, Bottom: 12},
				Gap:        10,
			}
			if compact {
				st.FlexGrow = 1
				st.FlexShrink = core.Shrink(1)
				st.Padding.Left = 14
			} else {
				st.Borders = core.Edges{Right: 1}
				st.BorderColor = p.Hairline
			}
			return st
		},
		Children: []core.Node{
			// Compact user identity header
			core.View{
				OnPress: func(core.PressEvent) { s.selectSection("profile") },
				StyleFunc: func() core.Style {
					p := s.app.palette()
					padRight := core.Points(8)
					if compact {
						padRight = 44 // clear floating close button in single-column mode
					}
					return core.Style{
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      core.Edges{Left: 8, Top: 6, Right: padRight, Bottom: 6},
						CornerRadius: 10,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					s.app.adwAvatar(
						cx,
						func() id.ContentURIString { return s.accountSnapshot().AvatarMXC },
						func() string { return state.AbbrFor(s.accountSnapshot().DisplayName) },
						func() int { return state.ColorIndexFor(string(s.accountSnapshot().UserID)) },
						36, 999, 14,
					),
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if n := s.accountSnapshot().DisplayName; n != "" {
										return n
									}
									return locales.CommonUser(s.cx)
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13.5, FontWeight: core.FontWeightBold, Color: s.app.palette().Text}
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										StyleFunc: func() core.Style {
											return core.Style{
												Width:        core.Pt(6),
												Height:       core.Pt(6),
												CornerRadius: 3,
												Background:   syncDotColor(s.app.palette()),
												FlexShrink:   core.NoShrink,
											}
										},
									},
									core.Text{
										ContentFunc: func() string {
											localpart := string(s.accountSnapshot().UserID)
											if idx := strings.IndexByte(localpart, ':'); idx > 0 {
												localpart = localpart[:idx]
											}
											return localpart
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 11.5, Color: s.app.palette().Subtext0}
										},
									},
								},
							},
						},
					},
				},
			},
			// Navigation categories
			core.View{
				Style:    core.Style{Direction: core.Column, Gap: 2},
				Children: navNodes,
			},
			core.View{Style: core.Style{FlexGrow: 1}},
			// Bottom-left destructive Log Out (2-step confirmation)
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0)},
						Children: []core.Node{
							s.app.adwCompactButton(s.cx, func() string {
								if s.confirmLogout.Get() {
									return locales.SettingsConfirmLogOut(s.cx)
								}
								return locales.CommonLogOut(s.cx)
							}, adwButtonDestructive, func() {
								if !s.confirmLogout.Get() {
									s.confirmLogout.Set(true)
									return
								}
								s.closePopup()
								if s.app.matrix != nil {
									go func() {
										_ = s.app.matrix.Logout(context.Background())
										s.cx.Post(func() { s.app.showToast(locales.CommonLoggedOut(s.cx)) })
									}()
								}
							}),
						},
					},
					core.Show{
						When: s.confirmLogout.Get,
						Then: func(cx *core.Scope) core.Node {
							return s.app.adwIconButtonFunc(s.cx, lucide.X, func() string { return locales.SettingsCancelLogOut(s.cx) }, nil, func() {
								s.confirmLogout.Set(false)
							})
						},
					},
				},
			},
		},
	}
}

func (s *settingsState) refreshControl(cx *core.Scope, section string, loading func() bool, label func(*core.Scope) string, refresh func()) core.Node {
	return core.Show{
		When: func() bool { return s.activeSection() == section },
		Then: func(cx *core.Scope) core.Node {
			return core.Show{
				When: loading,
				Then: func(cx *core.Scope) core.Node {
					return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
				},
				Else: func(cx *core.Scope) core.Node {
					return s.app.adwIconButtonFunc(s.cx, lucide.RefreshCw, func() string { return label(s.cx) }, nil, refresh)
				},
			}
		},
	}
}

func (s *settingsState) buildContentPane(cx *core.Scope, compact bool) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			return core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FlexBasis:  core.Pt(0),
				MinWidth:   core.Pt(0),
				MinHeight:  core.Pt(0),
				Direction:  core.Column,
				Background: s.app.palette().ViewBG,
			}
		},
		Children: []core.Node{
			// Right-pane header bar (48pt, clears floating close button on right)
			core.View{
				Style: core.Style{
					Height:         core.Pt(48),
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Edges{Left: 20, Right: 52},
					Gap:            8,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return compact || s.showMatrixEncryption() },
								Then: func(cx *core.Scope) core.Node {
									return s.app.adwIconButtonFunc(cx, lucide.ChevronLeft, func() string { return locales.CommonBack(cx) }, nil, func() {
										if s.showMatrixEncryption() {
											s.matrixEncryptionOpen.Set(false)
										} else {
											s.compactShowPage.Set(false)
										}
									})
								},
							},
							core.Text{
								ContentFunc: func() string {
									if s.showMatrixEncryption() {
										return locales.SettingsSecurityMatrixEncryption(cx)
									}
									return s.sectionTitle(cx, s.activeSection())
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexGrow:   1,
										MinWidth:   core.Pt(0),
										FontSize:   15,
										FontWeight: core.FontWeightBold,
										Color:      s.app.palette().Text,
									}
								},
							},
						},
					},
					s.refreshControl(s.cx, "devices", s.app.ownDevices.loading.Get, locales.SettingsDevicesRefresh, s.refreshDevices),
					s.refreshControl(s.cx, "server", s.serverView.loading.Get, locales.SettingsServerRefresh, func() {
						s.app.refreshServerInfo(s.cx, s.serverView)
					}),
				},
			},
			core.Scroll{
				StyleFunc: func() core.Style {
					style := core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}
					if s.showMatrixEncryption() {
						style.Display = core.DisplayNone
					}
					return style
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						sec := s.activeSection()
						for _, secDef := range settingsSections {
							if secDef.key == sec {
								return secDef.page(s, cx)
							}
						}
						return s.profilePage(cx)
					}),
				},
			},
			core.Show{When: s.showMatrixEncryption, Then: s.matrixEncryptionPage},
		},
	}
}

func (s *settingsState) sectionTitle(cx *core.Scope, sec string) string {
	for _, def := range settingsSections {
		if def.key == sec {
			return def.label(cx)
		}
	}
	return locales.SettingsTabProfile(cx)
}

func (s *settingsState) closePopup() {
	s.editingName.Set(false)
	s.timeZoneErr.Set("")
	s.timeZoneDirty = false
	s.confirmLogout.Set(false)
	s.compactShowPage.Set(false)
	s.app.settingsOpen.Set(false)
}

func (s *settingsState) selectSection(key string) {
	s.matrixEncryptionOpen.Set(false)
	s.app.settingsTab.Set(key)
	s.compactShowPage.Set(true)
	if key == "devices" && s.app.ownDevices.list.GetUntracked() == nil {
		s.refreshDevices()
	}
}

func (a *App) settingsDialog(cx *core.Scope) core.Node {
	s := newSettingsState(cx, a)
	s.installEffects()

	isCompact := core.NewMemo(cx, func() bool { return cx.Env().Window().Width < 600 })

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.settingsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				s.closePopup()
				return
			}
			a.settingsOpen.Set(true)
			s.syncProfileInputs()
			s.refreshStats()
		},
		LabelFunc: func() string { return locales.SidebarAccountSettings(cx) },
		Width:     680,
		Height:    520,
		Immersive: true,
		Body: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if isCompact.Get() {
					if s.compactShowPage.Get() {
						return s.buildContentPane(cx, true)
					}
					return s.buildSidebar(cx, true)
				}
				return core.View{
					Style: core.Style{
						FlexGrow:  1,
						MinHeight: core.Pt(0),
						Direction: core.Row,
					},
					Children: []core.Node{
						s.buildSidebar(cx, false),
						s.buildContentPane(cx, false),
					},
				}
			}),
		},
	})
}
