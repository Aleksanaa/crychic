// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"slices"
	"strconv"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/id"
)

// messageReactionMenuBar renders the 2x5 quick-reaction grid at the top of a
// message right-click menu (9 most recent reactions — including custom mxc://
// and freeform reactions — plus a circular "..." button that swaps the menu
// in place into the full emoji & custom reaction picker).
func (a *App) messageReactionMenuBar(
	cx *core.Scope,
	msgAt func() *state.Message,
	reactWith func(key string),
	openMore func(),
) core.Node {
	const (
		quickTileSize  = core.Points(30)
		quickEmojiEdge = core.Points(20)
	)
	keysMemo := core.NewMemoFunc(cx, a.quickReactionKeys, slices.Equal)

	emojiBtn := func(slot int) core.Node {
		keyAt := func() string {
			ks := keysMemo.Get()
			if slot < len(ks) {
				return ks[slot]
			}
			return ""
		}
		isCustom := func() bool { return isMXCReactionKey(keyAt()) }
		customImg := a.trackMedia(cx, func() matrix.MediaRef {
			k := keyAt()
			if !isMXCReactionKey(k) {
				return matrix.MediaRef{}
			}
			return matrix.MediaRef{MXC: id.ContentURIString(k), Use: matrix.MediaEmoji, Size: customEmojiThumbMaxEdge}
		}, nil)
		return base.MenuItem{
			LabelFunc: func() string { return locales.ReactionReactEmoji(cx, keyAt()) },
			OnSelect: func() {
				if k := keyAt(); k != "" {
					reactWith(k)
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if k := keyAt(); k != "" && messageHasOwnReaction(msgAt(), k) {
					bg = p.ActiveBG
				}
				return core.Style{
					Width:          core.Pt(quickTileSize),
					Height:         core.Pt(quickTileSize),
					CornerRadius:   6,
					Overflow:       core.Hidden,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					FlexShrink:     core.NoShrink,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Show{
					When: isCustom,
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								Width:          core.Pt(quickEmojiEdge),
								Height:         core.Pt(quickEmojiEdge),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								customImg.View(mediaViewSpec{
									Fit:   core.Contain,
									Style: fillBox,
									Placeholder: func(*core.Scope) core.Node {
										return core.Icon{
											SVG: lucide.Image(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, Color: a.palette().Overlay0}
											},
										}
									},
								}),
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Text{
							ContentFunc:   func() string { return formatReactionKeyText(keyAt()) },
							MaxLines:      1,
							EllipsizeMode: core.EllipsizeTail,
							StyleFunc: func() core.Style {
								k := formatReactionKeyText(keyAt())
								return core.Style{
									MaxWidth:   core.Pt(quickTileSize - 4),
									FontSize:   quickReactionFontSize(k),
									FontWeight: core.FontWeightMedium,
									Color:      a.palette().Text,
								}
							},
						}
					},
				},
			},
		}
	}

	row1 := make([]core.Node, 0, 5)
	for i := range 5 {
		row1 = append(row1, emojiBtn(i))
	}
	row2 := make([]core.Node, 0, 5)
	for i := 5; i < 9; i++ {
		row2 = append(row2, emojiBtn(i))
	}
	row2 = append(row2, base.MenuItem{
		LabelFunc:       func() string { return locales.ReactionMore(cx) },
		NoCloseOnSelect: true,
		OnSelect:        openMore,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:          core.Pt(quickTileSize),
				Height:         core.Pt(quickTileSize),
				CornerRadius:   6,
				Background:     p.Surface0,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				FlexShrink:     core.NoShrink,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Ellipsis(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: 14,
						Color:    a.palette().Text,
					}
				},
			},
		},
	})

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   edgesXY(6, 3),
			Gap:       4,
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            4,
				},
				Children: row1,
			},
			core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Gap:            4,
				},
				Children: row2,
			},
		},
	}
}

// adwMessageContextMenu renders a message right-click popover with the 2x4
// quick-reaction bar at the top and swaps in place to the full emoji & custom
// reaction picker when the user clicks "More reactions" ("...").
func (a *App) adwMessageContextMenu(
	cx *core.Scope,
	style core.Style,
	onOpenChange func(bool, base.Reason),
	trigger core.Node,
	msgAt func() *state.Message,
	reactWith func(key string),
	items ...core.Node,
) core.Node {
	menuOpen := core.NewSignal(cx, false)
	showPicker := core.NewSignal(cx, false)
	selectionMenu := core.NewSignal(cx, false)

	var trackedOpen bool
	setTrackedOpen := func(open bool, r base.Reason) {
		if open == trackedOpen {
			return
		}
		trackedOpen = open
		a.noteContextMenuOpenChange(open, r)
	}
	cx.Cleanup(func() {
		setTrackedOpen(false, 0)
	})

	closeMenu := func() {
		setTrackedOpen(false, 0)
		menuOpen.Set(false)
		showPicker.Set(false)
	}

	// Close the selection context menu if selection mode ends while it is open
	// (e.g. via Escape or the toolbar Close button), while keeping selectionMenu
	// latched so the closing transition never morphs into the normal menu.
	cx.Effect(func() {
		if !a.hasSelectedMessages() && menuOpen.GetUntracked() && selectionMenu.GetUntracked() {
			closeMenu()
		}
	})

	normalItems := make([]core.Node, 0, 2+len(items))
	normalItems = append(normalItems,
		// Built when the popup mounts, not per message row: the bar's memo,
		// media tracking, and ten tiles were most of a row's allocations.
		core.Func(func(barCx *core.Scope) core.Node {
			return a.messageReactionMenuBar(barCx, msgAt, reactWith, func() {
				showPicker.Set(true)
			})
		}),
		a.adwContextMenuSeparator(),
	)
	normalItems = append(normalItems, items...)

	return base.ContextMenu{
		Open: menuOpen.Get,
		OnOpenChange: func(open bool, r base.Reason) {
			if open {
				m := msgAt()
				selectionMenu.Set(a.hasSelectedMessages() && m != nil && a.isMessageSelected(m.EventID))
			}
			setTrackedOpen(open, r)
			menuOpen.Set(open)
			if !open {
				showPicker.Set(false)
			}
			if onOpenChange != nil {
				onOpenChange(open, r)
			}
		},
		Style:         style,
		Offset:        4,
		Margin:        8,
		StartingStyle: core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.94, TranslateY: -4}},
		EndingStyle:   core.Style{Opacity: core.Alpha(0), Transform: core.Transform{Scale: 0.97}},
		PopupStyleFunc: func() core.Style {
			p := a.palette()
			if showPicker.Get() {
				return core.Style{
					Padding:      core.All(0),
					CornerRadius: 10,
					Background:   p.PopoverBG,
					BorderWidth:  1,
					BorderColor:  p.CardBorder,
					Overflow:     core.Hidden,
					Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
					Transition: core.Transition{
						Duration:   140 * time.Millisecond,
						Easing:     snappyCurve,
						Properties: core.TransitionOpacity | core.TransitionTransform,
					},
				}
			}
			return core.Style{
				MinWidth:     core.Pt(184),
				Padding:      core.All(5),
				CornerRadius: 10,
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				Color:        p.Text,
				Gap:          2,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 6}, Blur: 18, Color: p.ShadowColor}},
				Transition: core.Transition{
					Duration:   140 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionOpacity | core.TransitionTransform,
				},
			}
		},
		Trigger: trigger,
		Children: []core.Node{
			core.Show{
				When: showPicker.Get,
				Then: func(pickerCx *core.Scope) core.Node {
					return a.emojiPickerPanel(pickerCx, emojiPickerOptions{
						RoomID: func() id.RoomID {
							if m := msgAt(); m != nil && m.RoomID != "" {
								return m.RoomID
							}
							return a.selectedRoom.Get()
						},
						AllowFreeform:    true,
						AllowCustomPacks: true,
						OnCancel:         closeMenu,
						OnSelect: func(key string) {
							closeMenu()
							reactWith(key)
						},
					})
				},
				Else: func(menuCx *core.Scope) core.Node {
					return core.Show{
						When: selectionMenu.Get,
						Then: func(selCx *core.Scope) core.Node {
							return core.Group{
								a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgSelectCopyConversation(selCx) }, func() {
									closeMenu()
									a.copySelectedConversation(selCx)
								}),
								a.adwContextMenuItemFunc(lucide.Image, func() string { return locales.MsgSelectGenerateImage(selCx) }, func() {
									closeMenu()
									a.startExportSelectedMessagesImage(selCx)
								}),
								core.Show{
									When: a.canForwardSelectedMessages,
									Then: func(fwdCx *core.Scope) core.Node {
										return a.adwContextMenuItemFunc(lucide.Forward, func() string { return locales.MsgForward(fwdCx) }, func() {
											closeMenu()
											a.forwardSelectedMessages()
										})
									},
								},
								a.adwContextMenuSeparator(),
								a.adwContextMenuItemFunc(lucide.X, func() string { return locales.MsgSelectCancel(selCx) }, func() {
									closeMenu()
									a.clearMessageSelection()
								}),
								core.Show{
									When: a.canDeleteSelectedMessages,
									Then: func(delCx *core.Scope) core.Node {
										return core.Group{
											a.adwContextMenuSeparator(),
											a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(delCx) }, func() {
												closeMenu()
												a.deleteSelectedMessages(delCx)
											}),
										}
									},
								},
							}
						},
						Else: func(*core.Scope) core.Node {
							return core.Group(normalItems)
						},
					}
				},
			},
		},
	}
}

type saveEmojiTarget struct {
	MXC                id.ContentURIString
	SuggestedShortcode string
	IsSticker          bool
	MIME               string
	Width              int
	Height             int
	Size               int64
}

func (a *App) getReactionDetails(roomID id.RoomID, eventID id.EventID, key string) matrix.ReactionDetails {
	if a.reactionDetailsFn != nil {
		return a.reactionDetailsFn(roomID, eventID, key)
	}
	if a.matrix != nil {
		return a.matrix.GetReactionDetails(context.Background(), roomID, eventID, key)
	}
	return matrix.ReactionDetails{Key: key}
}

// adwReactionPillContextMenu wraps a single reaction pill with a right-click
// menu showing a bounded scrollable list of users who reacted (clickable to
// open User Details) plus reaction and MSC2545/MSC4459 pack actions.
func (a *App) adwReactionPillContextMenu(
	cx *core.Scope,
	trigger core.Node,
	msgAt func() *state.Message,
	reactionAt func() state.Reaction,
) core.Node {
	detailsSig := core.NewSignal[*matrix.ReactionDetails](cx, nil)
	getDetails := func() matrix.ReactionDetails {
		if d := detailsSig.Get(); d != nil {
			return *d
		}
		return matrix.ReactionDetails{}
	}

	refreshDetails := func() {
		m := msgAt()
		r := reactionAt()
		if m == nil || r.Key == "" {
			detailsSig.Set(nil)
			return
		}
		d := a.getReactionDetails(m.RoomID, m.EventID, r.Key)
		detailsSig.Set(&d)
	}

	return a.adwContextMenu(
		core.Style{
			MinWidth:   core.Pt(0),
			MaxWidth:   core.Pct(100),
			FlexShrink: core.Shrink(1),
		},
		func(open bool, _ base.Reason) {
			if open {
				refreshDetails()
			}
		},
		trigger,
		// Bounded scrollable "Reacted by" list
		core.Show{
			When: func() bool { return len(getDetails().Senders) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.Group{
					core.Text{
						ContentFunc: func() string {
							n := len(getDetails().Senders)
							return locales.ReactionReactedBy(cx, strconv.Itoa(n))
						},
						StyleFunc: func() core.Style {
							return core.Style{
								FontSize:   11.5,
								FontWeight: core.FontWeightSemibold,
								Color:      a.palette().Subtext0,
								Padding:    edgesXY(10, 4),
							}
						},
					},
					core.Scroll{
						Style: core.Style{
							MaxHeight: core.Pt(180),
							MinWidth:  core.Pt(200),
							MaxWidth:  core.Pt(240),
						},
						Children: []core.Node{
							core.Each(
								func() []matrix.ReactionSender { return getDetails().Senders },
								func(s matrix.ReactionSender) id.UserID { return s.UserID },
								func(cx *core.Scope, itemFn func() matrix.ReactionSender, _ func() int) core.Node {
									return base.MenuItem{
										LabelFunc: func() string { return itemFn().DisplayName },
										OnSelect: func() {
											s := itemFn()
											if s.UserID == "" {
												return
											}
											rid := a.selectedRoom.Get()
											if m := msgAt(); m != nil && m.RoomID != "" {
												rid = m.RoomID
											}
											a.openUserDetails(cx, s.UserID, rid)
										},
										StyleFunc: func() core.Style {
											p := a.palette()
											return core.Style{
												Direction:    core.Row,
												AlignItems:   core.AlignCenter,
												MinHeight:    core.Pt(30),
												Padding:      edgesXY(8, 3),
												Gap:          8,
												CornerRadius: 7,
												Hover:        &core.Style{Background: p.HoverBG},
												Active:       &core.Style{Background: p.ActiveBG},
											}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{FlexShrink: core.NoShrink},
												Children: []core.Node{
													a.adwAvatar(
														cx,
														func() id.ContentURIString { return itemFn().AvatarMXC },
														func() string { return itemFn().Abbr },
														func() int { return itemFn().ColorIndex },
														20,
														999,
														9,
													),
												},
											},
											core.Text{
												ContentFunc: func() string { return itemFn().DisplayName },
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexGrow:   1,
														FlexShrink: core.Shrink(1),
														MinWidth:   core.Pt(0),
														FontSize:   13,
														Color:      a.palette().Text,
													}
												},
											},
										},
									}
								},
							),
						},
					},
					a.adwContextMenuSeparator(),
				}
			},
		},
		// Toggle own reaction
		a.adwContextMenuItemFunc(
			lucide.FaceSlightlySmiling,
			func() string {
				if reactionAt().Reacted {
					return locales.ReactionRemove(cx)
				}
				return locales.ReactionAdd(cx)
			},
			func() {
				a.toggleMessageReaction(cx, msgAt(), reactionAt().Key)
			},
		),
		// Custom mxc:// reaction pack actions
		core.Show{
			When: func() bool {
				r := reactionAt()
				return isMXCReactionKey(r.Key) && !getDetails().InPersonal
			},
			Then: func(*core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.ReactionSavePersonalPack(cx) }, func() {
					r := reactionAt()
					if !isMXCReactionKey(r.Key) {
						return
					}
					suggested := ""
					if d := getDetails(); d.SourcePack != nil && d.SourcePack.Shortcode != "" {
						suggested = d.SourcePack.Shortcode
					}
					a.saveEmojiTarget.Set(&saveEmojiTarget{
						MXC:                id.ContentURIString(r.Key),
						SuggestedShortcode: suggested,
					})
				})
			},
		},
		core.Show{
			When: func() bool {
				r := reactionAt()
				d := getDetails()
				return isMXCReactionKey(r.Key) && d.SourcePack != nil && d.SourcePack.RoomID != "" && !d.Subscribed
			},
			Then: func(*core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Layers, func() string { return locales.ReactionAddPack(cx) }, func() {
					d := getDetails()
					if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
						return
					}
					ref := *d.SourcePack
					a.showToast(locales.ReactionAddingPack(cx))
					go func() {
						err := a.matrix.SubscribeToRoomPack(context.Background(), ref)
						cx.Post(func() {
							if err != nil {
								a.showToast(locales.ReactionAddPackFailed(cx, formatMatrixError(locales.For(cx), err)))
								return
							}
							a.showToast(locales.ReactionAddedPack(cx))
						})
					}()
				})
			},
		},
		core.Show{
			When: func() bool {
				r := reactionAt()
				d := getDetails()
				return isMXCReactionKey(r.Key) && d.SourcePack != nil && d.SourcePack.RoomID != ""
			},
			Then: func(*core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.ReactionOpenPackRoom(cx) }, func() {
					d := getDetails()
					if d.SourcePack == nil || d.SourcePack.RoomID == "" {
						return
					}
					rid := d.SourcePack.RoomID
					var joined bool
					if a.store != nil {
						a.store.WithRLock(func(st *state.Store) {
							_, joined = st.Rooms[rid]
						})
					}
					if joined {
						a.navigateRoom(rid)
					} else {
						a.openUnjoinedDetails(cx, string(rid), d.SourcePack.Via)
					}
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(
			lucide.Copy,
			func() string {
				if isMXCReactionKey(reactionAt().Key) {
					return locales.ReactionCopyImageURL(cx)
				}
				return locales.ReactionCopyEmoji(cx)
			},
			func() {
				if k := reactionAt().Key; k != "" {
					cx.SetClipboard(k)
					if isMXCReactionKey(k) {
						a.showToast(locales.ReactionCopiedImageURL(cx))
					} else {
						a.showToast(locales.ReactionCopied(cx))
					}
				}
			},
		),
	)
}
