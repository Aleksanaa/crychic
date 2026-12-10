// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"
)

func (a *App) emojiPickerPanel(cx *core.Scope, opts emojiPickerOptions) core.Node {
	var rid id.RoomID
	if opts.RoomID != nil {
		rid = opts.RoomID()
	}
	var inlinePacks []state.CustomEmojiPack
	if opts.AllowCustomPacks {
		inlinePacks = a.customEmojiPacks(rid)
	}
	var stickerPacks []state.CustomEmojiPack
	if opts.AllowStickers {
		stickerPacks = a.stickerPacks(rid)
	}

	showStickerTab := opts.AllowStickers
	showInlineTab := opts.AllowCustomPacks && (len(inlinePacks) > 0 || len(a.prefsStore.Get().RecentInlineEmoji) > 0)
	showTabs := showStickerTab || showInlineTab

	recentEmoji := a.syncedRecentEmoji()
	initialTab := "emoji"
	switch last := a.prefsStore.Get().LastPickerTab; {
	case last == "sticker" && showStickerTab, last == "inline" && showInlineTab:
		initialTab = last
	}
	activeTab := core.NewSignal(cx, initialTab) // "emoji", "sticker", or "inline"
	// A search field takes the focus when the picker was opened to type in, or
	// once a tab is pressed, never when it only opened under the pointer.
	tabPressed := false
	autoFocus := func() bool { return tabPressed || (!opts.Docked && !opts.NoAutoFocus) }
	searchQuery := core.NewSignal(cx, "")
	customQuery := core.NewSignal(cx, "")
	stickerQuery := core.NewSignal(cx, "")

	selectKey := func(key string) {
		if key != "" && opts.OnSelect != nil {
			opts.OnSelect(key)
		}
	}

	tabButton := func(idStr string, label func() string) core.Node {
		return core.View{
			LabelFunc: label,
			TestID:    "emoji-picker-tab-" + idStr,
			Role:      core.RoleTab,
			OnPress: func(core.PressEvent) {
				tabPressed = true
				activeTab.Set(idStr)
				if a.prefsStore.Get().LastPickerTab != idStr {
					a.prefsStore.Save(func(p *config.Preferences) {
						p.LastPickerTab = idStr
					})
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if activeTab.Get() == idStr {
					bg = p.ActiveBG
				}
				return core.Style{
					FlexGrow:       1,
					Height:         core.Pt(28),
					CornerRadius:   7,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: label,
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext1
						w := core.FontWeightMedium
						if activeTab.Get() == idStr {
							c = p.Text
							w = core.FontWeightSemibold
						}
						return core.Style{
							FontSize:   12.5,
							FontWeight: w,
							Color:      c,
						}
					},
				},
			},
		}
	}

	var children []core.Node
	if showTabs {
		tabNodes := []core.Node{tabButton("emoji", func() string { return locales.PickerTabEmoji(cx) })}
		if showStickerTab {
			tabNodes = append(tabNodes, tabButton("sticker", func() string { return locales.PickerTabSticker(cx) }))
		}
		if showInlineTab {
			tabNodes = append(tabNodes, tabButton("inline", func() string { return locales.PickerTabInline(cx) }))
		}
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Direction:    core.Row,
					AlignItems:   core.AlignCenter,
					Gap:          4,
					Padding:      edgesXY(8, 6),
					Borders:      core.Edges{Bottom: 1},
					BorderColors: core.EdgeColors{Bottom: p.CardBorder},
					FlexShrink:   core.NoShrink,
				}
			},
			Children: tabNodes,
		})
	}

	emojiTab := core.View{
		Style: dockedPickerStyle(opts.Docked, core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		}),
		Children: []core.Node{
			nsui.EmojiPicker{
				AutoFocus:       autoFocus(),
				Recent:          func() []string { return recentEmoji },
				DefaultCategory: parseEmojiCategory(a.prefsStore.Get().LastEmojiCategory),
				OnCategoryChange: func(c base.EmojiCategory) {
					name := emojiCategoryName(c)
					if a.prefsStore.Get().LastEmojiCategory != name {
						a.prefsStore.Save(func(p *config.Preferences) {
							p.LastEmojiCategory = name
						})
					}
				},
				OnQueryChange: func(q string) {
					searchQuery.Set(q)
				},
				StyleFunc: func() core.Style {
					st := core.Style{CornerRadius: 0, Background: core.Transparent, BorderColor: core.Transparent}
					if opts.Docked {
						st.Width = core.Pct(100)
						st.FlexGrow = 1
						st.FlexBasis = core.Pt(0)
						st.MinHeight = core.Pt(0)
						st.BorderWidth = 0
					}
					return st
				},
				OnCancel: opts.OnCancel,
				OnSelect: func(em base.Emoji) {
					selectKey(em.Emoji)
				},
			},
			core.Show{
				When: func() bool {
					return opts.AllowFreeform && strings.TrimSpace(searchQuery.Get()) != ""
				},
				Then: func(*core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Padding:      edgesXY(8, 6),
								Borders:      core.Edges{Top: 1},
								BorderColors: core.EdgeColors{Top: p.CardBorder},
								FlexShrink:   core.NoShrink,
							}
						},
						Children: []core.Node{
							core.View{
								LabelFunc: func() string { return locales.PickerSendCustomReaction(cx) },
								TestID:    "freeform-react-button",
								Role:      core.RoleButton,
								OnPress: func(core.PressEvent) {
									selectKey(strings.TrimSpace(searchQuery.Get()))
								},
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          8,
										Padding:      edgesXY(10, 7),
										CornerRadius: 7,
										Background:   p.Surface0,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Surface1},
									}
								},
								Children: []core.Node{
									core.Icon{
										SVG: lucide.Plus(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   14,
												Color:      a.palette().Subtext1,
												FlexShrink: core.NoShrink,
											}
										},
									},
									core.Text{
										ContentFunc: func() string {
											return locales.PickerReactWith(cx, strings.TrimSpace(searchQuery.Get()))
										},
										MaxLines: 1,
										StyleFunc: func() core.Style {
											return core.Style{
												FlexGrow:   1,
												FlexShrink: core.Shrink(1),
												MinWidth:   core.Pt(0),
												FontSize:   13,
												FontWeight: core.FontWeightMedium,
												Color:      a.palette().Text,
											}
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}

	customEmojiTile := func(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
		emoji := a.trackMedia(tileCx, func() matrix.MediaRef {
			_, em, ok := itemAt()
			if !ok {
				return matrix.MediaRef{}
			}
			return matrix.MediaRef{MXC: em.URL, MIME: em.MIME, Use: matrix.MediaEmoji, Size: customEmojiThumbMaxEdge}
		}, nil)
		tileLabel := func() string {
			pack, em, ok := itemAt()
			if !ok {
				return ""
			}
			if opts.OnSelectCustom != nil {
				return ":" + matrix.QualifiedEmojiShortcode(pack, em.Shortcode) + ":"
			}
			return ":" + em.Shortcode + ":"
		}
		return core.View{
			LabelFunc: tileLabel,
			Tooltip:   a.tooltipFunc(tileLabel),
			Role:      core.RoleButton,
			OnPress: func(core.PressEvent) {
				pack, em, ok := itemAt()
				if !ok {
					return
				}
				a.recordRecentInlineEmoji(pack, em)
				if opts.OnSelectCustom != nil {
					opts.OnSelectCustom(pack, em)
					return
				}
				selectKey(string(em.URL))
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				_, _, ok := itemAt()
				st := core.Style{
					Width:          core.Pt(edge()),
					Height:         core.Pt(edge()),
					CornerRadius:   7,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
				if !ok {
					st.Display = core.DisplayNone
				}
				return st
			},
			Children: []core.Node{
				emoji.View(mediaViewSpec{
					Fit:   core.Contain,
					Style: core.Style{Width: core.Pct(70), Height: core.Pct(70)},
					Placeholder: func(*core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Image(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 16, Color: a.palette().Subtext0}
							},
						}
					},
				}),
			},
		}
	}

	pickerFilterBar := func(
		barCx *core.Scope,
		query *core.Signal[string],
		placeholder, label func() string,
		onSubmit func(),
	) core.Node {
		inputRef := new(core.Ref)
		return core.View{
			Style: core.Style{
				Padding:    core.Edges{Top: 8, Right: 8, Bottom: 4, Left: 8},
				FlexShrink: core.NoShrink,
			},
			Children: []core.Node{
				core.View{
					OnPress: func(core.PressEvent) { inputRef.Focus() },
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          6,
							Height:       core.Pt(34),
							Padding:      edgesXY(8, 0),
							CornerRadius: 8,
							Background:   p.CardBG,
							BorderWidth:  1,
							BorderColor:  p.CardBorder,
							FocusWithin:  &core.Style{BorderColor: p.Blue},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: lucide.Search(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 14, Color: a.palette().Subtext0, FlexShrink: core.NoShrink}
							},
						},
						core.Input{
							Ref:             inputRef,
							AutoFocus:       autoFocus(),
							Value:           query.Get,
							PlaceholderFunc: placeholder,
							LabelFunc:       label,
							SubmitBehavior:  core.SubmitBehaviorSubmit,
							OnChange:        func(s string) { query.Set(s) },
							OnSubmit: func(string) {
								if onSubmit != nil {
									onSubmit()
								}
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									FlexGrow:         1,
									FlexShrink:       core.Shrink(1),
									MinWidth:         core.Pt(0),
									Height:           core.Pt(32),
									Padding:          core.All(0),
									BorderWidth:      0,
									Background:       core.Transparent,
									FontSize:         13,
									Color:            p.Text,
									PlaceholderColor: p.Subtext0,
									CaretColor:       p.Blue,
									SelectionColor:   p.SelectionBG,
								}
							},
						},
						core.Show{
							When: func() bool { return query.Get() != "" },
							Then: func(*core.Scope) core.Node {
								return core.View{
									LabelFunc: func() string { return locales.PickerClearFilter(barCx) },
									Role:      core.RoleButton,
									OnPress: func(core.PressEvent) {
										query.Set("")
										inputRef.Focus()
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											Width:          core.Pt(20),
											Height:         core.Pt(20),
											CornerRadius:   5,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifyCenter,
											FlexShrink:     core.NoShrink,
											Cursor:         core.CursorPointer,
											Hover:          &core.Style{Background: p.HoverBG},
										}
									},
									Children: []core.Node{
										core.Icon{
											SVG: lucide.X(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 13, Color: a.palette().Subtext0}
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

	pickerPackTabBar := func(
		barCx *core.Scope,
		prefix string,
		hasRecent bool,
		packs []state.CustomEmojiPack,
		activePack *core.Signal[string],
		query *core.Signal[string],
		onSelect func(packKey string),
	) core.Node {
		if !hasRecent && len(packs) == 0 {
			return core.View{Style: core.Style{Height: core.Pt(0), FlexShrink: core.NoShrink}}
		}
		packTabIcon := func(iconCx *core.Scope, mxc id.ContentURIString) core.Node {
			icon := a.trackMedia(iconCx, func() matrix.MediaRef {
				return matrix.MediaRef{MXC: mxc, Use: matrix.MediaInline, Size: customEmojiThumbMaxEdge}
			}, nil)
			return icon.View(mediaViewSpec{
				Fit:   core.Contain,
				Style: core.Style{Width: core.Pt(26), Height: core.Pt(26)},
				Placeholder: func(*core.Scope) core.Node {
					return core.Icon{
						SVG: lucide.Image(),
						StyleFunc: func() core.Style {
							return core.Style{FontSize: 18, Color: a.palette().Subtext0}
						},
					}
				},
			})
		}

		makeTab := func(key string, name func() string, testID string, child core.Node) core.Node {
			return core.View{
				LabelFunc: name,
				Tooltip:   a.tooltipFunc(name),
				TestID:    testID,
				Role:      core.RoleTab,
				NoFocus:   true,
				OnPress: func(core.PressEvent) {
					onSelect(key)
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					bg := core.Transparent
					if strings.TrimSpace(query.Get()) == "" && activePack.Get() == key {
						bg = p.ActiveBG
					}
					return core.Style{
						Width:          core.Pt(36),
						Height:         core.Pt(36),
						CornerRadius:   7,
						Background:     bg,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifyCenter,
						FlexShrink:     core.NoShrink,
						Cursor:         core.CursorPointer,
						Hover:          &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{child},
			}
		}

		tabs := make([]core.Node, 0, len(packs)+1)
		if hasRecent {
			tabs = append(tabs, makeTab(
				pickerRecentPackKey,
				func() string { return locales.PickerRecent(barCx) },
				prefix+"-pack-tab-recent",
				core.Icon{
					SVG: lucide.Clock(),
					StyleFunc: func() core.Style {
						p := a.palette()
						c := p.Subtext0
						if strings.TrimSpace(query.Get()) == "" && activePack.Get() == pickerRecentPackKey {
							c = p.Text
						}
						return core.Style{FontSize: 18, Color: c}
					},
				},
			))
		}
		for _, pack := range packs {
			pk := pickerPackKey(pack)
			packName := pack.Name
			nameFn := func() string {
				if packName != "" {
					return packName
				}
				return locales.PickerPackFallback(barCx)
			}
			tabs = append(tabs, makeTab(
				pk,
				nameFn,
				prefix+"-pack-tab-"+pk,
				packTabIcon(barCx, pickerPackIconURL(pack)),
			))
		}

		return core.View{
			StyleFunc: func() core.Style {
				p := a.palette()
				return core.Style{
					Borders:      core.Edges{Bottom: 1},
					BorderColors: core.EdgeColors{Bottom: p.CardBorder},
					FlexShrink:   core.NoShrink,
				}
			},
			Children: []core.Node{
				core.Scroll{
					Horizontal:    true,
					HideIndicator: true,
					NoShrink:      true,
					TestID:        prefix + "-pack-tabs",
					Style: core.Style{
						Width:      core.Pct(100),
						Height:     core.Pt(44),
						FlexShrink: core.NoShrink,
					},
					Children: []core.Node{
						core.View{
							Style: core.Style{
								Direction:  core.Row,
								AlignItems: core.AlignCenter,
								Gap:        4,
								Padding:    edgesXY(8, 4),
								FlexShrink: core.NoShrink,
							},
							Children: tabs,
						},
					},
				},
			},
		}
	}

	resolveInitialPack := func(saved string, hasRecent bool, packs []state.CustomEmojiPack) string {
		if saved == pickerRecentPackKey && hasRecent {
			return pickerRecentPackKey
		}
		if saved != "" {
			for _, p := range packs {
				if pickerPackKey(p) == saved {
					return saved
				}
			}
		}
		if hasRecent {
			return pickerRecentPackKey
		}
		if len(packs) > 0 {
			return pickerPackKey(packs[0])
		}
		return ""
	}

	headerIndexForPack := func(rows []pickerGridRow, pk string) int {
		for i, r := range rows {
			if r.header != "" && r.packKey == pk {
				return i
			}
		}
		return -1
	}

	customTab := func(tabCx *core.Scope) core.Node {
		curPrefs := a.prefsStore.Get()
		recentInline := curPrefs.RecentInlineEmoji
		hasRecent := len(recentInline) > 0
		initialPack := resolveInitialPack(curPrefs.LastInlinePack, hasRecent, inlinePacks)
		activePack := core.NewSignal(tabCx, initialPack)
		listRef := new(core.Ref)
		appliedInitial := false
		pinnedPack := initialPack
		gridWidth := core.NewSignal(tabCx, core.Points(0))
		grid := core.NewMemoFunc(tabCx, func() pickerGrid {
			return pickerGridFor(opts.Docked, gridWidth.Get(), 40, 2, 7, 3)
		}, func(a, b pickerGrid) bool { return a == b })
		inlineEdge := func() core.Points { return grid.Get().tile }

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(inlinePacks, recentInline, customQuery.Get(), grid.Get().cols, true)
		}, func(a, b []pickerGridRow) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].key != b[i].key || len(a[i].items) != len(b[i].items) {
					return false
				}
			}
			return true
		})

		saveInlinePack := func(pk string) {
			if pk != "" && a.prefsStore.Get().LastInlinePack != pk {
				a.prefsStore.Save(func(p *config.Preferences) {
					p.LastInlinePack = pk
				})
			}
		}

		selectInlinePack := func(pk string) {
			if customQuery.GetUntracked() != "" {
				customQuery.Set("")
			}
			pinnedPack = pk
			activePack.Set(pk)
			saveInlinePack(pk)
			rows := rowsMemo.GetUntracked()
			if idx := headerIndexForPack(rows, pk); idx >= 0 {
				listRef.ScrollToIndexAt(idx, 0, 0, false)
			}
		}

		submitFirstInline := func() {
			for _, row := range rowsMemo.GetUntracked() {
				if row.header == "" && len(row.items) > 0 {
					em := row.items[0]
					pack := row.pack
					if len(row.itemPacks) > 0 {
						pack = row.itemPacks[0]
					}
					a.recordRecentInlineEmoji(pack, em)
					if opts.OnSelectCustom != nil {
						opts.OnSelectCustom(pack, em)
						return
					}
					selectKey(string(em.URL))
					return
				}
			}
		}

		return core.View{
			OnLayout: func(b core.Bounds) {
				if w := b.Size.Width; w != gridWidth.GetUntracked() {
					gridWidth.Set(w)
				}
			},
			Style: dockedPickerStyle(opts.Docked, core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			}),
			Children: []core.Node{
				pickerFilterBar(tabCx, customQuery, func() string { return locales.PickerFilterCustomEmojis(tabCx) }, func() string { return locales.PickerSearchCustomEmojis(tabCx) }, submitFirstInline),
				pickerPackTabBar(tabCx, "inline", hasRecent, inlinePacks, activePack, customQuery, selectInlinePack),
				// Virtualized pack grid (only visible rows mount and fetch thumbnails)
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						return core.View{
							Style: core.Style{
								FlexGrow:       1,
								Padding:        core.All(24),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return locales.PickerNoMatchingCustomEmojis(cx) },
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Subtext0}
									},
								},
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
							Ref:           listRef,
							TestID:        "custom-emoji-picker-list",
							EstimatedSize: 42,
							Count:         func() int { return len(rowsMemo.Get()) },
							Key: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) {
									return rows[i].key
								}
								return i
							},
							RowType: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) && rows[i].header != "" {
									return "header"
								}
								// Cells recycle by column count, as it follows the width.
								return grid.GetUntracked().cols
							},
							OnLayout: func(core.Bounds) {
								if appliedInitial {
									return
								}
								appliedInitial = true
								if initialPack != "" {
									if idx := headerIndexForPack(rowsMemo.GetUntracked(), initialPack); idx > 0 {
										listRef.ScrollToIndexAt(idx, 0, 0, false)
									}
								}
							},
							OnViewableItemsChange: func(vi core.ViewableItems) {
								if strings.TrimSpace(customQuery.GetUntracked()) != "" || len(vi.Viewable) == 0 {
									return
								}
								rows := rowsMemo.GetUntracked()
								if pinnedPack != "" {
									for _, tok := range vi.Viewable {
										if tok.Index >= 0 && tok.Index < len(rows) && rows[tok.Index].packKey == pinnedPack {
											return
										}
									}
									pinnedPack = ""
								}
								minIdx := vi.Viewable[0].Index
								for _, tok := range vi.Viewable[1:] {
									if tok.Index < minIdx {
										minIdx = tok.Index
									}
								}
								if minIdx >= 0 && minIdx < len(rows) {
									if pk := rows[minIdx].packKey; pk != "" && activePack.GetUntracked() != pk {
										activePack.Set(pk)
										saveInlinePack(pk)
									}
								}
							},
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								if r.Type() == "header" {
									return core.View{
										StyleFunc: func() core.Style {
											topPad := core.Points(8)
											if r.Index() == 0 {
												topPad = 6
											}
											return core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: topPad, Bottom: 4}}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													row := rowAt()
													if row.packKey == pickerRecentPackKey {
														return locales.PickerRecent(rowCx)
													}
													return row.header
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   11.5,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext0,
													}
												},
											},
										},
									}
								}
								inlineCols := grid.GetUntracked().cols
								tiles := make([]core.Node, inlineCols)
								for col := range inlineCols {
									c := col
									tiles[c] = customEmojiTile(rowCx, inlineEdge, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
										row := rowAt()
										if row.header != "" || c >= len(row.items) {
											return state.CustomEmojiPack{}, state.CustomEmoji{}, false
										}
										pack := row.pack
										if c < len(row.itemPacks) {
											pack = row.itemPacks[c]
										}
										return pack, row.items[c], true
									})
								}
								return core.View{
									Style: core.Style{
										Direction: core.Row,
										Gap:       2,
										Padding:   core.Edges{Left: 8, Right: 8, Bottom: 2},
									},
									Children: tiles,
								}
							},
						}
					},
				},
			},
		}
	}

	stickerTile := func(tileCx *core.Scope, edge func() core.Points, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
		sticker := a.trackMedia(tileCx, func() matrix.MediaRef {
			_, em, ok := itemAt()
			if !ok {
				return matrix.MediaRef{}
			}
			return matrix.MediaRef{MXC: em.URL, MIME: em.MIME, Use: matrix.MediaEmoji, Size: stickerThumbMaxEdge}
		}, nil)
		tipFn := func() string {
			_, em, ok := itemAt()
			if !ok {
				return ""
			}
			if em.Body != "" {
				return em.Body
			}
			return em.Shortcode
		}
		return core.View{
			LabelFunc: func() string {
				if t := tipFn(); t != "" {
					return locales.PickerStickerLabel(cx, t)
				}
				return ""
			},
			Tooltip: a.tooltipFunc(tipFn),
			Role:    core.RoleButton,
			OnPress: func(core.PressEvent) {
				pack, em, ok := itemAt()
				if !ok {
					return
				}
				a.recordRecentSticker(pack, em)
				if opts.OnSelectSticker != nil {
					opts.OnSelectSticker(pack, em)
				}
			},
			StyleFunc: func() core.Style {
				p := a.palette()
				_, _, ok := itemAt()
				st := core.Style{
					Width:          core.Pt(edge()),
					Height:         core.Pt(edge()),
					CornerRadius:   9,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
				if !ok {
					st.Display = core.DisplayNone
				}
				return st
			},
			Children: []core.Node{
				sticker.View(mediaViewSpec{
					Fit:   core.Contain,
					Style: core.Style{Width: core.Pct(stickerImagePct), Height: core.Pct(stickerImagePct)},
					Placeholder: func(*core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Image(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 22, Color: a.palette().Overlay0}
							},
						}
					},
				}),
			},
		}
	}

	stickerTab := func(tabCx *core.Scope) core.Node {
		curPrefs := a.prefsStore.Get()
		recentStickers := curPrefs.RecentStickers
		hasRecent := len(recentStickers) > 0
		initialPack := resolveInitialPack(curPrefs.LastStickerPack, hasRecent, stickerPacks)
		activePack := core.NewSignal(tabCx, initialPack)
		listRef := new(core.Ref)
		appliedInitial := false
		pinnedPack := initialPack
		gridWidth := core.NewSignal(tabCx, core.Points(0))
		grid := core.NewMemoFunc(tabCx, func() pickerGrid {
			return pickerGridFor(opts.Docked, gridWidth.Get(), 72, 4, 4, 1)
		}, func(a, b pickerGrid) bool { return a == b })
		stickerEdge := func() core.Points { return grid.Get().tile }

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(stickerPacks, recentStickers, stickerQuery.Get(), grid.Get().cols, true)
		}, func(a, b []pickerGridRow) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].key != b[i].key || len(a[i].items) != len(b[i].items) {
					return false
				}
			}
			return true
		})

		saveStickerPack := func(pk string) {
			if pk != "" && a.prefsStore.Get().LastStickerPack != pk {
				a.prefsStore.Save(func(p *config.Preferences) {
					p.LastStickerPack = pk
				})
			}
		}

		selectStickerPack := func(pk string) {
			if stickerQuery.GetUntracked() != "" {
				stickerQuery.Set("")
			}
			pinnedPack = pk
			activePack.Set(pk)
			saveStickerPack(pk)
			rows := rowsMemo.GetUntracked()
			if idx := headerIndexForPack(rows, pk); idx >= 0 {
				listRef.ScrollToIndexAt(idx, 0, 0, false)
			}
		}

		submitFirstSticker := func() {
			for _, row := range rowsMemo.GetUntracked() {
				if row.header == "" && len(row.items) > 0 {
					pack := row.pack
					if len(row.itemPacks) > 0 {
						pack = row.itemPacks[0]
					}
					em := row.items[0]
					a.recordRecentSticker(pack, em)
					if opts.OnSelectSticker != nil {
						opts.OnSelectSticker(pack, em)
					}
					return
				}
			}
		}

		return core.View{
			OnLayout: func(b core.Bounds) {
				if w := b.Size.Width; w != gridWidth.GetUntracked() {
					gridWidth.Set(w)
				}
			},
			Style: dockedPickerStyle(opts.Docked, core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			}),
			Children: []core.Node{
				pickerFilterBar(tabCx, stickerQuery, func() string { return locales.PickerFilterStickers(tabCx) }, func() string { return locales.PickerSearchStickers(tabCx) }, submitFirstSticker),
				pickerPackTabBar(tabCx, "sticker", hasRecent, stickerPacks, activePack, stickerQuery, selectStickerPack),
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						hasPacks := len(stickerPacks) > 0 || hasRecent
						return core.View{
							Style: core.Style{
								FlexGrow:       1,
								Padding:        core.All(24),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if hasPacks {
											return locales.PickerNoMatchingStickers(cx)
										}
										return locales.PickerNoStickerPacks(cx)
									},
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Subtext0}
									},
								},
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
							Ref:           listRef,
							TestID:        "sticker-picker-list",
							EstimatedSize: 76,
							Count:         func() int { return len(rowsMemo.Get()) },
							Key: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) {
									return rows[i].key
								}
								return i
							},
							RowType: func(i int) any {
								rows := rowsMemo.GetUntracked()
								if i >= 0 && i < len(rows) && rows[i].header != "" {
									return "header"
								}
								// Cells recycle by column count, as it follows the width.
								return grid.GetUntracked().cols
							},
							OnLayout: func(core.Bounds) {
								if appliedInitial {
									return
								}
								appliedInitial = true
								if initialPack != "" {
									if idx := headerIndexForPack(rowsMemo.GetUntracked(), initialPack); idx > 0 {
										listRef.ScrollToIndexAt(idx, 0, 0, false)
									}
								}
							},
							OnViewableItemsChange: func(vi core.ViewableItems) {
								if strings.TrimSpace(stickerQuery.GetUntracked()) != "" || len(vi.Viewable) == 0 {
									return
								}
								rows := rowsMemo.GetUntracked()
								if pinnedPack != "" {
									for _, tok := range vi.Viewable {
										if tok.Index >= 0 && tok.Index < len(rows) && rows[tok.Index].packKey == pinnedPack {
											return
										}
									}
									pinnedPack = ""
								}
								minIdx := vi.Viewable[0].Index
								for _, tok := range vi.Viewable[1:] {
									if tok.Index < minIdx {
										minIdx = tok.Index
									}
								}
								if minIdx >= 0 && minIdx < len(rows) {
									if pk := rows[minIdx].packKey; pk != "" && activePack.GetUntracked() != pk {
										activePack.Set(pk)
										saveStickerPack(pk)
									}
								}
							},
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								if r.Type() == "header" {
									return core.View{
										StyleFunc: func() core.Style {
											topPad := core.Points(8)
											if r.Index() == 0 {
												topPad = 6
											}
											return core.Style{Padding: core.Edges{Left: 12, Right: 12, Top: topPad, Bottom: 4}}
										},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													row := rowAt()
													if row.packKey == pickerRecentPackKey {
														return locales.PickerRecent(rowCx)
													}
													return row.header
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   11.5,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext0,
													}
												},
											},
										},
									}
								}
								stickerCols := grid.GetUntracked().cols
								tiles := make([]core.Node, stickerCols)
								for col := range stickerCols {
									c := col
									tiles[c] = stickerTile(rowCx, stickerEdge, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
										row := rowAt()
										if row.header != "" || c >= len(row.items) {
											return state.CustomEmojiPack{}, state.CustomEmoji{}, false
										}
										pack := row.pack
										if c < len(row.itemPacks) {
											pack = row.itemPacks[c]
										}
										return pack, row.items[c], true
									})
								}
								return core.View{
									Style: core.Style{
										Direction: core.Row,
										Gap:       4,
										Padding:   core.Edges{Left: 8, Right: 8, Bottom: 4},
									},
									Children: tiles,
								}
							},
						}
					},
				},
			},
		}
	}

	if showTabs {
		children = append(children, core.Show{
			When: func() bool { return activeTab.Get() == "inline" && showInlineTab },
			Then: customTab,
			Else: func(*core.Scope) core.Node {
				return core.Show{
					When: func() bool { return activeTab.Get() == "sticker" && showStickerTab },
					Then: stickerTab,
					Else: func(*core.Scope) core.Node { return emojiTab },
				}
			},
		})
	} else {
		children = append(children, emojiTab)
	}

	return core.View{
		Style: dockedPickerStyle(opts.Docked, core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		}),
		Children: children,
	}
}

// dockedPickerStyle lets a picker container fill the right sidebar instead of
// keeping its popover size.
func dockedPickerStyle(docked bool, st core.Style) core.Style {
	if !docked {
		return st
	}
	st.Width = core.Pct(100)
	st.Height = core.Style{}.Height
	st.FlexGrow = 1
	st.FlexBasis = core.Pt(0)
	st.MinHeight = core.Pt(0)
	return st
}

// stickerImagePct is how much of a sticker tile its picture fills.
const stickerImagePct = 62.0 / 72 * 100

// pickerGrid is a sticker or inline emoji grid's column count and tile edge.
type pickerGrid struct {
	cols int
	tile core.Points
}

// pickerGridFor lays a docked grid out across width: its tiles grow from
// base until one more column fits at base, up to extra more columns than the
// popover's cols, and then keep growing. The popover keeps its fixed grid.
func pickerGridFor(docked bool, width, base, gap core.Points, cols, extra int) pickerGrid {
	const pad = 8 // each side of a grid row
	inner := width - 2*pad
	if !docked || inner <= 0 {
		return pickerGrid{cols: cols, tile: base}
	}
	n := max(cols, min(int((inner+gap)/(base+gap)), cols+extra))
	return pickerGrid{cols: n, tile: (inner - gap*core.Points(n-1)) / core.Points(n)}
}
