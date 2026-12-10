// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func (s *settingsState) profilePage(cx *core.Scope) core.Node {
	acc := s.accountSnapshot()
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
				return core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 12, FontWeight: core.FontWeightMedium, Color: s.app.palette().Subtext1}
			},
		},
	}
	if server != "" {
		handleNodes = append(handleNodes,
			core.Text{
				Content: ":",
				StyleFunc: func() core.Style {
					return core.Style{FontFamily: core.FontMonospace, FontSize: 12, Color: s.app.palette().Overlay1, FlexShrink: core.NoShrink}
				},
			},
			core.View{
				StyleFunc: func() core.Style {
					return core.Style{
						Padding:      edgesXY(6, 1),
						CornerRadius: 5,
						Background:   s.app.palette().HoverBG,
						FlexShrink:   core.Shrink(1),
						MinWidth:     core.Pt(0),
					}
				},
				Children: []core.Node{
					core.Text{
						Content:  server,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FontFamily: core.FontMonospace, FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: s.app.palette().Subtext0}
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
							When: func() bool { return s.serverCaps().CanSetAvatar },
							Then: func(cx *core.Scope) core.Node {
								return s.app.tooltipFunc(func() string { return locales.SettingsChangeAvatar(cx) })
							},
						},
						OnPress: func(core.PressEvent) { s.pickAvatar() },
						StyleFunc: func() core.Style {
							st := core.Style{Position: core.Relative, FlexShrink: core.NoShrink}
							if s.serverCaps().CanSetAvatar {
								st.Hover = &core.Style{Opacity: core.Alpha(0.85)}
							}
							return st
						},
						Children: []core.Node{
							s.app.adwAvatar(
								cx,
								func() id.ContentURIString { return s.accountSnapshot().AvatarMXC },
								func() string { return state.AbbrFor(s.accountSnapshot().DisplayName) },
								func() int { return state.ColorIndexFor(string(s.accountSnapshot().UserID)) },
								60, 999, 22,
							),
							core.Show{
								When: s.uploadingAvatar.Get,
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
											nsui.Spinner{Size: 18, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }},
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
								When: s.editingName.Get,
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
														p := s.app.palette()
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
															Value:           s.displayNameInput.Get,
															PlaceholderFunc: func() string { return locales.SettingsDisplayName(cx) },
															OnChange:        func(v string) { s.displayNameInput.Set(v) },
															OnSubmit:        func(string) { s.saveDisplayName() },
															StyleFunc: func() core.Style {
																return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: s.app.palette().Text}
															},
														},
													},
												}
											}),
											core.Show{
												When: s.savingName.Get,
												Then: func(cx *core.Scope) core.Node {
													return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
												},
												Else: func(cx *core.Scope) core.Node {
													return core.View{
														LabelFunc: func() string { return locales.SettingsSaveDisplayName(cx) },
														Tooltip:   s.app.tooltipFunc(func() string { return locales.SettingsSaveDisplayName(cx) }),
														OnPress:   func(core.PressEvent) { s.saveDisplayName() },
														StyleFunc: func() core.Style {
															p := s.app.palette()
															bg := p.HoverBG
															if s.hasNameChanges() {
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
																	p := s.app.palette()
																	c := p.Subtext0
																	if s.hasNameChanges() {
																		c = p.AccentFG
																	}
																	return core.Style{FontSize: 15, Color: c}
																},
															},
														},
													}
												},
											},
											s.app.adwIconButtonFunc(cx, lucide.X, func() string { return locales.CommonCancel(cx) }, nil, s.cancelEditName),
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0)},
										Children: []core.Node{
											core.View{
												OnPress: func(core.PressEvent) { s.startEditName() },
												Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if n := s.accountSnapshot().DisplayName; n != "" {
																return n
															}
															return locales.CommonUser(cx)
														},
														MaxLines: 1,
														StyleFunc: func() core.Style {
															return core.Style{FontSize: 17, FontWeight: core.FontWeightBold, Color: s.app.palette().Text}
														},
													},
												},
											},
											core.Show{
												When: func() bool { return s.serverCaps().CanSetDisplayName },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														LabelFunc: func() string { return locales.SettingsEditDisplayName(cx) },
														Tooltip:   s.app.tooltipFunc(func() string { return locales.SettingsEditDisplayName(cx) }),
														OnPress:   func(core.PressEvent) { s.startEditName() },
														StyleFunc: func() core.Style {
															return core.Style{
																Width:          core.Pt(26),
																Height:         core.Pt(26),
																CornerRadius:   6,
																FlexShrink:     core.NoShrink,
																AlignItems:     core.AlignCenter,
																JustifyContent: core.JustifyCenter,
																Hover:          &core.Style{Background: s.app.palette().HoverBG},
															}
														},
														Children: []core.Node{
															core.Icon{
																SVG: lucide.Pencil(),
																StyleFunc: func() core.Style {
																	return core.Style{FontSize: 13.5, Color: s.app.palette().Subtext0}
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
								Tooltip: s.app.tooltipFunc(func() string { return locales.SidebarCopyMatrixID(cx) }),
								OnPress: func(core.PressEvent) {
									if uidStr != "" {
										s.cx.SetClipboard(uidStr)
										s.app.showToast(locales.SidebarCopiedMatrixID(cx))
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
												Background:   syncColor(s.app.palette()),
												FlexShrink:   core.NoShrink,
											}
										},
									},
									core.Text{
										ContentFunc: syncLabel,
										StyleFunc: func() core.Style {
											return core.Style{FontSize: 12, Color: s.app.palette().Subtext0}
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
				canSetAvatar := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetAvatar })
				canSetTZ := core.NewMemo(cx, func() bool { return s.serverCaps().CanSetTimeZone })
				hasReadOnlyTZ := core.NewMemo(cx, func() bool { return !canSetTZ.Get() && s.ownTimeZone() != "" })
				timeZoneRow := func(cx *core.Scope) core.Node {
					inputRef := new(core.Ref)
					sysTZ := s.app.detectSystemTimeZone()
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
								Hover:   &core.Style{Background: s.app.palette().HoverBG},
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
														Color:      s.app.palette().Subtext0,
													}
												},
											},
											core.Input{
												Ref:             inputRef,
												TestID:          "settings-timezone-input",
												Value:           s.timeZoneInput.Get,
												PlaceholderFunc: placeholder,
												OnChange: func(v string) {
													s.timeZoneDirty = true
													s.timeZoneErr.Set("")
													s.timeZoneInput.Set(v)
												},
												OnSubmit: func(string) { s.saveTimeZone(s.timeZoneInput.Get()) },
												StyleFunc: func() core.Style {
													return core.Style{
														Height:   core.Pt(24),
														FontSize: 14,
														Color:    s.app.palette().Text,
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
												When: func() bool { return s.timeZoneErr.Get() != "" },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Tooltip: s.app.tooltipFunc(s.timeZoneErr.Get),
														Style:   core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.Text{
																TestID:      "settings-timezone-error",
																ContentFunc: s.timeZoneErr.Get,
																MaxLines:    1,
																StyleFunc: func() core.Style {
																	return core.Style{
																		FontSize:   11.5,
																		FontWeight: core.FontWeightMedium,
																		Color:      s.app.palette().Red,
																	}
																},
															},
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Show{
														When: func() bool {
															_, ok := matrix.ParseTimeZone(strings.TrimSpace(s.timeZoneInput.Get()))
															return ok
														},
														Then: func(cx *core.Scope) core.Node {
															return core.Text{
																TestID: "settings-timezone-preview",
																ContentFunc: func() string {
																	loc, ok := matrix.ParseTimeZone(strings.TrimSpace(s.timeZoneInput.Get()))
																	if !ok {
																		return ""
																	}
																	nowInLoc := s.app.now().In(loc)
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
																		Color:      s.app.palette().Subtext0,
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
										When: s.savingTimeZone.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
										},
										Else: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool {
															return sysTZ != "" && strings.TrimSpace(s.timeZoneInput.Get()) != sysTZ
														},
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.LocateFixed,
																func() string { return locales.SettingsUseSystemTimeZoneNamed(cx, sysTZ) },
																nil,
																s.useSystemTimeZone,
															)
														},
													},
													core.Show{
														When: func() bool { return strings.TrimSpace(s.timeZoneInput.Get()) != s.ownTimeZone() },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.Check,
																func() string { return locales.SettingsSaveTimeZone(cx) },
																nil,
																func() { s.saveTimeZone(s.timeZoneInput.Get()) },
															)
														},
													},
													core.Show{
														When: func() bool { return s.ownTimeZone() != "" },
														Then: func(cx *core.Scope) core.Node {
															return s.app.adwIconButtonFunc(
																cx,
																lucide.X,
																func() string { return locales.SettingsClearTimeZone(cx) },
																nil,
																func() { s.saveTimeZone("") },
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
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.SettingsAvatar(cx) },
							func() string { return locales.SettingsAvatarDesc(cx) },
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
								Children: []core.Node{
									core.Show{
										When: func() bool { return s.accountSnapshot().AvatarMXC != "" },
										Then: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveAvatar(cx) }, nil, s.clearAvatar)
										},
									},
									core.Show{
										When: s.uploadingAvatar.Get,
										Then: func(cx *core.Scope) core.Node {
											return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
										},
										Else: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeAvatar(cx) }, nil, s.pickAvatar)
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
						rows = append(rows, s.app.adwActionRowFunc(
							cx,
							func() string { return locales.DetailsLocalTime(cx) },
							func() string {
								_, zoneText, ok := formatUserLocalTime(locales.For(cx), s.ownTimeZone(), s.app.now())
								if !ok {
									return ""
								}
								return zoneText
							},
							core.Text{
								ContentFunc: func() string {
									clockText, _, ok := formatUserLocalTime(locales.For(cx), s.ownTimeZone(), s.app.now())
									if !ok {
										return ""
									}
									return clockText
								},
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold, Color: s.app.palette().Text, FlexShrink: core.NoShrink}
								},
							},
							nil,
						))
					}
					rows = append(rows,
						s.app.adwMonoActionRowFunc(
							cx,
							func() string { return locales.SettingsMatrixID(cx) },
							func() string { return uidStr },
							s.app.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SidebarCopyMatrixID(cx) }, nil, func() {
								s.cx.SetClipboard(uidStr)
								s.app.showToast(locales.SidebarCopiedMatrixID(cx))
							}),
							nil,
						),
						s.app.adwMonoActionRowFunc(
							cx,
							func() string { return locales.SettingsCurrentDevice(cx) },
							func() string { return devStr },
							s.app.adwIconButtonFunc(cx, lucide.Copy, func() string { return locales.SettingsCopyDeviceID(cx) }, nil, func() {
								s.cx.SetClipboard(devStr)
								s.app.showToast(locales.SettingsCopiedDeviceID(cx))
							}),
							nil,
						),
					)
					return s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupAccount(cx) }, nil, rows...)
				})
			}),
			s.app.adwPreferencesGroupFunc(cx, func() string { return locales.SettingsGroupPresence(cx) }, nil,
				s.app.adwEntryRowWithSuffixFunc(
					cx,
					func() string { return locales.SettingsStatusMessage(cx) },
					func() string { return locales.SettingsStatusPlaceholder(cx) },
					s.statusInput, false,
					func() { s.saveStatus(s.statusInput.Get()) },
					core.Show{
						When: s.savingStatus.Get,
						Then: func(cx *core.Scope) core.Node {
							return adwRowTrailingIcon(nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return s.app.palette().Blue }})
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return strings.TrimSpace(s.statusInput.Get()) != s.ownStatus() },
								Then: func(cx *core.Scope) core.Node {
									return s.app.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.SettingsSetStatus(cx) }, nil, func() { s.saveStatus(s.statusInput.Get()) })
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return s.ownStatus() != "" },
										Then: func(cx *core.Scope) core.Node {
											return s.app.adwIconButtonFunc(cx, lucide.X, func() string { return locales.SettingsClearStatus(cx) }, nil, func() { s.saveStatus("") })
										},
									}
								},
							}
						},
					},
				),
				core.View{
					Children: []core.Node{
						s.app.adwTitledToggleRow(cx, func() string { return locales.SettingsPresenceMode(cx) }, []adwToggleOption{
							s.presenceModeOption(func() string { return locales.SettingsPresenceAutomatic(cx) }, config.PresenceAutomatic),
							s.presenceModeOption(func() string { return locales.DetailsPresenceOnline(cx) }, config.PresenceOnline),
							s.presenceModeOption(func() string { return locales.SettingsPresenceAway(cx) }, config.PresenceAway),
							s.presenceModeOption(func() string { return locales.DetailsPresenceOffline(cx) }, config.PresenceOffline),
						}),
						core.Show{
							When: func() bool { return s.app.presenceMode.Get() == config.PresenceAutomatic },
							Then: func(cx *core.Scope) core.Node {
								choiceLabel := func(minutes int) string {
									if minutes == 0 {
										return locales.SettingsAutoAwayNever(cx)
									}
									return locales.SettingsAutoAwayMinutes(cx, minutes)
								}
								items := make([]core.Node, 0, len(config.AutoAwayChoices))
								for _, minutes := range config.AutoAwayChoices {
									items = append(items, s.app.adwContextMenuRadioItemFunc(
										nil,
										func() string { return choiceLabel(minutes) },
										func() bool { return s.app.autoAwayMinutes.Get() == minutes },
										func() { s.app.setPresencePrefs(s.app.presenceMode.Get(), minutes) },
									))
								}
								trigger := core.View{
									StyleFunc: func() core.Style {
										p := s.app.palette()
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
													Color:      s.app.palette().Text,
												}
											},
										},
										core.Text{
											ContentFunc: func() string { return choiceLabel(s.app.autoAwayMinutes.Get()) },
											MaxLines:    1,
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13.5, Color: s.app.palette().Subtext1, FlexShrink: core.NoShrink}
											},
										},
										core.Icon{
											SVG: lucide.ChevronDown(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 15, Color: s.app.palette().Subtext1, FlexShrink: core.NoShrink}
											},
										},
									},
								}
								return core.Group{
									core.View{
										StyleFunc: func() core.Style {
											return core.Style{Height: core.Pt(1), Background: s.app.palette().Hairline}
										},
									},
									s.app.adwDropdownMenu(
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
