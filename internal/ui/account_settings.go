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

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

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
	cacheInfo := core.NewSignal(cx, "Calculating...")

	editingName := core.NewSignal(cx, false)
	displayNameInput := core.NewSignal(cx, "")
	savingName := core.NewSignal(cx, false)
	uploadingAvatar := core.NewSignal(cx, false)

	devices := core.NewSignal[*[]matrix.OwnDeviceInfo](cx, nil)
	devicesLoading := core.NewSignal(cx, false)
	devicesErr := core.NewSignal(cx, "")

	confirmLogout := core.NewSignal(cx, false)
	// Narrow-window drill-down state: false = sidebar menu, true = active page.
	compactShowPage := core.NewSignal(cx, false)

	accountSnapshot := func() state.AccountState {
		_ = a.rev.Get()
		var acc state.AccountState
		a.store.WithRLock(func(st *state.Store) { acc = st.Account })
		return acc
	}

	activeSection := func() string {
		sec := a.settingsTab.Get()
		switch sec {
		case "profile", "appearance", "notifications", "storage", "devices":
			return sec
		case "general":
			return "appearance"
		default:
			return "profile"
		}
	}

	refreshStats := func() {
		if a.cache == nil {
			cacheInfo.Set("Unavailable")
			return
		}
		go func() {
			st, err := a.cache.Stats(context.Background())
			cx.Post(func() {
				if err != nil {
					cacheInfo.Set("Unavailable")
					return
				}
				cacheInfo.Set(fmt.Sprintf("%d items · %.2f MiB", st.MediaCount, float64(st.MediaBytes)/(1024*1024)))
			})
		}()
	}

	syncProfileInputs := func() {
		var name string
		a.store.WithRLock(func(st *state.Store) {
			name = st.Account.DisplayName
		})
		displayNameInput.Set(name)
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
					devicesErr.Set(err.Error())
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

	startEditName := func() {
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
					a.showToast("Could not update display name: " + err.Error())
					return
				}
				editingName.Set(false)
				a.showToast("Display name updated")
			})
		}()
	}

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		cx.PickFiles(core.PickFilesOptions{
			Multiple: false,
			Title:    "Choose profile avatar",
			Button:   "Select",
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
						a.showToast("Could not update avatar: " + uErr.Error())
						return
					}
					a.showToast("Profile avatar updated")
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
					a.showToast("Could not remove avatar: " + err.Error())
					return
				}
				a.showToast("Profile avatar removed")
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
		label string
		icon  func() *core.SVG
	}
	navItems := []navItem{
		{key: "profile", label: "Profile", icon: lucide.User},
		{key: "appearance", label: "Appearance", icon: lucide.Palette},
		{key: "notifications", label: "Notifications", icon: lucide.Bell},
		{key: "storage", label: "Storage", icon: lucide.HardDrive},
		{key: "devices", label: "Devices", icon: lucide.Laptop},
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
						Content:  item.label,
						MaxLines: 1,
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
										return "User"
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
										return "Confirm Log Out"
									}
									return "Log Out"
								}, adwButtonDestructive, func() {
									if !confirmLogout.Get() {
										confirmLogout.Set(true)
										return
									}
									closePopup()
									if a.matrix != nil {
										go func() {
											_ = a.matrix.Logout(context.Background())
											a.showToast("Logged out")
										}()
									}
								}),
							},
						},
						core.Show{
							When: confirmLogout.Get,
							Then: func(cx *core.Scope) core.Node {
								return a.adwIconButton(cx, lucide.X, "Cancel log out", nil, func() {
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
		hsStr := acc.HomeserverURL

		localpart, server := uidStr, ""
		if idx := strings.IndexByte(uidStr, ':'); idx > 0 {
			localpart = uidStr[:idx]
			server = uidStr[idx+1:]
		}

		syncLabel := "Connected"
		syncColor := func(p Palette) core.Color { return p.Green }
		switch acc.SyncStatus {
		case "waiting":
			syncLabel = "Connecting..."
			syncColor = func(p Palette) core.Color { return p.Yellow }
		case "erroring", "permanently-failed":
			syncLabel = "Connection issue"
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
							Tooltip: a.tooltip("Change avatar"),
							OnPress: func(core.PressEvent) { pickAvatar() },
							Style: core.Style{
								Position:   core.Relative,
								FlexShrink: core.NoShrink,
								Hover:      &core.Style{Opacity: core.Alpha(0.85)},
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
																Ref:         nameInputRef,
																Value:       displayNameInput.Get,
																Placeholder: "Display name",
																OnChange:    func(s string) { displayNameInput.Set(s) },
																OnSubmit:    func(string) { saveDisplayName() },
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
															Label:   "Save display name",
															Tooltip: a.tooltip("Save display name"),
															OnPress: func(core.PressEvent) { saveDisplayName() },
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
												a.adwIconButton(cx, lucide.X, "Cancel", nil, cancelEditName),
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
																return "User"
															},
															MaxLines: 1,
															StyleFunc: func() core.Style {
																return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: a.palette().Text}
															},
														},
													},
												},
												core.View{
													Label:   "Edit display name",
													Tooltip: a.tooltip("Edit display name"),
													OnPress: func(core.PressEvent) { startEditName() },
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
												},
											},
										}
									},
								},
								core.View{
									Tooltip: a.tooltip("Copy Matrix ID"),
									OnPress: func(core.PressEvent) {
										if uidStr != "" {
											cx.SetClipboard(uidStr)
											a.showToast("Copied Matrix ID")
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
											Content: syncLabel,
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
				// Avatar & Identity rows
				a.adwPreferencesGroup(cx, "Account", "",
					a.adwActionRow(
						cx,
						"Avatar",
						func() string { return "Shown in rooms and member lists" },
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
							Children: []core.Node{
								core.Show{
									When: func() bool { return accountSnapshot().AvatarMXC != "" },
									Then: func(cx *core.Scope) core.Node {
										return a.adwIconButton(cx, lucide.Trash, "Remove avatar", nil, clearAvatar)
									},
								},
								core.Show{
									When: uploadingAvatar.Get,
									Then: func(cx *core.Scope) core.Node {
										return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
									},
									Else: func(cx *core.Scope) core.Node {
										return a.adwIconButton(cx, lucide.Upload, "Change avatar", nil, pickAvatar)
									},
								},
							},
						},
						nil,
					),
					a.adwMonoActionRow(
						cx,
						"Matrix ID",
						func() string { return uidStr },
						a.adwIconButton(cx, lucide.Copy, "Copy Matrix ID", nil, func() {
							cx.SetClipboard(uidStr)
							a.showToast("Copied Matrix ID")
						}),
						nil,
					),
					a.adwMonoActionRow(
						cx,
						"Homeserver",
						func() string { return hsStr },
						a.adwIconButton(cx, lucide.Copy, "Copy homeserver", nil, func() {
							cx.SetClipboard(hsStr)
							a.showToast("Copied homeserver")
						}),
						nil,
					),
					a.adwMonoActionRow(
						cx,
						"Current Device",
						func() string { return devStr },
						a.adwIconButton(cx, lucide.Copy, "Copy device ID", nil, func() {
							cx.SetClipboard(devStr)
							a.showToast("Copied device ID")
						}),
						nil,
					),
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
		notificationSwitch := func(title string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
			return nsui.Switch{
				Label:    title,
				Checked:  checked,
				Disabled: isDisabled,
				OnChange: onChange,
			}
		}
		switchRow := func(title string, subtitle func() string, checked func() bool, isDisabled func() bool, onChange func(bool)) core.Node {
			return a.adwActionRow(cx, title, subtitle, notificationSwitch(title, checked, isDisabled, onChange), nil)
		}
		openSystemSettings := func() {
			cx.OpenPermissionSettings(core.PermissionNotifications, func(opened bool) {
				if !opened {
					cx.Post(func() { a.showToast("Could not open system settings") })
				}
			})
		}
		return core.View{
			Style: core.Style{Padding: core.Edges{Left: 20, Top: 4, Right: 20, Bottom: 20}, Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroup(cx, "This Device", "",
					a.adwActionRow(cx, "Show Notifications",
						func() string {
							switch permission.Get() {
							case core.NotificationsDenied:
								return "Blocked in system settings"
							case core.NotificationsUnavailable:
								return "Not available on this system"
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
										return a.adwCompactButton(cx, func() string { return "Open Settings" }, adwButtonRegular, openSystemSettings)
									},
								},
								notificationSwitch("Show Notifications", enabled, blocked, func(on bool) {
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
					switchRow("Show Message Content", nil,
						func() bool { return prefs().ShowContent },
						disabled,
						func(on bool) { update(func(p *config.NotificationPrefs) { p.ShowContent = on }) },
					),
					switchRow("Play Sound", nil,
						func() bool { return prefs().Sound },
						disabled,
						func(on bool) { update(func(p *config.NotificationPrefs) { p.Sound = on }) },
					),
				),
				core.Group(a.accountNotifyGroups(cx)),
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
				a.adwPreferencesGroup(cx, "Media Cache", "",
					core.View{
						Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									core.Text{
										Content: "Cache Limit",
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
					a.adwActionRow(
						cx,
						"Cached Media",
						cacheInfo.Get,
						a.adwCompactButton(cx, func() string { return "Clear" }, adwButtonDestructive, func() {
							if a.matrix != nil && a.matrix.Media() != nil {
								a.matrix.Media().Clear()
							}
							if a.cache != nil {
								go func() {
									_ = a.cache.ClearMedia(context.Background())
									refreshStats()
									a.showToast("Cache cleared")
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
							Content: "No devices found.",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, Color: a.palette().Subtext0}
							},
						}
					}
					rows := make([]core.Node, 0, len(list))
					for _, dev := range list {
						d := dev
						metaParts := []string{string(d.DeviceID)}
						if !d.LastSeen.IsZero() {
							metaParts = append(metaParts, d.LastSeen.Local().Format("Jan 2, 15:04"))
						}
						if d.LastSeenIP != "" {
							metaParts = append(metaParts, d.LastSeenIP)
						}
						sub := strings.Join(metaParts, " · ")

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
										Content: "This device",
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
											Content:  sub,
											MaxLines: 1,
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
					return a.adwPreferencesGroup(cx, "Signed-in Devices", "", rows...)
				}),
			},
		}
	}

	sectionTitle := func(sec string) string {
		switch sec {
		case "appearance":
			return "Appearance"
		case "notifications":
			return "Notifications"
		case "storage":
			return "Storage"
		case "devices":
			return "Devices"
		default:
			return "Profile"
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
										return a.adwIconButton(cx, lucide.ChevronLeft, "Back", nil, func() {
											compactShowPage.Set(false)
										})
									},
								},
								core.Text{
									ContentFunc: func() string { return sectionTitle(activeSection()) },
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
						core.Show{
							When: func() bool { return activeSection() == "devices" },
							Then: func(cx *core.Scope) core.Node {
								return core.Show{
									When: devicesLoading.Get,
									Then: func(cx *core.Scope) core.Node {
										return adwRowTrailingIcon(nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }})
									},
									Else: func(cx *core.Scope) core.Node {
										return a.adwIconButton(cx, lucide.RefreshCw, "Refresh devices", nil, refreshDevices)
									},
								}
							},
						},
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
							case "storage":
								return buildStoragePage(cx)
							case "devices":
								return buildDevicesPage(cx)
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
		Label:     "Account & Settings",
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
