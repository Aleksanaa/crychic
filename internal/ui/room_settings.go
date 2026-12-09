// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

// roomSettingsSections holds power-level gated interactive settings widgets
// merged directly into the single-page Room/Space Details dialog.
type roomSettingsSections struct {
	caps            matrix.RoomSettingsCaps
	general         []core.Node
	joinRuleRow     core.Node
	directoryRow    core.Node
	aliasAddRow     core.Node
	setPrimaryAlias func(id.RoomAlias)
	removeAlias     func(id.RoomAlias)
	upgradeButton   core.Node
}

type roomSettingsTestHooks struct {
	caps         func(id.RoomID) matrix.RoomSettingsCaps
	setRoomName  func(ctx context.Context, roomID id.RoomID, name string) error
	setRoomTopic func(ctx context.Context, roomID id.RoomID, topic string) error
}

func (a *App) buildRoomSettingsSections(
	cx *core.Scope,
	d *matrix.RoomDetails,
	refreshDetails func(),
) roomSettingsSections {
	if d == nil || (a.matrix == nil && a.roomSettingsHooks == nil) {
		return roomSettingsSections{}
	}
	rid := d.ID
	var caps matrix.RoomSettingsCaps
	if a.roomSettingsHooks != nil && a.roomSettingsHooks.caps != nil {
		caps = a.roomSettingsHooks.caps(rid)
	} else if a.matrix != nil {
		caps = a.matrix.GetRoomSettingsCaps(context.Background(), rid)
	}
	if !caps.CanEditAny() {
		return roomSettingsSections{caps: caps}
	}
	res := roomSettingsSections{caps: caps}

	isSpace := d.IsSpace

	nameInput := core.NewSignal(cx, d.Name)
	savedName := core.NewSignal(cx, d.Name)
	savingName := core.NewSignal(cx, false)
	topicInput := core.NewSignal(cx, d.Topic)
	savedTopic := core.NewSignal(cx, d.Topic)
	savingTopic := core.NewSignal(cx, false)
	hasAvatar := core.NewSignal(cx, d.AvatarMXC != "")
	uploadingAvatar := core.NewSignal(cx, false)

	initialJoinRule := event.JoinRuleInvite
	if a.matrix != nil {
		initialJoinRule = a.matrix.GetRoomJoinRuleRaw(context.Background(), rid)
	} else if d.JoinRule != "" {
		initialJoinRule = d.JoinRule
	}
	joinRule := core.NewSignal(cx, initialJoinRule)
	savingRule := core.NewSignal(cx, false)

	dirLoaded := core.NewSignal(cx, false)
	dirPublic := core.NewSignal(cx, false)
	savingDir := core.NewSignal(cx, false)

	aliasInput := core.NewSignal(cx, "")
	aliasBusy := core.NewSignal(cx, false)

	confirmUpgrade := core.NewSignal(cx, false)
	upgrading := core.NewSignal(cx, false)

	if caps.CanEditVisibility && a.matrix != nil {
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

	hasNameChanges := func() bool {
		newName := strings.TrimSpace(nameInput.Get())
		return caps.CanEditName && newName != "" && newName != savedName.Get()
	}

	saveName := func() {
		if savingName.Get() || !hasNameChanges() {
			return
		}
		var setNameFn func(context.Context, id.RoomID, string) error
		if a.roomSettingsHooks != nil && a.roomSettingsHooks.setRoomName != nil {
			setNameFn = a.roomSettingsHooks.setRoomName
		} else if a.matrix != nil {
			setNameFn = a.matrix.SetRoomName
		}
		if setNameFn == nil {
			return
		}
		newName := strings.TrimSpace(nameInput.Get())
		savingName.Set(true)
		go func() {
			err := setNameFn(context.Background(), rid, newName)
			cx.Post(func() {
				savingName.Set(false)
				if err != nil {
					a.showToast(locales.RoomSettingsSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedName.Set(newName)
				nameInput.Set(newName)
				d.Name = newName
				a.showToast(locales.RoomSettingsSaved(cx))
			})
		}()
	}

	hasTopicChanges := func() bool {
		return caps.CanEditTopic && strings.TrimSpace(topicInput.Get()) != savedTopic.Get()
	}

	saveTopic := func() {
		if savingTopic.Get() || !hasTopicChanges() {
			return
		}
		var setTopicFn func(context.Context, id.RoomID, string) error
		if a.roomSettingsHooks != nil && a.roomSettingsHooks.setRoomTopic != nil {
			setTopicFn = a.roomSettingsHooks.setRoomTopic
		} else if a.matrix != nil {
			setTopicFn = a.matrix.SetRoomTopic
		}
		if setTopicFn == nil {
			return
		}
		newTopic := strings.TrimSpace(topicInput.Get())
		savingTopic.Set(true)
		go func() {
			err := setTopicFn(context.Background(), rid, newTopic)
			cx.Post(func() {
				savingTopic.Set(false)
				if err != nil {
					a.showToast(locales.RoomSettingsSaveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				savedTopic.Set(newTopic)
				topicInput.Set(newTopic)
				d.Topic = newTopic
				a.showToast(locales.RoomSettingsSaved(cx))
			})
		}()
	}

	entrySaveSuffix := func(testID string, hasChanges, saving func() bool, onSave func()) core.Node {
		return core.View{
			Style: core.Style{
				Width:          core.Pt(32),
				Height:         core.Pt(32),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
			},
			Children: []core.Node{
				core.Show{
					When: saving,
					Then: func(cx *core.Scope) core.Node {
						return nsui.Spinner{Size: 15, LineWidth: 2, Tint: func() core.Color { return a.palette().Blue }}
					},
					Else: func(cx *core.Scope) core.Node {
						return core.Show{
							When: hasChanges,
							Then: func(cx *core.Scope) core.Node {
								btn := a.adwIconButtonFunc(cx, lucide.Check, func() string { return locales.DetailsSaveChanges(cx) }, nil, onSave)
								if v, ok := btn.(core.View); ok {
									v.TestID = testID
									return v
								}
								return btn
							},
						}
					},
				},
			},
		}
	}

	pickAvatar := func() {
		if uploadingAvatar.Get() || a.matrix == nil {
			return
		}
		pickerTitle := locales.RoomSettingsChooseRoomAvatar(cx)
		if isSpace {
			pickerTitle = locales.RoomSettingsChooseSpaceAvatar(cx)
		}
		cx.PickFiles(core.PickFilesOptions{
			Multiple: false,
			Title:    pickerTitle,
			Button:   locales.RoomSettingsSelect(cx),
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
						a.showToast(locales.RoomSettingsAvatarUpdateFailed(cx, formatMatrixError(locales.For(cx), uErr)))
						return
					}
					hasAvatar.Set(true)
					a.showToast(locales.RoomSettingsAvatarUpdated(cx))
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
					a.showToast(locales.RoomSettingsAvatarRemoveFailed(cx, formatMatrixError(locales.For(cx), err)))
					return
				}
				hasAvatar.Set(false)
				d.AvatarMXC = ""
				a.showToast(locales.RoomSettingsAvatarRemoved(cx))
			})
		}()
	}

	// 1. General settings (Avatar icon actions, Name, Topic) — each row saves in place
	var generalRows []core.Node
	if caps.CanEditAvatar {
		generalRows = append(generalRows, a.adwActionRowFunc(
			cx,
			func() string { return locales.SettingsAvatar(cx) },
			func() string { return locales.RoomSettingsAvatarSubtitle(cx) },
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
				Children: []core.Node{
					core.Show{
						When: hasAvatar.Get,
						Then: func(cx *core.Scope) core.Node {
							return a.adwIconButtonFunc(cx, lucide.Trash, func() string { return locales.SettingsRemoveAvatar(cx) }, nil, clearAvatar)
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
							return a.adwIconButtonFunc(cx, lucide.Upload, func() string { return locales.SettingsChangeAvatar(cx) }, nil, pickAvatar)
						},
					},
				},
			},
			nil,
		))
	}
	if caps.CanEditName {
		generalRows = append(generalRows, a.adwEntryRowWithSuffixFunc(
			cx,
			func() string { return locales.RoomSettingsNameLabel(cx) },
			func() string {
				if isSpace {
					return locales.RoomSettingsSpaceNamePlaceholder(cx)
				}
				return locales.RoomSettingsRoomNamePlaceholder(cx)
			},
			nameInput, false, saveName,
			entrySaveSuffix("room-settings-save-name", hasNameChanges, savingName.Get, saveName),
		))
	}
	if caps.CanEditTopic {
		generalRows = append(generalRows, a.adwEntryRowWithSuffixFunc(
			cx,
			func() string { return locales.RoomSettingsTopicLabel(cx) },
			func() string {
				if isSpace {
					return locales.RoomSettingsSpaceTopicPlaceholder(cx)
				}
				return locales.RoomSettingsRoomTopicPlaceholder(cx)
			},
			topicInput, false, saveTopic,
			entrySaveSuffix("room-settings-save-topic", hasTopicChanges, savingTopic.Get, saveTopic),
		))
	}
	if len(generalRows) > 0 {
		res.general = append(res.general, a.adwPreferencesGroupFunc(cx, func() string { return locales.RoomSettingsTitle(cx) }, nil, generalRows...))
	}

	// 2. Editable Who Can Join segmented exclusive toggle group (replaces read-only Who Can Join)
	if caps.CanEditJoinRule {
		type ruleChoice struct {
			label func(*core.Scope) string
			rule  event.JoinRule
		}
		choices := []ruleChoice{
			{label: locales.RoomSettingsJoinInvite, rule: event.JoinRuleInvite},
			{label: locales.RoomSettingsJoinKnock, rule: event.JoinRuleKnock},
			{label: locales.RoomSettingsJoinPublic, rule: event.JoinRulePublic},
			{label: locales.RoomSettingsJoinRestricted, rule: event.JoinRuleRestricted},
		}
		opts := make([]adwToggleOption, 0, len(choices))
		for _, ch := range choices {
			choice := ch
			opts = append(opts, adwToggleOption{
				LabelFunc: func() string { return choice.label(cx) },
				Active:    func() bool { return joinRule.Get() == choice.rule },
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
								a.showToast(locales.RoomSettingsJoinRuleFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							joinRule.Set(choice.rule)
							d.JoinRule = choice.rule
							a.showToast(locales.RoomSettingsJoinRuleSet(cx, choice.label(cx)))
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
							ContentFunc: func() string { return locales.RoomSettingsWhoCanJoin(cx) },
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
		res.directoryRow = a.adwActionRowFunc(
			cx,
			func() string { return locales.RoomSettingsPublicDirectory(cx) },
			func() string {
				if !dirLoaded.Get() {
					return locales.RoomSettingsDirChecking(cx)
				}
				if dirPublic.Get() {
					return locales.RoomSettingsDirListed(cx)
				}
				return locales.RoomSettingsDirNotListed(cx)
			},
			a.adwCompactButton(cx, func() string {
				if savingDir.Get() {
					return locales.RoomSettingsUpdating(cx)
				}
				if !dirLoaded.Get() {
					return "..."
				}
				if dirPublic.Get() {
					return locales.RoomSettingsUnpublish(cx)
				}
				return locales.RoomSettingsPublish(cx)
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
							a.showToast(locales.RoomSettingsDirFailed(cx, formatMatrixError(locales.For(cx), err)))
							return
						}
						dirPublic.Set(next)
						if next {
							a.showToast(locales.RoomSettingsDirPublished(cx))
						} else {
							a.showToast(locales.RoomSettingsDirRemoved(cx))
						}
					})
				}()
			}),
			nil,
		)
	}

	// 4. Editable alias actions + Add row (merged into the unified Addresses block in details.go)
	if caps.CanEditAliases {
		res.setPrimaryAlias = func(al id.RoomAlias) {
			if aliasBusy.Get() {
				return
			}
			aliasBusy.Set(true)
			alStr := string(al)
			go func() {
				err := a.matrix.SetRoomCanonicalAlias(context.Background(), rid, al)
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showToast(locales.RoomSettingsPrimaryAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					a.showToast(locales.RoomSettingsPrimaryAliasSet(cx, alStr))
					refreshDetails()
				})
			}()
		}
		res.removeAlias = func(al id.RoomAlias) {
			if aliasBusy.Get() {
				return
			}
			aliasBusy.Set(true)
			alStr := string(al)
			go func() {
				err := a.matrix.RemoveRoomAlias(context.Background(), rid, al)
				cx.Post(func() {
					aliasBusy.Set(false)
					if err != nil {
						a.showToast(locales.RoomSettingsRemoveAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					a.showToast(locales.RoomSettingsRemovedAlias(cx, alStr))
					refreshDetails()
				})
			}()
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
						a.showToast(locales.RoomSettingsAddAliasFailed(cx, formatMatrixError(locales.For(cx), err)))
						return
					}
					aliasInput.Set("")
					a.showToast(locales.RoomSettingsAddedAlias(cx, raw))
					refreshDetails()
				})
			}()
		}

		aliasInputRef := new(core.Ref)
		res.aliasAddRow = core.View{
			NoFocus: true,
			OnPress: func(core.PressEvent) { aliasInputRef.Focus() },
			StyleFunc: func() core.Style {
				return core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Padding:    core.Edges{Left: 14, Right: 10, Top: 6, Bottom: 6},
					Hover:      &core.Style{Background: a.palette().HoverBG},
				}
			},
			Children: []core.Node{
				core.Input{
					Ref:         aliasInputRef,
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
						return locales.RoomSettingsAdding(cx)
					}
					return locales.RoomSettingsAdd(cx)
				}, adwButtonRegular, addAlias),
			},
		}
	}

	// 5. Room Version upgrade trailing button (merged into Details -> Room Version row)
	if caps.CanUpgrade && a.matrix != nil {
		if targetVersion, ok := a.matrix.ServerCapabilities().RoomUpgradeTarget(d.RoomVersion); ok {
			res.upgradeButton = a.adwCompactButton(cx, func() string {
				if upgrading.Get() {
					return locales.RoomSettingsUpgrading(cx)
				}
				if confirmUpgrade.Get() {
					return locales.RoomSettingsConfirmUpgrade(cx, string(targetVersion))
				}
				return locales.RoomSettingsUpgradeTo(cx, string(targetVersion))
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
							a.showToast(locales.RoomSettingsUpgradeFailed(cx, formatMatrixError(locales.For(cx), err)))
							return
						}
						a.detailsRoom.Set("")
						a.showToast(locales.RoomSettingsUpgradedTo(cx, string(targetVersion)))
						if newRoomID != "" {
							a.navigateRoom(newRoomID)
						}
					})
				}()
			})
		}
	}

	return res
}
