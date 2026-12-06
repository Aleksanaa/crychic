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

func (a *App) roomSettingsBody(cx *core.Scope, d *matrix.RoomDetails, refreshDetails func()) core.Node {
	if d == nil || a.matrix == nil {
		return core.View{}
	}
	rid := d.ID
	caps := a.matrix.GetRoomSettingsCaps(context.Background(), rid)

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

	saveGeneral := func() {
		if savingGeneral.Get() || a.matrix == nil {
			return
		}
		newName := strings.TrimSpace(nameInput.Get())
		newTopic := strings.TrimSpace(topicInput.Get())
		nameChanged := caps.CanEditName && newName != d.Name && newName != ""
		topicChanged := caps.CanEditTopic && newTopic != d.Topic
		if !nameChanged && !topicChanged {
			a.showToast("No changes to save")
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
				a.showToast("Room settings saved")
				refreshDetails()
			})
		}()
	}

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		cx.PickFiles(core.PickFilesOptions{
			Multiple: false,
			Title:    "Choose room avatar",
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
					a.showToast("Room avatar updated")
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
				a.showToast("Room avatar removed")
				refreshDetails()
			})
		}()
	}

	var sections []core.Node

	// 1. General (Avatar, Name, Topic)
	var generalRows []core.Node
	if caps.CanEditAvatar {
		radius := core.Points(999)
		if d.IsSpace {
			radius = 12
		}
		generalRows = append(generalRows, core.View{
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
							func() id.ContentURIString { return d.AvatarMXC },
							func() string { return d.Abbr },
							func() int { return d.ColorIndex },
							44, radius, 16,
						),
						core.View{
							Style: core.Style{Gap: 2},
							Children: []core.Node{
								core.Text{
									Content: "Room Avatar",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium, Color: a.palette().Text}
									},
								},
								core.Text{
									Content: "Shown in the room list and header",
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
							When: func() bool { return d.AvatarMXC != "" },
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
		})
	}
	if caps.CanEditName {
		generalRows = append(generalRows, a.adwEntryRow(cx, "Name", "Room name", nameInput, false, saveGeneral))
	}
	if caps.CanEditTopic {
		generalRows = append(generalRows, a.adwEntryRow(cx, "Topic", "What is this room about?", topicInput, false, saveGeneral))
	}
	if len(generalRows) > 0 {
		sections = append(sections, a.adwPreferencesGroup(cx, "General", "", generalRows...))
		if caps.CanEditName || caps.CanEditTopic {
			sections = append(sections, core.View{
				Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
				Children: []core.Node{
					a.adwCompactButton(cx, func() string {
						if savingGeneral.Get() {
							return "Saving..."
						}
						return "Save Changes"
					}, adwButtonSuggested, saveGeneral),
				},
			})
		}
	}

	// 2. Access & Discovery (Join rules + Room directory visibility)
	var accessRows []core.Node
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
		ruleBtns := make([]core.Node, 0, len(choices))
		for _, ch := range choices {
			choice := ch
			ruleBtns = append(ruleBtns, core.View{
				OnPress: func(core.PressEvent) {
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
				StyleFunc: func() core.Style {
					p := a.palette()
					active := joinRule.Get() == choice.rule
					bg := p.HoverBG
					if active {
						bg = p.ActiveBG
					}
					return core.Style{
						Padding:      edgesXY(10, 6),
						CornerRadius: 6,
						Background:   bg,
						Hover:        &core.Style{Background: p.ActiveBG},
					}
				},
				Children: []core.Node{
					core.Text{
						Content: choice.label,
						StyleFunc: func() core.Style {
							p := a.palette()
							active := joinRule.Get() == choice.rule
							c := p.Subtext1
							w := core.FontWeightMedium
							if active {
								c = p.Text
								w = core.FontWeightBold
							}
							return core.Style{FontSize: 12.5, FontWeight: w, Color: c}
						},
					},
				},
			})
		}
		accessRows = append(accessRows, core.View{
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
				core.View{
					Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
					Children: ruleBtns,
				},
			},
		})
	}
	if caps.CanEditVisibility {
		accessRows = append(accessRows, a.adwActionRow(
			cx,
			"Public Room Directory",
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
							a.showToast("Published to room directory")
						} else {
							a.showToast("Removed from room directory")
						}
					})
				}()
			}),
			nil,
		))
	}
	if len(accessRows) > 0 {
		sections = append(sections, a.adwPreferencesGroup(cx, "Access & Discovery", "", accessRows...))
	}

	// 3. Room Aliases & Canonical Alias
	if caps.CanEditAliases {
		var aliasRows []core.Node
		if d.CanonicalAlias != "" {
			canon := d.CanonicalAlias
			aliasRows = append(aliasRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            8,
					Padding:        edgesXY(14, 10),
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								Content:  string(canon),
								MaxLines: 1,
								StyleFunc: func() core.Style {
									return core.Style{FontFamily: core.FontMonospace, FontSize: 13, FontWeight: core.FontWeightSemibold, Color: a.palette().Text}
								},
							},
							core.Text{
								Content: "Primary address",
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 11.5, Color: a.palette().Subtext0}
								},
							},
						},
					},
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
								a.showToast("Removed " + string(canon))
								refreshDetails()
							})
						}()
					}),
				},
			})
		}
		for _, alt := range d.AltAliases {
			if alt == "" || alt == d.CanonicalAlias {
				continue
			}
			al := alt
			aliasRows = append(aliasRows, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            6,
					Padding:        edgesXY(14, 10),
				},
				Children: []core.Node{
					core.Text{
						Content:  string(al),
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{FlexGrow: 1, MinWidth: core.Pt(0), FontFamily: core.FontMonospace, FontSize: 13, Color: a.palette().Subtext1}
						},
					},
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
								a.showToast("Primary address set to " + string(al))
								refreshDetails()
							})
						}()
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
								a.showToast("Removed " + string(al))
								refreshDetails()
							})
						}()
					}),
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

		aliasRows = append(aliasRows, core.View{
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
		sections = append(sections, a.adwPreferencesGroup(cx, "Addresses", "", aliasRows...))
	}

	// 4. Advanced (Room Version Upgrade)
	if caps.CanUpgrade {
		const targetVersion = id.RoomVersion("11")
		curVer := d.RoomVersion
		if curVer == "" {
			curVer = "Unknown"
		}
		canUpgradeVer := curVer != string(targetVersion) && curVer != "12"
		var trailing core.Node
		if canUpgradeVer {
			trailing = a.adwCompactButton(cx, func() string {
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
						a.showToast("Room upgraded to version " + string(targetVersion))
						if newRoomID != "" {
							a.selectRoom(newRoomID)
						}
					})
				}()
			})
		}
		sections = append(sections, a.adwPreferencesGroup(cx, "Advanced", "",
			a.adwActionRow(
				cx,
				"Room Version",
				func() string { return "Version " + curVer },
				trailing,
				nil,
			),
		))
	}

	return core.View{
		Style:    core.Style{Padding: core.All(16), Gap: 16},
		Children: sections,
	}
}
