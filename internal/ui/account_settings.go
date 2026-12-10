// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic"
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// timeZoneStatusWidth fits the widest 12-hour preview, "12:30 PM · UTC+12:45",
// at 11.5pt, and stays fixed so errors replacing the preview never resize the input.
const timeZoneStatusWidth = 140

func (a *App) setShowMessageProperties(on bool) {
	snap := a.prefsStore.Save(func(p *config.Preferences) {
		p.ShowMessageProperties = on
	})
	if a.showMessageProperties != nil {
		a.showMessageProperties.Set(snap.ShowMessageProperties)
	}
}

func (a *App) setPrivateReadReceipts(on bool) {
	snap := a.prefsStore.Save(func(p *config.Preferences) {
		p.PrivateReadReceipts = on
	})
	if a.privateReadReceipts != nil {
		a.privateReadReceipts.Set(snap.PrivateReadReceipts)
	}
}

func (a *App) setSendTypingNotifications(on bool) {
	snap := a.prefsStore.Save(func(p *config.Preferences) {
		p.DisableTypingNotifications = !on
	})
	if a.disableTypingNotifications != nil {
		a.disableTypingNotifications.Set(snap.DisableTypingNotifications)
	}
}

func (a *App) openSettingsTab(tab string) {
	switch tab {
	case "", "profile":
		tab = "profile"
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

func (a *App) settingsDialog(cx *core.Scope) core.Node {
	type cacheStatsSnapshot struct {
		status uint8 // 0=calculating, 1=unavailable, 2=ready
		count  int
		bytes  int64
	}
	cacheStats := core.NewSignal(cx, cacheStatsSnapshot{})
	cacheInfoText := func() string {
		st := cacheStats.Get()
		switch st.status {
		case 1:
			return locales.CommonUnavailable(cx)
		case 2:
			sizeMiB := fmt.Sprintf("%.2f", float64(st.bytes)/(1024*1024))
			return locales.SettingsStorageCacheSummary(cx, st.count, sizeMiB)
		default:
			return locales.CommonCalculating(cx)
		}
	}

	editingName := core.NewSignal(cx, false)
	displayNameInput := core.NewSignal(cx, "")
	savingName := core.NewSignal(cx, false)
	statusInput := core.NewSignal(cx, "")
	savingStatus := core.NewSignal(cx, false)
	timeZoneInput := core.NewSignal(cx, "")
	savingTimeZone := core.NewSignal(cx, false)
	timeZoneErr := core.NewSignal(cx, "")
	timeZoneDirty := false
	uploadingAvatar := core.NewSignal(cx, false)
	savingBlockInvites := core.NewSignal(cx, false)
	pendingBlockInvites := core.NewSignal[*bool](cx, nil)

	devices := core.NewSignal[*[]matrix.OwnDeviceInfo](cx, nil)
	devicesLoading := core.NewSignal(cx, false)
	devicesErr := core.NewSignal(cx, "")
	serverView := newServerInfoView(cx)

	confirmLogout := core.NewSignal(cx, false)
	// Narrow-window drill-down state: false = sidebar menu, true = active page.
	compactShowPage := core.NewSignal(cx, false)

	accountSnapshot := func() state.AccountState {
		_ = a.rev.Get()
		var acc state.AccountState
		a.store.WithRLock(func(st *state.Store) { acc = st.Account })
		return acc
	}

	blockInvitesValue := func() bool {
		if p := pendingBlockInvites.Get(); p != nil {
			return *p
		}
		return accountSnapshot().BlockInvites
	}

	setBlockInvites := func(on bool) {
		if savingBlockInvites.Get() {
			return
		}
		fn := a.setBlockInvitesFn
		if fn == nil {
			if a.matrix == nil {
				return
			}
			fn = a.matrix.SetBlockInvites
		}
		want := on
		pendingBlockInvites.Set(&want)
		savingBlockInvites.Set(true)
		go func() {
			err := fn(context.Background(), want)
			cx.Post(func() {
				savingBlockInvites.Set(false)
				pendingBlockInvites.Set(nil)
				if err != nil {
					a.showToast(locales.SettingsPrivacyBlockInvitesFailed(cx, formatMatrixError(locales.For(cx), err)))
				}
			})
		}()
	}

	serverCaps := func() matrix.ServerCapabilities {
		_ = a.rev.Get()
		return a.serverCapabilities()
	}

	activeSection := func() string {
		sec := a.settingsTab.Get()
		switch sec {
		case "profile", "appearance", "notifications", "privacy", "storage", "devices", "server", "development", "about":
			return sec
		case "general":
			return "appearance"
		default:
			return "profile"
		}
	}

	refreshStats := func() {
		if a.matrix == nil {
			cacheStats.Set(cacheStatsSnapshot{status: 1})
			return
		}
		go func() {
			st, err := a.matrix.MediaCacheStats(context.Background())
			cx.Post(func() {
				if err != nil {
					cacheStats.Set(cacheStatsSnapshot{status: 1})
					return
				}
				cacheStats.Set(cacheStatsSnapshot{status: 2, count: int(st.MediaCount), bytes: st.MediaBytes})
			})
		}()
	}

	ownStatus := func() string {
		_ = a.rev.Get()
		var msg string
		a.store.WithRLock(func(st *state.Store) { msg = st.StatusMessages[st.Account.UserID] })
		return msg
	}

	ownTimeZone := func() string {
		tz := accountSnapshot().TimeZone
		if _, ok := matrix.ParseTimeZone(tz); !ok {
			return ""
		}
		return tz
	}

	syncProfileInputs := func() {
		var name, status, tz string
		a.store.WithRLock(func(st *state.Store) {
			name = st.Account.DisplayName
			status = st.StatusMessages[st.Account.UserID]
			if _, ok := matrix.ParseTimeZone(st.Account.TimeZone); ok {
				tz = st.Account.TimeZone
			}
		})
		displayNameInput.Set(name)
		statusInput.Set(status)
		timeZoneInput.Set(tz)
		timeZoneErr.Set("")
		timeZoneDirty = false
	}

	refreshOwnTimeZone := func() {
		if a.matrix == nil && a.getOwnTimeZoneFn == nil {
			return
		}
		go func() {
			tz, err := a.getOwnTimeZone(context.Background())
			cx.Post(func() {
				if err != nil || !a.settingsOpen.GetUntracked() || timeZoneDirty || savingTimeZone.GetUntracked() {
					return
				}
				if _, ok := matrix.ParseTimeZone(tz); !ok {
					tz = ""
				}
				timeZoneInput.Set(tz)
			})
		}()
	}

	refreshDevices := func() {
		if a.matrix == nil || devicesLoading.Get() {
			return
		}
		devicesLoading.Set(true)
		devicesErr.Set("")
		go func() {
			list, err := a.matrix.GetOwnDevices(context.Background())
			cx.Post(func() {
				devicesLoading.Set(false)
				if err != nil {
					devicesErr.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				devices.Set(&list)
			})
		}()
	}

	cx.Effect(func() {
		if a.settingsOpen.Get() {
			editingName.Set(false)
			confirmLogout.Set(false)
			compactShowPage.Set(false)
			syncProfileInputs()
			refreshOwnTimeZone()
			refreshStats()
			if activeSection() == "devices" && devices.GetUntracked() == nil {
				refreshDevices()
			}
		}
	})

	cx.Effect(func() {
		if a.settingsOpen.Get() && activeSection() == "devices" && devices.GetUntracked() == nil {
			refreshDevices()
		}
	})

	cx.Effect(func() {
		if a.settingsOpen.Get() && activeSection() == "server" {
			a.refreshServerInfo(cx, serverView)
		}
	})

	startEditName := func() {
		if !serverCaps().CanSetDisplayName {
			return
		}
		syncProfileInputs()
		editingName.Set(true)
	}

	cancelEditName := func() {
		editingName.Set(false)
		syncProfileInputs()
	}

	hasNameChanges := func() bool {
		cur := accountSnapshot().DisplayName
		next := strings.TrimSpace(displayNameInput.Get())
		return next != cur
	}

	saveDisplayName := func() {
		if savingName.Get() || a.matrix == nil {
			return
		}
		next := strings.TrimSpace(displayNameInput.Get())
		if next == accountSnapshot().DisplayName {
			editingName.Set(false)
			return
		}
		savingName.Set(true)
		go func() {
			err := a.matrix.SetOwnDisplayName(context.Background(), next)
			cx.Post(func() {
				savingName.Set(false)
				if err != nil {
					a.showToast(locales.SettingsUpdateNameFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				editingName.Set(false)
				a.showToast(locales.SettingsNameUpdated(cx))
			})
		}()
	}

	saveStatus := func(next string) {
		if savingStatus.Get() || a.matrix == nil {
			return
		}
		next = strings.TrimSpace(next)
		if next == ownStatus() {
			statusInput.Set(next)
			return
		}
		savingStatus.Set(true)
		go func() {
			err := a.matrix.SetOwnStatusMessage(context.Background(), next)
			cx.Post(func() {
				savingStatus.Set(false)
				if err != nil {
					a.showToast(locales.SettingsUpdateStatusFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				statusInput.Set(next)
				if next == "" {
					a.showToast(locales.SettingsStatusCleared(cx))
				} else {
					a.showToast(locales.SettingsStatusUpdated(cx))
				}
			})
		}()
	}

	saveTimeZone := func(raw string) {
		if savingTimeZone.Get() || (a.matrix == nil && a.setOwnTimeZoneFn == nil) {
			return
		}
		next := strings.TrimSpace(raw)
		if next != "" {
			if _, ok := matrix.ParseTimeZone(next); !ok {
				timeZoneErr.Set(locales.ErrInvalidTimeZone(cx))
				return
			}
		}
		timeZoneErr.Set("")
		if next == ownTimeZone() {
			timeZoneInput.Set(next)
			timeZoneDirty = false
			return
		}
		savingTimeZone.Set(true)
		go func() {
			err := a.setOwnTimeZone(context.Background(), next)
			cx.Post(func() {
				savingTimeZone.Set(false)
				if err != nil {
					timeZoneErr.Set(formatMatrixError(locales.For(cx), err))
					return
				}
				timeZoneInput.Set(next)
				timeZoneErr.Set("")
				timeZoneDirty = false
				if next == "" {
					a.showToast(locales.SettingsTimeZoneCleared(cx))
				} else {
					a.showToast(locales.SettingsTimeZoneUpdated(cx))
				}
			})
		}()
	}

	useSystemTimeZone := func() {
		sysTZ := a.detectSystemTimeZone()
		if sysTZ == "" {
			return
		}
		timeZoneDirty = true
		timeZoneInput.Set(sysTZ)
		saveTimeZone(sysTZ)
	}

	presenceModeOption := func(label func() string, mode config.PresenceMode) adwToggleOption {
		return adwToggleOption{
			LabelFunc: label,
			Active:    func() bool { return a.presenceMode.Get() == mode },
			OnPress:   func() { a.setPresencePrefs(mode, a.autoAwayMinutes.Get()) },
		}
	}

	pickAvatar := func() {
		if uploadingAvatar.Get() || !serverCaps().CanSetAvatar {
			return
		}
		cx.PickFiles(core.PickFilesOptions{
			Multiple: false,
			Title:    locales.SettingsChooseAvatarTitle(cx),
			Button:   locales.CommonSelect(cx),
		}, func(files []core.File, err error) {
			if err != nil || len(files) == 0 || files[0].Path == "" {
				return
			}
			f := files[0]
			uploadingAvatar.Set(true)
			go func() {
				uErr := a.matrix.SetOwnAvatar(context.Background(), f.Path, f.Name, f.MIME)
				cx.Post(func() {
					uploadingAvatar.Set(false)
					if uErr != nil {
						a.showToast(locales.SettingsUpdateAvatarFailed(cx, formatMatrixError(locales.For(cx), uErr)))
						return
					}
					a.showToast(locales.SettingsAvatarUpdated(cx))
				})
			}()
		})
	}

	clearAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		uploadingAvatar.Set(true)
		go func() {
			err := a.matrix.ClearOwnAvatar(context.Background())
			cx.Post(func() {
				uploadingAvatar.Set(false)
				if err != nil {
					a.showToast(locales.SettingsRemoveAvatarFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				a.showToast(locales.SettingsAvatarRemoved(cx))
			})
		}()
	}

	cachePresets := []int{256, 512, 1024, 2048, 4096}
	formatCacheLimit := func(mb int) string {
		if mb >= 1024 && mb%1024 == 0 {
			return fmt.Sprintf("%d GB", mb/1024)
		}
		return fmt.Sprintf("%d MB", mb)
	}

	closePopup := func() {
		editingName.Set(false)
		timeZoneErr.Set("")
		timeZoneDirty = false
		confirmLogout.Set(false)
		compactShowPage.Set(false)
		a.settingsOpen.Set(false)
	}

	selectSection := func(key string) {
		a.settingsTab.Set(key)
		compactShowPage.Set(true)
		if key == "devices" && devices.GetUntracked() == nil {
			refreshDevices()
		}
	}

	type navItem struct {
		key   string
		label func(*core.Scope) string
		icon  func() *core.SVG
	}
	navItems := []navItem{
		{key: "profile", label: locales.SettingsTabProfile, icon: lucide.User},
		{key: "appearance", label: locales.SettingsTabAppearance, icon: lucide.Palette},
		{key: "notifications", label: locales.SettingsTabNotifications, icon: lucide.Bell},
		{key: "privacy", label: locales.SettingsTabPrivacy, icon: lucide.Shield},
		{key: "storage", label: locales.SettingsTabStorage, icon: lucide.HardDrive},
		{key: "devices", label: locales.SettingsTabDevices, icon: lucide.Laptop},
		{key: "server", label: locales.SettingsTabServer, icon: lucide.Server},
		{key: "development", label: locales.SettingsTabDevelopment, icon: lucide.Code},
		{key: "about", label: locales.SettingsTabAbout, icon: lucide.Info},
	}

	buildSidebar := func(cx *core.Scope, compact bool) core.Node {
		syncDotColor := func(p Palette) core.Color {
			switch accountSnapshot().SyncStatus {
			case "waiting":
				return p.Yellow
			case "erroring", "permanently-failed":
				return p.Red
			default:
				return p.Green
			}
		}

		navNodes := make([]core.Node, 0, len(navItems))
		for _, it := range navItems {
			item := it
			navNodes = append(navNodes, core.View{
				OnPress: func(core.PressEvent) { selectSection(item.key) },
				StyleFunc: func() core.Style {
					p := a.palette()
					selected := !compact && activeSection() == item.key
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
							p := a.palette()
							c := p.Subtext1
							if !compact && activeSection() == item.key {
								c = p.Text
							}
							return core.Style{FontSize: 16, Color: c, FlexShrink: core.NoShrink}
						},
					},
					core.Text{
						ContentFunc: func() string { return item.label(cx) },
						MaxLines:    1,
						StyleFunc: func() core.Style {
							p := a.palette()
							c := p.Subtext1
							w := core.FontWeightMedium
							if !compact && activeSection() == item.key {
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
									return core.Style{FontSize: 15, Color: a.palette().Overlay1, FlexShrink: core.NoShrink}
								},
							}
						},
					},
				},
			})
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
				p := a.palette()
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
					OnPress: func(core.PressEvent) { selectSection("profile") },
					StyleFunc: func() core.Style {
						p := a.palette()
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
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return accountSnapshot().AvatarMXC },
							func() string { return state.AbbrFor(accountSnapshot().DisplayName) },
							func() int { return state.ColorIndexFor(string(accountSnapshot().UserID)) },
							36, 999, 14,
						),
						core.View{
							Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if n := accountSnapshot().DisplayName; n != "" {
											return n
										}
										return locales.CommonUser(cx)
									},
									MaxLines: 1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13.5, FontWeight: core.FontWeightBold, Color: a.palette().Text}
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
													Background:   syncDotColor(a.palette()),
													FlexShrink:   core.NoShrink,
												}
											},
										},
										core.Text{
											ContentFunc: func() string {
												localpart := string(accountSnapshot().UserID)
												if idx := strings.IndexByte(localpart, ':'); idx > 0 {
													localpart = localpart[:idx]
												}
												return localpart
											},
											MaxLines: 1,
											StyleFunc: func() core.Style {
												return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 11.5, Color: a.palette().Subtext0}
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
								a.adwCompactButton(cx, func() string {
									if confirmLogout.Get() {
										return locales.SettingsConfirmLogOut(cx)
									}
									return locales.CommonLogOut(cx)
								}, adwButtonDestructive, func() {
									if !confirmLogout.Get() {
										confirmLogout.Set(true)
										return
									}
									closePopup()
									if a.matrix != nil {
										go func() {
											_ = a.matrix.Logout(context.Background())
											cx.Post(func() { a.showToast(locales.CommonLoggedOut(cx)) })
										}()
									}
								}),
							},
						},
						core.Show{
							When: confirmLogout.Get,
							Then: func(cx *core.Scope) core.Node {
								return a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsCancelLogOut(cx) }, nil, func() {
									confirmLogout.Set(false)
								})
							},
						},
					},
				},
			},
		}
	}

	buildProfilePage := func(cx *core.Scope) core.Node {
		acc := accountSnapshot()
		uidStr := string(acc.UserID)
		devStr := string(acc.DeviceID)

		localpart, server := uidStr, ""
		if idx := strings.IndexByte(uidStr, ':'); idx > 0 {
			localpart = uidStr[:idx]
			server = uidStr[idx+1:]
		}

		syncLabel := func() string {
			switch acc.SyncStatus {
			case "waiting":
				return locales.SettingsSyncConnecting(cx)
			case "erroring", "permanently-failed":
				return locales.SettingsSyncIssue(cx)
			default:
				return locales.SettingsSyncConnected(cx)
			}
		}
		syncColor := func(p Palette) core.Color { return p.Green }
		switch acc.SyncStatus {
		case "waiting":
			syncColor = func(p Palette) core.Color { return p.Yellow }
		case "erroring", "permanently-failed":
			syncColor = func(p Palette) core.Color { return p.Red }
		}

		handleNodes := []core.Node{
			core.Text{
				Content:  localpart,
				MaxLines: 1,
				StyleFunc: func() core.Style {
					return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 12, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext1}
				},
			},
		}
		if server != "" {
			handleNodes = append(handleNodes,
				core.Text{
					Content: ":",
					StyleFunc: func() core.Style {
						return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: a.palette().Overlay1, FlexShrink: core.NoShrink}
					},
				},
				core.View{
					StyleFunc: func() core.Style {
						return core.Style{
							Padding:      edgesXY(6, 1),
							CornerRadius: 5,
							Background:   a.palette().HoverBG,
							FlexShrink:   core.Shrink(1),
							MinWidth:     core.Pt(0),
						}
					},
					Children: []core.Node{
						core.Text{
							Content:  server,
							MaxLines: 1,
							StyleFunc: func() core.Style {
								return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: a.palette().Subtext0}
							},
						},
					},
				},
			)
		}

		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				// Clean User Hero (clickable avatar + inline editable name with trailing pencil + @user : [server])
				core.View{
					Style: core.Style{
						Direction:  core.Row,
						AlignItems: core.AlignCenter,
						Gap:        16,
					},
					Children: []core.Node{
						core.View{
							Tooltip: core.Show{
								When: func() bool { return serverCaps().CanSetAvatar },
								Then: func(cx *core.Scope) core.Node {
									return a.tooltipFunc(func() string { return locales.SettingsChangeAvatar(cx) })
								},
							},
							OnPress: func(core.PressEvent) { pickAvatar() },
							StyleFunc: func() core.Style {
								st := core.Style{Position: core.Relative, FlexShrink: core.NoShrink}
								if serverCaps().CanSetAvatar {
									st.Hover = &core.Style{Opacity: core.Alpha(0.85)}
								}
								return st
							},
							Children: []core.Node{
								a.adwAvatar(
									cx,
									func() id.ContentURIString { return accountSnapshot().AvatarMXC },
									func() string { return state.AbbrFor(accountSnapshot().DisplayName) },
									func() int { return state.ColorIndexFor(string(accountSnapshot().UserID)) },
									60, 999, 22,
								),
								core.Show{
									When: uploadingAvatar.Get,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{
												Position:       core.Absolute,
												Top:            core.Pt(0),
												Left:           core.Pt(0),
												Width:          core.Pt(60),
												Height:         core.Pt(60),
												CornerRadius:   30,
												Background:     core.RGBA(0x000000, 0.45),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											},
											Children: []core.Node{
												nsui.Spinner{Size: 18, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }},
											},
										}
									},
								},
							},
						},
						core.View{
							Style: core.Style{
								FlexGrow:   1,
								FlexShrink: core.Shrink(1),
								FlexBasis:  core.Pt(0),
								MinWidth:   core.Pt(0),
								Gap:        4,
							},
							Children: []core.Node{
								core.Show{
									When: editingName.Get,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
											Children: []core.Node{
												core.Func(func(*core.Scope) core.Node {
													nameInputRef := new(core.Ref)
													return core.View{
														NoFocus: true,
														OnPress: func(core.PressEvent) { nameInputRef.Focus() },
														StyleFunc: func() core.Style {
															p := a.palette()
															return core.Style{
																FlexGrow:       1,
																FlexShrink:     core.Shrink(1),
																FlexBasis:      core.Pt(0),
																MinWidth:       core.Pt(0),
																Height:         core.Pt(32),
																Padding:        edgesXY(10, 0),
																CornerRadius:   7,
																Background:     p.EntryBG,
																BorderWidth:    1,
																BorderColor:    p.FocusRing,
																JustifyContent: core.JustifyCenter,
															}
														},
														Children: []core.Node{
															core.Input{
																Ref:             nameInputRef,
																Value:           displayNameInput.Get,
																PlaceholderFunc: func() string { return locales.SettingsDisplayName(cx) },
																OnChange:        func(s string) { displayNameInput.Set(s) },
																OnSubmit:        func(string) { saveDisplayName() },
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
																},
															},
														},
													}
												}),
												core.Show{
													When: savingName.Get,
													Then: func(cx *core.Scope) core.Node {
														return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
													},
													Else: func(cx *core.Scope) core.Node {
														return core.View{
															LabelFunc: func() string { return locales.SettingsSaveDisplayName(cx) },
															Tooltip:   a.tooltipFunc(func() string { return locales.SettingsSaveDisplayName(cx) }),
															OnPress:   func(core.PressEvent) { saveDisplayName() },
															StyleFunc: func() core.Style {
																p := a.palette()
																bg := p.HoverBG
																if hasNameChanges() {
																	bg = p.Blue
																}
																return core.Style{
																	Width:          core.Pt(32),
																	Height:         core.Pt(32),
																	CornerRadius:   7,
																	Background:     bg,
																	FlexShrink:     core.NoShrink,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																}
															},
															Children: []core.Node{
																core.Icon{
																	SVG: lucide.Check(),
																	StyleFunc: func() core.Style {
																		p := a.palette()
																		c := p.Subtext0
																		if hasNameChanges() {
																			c = p.AccentFG
																		}
																		return core.Style{FontSize: 15, Color: c}
																	},
																},
															},
														}
													},
												},
												a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.CommonCancel(cx) }, nil, cancelEditName),
											},
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)},
											Children: []core.Node{
												core.View{
													OnPress: func(core.PressEvent) { startEditName() },
													Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string {
																if n := accountSnapshot().DisplayName; n != "" {
																	return n
																}
																return locales.CommonUser(cx)
															},
															MaxLines: 1,
															StyleFunc: func() core.Style {
																return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: a.palette().Text}
															},
														},
													},
												},
												core.Show{
													When: func() bool { return serverCaps().CanSetDisplayName },
													Then: func(cx *core.Scope) core.Node {
														return core.View{
															LabelFunc: func() string { return locales.SettingsEditDisplayName(cx) },
															Tooltip:   a.tooltipFunc(func() string { return locales.SettingsEditDisplayName(cx) }),
															OnPress:   func(core.PressEvent) { startEditName() },
															StyleFunc: func() core.Style {
																return core.Style{
																	Width:          core.Pt(26),
																	Height:         core.Pt(26),
																	CornerRadius:   6,
																	FlexShrink:     core.NoShrink,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifyCenter,
																	Hover:          &core.Style{Background: a.palette().HoverBG},
																}
															},
															Children: []core.Node{
																core.Icon{
																	SVG: lucide.Pencil(),
																	StyleFunc: func() core.Style {
																		return core.Style{FontSize: 13.5, Color: a.palette().Subtext0}
																	},
																},
															},
														}
													},
												},
											},
										}
									},
								},
								core.View{
									Tooltip: a.tooltipFunc(func() string { return locales.SidebarCopyMatrixID(cx) }),
									OnPress: func(core.PressEvent) {
										if uidStr != "" {
											cx.SetClipboard(uidStr)
											a.showToast(locales.SidebarCopiedMatrixID(cx))
										}
									},
									Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)},
									Children: handleNodes,
								},
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
									Children: []core.Node{
										core.View{
											StyleFunc: func() core.Style {
												return core.Style{
													Width:        core.Pt(7),
													Height:       core.Pt(7),
													CornerRadius: 4,
													Background:   syncColor(a.palette()),
													FlexShrink:   core.NoShrink,
												}
											},
										},
										core.Text{
											ContentFunc: syncLabel,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 12, Color: a.palette().Subtext0}
											},
										},
									},
								},
							},
						},
					},
				},
				// Avatar, Time Zone & Identity rows
				core.Func(func(cx *core.Scope) core.Node {
					canSetAvatar := core.NewMemo(cx, func() bool { return serverCaps().CanSetAvatar })
					canSetTZ := core.NewMemo(cx, func() bool { return serverCaps().CanSetTimeZone })
					hasReadOnlyTZ := core.NewMemo(cx, func() bool { return !canSetTZ.Get() && ownTimeZone() != "" })
					timeZoneRow := func(cx *core.Scope) core.Node {
						inputRef := new(core.Ref)
						sysTZ := a.detectSystemTimeZone()
						placeholder := func() string {
							if sysTZ != "" {
								return sysTZ
							}
							return "Europe/London"
						}
						return core.View{
							NoFocus: true,
							OnPress: func(core.PressEvent) { inputRef.Focus() },
							StyleFunc: func() core.Style {
								return core.Style{
									Padding: core.Edges{Left: 14, Right: 10, Top: 8, Bottom: 8},
									Hover:   &core.Style{Background: a.palette().HoverBG},
								}
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Direction:  core.Row,
										AlignItems: core.AlignCenter,
										Gap:        8,
									},
									Children: []core.Node{
										core.View{
											Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
											Children: []core.Node{
												core.Text{
													ContentFunc: func() string { return locales.SettingsTimeZone(cx) },
													StyleFunc: func() core.Style {
														return core.Style{
															FontSize:   11.5,
															FontWeight: core.FontWeightMedium,
															Color:      a.palette().Subtext0,
														}
													},
												},
												core.Input{
													Ref:             inputRef,
													TestID:          "settings-timezone-input",
													Value:           timeZoneInput.Get,
													PlaceholderFunc: placeholder,
													OnChange: func(s string) {
														timeZoneDirty = true
														timeZoneErr.Set("")
														timeZoneInput.Set(s)
													},
													OnSubmit: func(string) { saveTimeZone(timeZoneInput.Get()) },
													StyleFunc: func() core.Style {
														return core.Style{
															Height:   core.Pt(24),
															FontSize: 14,
															Color:    a.palette().Text,
														}
													},
												},
											},
										},
										core.View{
											TestID: "settings-timezone-status",
											Style: core.Style{
												Direction:      core.Row,
												JustifyContent: core.JustifyEnd,
												Width:          core.Pt(timeZoneStatusWidth),
												FlexShrink:     core.NoShrink,
											},
											Children: []core.Node{
												core.Show{
													When: func() bool { return timeZoneErr.Get() != "" },
													Then: func(cx *core.Scope) core.Node {
														return core.View{
															Tooltip: a.tooltipFunc(timeZoneErr.Get),
															Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
															Children: []core.Node{
																core.Text{
																	TestID:      "settings-timezone-error",
																	ContentFunc: timeZoneErr.Get,
																	MaxLines:    1,
																	StyleFunc: func() core.Style {
																		return core.Style{
																			FontSize:   11.5,
																			FontWeight: core.FontWeightMedium,
																			Color:      a.palette().Red,
																		}
																	},
																},
															},
														}
													},
													Else: func(cx *core.Scope) core.Node {
														return core.Show{
															When: func() bool {
																_, ok := matrix.ParseTimeZone(strings.TrimSpace(timeZoneInput.Get()))
																return ok
															},
															Then: func(cx *core.Scope) core.Node {
																return core.Text{
																	TestID: "settings-timezone-preview",
																	ContentFunc: func() string {
																		loc, ok := matrix.ParseTimeZone(strings.TrimSpace(timeZoneInput.Get()))
																		if !ok {
																			return ""
																		}
																		nowInLoc := a.now().In(loc)
																		_, offsetSec := nowInLoc.Zone()
																		return locales.SettingsTimeZonePreview(
																			cx,
																			locales.TimeShort(cx, nowInLoc),
																			matrix.FormatUTCOffset(offsetSec),
																		)
																	},
																	MaxLines: 1,
																	StyleFunc: func() core.Style {
																		return core.Style{
																			FontSize:   11.5,
																			Color:      a.palette().Subtext0,
																			FlexShrink: core.Shrink(1),
																			MinWidth:   core.Pt(0),
																		}
																	},
																}
															},
														}
													},
												},
											},
										},
										core.Show{
											When: savingTimeZone.Get,
											Then: func(cx *core.Scope) core.Node {
												return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
											},
											Else: func(cx *core.Scope) core.Node {
												return core.View{
													Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
													Children: []core.Node{
														core.Show{
															When: func() bool {
																return sysTZ != "" && strings.TrimSpace(timeZoneInput.Get()) != sysTZ
															},
															Then: func(cx *core.Scope) core.Node {
																return a.adwIconButtonFunc(
																	cx,
																	lucide.LocateFixed,
																	func() string { return locales.SettingsUseSystemTimeZoneNamed(cx, sysTZ) },
																	nil,
																	useSystemTimeZone,
																)
															},
														},
														core.Show{
															When: func() bool { return strings.TrimSpace(timeZoneInput.Get()) != ownTimeZone() },
															Then: func(cx *core.Scope) core.Node {
																return a.adwIconButtonFunc(
																	cx,
																	lucide.Check,
																	func() string { return locales.SettingsSaveTimeZone(cx) },
																	nil,
																	func() { saveTimeZone(timeZoneInput.Get()) },
																)
															},
														},
														core.Show{
															When: func() bool { return ownTimeZone() != "" },
															Then: func(cx *core.Scope) core.Node {
																return a.adwIconButtonFunc(
																	cx,
																	lucide.X,
																	func() string { return locales.SettingsClearTimeZone(cx) },
																	nil,
																	func() { saveTimeZone("") },
																)
															},
														},
													},
												}
											},
										},
									},
								},
							},
						}
					}
					return core.Dynamic(func(cx *core.Scope) core.Node {
						rows := make([]core.Node, 0, 5)
						if canSetAvatar.Get() {
							rows = append(rows, a.adwActionRowFunc(
								cx,
								func() string { return locales.SettingsAvatar(cx) },
								func() string { return locales.SettingsAvatarDesc(cx) },
								core.View{
									Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
									Children: []core.Node{
										core.Show{
											When: func() bool { return accountSnapshot().AvatarMXC != "" },
											Then: func(cx *core.Scope) core.Node {
												return a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveAvatar(cx) }, nil, clearAvatar)
											},
										},
										core.Show{
											When: uploadingAvatar.Get,
											Then: func(cx *core.Scope) core.Node {
												return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
											},
											Else: func(cx *core.Scope) core.Node {
												return a.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeAvatar(cx) }, nil, pickAvatar)
											},
										},
									},
								},
								nil,
							))
						}
						if canSetTZ.Get() {
							rows = append(rows, timeZoneRow(cx))
						} else if hasReadOnlyTZ.Get() {
							rows = append(rows, a.adwActionRowFunc(
								cx,
								func() string { return locales.DetailsLocalTime(cx) },
								func() string {
									_, zoneText, ok := formatUserLocalTime(locales.For(cx), ownTimeZone(), a.now())
									if !ok {
										return ""
									}
									return zoneText
								},
								core.Text{
									ContentFunc: func() string {
										clockText, _, ok := formatUserLocalTime(locales.For(cx), ownTimeZone(), a.now())
										if !ok {
											return ""
										}
										return clockText
									},
									MaxLines: 1,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: a.palette().Text, FlexShrink: core.NoShrink}
									},
								},
								nil,
							))
						}
						rows = append(rows,
							a.adwMonoActionRowFunc(
								cx,
								func() string { return locales.SettingsMatrixID(cx) },
								func() string { return uidStr },
								a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SidebarCopyMatrixID(cx) }, nil, func() {
									cx.SetClipboard(uidStr)
									a.showToast(locales.SidebarCopiedMatrixID(cx))
								}),
								nil,
							),
							a.adwMonoActionRowFunc(
								cx,
								func() string { return locales.SettingsCurrentDevice(cx) },
								func() string { return devStr },
								a.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsCopyDeviceID(cx) }, nil, func() {
									cx.SetClipboard(devStr)
									a.showToast(locales.SettingsCopiedDeviceID(cx))
								}),
								nil,
							),
						)
						return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupAccount(cx) }, nil, rows...)
					})
				}),
				a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupPresence(cx) }, nil,
					a.adwEntryRowWithSuffixFunc(
						cx,
						func() string { return locales.SettingsStatusMessage(cx) },
						func() string { return locales.SettingsStatusPlaceholder(cx) },
						statusInput, false,
						func() { saveStatus(statusInput.Get()) },
						core.Show{
							When: savingStatus.Get,
							Then: func(cx *core.Scope) core.Node {
								return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
							},
							Else: func(cx *core.Scope) core.Node {
								return core.Show{
									When: func() bool { return strings.TrimSpace(statusInput.Get()) != ownStatus() },
									Then: func(cx *core.Scope) core.Node {
										return a.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.SettingsSetStatus(cx) }, nil, func() { saveStatus(statusInput.Get()) })
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Show{
											When: func() bool { return ownStatus() != "" },
											Then: func(cx *core.Scope) core.Node {
												return a.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsClearStatus(cx) }, nil, func() { saveStatus("") })
											},
										}
									},
								}
							},
						},
					),
					core.View{
						Children: []core.Node{
							a.adwTitledToggleRow(cx, func() string { return locales.SettingsPresenceMode(cx) }, []adwToggleOption{
								presenceModeOption(func() string { return locales.SettingsPresenceAutomatic(cx) }, config.PresenceAutomatic),
								presenceModeOption(func() string { return locales.DetailsPresenceOnline(cx) }, config.PresenceOnline),
								presenceModeOption(func() string { return locales.SettingsPresenceAway(cx) }, config.PresenceAway),
								presenceModeOption(func() string { return locales.DetailsPresenceOffline(cx) }, config.PresenceOffline),
							}),
							core.Show{
								When: func() bool { return a.presenceMode.Get() == config.PresenceAutomatic },
								Then: func(cx *core.Scope) core.Node {
									choiceLabel := func(minutes int) string {
										if minutes == 0 {
											return locales.SettingsAutoAwayNever(cx)
										}
										return locales.SettingsAutoAwayMinutes(cx, minutes)
									}
									items := make([]core.Node, 0, len(config.AutoAwayChoices))
									for _, minutes := range config.AutoAwayChoices {
										items = append(items, a.adwContextMenuRadioItemFunc(
											nil,
											func() string { return choiceLabel(minutes) },
											func() bool { return a.autoAwayMinutes.Get() == minutes },
											func() { a.setPresencePrefs(a.presenceMode.Get(), minutes) },
										))
									}
									trigger := core.View{
										StyleFunc: func() core.Style {
											p := a.palette()
											return core.Style{
												Direction:  core.Row,
												AlignItems: core.AlignCenter,
												Width:      core.Pct(100),
												MinHeight:  core.Pt(48),
												Padding:    edgesXY(14, 10),
												Gap:        12,
												Hover:      &core.Style{Background: p.HoverBG},
												Active:     &core.Style{Background: p.ActiveBG},
											}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.SettingsAutoAway(cx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														FlexShrink: core.Shrink(1),
														FontSize:   13.5,
														FontWeight: core.FontWeightMedium,
														Color:      a.palette().Text,
													}
												},
											},
											core.Text{
												ContentFunc: func() string { return choiceLabel(a.autoAwayMinutes.Get()) },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 13.5, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
												},
											},
											core.Icon{
												SVG: lucide.ChevronDown(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
												},
											},
										},
									}
									return core.Group{
										core.View{
											StyleFunc: func() core.Style {
												return core.Style{Height: core.Pt(1), Background: a.palette().Hairline}
											},
										},
										a.adwDropdownMenu(
											core.Style{Width: core.Pct(100)},
											core.AlignEnd,
											func() string { return locales.SettingsAutoAway(cx) },
											"settings-auto-away-select",
											trigger,
											items...,
										),
									}
								},
							},
						},
					},
				),
			},
		}
	}

	buildAppearancePage := func(cx *core.Scope) core.Node {
		langItem := func(lang string) core.Node {
			return a.adwContextMenuRadioItemFunc(
				nil,
				func() string { return a.languageDisplayName(cx, lang) },
				func() bool { return a.language.Get() == lang },
				func() { a.setLanguage(cx, lang) },
			)
		}
		langItems := []core.Node{langItem(""), a.adwContextMenuSeparator()}
		for _, lang := range locales.Catalog.Languages() {
			langItems = append(langItems, langItem(lang))
		}
		langTrigger := core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Width:          core.Pct(100),
					MinHeight:      core.Pt(48),
					Padding:        edgesXY(14, 10),
					Gap:            12,
					Hover:          &core.Style{Background: p.HoverBG},
					Active:         &core.Style{Background: p.ActiveBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: func() string { return a.languageDisplayName(cx, a.language.Get()) },
					MaxLines:    1,
					StyleFunc: func() core.Style {
						return core.Style{
							FlexGrow:   1,
							FlexShrink: core.Shrink(1),
							FontSize:   14,
							FontWeight: core.FontWeightMedium,
							Color:      a.palette().Text,
						}
					},
				},
				core.Icon{
					SVG: lucide.ChevronDown(),
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 15, Color: a.palette().Subtext1, FlexShrink: core.NoShrink}
					},
				},
			},
		}

		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(cx, func() string { return locales.AppearanceColorScheme(cx) }, nil,
					core.View{
						Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
						Children: []core.Node{
							a.adwToggleGroup(cx,
								adwToggleOption{
									Label:  "Catppuccin Mocha",
									Active: func() bool { return a.themeMode.Get() == config.ThemeMocha },
									OnPress: func() {
										if a.themeMode.Get() != config.ThemeMocha {
											a.toggleTheme(cx)
										}
									},
								},
								adwToggleOption{
									Label:  "Catppuccin Latte",
									Active: func() bool { return a.themeMode.Get() == config.ThemeLatte },
									OnPress: func() {
										if a.themeMode.Get() != config.ThemeLatte {
											a.toggleTheme(cx)
										}
									},
								},
							),
						},
					},
				),
				a.adwPreferencesGroupFunc(cx, func() string { return locales.Language(cx) }, nil,
					a.adwDropdownMenu(
						core.Style{Width: core.Pct(100)},
						core.AlignEnd,
						func() string { return locales.Language(cx) },
						"settings-language-select",
						langTrigger,
						langItems...,
					),
				),
			},
		}
	}

	buildNotificationsPage := func(cx *core.Scope) core.Node {
		permission := core.NewSignal(cx, core.NotificationsNotAsked)
		// Check once when opened, and again whenever the window comes back, as
		// the user may have changed it in the system's settings meanwhile.
		firstCheck := true
		cx.Effect(func() {
			active := cx.Env().Lifecycle() == core.LifecycleActive
			if !firstCheck && !active {
				return
			}
			firstCheck = false
			cx.NotificationPermission(func(p core.NotificationPermission) {
				cx.Post(func() { permission.Set(p) })
			})
		})
		prefs := a.notifyPrefs.Get
		blocked := func() bool {
			p := permission.Get()
			return p == core.NotificationsDenied || p == core.NotificationsUnavailable
		}
		enabled := func() bool { return prefs().Enabled && !blocked() }
		disabled := func() bool { return !enabled() }
		update := func(edit func(*config.NotificationPrefs)) {
			next := prefs()
			edit(&next)
			a.setNotificationPrefs(next)
		}
		notificationSwitch := func(title func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
			return a.adwSwitch(cx, title, checked, isDisabled, onChange)
		}
		switchRow := func(title func() string, subtitle func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
			return a.adwSwitchRowFunc(cx, title, subtitle, checked, isDisabled, onChange)
		}
		openSystemSettings := func() {
			cx.OpenPermissionSettings(core.PermissionNotifications, func(opened bool) {
				if !opened {
					cx.Post(func() { a.showToast(locales.SettingsNotifOpenSettingsFailed(cx)) })
				}
			})
		}
		showNotifTitle := func() string { return locales.SettingsNotifShow(cx) }
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsNotifGroupThisDevice(cx) }, nil,
					a.adwActionRowFunc(cx, showNotifTitle,
						func() string {
							switch permission.Get() {
							case core.NotificationsDenied:
								return locales.SettingsNotifBlocked(cx)
							case core.NotificationsUnavailable:
								return locales.SettingsNotifUnavailable(cx)
							default:
								return ""
							}
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexShrink: core.NoShrink},
							Children: []core.Node{
								core.Show{
									When: func() bool { return permission.Get() == core.NotificationsDenied },
									Then: func(cx *core.Scope) core.Node {
										return a.adwCompactButton(cx, func() string { return locales.SettingsNotifOpenSettings(cx) }, adwButtonRegular, openSystemSettings)
									},
								},
								notificationSwitch(showNotifTitle, enabled, blocked, func(on bool) {
									if !on {
										a.setNotificationsEnabled(cx, false)
										return
									}
									cx.RequestNotificationPermission(func(p core.NotificationPermission) {
										cx.Post(func() {
											permission.Set(p)
											if p == core.NotificationsGranted {
												a.setNotificationsEnabled(cx, true)
											}
										})
									})
								}),
							},
						},
						nil,
					),
					switchRow(func() string { return locales.SettingsNotifShowContent(cx) }, nil,
						func() bool { return prefs().ShowContent },
						disabled,
						func(on bool) { update(func(p *config.NotificationPrefs) { p.ShowContent = on }) },
					),
					switchRow(func() string { return locales.SettingsNotifPlaySound(cx) }, nil,
						func() bool { return prefs().Sound },
						disabled,
						func(on bool) { update(func(p *config.NotificationPrefs) { p.Sound = on }) },
					),
				),
				core.Group(a.accountNotifyGroups(cx)),
			},
		}
	}

	buildPrivacyPage := func(pageCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupActivity(pageCx) }, nil,
					a.adwSwitchRowFunc(
						pageCx,
						func() string { return locales.SettingsPrivacyPrivateReadReceipts(pageCx) },
						func() string { return locales.SettingsPrivacyPrivateReadReceiptsDesc(pageCx) },
						a.privateReadReceipts.Get,
						nil,
						a.setPrivateReadReceipts,
					),
					a.adwSwitchRowFunc(
						pageCx,
						func() string { return locales.SettingsPrivacyTypingNotifications(pageCx) },
						func() string { return locales.SettingsPrivacyTypingNotificationsDesc(pageCx) },
						func() bool { return !a.disableTypingNotifications.Get() },
						nil,
						a.setSendTypingNotifications,
					),
				),
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupMedia(pageCx) }, nil,
					a.mediaPreviewSettingRows(pageCx, accountSnapshot)...,
				),
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsPrivacyGroupInvites(pageCx) }, nil,
					a.adwActionRowFunc(
						pageCx,
						func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
						func() string { return locales.SettingsPrivacyBlockInvitesDesc(pageCx) },
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        8,
								FlexShrink: core.NoShrink,
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{
										Width:          core.Pt(16),
										Height:         core.Pt(16),
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifyCenter,
										FlexShrink:     core.NoShrink,
									},
									Children: []core.Node{
										core.Show{
											When: savingBlockInvites.Get,
											Then: func(pageCx *core.Scope) core.Node {
												return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
											},
										},
									},
								},
								a.adwSwitch(
									pageCx,
									func() string { return locales.SettingsPrivacyBlockInvites(pageCx) },
									blockInvitesValue,
									savingBlockInvites.Get,
									setBlockInvites,
								),
							},
						},
						nil,
					),
				),
				a.ignoredUsersGroup(pageCx),
			},
		}
	}

	buildStoragePage := func(cx *core.Scope) core.Node {
		cacheOpts := make([]adwToggleOption, 0, len(cachePresets))
		for _, preset := range cachePresets {
			mb := preset
			cacheOpts = append(cacheOpts, adwToggleOption{
				Label:  formatCacheLimit(mb),
				Active: func() bool { return a.mediaCacheMB.Get() == mb },
				OnPress: func() {
					if a.mediaCacheMB.Get() != mb {
						a.setMediaCacheMB(mb)
						refreshStats()
					}
				},
			})
		}
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsStorageGroupCache(cx) }, nil,
					core.View{
						Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.SettingsStorageCacheLimit(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
										},
									},
									core.Text{
										ContentFunc: func() string { return formatCacheLimit(a.mediaCacheMB.Get()) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: a.palette().Subtext0}
										},
									},
								},
							},
							a.adwToggleGroup(cx, cacheOpts...),
						},
					},
					a.adwActionRowFunc(
						cx,
						func() string { return locales.SettingsStorageCachedMedia(cx) },
						cacheInfoText,
						a.adwCompactButton(cx, func() string { return locales.CommonClear(cx) }, adwButtonDestructive, func() {
							if a.matrix != nil {
								go func() {
									_ = a.matrix.ClearMediaCache(context.Background())
									refreshStats()
									cx.Post(func() { a.showToast(locales.SettingsStorageCacheCleared(cx)) })
								}()
							}
						}),
						nil,
					),
				),
			},
		}
	}

	buildDevicesPage := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 14},
			Children: []core.Node{
				core.Dynamic(func(cx *core.Scope) core.Node {
					listPtr := devices.Get()
					if devicesLoading.Get() && listPtr == nil {
						return core.View{
							Style: core.Style{Padding: core.All(32), AlignItems: core.AlignCenter},
							Children: []core.Node{
								nsui.Spinner{Size: 22, LineWidth: 2.5, Tint: func() core.Color { return a.palette().Blue }},
							},
						}
					}
					if errStr := devicesErr.Get(); errStr != "" {
						return core.Text{
							Content: errStr,
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, Color: a.palette().Red}
							},
						}
					}
					var list []matrix.OwnDeviceInfo
					if listPtr != nil {
						list = *listPtr
					}
					if len(list) == 0 {
						return core.Text{
							ContentFunc: func() string { return locales.SettingsDevicesEmpty(cx) },
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, Color: a.palette().Subtext0}
							},
						}
					}
					rows := make([]core.Node, 0, len(list))
					for _, dev := range list {
						d := dev
						subFn := func() string {
							metaParts := []string{string(d.DeviceID)}
							if !d.LastSeen.IsZero() {
								metaParts = append(metaParts, locales.DateMonthDayTime(cx, d.LastSeen.Local()))
							}
							if d.LastSeenIP != "" {
								metaParts = append(metaParts, d.LastSeenIP)
							}
							return strings.Join(metaParts, " · ")
						}

						titleChildren := []core.Node{
							core.Text{
								Content:  d.DisplayName,
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{
										FlexShrink: core.Shrink(1),
										MinWidth:   core.Pt(0),
										FontSize:   13.5,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
									}
								},
							},
						}
						if d.IsCurrent {
							titleChildren = append(titleChildren, core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Padding:      edgesXY(6, 1),
										CornerRadius: 999,
										Background:   a.palette().ActiveBG,
										FlexShrink:   core.NoShrink,
									}
								},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.SettingsDevicesThisDevice(cx) },
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Subtext1}
										},
									},
								},
							})
						}

						shieldSVG := lucide.ShieldAlert()
						if d.Verified {
							shieldSVG = lucide.ShieldCheck()
						}
						rows = append(rows, core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        10,
								Padding:    edgesXY(14, 10),
							},
							Children: []core.Node{
								core.View{
									Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), Gap: 2},
									Children: []core.Node{
										core.View{
											Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
											Children: titleChildren,
										},
										core.Text{
											ContentFunc: subFn,
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, Color: a.palette().Subtext0}
											},
										},
									},
								},
								adwRowTrailingIcon(core.Icon{
									SVG: shieldSVG,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Overlay1
										if d.Verified {
											c = p.Green
										}
										return core.Style{FontSize: 16, Color: c}
									},
								}),
							},
						})
					}
					return a.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsDevicesGroup(cx) }, nil, rows...)
				}),
			},
		}
	}

	buildDevelopmentPage := func(pageCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsDevGroupTools(pageCx) }, nil,
					a.adwSwitchRowFunc(
						pageCx,
						func() string { return locales.SettingsDevShowMessageProperties(pageCx) },
						nil,
						a.showMessageProperties.Get,
						nil,
						a.setShowMessageProperties,
					),
				),
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.SettingsAboutGroupDiagnostics(pageCx) }, nil,
					a.adwActionRowFunc(
						pageCx,
						func() string { return locales.SettingsAboutExportDiagnostics(pageCx) },
						func() string { return locales.SettingsAboutExportDiagnosticsDesc(pageCx) },
						core.Show{
							When: a.diagnosticsExporting.Get,
							Then: func(pageCx *core.Scope) core.Node {
								return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
							},
							Else: func(pageCx *core.Scope) core.Node {
								return adwRowTrailingIcon(core.Icon{
									SVG: lucide.ChevronRight(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 15, Color: a.palette().Subtext1}
									},
								})
							},
						},
						func() { a.exportDiagnostics(cx) },
					),
					a.adwActionRowFunc(
						pageCx,
						func() string { return locales.SettingsAboutOpenLogs(pageCx) },
						func() string { return locales.SettingsAboutOpenLogsDesc(pageCx) },
						adwRowTrailingIcon(core.Icon{
							SVG: lucide.FolderOpen(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: a.palette().Subtext1}
							},
						}),
						func() { a.openLogsFolder(cx) },
					),
				),
			},
		}
	}

	buildAboutPage := func(pageCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroupFunc(pageCx, func() string { return locales.AppName(pageCx) }, nil,
					a.adwMonoActionRowFunc(
						pageCx,
						func() string { return locales.SettingsAboutVersion(pageCx) },
						func() string { return crychic.Version },
						a.adwIconButtonFunc(pageCx, lucide.Copy, func() string { return locales.SettingsAboutCopyVersion(pageCx) }, nil, func() {
							pageCx.SetClipboard(crychic.Version)
							a.showToast(locales.SettingsAboutCopiedVersion(pageCx))
						}),
						nil,
					),
				),
			},
		}
	}

	sectionTitle := func(cx *core.Scope, sec string) string {
		switch sec {
		case "appearance":
			return locales.SettingsTabAppearance(cx)
		case "notifications":
			return locales.SettingsTabNotifications(cx)
		case "privacy":
			return locales.SettingsTabPrivacy(cx)
		case "storage":
			return locales.SettingsTabStorage(cx)
		case "devices":
			return locales.SettingsTabDevices(cx)
		case "server":
			return locales.SettingsTabServer(cx)
		case "development":
			return locales.SettingsTabDevelopment(cx)
		case "about":
			return locales.SettingsTabAbout(cx)
		default:
			return locales.SettingsTabProfile(cx)
		}
	}

	// refreshControl is the header's reload button for section, replaced in
	// place by a spinner while loading.
	refreshControl := func(cx *core.Scope, section string, loading func() bool, label func(*core.Scope) string, refresh func()) core.Node {
		return core.Show{
			When: func() bool { return activeSection() == section },
			Then: func(cx *core.Scope) core.Node {
				return core.Show{
					When: loading,
					Then: func(cx *core.Scope) core.Node {
						return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
					},
					Else: func(cx *core.Scope) core.Node {
						return a.adwIconButtonFunc(cx, lucide.RefreshCw, func() string { return label(cx) }, nil, refresh)
					},
				}
			},
		}
	}

	buildContentPane := func(cx *core.Scope, compact bool) core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexGrow:   1,
					FlexShrink: core.Shrink(1),
					FlexBasis:  core.Pt(0),
					MinWidth:   core.Pt(0),
					MinHeight:  core.Pt(0),
					Direction:  core.Column,
					Background: a.palette().ViewBG,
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
									When: func() bool { return compact },
									Then: func(cx *core.Scope) core.Node {
										return a.adwIconButtonFunc(cx, lucide.ChevronLeft, func() string { return locales.CommonBack(cx) }, nil, func() {
											compactShowPage.Set(false)
										})
									},
								},
								core.Text{
									ContentFunc: func() string { return sectionTitle(cx, activeSection()) },
									MaxLines:    1,
									StyleFunc: func() core.Style {
										return core.Style{
											FlexGrow:   1,
											MinWidth:   core.Pt(0),
											FontSize:   15,
											FontWeight: core.FontWeightBold,
											Color:      a.palette().Text,
										}
									},
								},
							},
						},
						refreshControl(cx, "devices", devicesLoading.Get, locales.SettingsDevicesRefresh, refreshDevices),
						refreshControl(cx, "server", serverView.loading.Get, locales.SettingsServerRefresh, func() {
							a.refreshServerInfo(cx, serverView)
						}),
					},
				},
				core.Scroll{
					Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
					Children: []core.Node{
						core.Dynamic(func(cx *core.Scope) core.Node {
							switch activeSection() {
							case "appearance":
								return buildAppearancePage(cx)
							case "notifications":
								return buildNotificationsPage(cx)
							case "privacy":
								return buildPrivacyPage(cx)
							case "storage":
								return buildStoragePage(cx)
							case "devices":
								return buildDevicesPage(cx)
							case "server":
								return a.serverSettingsPage(cx, serverView)
							case "development":
								return buildDevelopmentPage(cx)
							case "about":
								return buildAboutPage(cx)
							default:
								return buildProfilePage(cx)
							}
						}),
					},
				},
			},
		}
	}

	isCompact := core.NewMemo(cx, func() bool { return cx.Env().Window().Width < 600 })

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.settingsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				closePopup()
				return
			}
			a.settingsOpen.Set(true)
			syncProfileInputs()
			refreshStats()
		},
		LabelFunc: func() string { return locales.SidebarAccountSettings(cx) },
		Width:     680,
		Height:    520,
		Immersive: true,
		Body: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				if isCompact.Get() {
					if compactShowPage.Get() {
						return buildContentPane(cx, true)
					}
					return buildSidebar(cx, true)
				}
				return core.View{
					Style: core.Style{
						FlexGrow:  1,
						MinHeight: core.Pt(0),
						Direction: core.Row,
					},
					Children: []core.Node{
						buildSidebar(cx, false),
						buildContentPane(cx, false),
					},
				}
			}),
		},
	})
}
