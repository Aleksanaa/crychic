// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
)

// roomSettingsSections holds power-level gated interactive settings widgets
// merged directly into the single-page Room/Space Details dialog.
type roomSettingsSections struct {
	caps          matrix.RoomSettingsCaps
	general       []core.Node
	joinRuleRow   core.Node
	directoryRow  core.Node
	aliasRows     []core.Node
	upgradeButton core.Node
}

// roomGeneralController holds the live Name/Topic draft state shared between
// the Settings form in the scroll body and the Save Changes button in the footer.
type roomGeneralController struct {
	canSave    func() bool
	hasChanges func() bool
	saving     func() bool
	save       func()
}

func (a *App) buildRoomSettingsSections(
	cx *core.Scope,
	d *matrix.RoomDetails,
	refreshDetails func(),
	copyValue func(label, val string),
	onGeneralReady func(roomGeneralController),
) roomSettingsSections {
	if d == nil || a.matrix == nil {
		return roomSettingsSections{}
	}
	rid := d.ID
	caps := a.matrix.GetRoomSettingsCaps(context.Background(), rid)
	if !caps.CanEditAny() {
		if onGeneralReady != nil {
			onGeneralReady(roomGeneralController{})
		}
		return roomSettingsSections{caps: caps}
	}
	res := roomSettingsSections{caps: caps}

	entityNoun := "room"
	if d.IsSpace {
		entityNoun = "space"
	}

	nameInput := core.NewSignal(cx, d.Name)
	topicInput := core.NewSignal(cx, d.Topic)
	savingGeneral := core.NewSignal(cx, false)
	uploadingAvatar := core.NewSignal(cx, false)

	joinRule := core.NewSignal(cx, a.matrix.GetRoomJoinRuleRaw(context.Background(), rid))
	savingRule := core.NewSignal(cx, false)

	dirLoaded := core.NewSignal(cx, false)
	dirPublic := core.NewSignal(cx, false)
	savingDir := core.NewSignal(cx, false)

	aliasInput := core.NewSignal(cx, "")
	aliasBusy := core.NewSignal(cx, false)

	confirmUpgrade := core.NewSignal(cx, false)
	upgrading := core.NewSignal(cx, false)

	if caps.CanEditVisibility {
		go func() {
			pub, err := a.matrix.GetRoomDirectoryVisibility(context.Background(), rid)
			cx.Post(func() {
				dirLoaded.Set(true)
				if err == nil {
					dirPublic.Set(pub)
				}
			})
		}()
	}

	hasGeneralChanges := func() bool {
		newName := strings.TrimSpace(nameInput.Get())
		newTopic := strings.TrimSpace(topicInput.Get())
		nameChanged := caps.CanEditName && newName != d.Name && newName != ""
		topicChanged := caps.CanEditTopic && newTopic != d.Topic
		return nameChanged || topicChanged
	}

	saveGeneral := func() {
		if savingGeneral.Get() || a.matrix == nil {
			return
		}
		newName := strings.TrimSpace(nameInput.Get())
		newTopic := strings.TrimSpace(topicInput.Get())
		nameChanged := caps.CanEditName && newName != d.Name && newName != ""
		topicChanged := caps.CanEditTopic && newTopic != d.Topic
		if !nameChanged && !topicChanged {
			return
		}
		savingGeneral.Set(true)
		go func() {
			var err error
			if nameChanged {
				err = a.matrix.SetRoomName(context.Background(), rid, newName)
			}
			if err == nil && topicChanged {
				err = a.matrix.SetRoomTopic(context.Background(), rid, newTopic)
			}
			cx.Post(func() {
				savingGeneral.Set(false)
				if err != nil {
					a.showToast("Could not save settings: " + err.Error())
					return
				}
				a.showToast("Settings saved")
				refreshDetails()
			})
		}()
	}

	if onGeneralReady != nil {
		canSave := caps.CanEditName || caps.CanEditTopic
		onGeneralReady(roomGeneralController{
			canSave:    func() bool { return canSave },
			hasChanges: hasGeneralChanges,
			saving:     savingGeneral.Get,
			save:       saveGeneral,
		})
	}

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		cx.PickFiles(core.PickFilesOptions{
			Multiple: false,
			Title:    "Choose " + entityNoun + " avatar",
			Button:   "Select",
		}, func(files []core.File, err error) {
			if err != nil || len(files) == 0 {
				return
			}
			f := files[0]
			if f.Path == "" {
				return
			}
			uploadingAvatar.Set(true)
			go func() {
				uErr := a.matrix.SetRoomAvatar(context.Background(), rid, f.Path, f.Name, f.MIME)
				cx.Post(func() {
					uploadingAvatar.Set(false)
					if uErr != nil {
						a.showToast("Could not update avatar: " + uErr.Error())
						return
					}
					a.showToast("Avatar updated")
					refreshDetails()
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
			err := a.matrix.ClearRoomAvatar(context.Background(), rid)
			cx.Post(func() {
				uploadingAvatar.Set(false)
				if err != nil {
					a.showToast("Could not remove avatar: " + err.Error())
					return
				}
				a.showToast("Avatar removed")
				refreshDetails()
			})
		}()
	}

	// 1. General settings (Avatar icon actions, Name, Topic) — Save Changes lives in the footer
	var generalRows []core.Node
	if caps.CanEditAvatar {
		generalRows = append(generalRows, a.adwActionRow(
			cx,
			"Avatar",
			func() string { return "Shown in the list and header" },
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: func() bool { return d.AvatarMXC != "" },
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButton(cx, lucide.Trash, "Remove avatar", nil, clearAvatar)
						},
					},
					core.Show{
						When: uploadingAvatar.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{
									Width:          core.Pt(32),
									Height:         core.Pt(32),
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
								},
								Children: []core.Node{
									nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }},
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return a.adwIconButton(cx, lucide.Upload, "Change avatar", nil, pickAvatar)
						},
					},
				},
			},
			nil,
		))
	}
	if caps.CanEditName {
		generalRows = append(generalRows, a.adwEntryRow(cx, "Name", strings.ToUpper(entityNoun[:1])+entityNoun[1:]+" name", nameInput, false, saveGeneral))
	}
	if caps.CanEditTopic {
		generalRows = append(generalRows, a.adwEntryRow(cx, "Topic", "What is this "+entityNoun+" about?", topicInput, false, saveGeneral))
	}
	if len(generalRows) > 0 {
		res.general = append(res.general, a.adwPreferencesGroup(cx, "Settings", "", generalRows...))
	}

	// 2. Editable Who Can Join segmented exclusive toggle group (replaces read-only Who Can Join)
	if caps.CanEditJoinRule {
		type ruleChoice struct {
			label string
			rule  event.JoinRule
		}
		choices := []ruleChoice{
			{label: "Invite only", rule: event.JoinRuleInvite},
			{label: "Knock", rule: event.JoinRuleKnock},
			{label: "Public", rule: event.JoinRulePublic},
			{label: "Restricted", rule: event.JoinRuleRestricted},
		}
		opts := make([]adwToggleOption, 0, len(choices))
		for _, ch := range choices {
			choice := ch
			opts = append(opts, adwToggleOption{
				Label:  choice.label,
				Active: func() bool { return joinRule.Get() == choice.rule },
				OnPress: func() {
					if savingRule.Get() || joinRule.Get() == choice.rule {
						return
					}
					savingRule.Set(true)
					go func() {
						err := a.matrix.SetRoomJoinRule(context.Background(), rid, choice.rule)
						cx.Post(func() {
							savingRule.Set(false)
							if err != nil {
								a.showToast("Could not update join rule: " + err.Error())
								return
							}
							joinRule.Set(choice.rule)
							a.showToast("Join rule set to " + choice.label)
							refreshDetails()
						})
					}()
				},
			})
		}
		res.joinRuleRow = core.View{
			Style: core.Style{Padding: edgesXY(14, 12), Gap: 8},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.Text{
							Content: "Who Can Join",
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
							},
						},
						core.Show{
							When: savingRule.Get,
							Then: func(cx *core.Scope) core.Node {
								return nsui.Spinner{Size: 14, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
							},
						},
					},
				},
				a.adwToggleGroup(cx, opts...),
			},
		}
	}

	// 3. Public directory visibility row (merged into Access & Privacy)
	if caps.CanEditVisibility {
		res.directoryRow = a.adwActionRow(
			cx,
			"Public Directory",
			func() string {
				if !dirLoaded.Get() {
					return "Checking directory status..."
				}
				if dirPublic.Get() {
					return "Listed in your homeserver's public directory"
				}
				return "Not listed in the public directory"
			},
			a.adwCompactButton(cx, func() string {
				if savingDir.Get() {
					return "Updating..."
				}
				if !dirLoaded.Get() {
					return "..."
				}
				if dirPublic.Get() {
					return "Unpublish"
				}
				return "Publish"
			}, adwButtonRegular, func() {
				if savingDir.Get() || !dirLoaded.Get() {
					return
				}
				next := !dirPublic.Get()
				savingDir.Set(true)
				go func() {
					err := a.matrix.SetRoomDirectoryVisibility(context.Background(), rid, next)
					cx.Post(func() {
						savingDir.Set(false)
						if err != nil {
							a.showToast("Could not update directory visibility: " + err.Error())
							return
						}
						dirPublic.Set(next)
						if next {
							a.showToast("Published to public directory")
						} else {
							a.showToast("Removed from public directory")
						}
					})
				}()
			}),
			nil,
		)
	}

	// 4. Editable aliases rows (merged at the top of Addresses, above Room/Space ID)
	if caps.CanEditAliases {
		if d.CanonicalAlias != "" {
			canon := d.CanonicalAlias
			canonStr := string(canon)
			res.aliasRows = append(res.aliasRows, a.adwActionRow(
				cx,
				"Main Address",
				func() string { return canonStr },
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
					Children: []core.Node{
						a.adwIconButton(cx, lucide.Copy, "Copy address", nil, func() {
							copyValue("address", canonStr)
						}),
						a.adwIconButton(cx, lucide.Trash, "Remove address", nil, func() {
							if aliasBusy.Get() {
								return
							}
							aliasBusy.Set(true)
							go func() {
								err := a.matrix.RemoveRoomAlias(context.Background(), rid, canon)
								cx.Post(func() {
									aliasBusy.Set(false)
									if err != nil {
										a.showToast("Could not remove address: " + err.Error())
										return
									}
									a.showToast("Removed " + canonStr)
									refreshDetails()
								})
							}()
						}),
					},
				},
				nil,
			))
		}
		for _, alt := range d.AltAliases {
			if alt == "" || alt == d.CanonicalAlias {
				continue
			}
			al := alt
			alStr := string(al)
			res.aliasRows = append(res.aliasRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            6,
					Padding:        edgesXY(14, 10),
				},
				Children: []core.Node{
					core.Text{
						Content:  alStr,
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), FlexBasis: core.Pt(0), MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 13, Color: a.palette().Subtext1}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
						Children: []core.Node{
							a.adwCompactButton(cx, func() string { return "Make Primary" }, adwButtonFlat, func() {
								if aliasBusy.Get() {
									return
								}
								aliasBusy.Set(true)
								go func() {
									err := a.matrix.SetRoomCanonicalAlias(context.Background(), rid, al)
									cx.Post(func() {
										aliasBusy.Set(false)
										if err != nil {
											a.showToast("Could not set primary address: " + err.Error())
											return
										}
										a.showToast("Primary address set to " + alStr)
										refreshDetails()
									})
								}()
							}),
							a.adwIconButton(cx, lucide.Copy, "Copy address", nil, func() {
								copyValue("address", alStr)
							}),
							a.adwIconButton(cx, lucide.Trash, "Remove address", nil, func() {
								if aliasBusy.Get() {
									return
								}
								aliasBusy.Set(true)
								go func() {
									err := a.matrix.RemoveRoomAlias(context.Background(), rid, al)
									cx.Post(func() {
										aliasBusy.Set(false)
										if err != nil {
											a.showToast("Could not remove address: " + err.Error())
											return
										}
										a.showToast("Removed " + alStr)
										refreshDetails()
									})
								}()
							}),
						},
					},
				},
			})
		}

		addAlias := func() {
			raw := strings.TrimSpace(aliasInput.Get())
			if raw == "" || aliasBusy.Get() {
				return
			}
			aliasBusy.Set(true)
			go func() {
				err := a.matrix.AddRoomAlias(context.Background(), rid, id.RoomAlias(raw), d.CanonicalAlias == "")
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showToast("Could not add address: " + err.Error())
						return
					}
					aliasInput.Set("")
					a.showToast("Added " + raw)
					refreshDetails()
				})
			}()
		}

		res.aliasRows = append(res.aliasRows, core.View{
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        8,
				Padding:    core.Edges{Left: 14, Right: 10, Top: 6, Bottom: 6},
			},
			Children: []core.Node{
				core.Input{
					Value:       aliasInput.Get,
					Placeholder: "#room:example.org",
					OnChange:    func(s string) { aliasInput.Set(s) },
					OnSubmit:    func(string) { addAlias() },
					StyleFunc: func() core.Style {
						return core.Style{
							FlexGrow:   1,
							MinWidth:   core.Pt(0),
							Height:     core.Pt(28),
							FontFamily: core.FontMonospace,
							FontSize:   13,
							Color:      a.palette().Text,
						}
					},
				},
				a.adwCompactButton(cx, func() string {
					if aliasBusy.Get() {
						return "Adding..."
					}
					return "Add"
				}, adwButtonRegular, addAlias),
			},
		})
	}

	// 5. Room Version upgrade trailing button (merged into Details -> Room Version row)
	if caps.CanUpgrade {
		const targetVersion = id.RoomVersion("11")
		curVer := d.RoomVersion
		if curVer != string(targetVersion) && curVer != "12" {
			res.upgradeButton = a.adwCompactButton(cx, func() string {
				if upgrading.Get() {
					return "Upgrading..."
				}
				if confirmUpgrade.Get() {
					return fmt.Sprintf("Confirm v%s", targetVersion)
				}
				return fmt.Sprintf("Upgrade to v%s", targetVersion)
			}, adwButtonRegular, func() {
				if upgrading.Get() {
					return
				}
				if !confirmUpgrade.Get() {
					confirmUpgrade.Set(true)
					return
				}
				upgrading.Set(true)
				go func() {
					newRoomID, err := a.matrix.UpgradeRoomVersion(context.Background(), rid, targetVersion)
					cx.Post(func() {
						upgrading.Set(false)
						confirmUpgrade.Set(false)
						if err != nil {
							a.showToast("Could not upgrade room: " + err.Error())
							return
						}
						a.detailsRoom.Set("")
						a.showToast("Upgraded to version " + string(targetVersion))
						if newRoomID != "" {
							a.selectRoom(newRoomID)
						}
					})
				}()
			})
		}
	}

	return res
}
