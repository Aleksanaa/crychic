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
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (a *App) openSettingsTab(tab string) {
	if tab == "" {
		tab = "profile"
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

	displayNameInput := core.NewSignal(cx, "")
	savingName := core.NewSignal(cx, false)
	uploadingAvatar := core.NewSignal(cx, false)

	devices := core.NewSignal[*[]matrix.OwnDeviceInfo](cx, nil)
	devicesLoading := core.NewSignal(cx, false)
	devicesErr := core.NewSignal(cx, "")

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
			syncProfileInputs()
			refreshStats()
			if a.settingsTab.Get() == "devices" && devices.GetUntracked() == nil {
				refreshDevices()
			}
		}
	})

	cx.Effect(func() {
		if a.settingsOpen.Get() && a.settingsTab.Get() == "devices" && devices.GetUntracked() == nil {
			refreshDevices()
		}
	})

	saveDisplayName := func() {
		if savingName.Get() || a.matrix == nil {
			return
		}
		next := strings.TrimSpace(displayNameInput.Get())
		savingName.Set(true)
		go func() {
			err := a.matrix.SetOwnDisplayName(context.Background(), next)
			cx.Post(func() {
				savingName.Set(false)
				if err != nil {
					a.showToast("Could not update display name: " + err.Error())
					return
				}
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
	stepCacheLimit := func(delta int) {
		cur := a.mediaCacheMB.Get()
		idx := 2
		for i, v := range cachePresets {
			if v >= cur {
				idx = i
				break
			}
		}
		nextIdx := idx + delta
		if nextIdx < 0 {
			nextIdx = 0
		}
		if nextIdx >= len(cachePresets) {
			nextIdx = len(cachePresets) - 1
		}
		a.setMediaCacheMB(cachePresets[nextIdx])
		refreshStats()
	}

	tabBtn := func(key, label string) core.Node {
		return core.View{
			OnPress: func(core.PressEvent) { a.settingsTab.Set(key) },
			StyleFunc: func() core.Style {
				p := a.palette()
				selected := a.settingsTab.Get() == key
				var bg core.Color
				if selected {
					bg = p.ActiveBG
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(30),
					CornerRadius:   7,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					Content: label,
					StyleFunc: func() core.Style {
						p := a.palette()
						selected := a.settingsTab.Get() == key
						c := p.Subtext0
						w := core.FontWeightMedium
						if selected {
							c = p.Text
							w = core.FontWeightBold
						}
						return core.Style{FontSize: 13, FontWeight: w, Color: c}
					},
				},
			},
		}
	}

	accountSnapshot := func() state.AccountState {
		_ = a.rev.Get()
		var acc state.AccountState
		a.store.WithRLock(func(st *state.Store) { acc = st.Account })
		return acc
	}

	profileTab := func(cx *core.Scope) core.Node {
		acc := accountSnapshot()
		syncText := "Connected"
		switch acc.SyncStatus {
		case "waiting":
			syncText = "Connecting..."
		case "erroring", "permanently-failed":
			syncText = "Connection issue"
		}
		uidStr := string(acc.UserID)
		devStr := string(acc.DeviceID)
		hsStr := acc.HomeserverURL

		return core.View{
			Style: core.Style{Padding: core.All(16), Gap: 16},
			Children: []core.Node{
				a.adwPreferencesGroup(cx, "Profile", "",
					core.View{
						Style: core.Style{
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifySpaceBetween,
							Gap:            12,
							Padding:        edgesXY(14, 12),
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12},
								Children: []core.Node{
									a.adwAvatar(
										cx,
										func() id.ContentURIString { return accountSnapshot().AvatarMXC },
										func() string { return state.AbbrFor(accountSnapshot().DisplayName) },
										func() int { return state.ColorIndexFor(string(accountSnapshot().UserID)) },
										48, 999, 17,
									),
									core.View{
										Style: core.Style{Gap: 2},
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
													return core.Style{FontSize: 14.5, FontWeight: core.FontWeightBold, Color: a.palette().Text}
												},
											},
											core.Text{
												Content:  uidStr,
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 12, Color: a.palette().Subtext0}
												},
											},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.Show{
										When: func() bool { return accountSnapshot().AvatarMXC != "" },
										Then: func(cx *core.Scope) core.Node {
											return a.adwCompactButton(cx, func() string { return "Remove" }, adwButtonFlat, clearAvatar)
										},
									},
									a.adwCompactButton(cx, func() string {
										if uploadingAvatar.Get() {
											return "Uploading..."
										}
										return "Change"
									}, adwButtonRegular, pickAvatar),
								},
							},
						},
					},
					a.adwEntryRow(cx, "Display Name", "Your display name", displayNameInput, false, saveDisplayName),
				),
				core.View{
					Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
					Children: []core.Node{
						a.adwCompactButton(cx, func() string {
							if savingName.Get() {
								return "Saving..."
							}
							return "Save Profile"
						}, adwButtonSuggested, saveDisplayName),
					},
				},
				a.adwPreferencesGroup(cx, "Account", "",
					a.adwActionRow(
						cx,
						"Matrix ID",
						func() string { return uidStr },
						a.adwIconButton(cx, lucide.Copy, "Copy Matrix ID", nil, func() {
							cx.SetClipboard(uidStr)
							a.showToast("Copied Matrix ID")
						}),
						nil,
					),
					a.adwActionRow(
						cx,
						"Homeserver",
						func() string { return hsStr },
						a.adwIconButton(cx, lucide.Copy, "Copy homeserver", nil, func() {
							cx.SetClipboard(hsStr)
							a.showToast("Copied homeserver")
						}),
						nil,
					),
					a.adwActionRow(
						cx,
						"Current Device",
						func() string { return devStr },
						a.adwIconButton(cx, lucide.Copy, "Copy device ID", nil, func() {
							cx.SetClipboard(devStr)
							a.showToast("Copied device ID")
						}),
						nil,
					),
					a.adwActionRow(cx, "Connection", func() string { return syncText }, nil, nil),
				),
			},
		}
	}

	devicesTab := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.All(16), Gap: 14},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
					},
					Children: []core.Node{
						core.Text{
							Content: "Signed-in Devices",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13, FontWeight: core.FontWeightBold, Color: a.palette().Subtext0}
							},
						},
						a.adwCompactButton(cx, func() string {
							if devicesLoading.Get() {
								return "Refreshing..."
							}
							return "Refresh"
						}, adwButtonFlat, refreshDevices),
					},
				},
				core.Dynamic(func(cx *core.Scope) core.Node {
					listPtr := devices.Get()
					if devicesLoading.Get() && listPtr == nil {
						return core.View{
							Style: core.Style{Padding: core.All(28), AlignItems: core.AlignCenter},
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
									return core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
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
								core.Icon{
									SVG: shieldSVG,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Overlay1
										if d.Verified {
											c = p.Green
										}
										return core.Style{FontSize: 16, Color: c}
									},
								},
								core.View{
									Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
									Children: []core.Node{
										core.View{
											Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
											Children: titleChildren,
										},
										core.Text{
											Content:  sub,
											MaxLines: 1,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 11.5, Color: a.palette().Subtext0}
											},
										},
									},
								},
								core.Text{
									Content: d.TrustLabel,
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Overlay1
										if d.Verified {
											c = p.Subtext1
										}
										return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: c}
									},
								},
							},
						})
					}
					return a.adwBoxedList(cx, rows...)
				}),
			},
		}
	}

	generalTab := func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Padding: core.All(16), Gap: 18},
			Children: []core.Node{
				a.adwPreferencesGroup(cx, "Appearance", "",
					a.adwActionRow(
						cx,
						"Color Scheme",
						func() string {
							if a.themeMode.Get() == config.ThemeLatte {
								return "Catppuccin Latte"
							}
							return "Catppuccin Mocha"
						},
						a.adwCompactButton(cx, func() string { return "Toggle" }, adwButtonRegular, func() {
							a.toggleTheme(cx)
						}),
						nil,
					),
				),
				a.adwPreferencesGroup(cx, "Storage", "",
					a.adwActionRow(
						cx,
						"Media Cache Limit",
						func() string {
							return fmt.Sprintf("Keep up to %s of images and avatars", formatCacheLimit(a.mediaCacheMB.Get()))
						},
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
							Children: []core.Node{
								a.adwIconButton(cx, lucide.Minus, "Decrease cache limit", nil, func() {
									stepCacheLimit(-1)
								}),
								a.adwCompactButton(cx, func() string {
									return formatCacheLimit(a.mediaCacheMB.Get())
								}, adwButtonRegular, func() {
									a.setMediaCacheMB(1024)
									refreshStats()
								}),
								a.adwIconButton(cx, lucide.Plus, "Increase cache limit", nil, func() {
									stepCacheLimit(1)
								}),
							},
						},
						nil,
					),
					a.adwActionRow(
						cx,
						"Media Cache",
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

	return a.adwPopup(cx, adwPopupSpec{
		Open: a.settingsOpen.Get,
		OnOpenChange: func(open bool, _ base.Reason) {
			a.settingsOpen.Set(open)
			if open {
				syncProfileInputs()
				refreshStats()
			}
		},
		Title:  "Account & Settings",
		Width:  480,
		Height: 560,
		Body: []core.Node{
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						FlexShrink:  core.NoShrink,
						Direction:   core.Row,
						Gap:         4,
						Padding:     core.Edges{Left: 16, Right: 16, Top: 10, Bottom: 10},
						Borders:     core.Edges{Bottom: 1},
						BorderColor: a.palette().Hairline,
					}
				},
				Children: []core.Node{
					tabBtn("profile", "Profile"),
					tabBtn("devices", "Devices"),
					tabBtn("general", "General"),
				},
			},
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						switch a.settingsTab.Get() {
						case "devices":
							return devicesTab(cx)
						case "general":
							return generalTab(cx)
						default:
							return profileTab(cx)
						}
					}),
				},
			},
		},
		Footer: []core.Node{
			a.adwCompactButton(cx, func() string { return "Log Out" }, adwButtonDestructive, func() {
				a.settingsOpen.Set(false)
				if a.matrix != nil {
					go func() {
						_ = a.matrix.Logout(context.Background())
						a.showToast("Logged out")
					}()
				}
			}),
		},
	})
}
