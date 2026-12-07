// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/id"

	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	customEmojiThumbMaxEdge = 64
	stickerThumbMaxEdge     = 160
)

var (
	quickReactionRow1 = []string{"👍", "👎", "😄", "🎉"}
	quickReactionRow2 = []string{"😕", "❤️", "🚀"}
)

func messageHasOwnReaction(m *state.Message, key string) bool {
	if m == nil {
		return false
	}
	for _, r := range m.Reactions {
		if r.Key == key && r.Reacted {
			return true
		}
	}
	return false
}

func (a *App) customEmojiPacks(roomID id.RoomID) []state.CustomEmojiPack {
	if a.customEmojiPacksFn != nil {
		return a.customEmojiPacksFn(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.GetCustomEmojiPacks(context.Background(), roomID)
}

func (a *App) stickerPacks(roomID id.RoomID) []state.CustomEmojiPack {
	if a.stickerPacksFn != nil {
		return a.stickerPacksFn(roomID)
	}
	if a.matrix == nil {
		return nil
	}
	return a.matrix.GetStickerPacks(context.Background(), roomID)
}

type emojiPickerOptions struct {
	RoomID           func() id.RoomID
	AllowFreeform    bool
	AllowCustomPacks bool
	AllowStickers    bool
	OnSelect         func(key string)
	OnSelectCustom   func(em state.CustomEmoji)
	OnSelectSticker  func(pack state.CustomEmojiPack, em state.CustomEmoji)
	OnCancel         func()
}

// emojiPickerPanel renders Crychic's unified picker inside a popover:
//   - "Emoji": standard Unicode emojis (plus optional freeform reaction action)
//   - "Sticker": MSC2545 sticker packs (in the composer)
//   - "Inline": MSC2545 inline custom emoji packs
//
// The outer popover owns the single card border so there is never a double edge.
type pickerGridRow struct {
	key    string
	header string
	pack   state.CustomEmojiPack
	items  []state.CustomEmoji
}

func buildPickerGridRows(packs []state.CustomEmojiPack, query string, cols int, matchPackName bool) []pickerGridRow {
	q := strings.ToLower(strings.TrimSpace(query))
	if cols <= 0 {
		cols = 1
	}
	var rows []pickerGridRow
	for pi, pack := range packs {
		packMatches := matchPackName && q != "" && strings.Contains(strings.ToLower(pack.Name), q)
		var matched []state.CustomEmoji
		for _, em := range pack.Emojis {
			if q == "" || packMatches ||
				strings.Contains(strings.ToLower(em.Shortcode), q) ||
				strings.Contains(strings.ToLower(em.Body), q) {
				matched = append(matched, em)
			}
		}
		if len(matched) == 0 {
			continue
		}
		rows = append(rows, pickerGridRow{
			key:    fmt.Sprintf("hdr:%d:%s:%s", pi, pack.RoomID, pack.StateKey),
			header: pack.Name,
			pack:   pack,
		})
		for start := 0; start < len(matched); start += cols {
			end := min(start+cols, len(matched))
			chunk := matched[start:end]
			rows = append(rows, pickerGridRow{
				key:   fmt.Sprintf("row:%d:%s:%d:%s", pi, q, start, chunk[0].Shortcode),
				pack:  pack,
				items: chunk,
			})
		}
	}
	return rows
}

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
	showInlineTab := len(inlinePacks) > 0
	showTabs := showStickerTab || showInlineTab

	activeTab := core.NewSignal(cx, "emoji") // "emoji", "sticker", or "inline"
	searchQuery := core.NewSignal(cx, "")
	customQuery := core.NewSignal(cx, "")
	stickerQuery := core.NewSignal(cx, "")

	selectKey := func(key string) {
		if key != "" && opts.OnSelect != nil {
			opts.OnSelect(key)
		}
	}

	tabButton := func(idStr, label string) core.Node {
		return core.View{
			Label:  label,
			TestID: "emoji-picker-tab-" + idStr,
			Role:   core.RoleTab,
			OnPress: func(core.PressEvent) {
				activeTab.Set(idStr)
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
					Content: label,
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
		tabNodes := []core.Node{tabButton("emoji", "Emoji")}
		if showStickerTab {
			tabNodes = append(tabNodes, tabButton("sticker", "Sticker"))
		}
		if showInlineTab {
			tabNodes = append(tabNodes, tabButton("inline", "Inline"))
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
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		},
		Children: []core.Node{
			nsui.EmojiPicker{
				AutoFocus: true,
				OnQueryChange: func(q string) {
					searchQuery.Set(q)
				},
				StyleFunc: func() core.Style {
					return core.Style{
						CornerRadius: 0,
						Background:   core.Transparent,
						BorderColor:  core.Transparent,
					}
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
								Label:  "Send custom reaction",
								TestID: "freeform-react-button",
								Role:   core.RoleButton,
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
											return `React with "` + strings.TrimSpace(searchQuery.Get()) + `"`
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

	type fetchedTileImage struct {
		url id.ContentURIString
		img *image.RGBA
	}

	customEmojiTile := func(tileCx *core.Scope, itemAt func() (state.CustomEmoji, bool)) core.Node {
		res := core.NewResource(
			tileCx,
			func() (id.ContentURIString, bool) {
				em, ok := itemAt()
				if !ok || a.matrix == nil || em.URL == "" {
					return "", false
				}
				if a.matrix.Media().PeekImage(em.URL, customEmojiThumbMaxEdge) != nil {
					return "", false
				}
				return em.URL, true
			},
			func(ctx context.Context, mxc id.ContentURIString, _ core.ResourceInfo) (fetchedTileImage, error) {
				img, err := a.matrix.Media().FetchImage(ctx, mxc, nil, customEmojiThumbMaxEdge)
				return fetchedTileImage{url: mxc, img: img}, err
			},
		)
		currentPixels := func() *image.RGBA {
			em, ok := itemAt()
			if !ok || a.matrix == nil || em.URL == "" {
				return nil
			}
			if rgba := a.matrix.Media().PeekImage(em.URL, customEmojiThumbMaxEdge); rgba != nil {
				return rgba
			}
			if got, ok := res.Get(); ok && got.url == em.URL && got.img != nil {
				return got.img
			}
			return nil
		}
		return core.Show{
			When: func() bool {
				_, ok := itemAt()
				return ok
			},
			Then: func(*core.Scope) core.Node {
				return core.View{
					LabelFunc: func() string {
						if em, ok := itemAt(); ok {
							return ":" + em.Shortcode + ":"
						}
						return ""
					},
					Tooltip: a.tooltipFunc(func() string {
						if em, ok := itemAt(); ok {
							return ":" + em.Shortcode + ":"
						}
						return ""
					}),
					Role: core.RoleButton,
					OnPress: func(core.PressEvent) {
						em, ok := itemAt()
						if !ok {
							return
						}
						if opts.OnSelectCustom != nil {
							opts.OnSelectCustom(em)
							return
						}
						selectKey(string(em.URL))
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Width:          core.Pt(40),
							Height:         core.Pt(40),
							CornerRadius:   7,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          &core.Style{Background: p.HoverBG},
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return currentPixels() != nil },
							Then: func(*core.Scope) core.Node {
								return core.Image{
									SourceFunc: func() core.ImageSource {
										rgba := currentPixels()
										if rgba == nil {
											return core.ImageSource{}
										}
										return core.ImageSource{Pixels: rgba, Version: 1}
									},
									ResizeMode: core.Contain,
									Style: core.Style{
										Width:  core.Pt(28),
										Height: core.Pt(28),
									},
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.Icon{
									SVG: lucide.Image(),
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 16, Color: a.palette().Subtext0}
									},
								}
							},
						},
					},
				}
			},
		}
	}

	customTab := func(tabCx *core.Scope) core.Node {
		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(inlinePacks, customQuery.Get(), 7, false)
		}, func(a, b []pickerGridRow) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].key != b[i].key {
					return false
				}
			}
			return true
		})
		return core.View{
			Style: core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			},
			Children: []core.Node{
				// Search input
				core.View{
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Padding:      edgesXY(10, 8),
							Borders:      core.Edges{Bottom: 1},
							BorderColors: core.EdgeColors{Bottom: p.CardBorder},
							FlexShrink:   core.NoShrink,
						}
					},
					Children: []core.Node{
						core.View{
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          6,
									Height:       core.Pt(32),
									Padding:      edgesXY(10, 0),
									CornerRadius: 8,
									Background:   p.CardBG,
									BorderWidth:  1,
									BorderColor:  p.CardBorder,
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
									Value:       customQuery.Get,
									Placeholder: "Filter custom emojis...",
									OnChange:    func(s string) { customQuery.Set(s) },
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											FlexGrow:       1,
											MinWidth:       core.Pt(0),
											FontSize:       13,
											Color:          p.Text,
											SelectionColor: p.SelectionBG,
										}
									},
								},
							},
						},
					},
				},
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
									Content: "No matching custom emojis",
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Subtext0}
									},
								},
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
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
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								return core.Show{
									When: func() bool { return rowAt().header != "" },
									Then: func(*core.Scope) core.Node {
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
													ContentFunc: func() string { return rowAt().header },
													MaxLines:    1,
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
									},
									Else: func(gridCx *core.Scope) core.Node {
										tiles := make([]core.Node, 7)
										for col := range 7 {
											c := col
											tiles[c] = customEmojiTile(gridCx, func() (state.CustomEmoji, bool) {
												row := rowAt()
												if row.header != "" || c >= len(row.items) {
													return state.CustomEmoji{}, false
												}
												return row.items[c], true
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
						}
					},
				},
			},
		}
	}

	stickerTile := func(tileCx *core.Scope, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
		res := core.NewResource(
			tileCx,
			func() (id.ContentURIString, bool) {
				_, em, ok := itemAt()
				if !ok || a.matrix == nil || em.URL == "" {
					return "", false
				}
				if a.matrix.Media().PeekImage(em.URL, stickerThumbMaxEdge) != nil {
					return "", false
				}
				return em.URL, true
			},
			func(ctx context.Context, mxc id.ContentURIString, _ core.ResourceInfo) (fetchedTileImage, error) {
				img, err := a.matrix.Media().FetchImage(ctx, mxc, nil, stickerThumbMaxEdge)
				return fetchedTileImage{url: mxc, img: img}, err
			},
		)
		currentPixels := func() *image.RGBA {
			_, em, ok := itemAt()
			if !ok || a.matrix == nil || em.URL == "" {
				return nil
			}
			if rgba := a.matrix.Media().PeekImage(em.URL, stickerThumbMaxEdge); rgba != nil {
				return rgba
			}
			if got, ok := res.Get(); ok && got.url == em.URL && got.img != nil {
				return got.img
			}
			return nil
		}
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
		return core.Show{
			When: func() bool {
				_, _, ok := itemAt()
				return ok
			},
			Then: func(*core.Scope) core.Node {
				return core.View{
					LabelFunc: func() string {
						if t := tipFn(); t != "" {
							return "Sticker " + t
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
						if opts.OnSelectSticker != nil {
							opts.OnSelectSticker(pack, em)
						}
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Width:          core.Pt(72),
							Height:         core.Pt(72),
							CornerRadius:   9,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Cursor:         core.CursorPointer,
							Hover:          &core.Style{Background: p.HoverBG},
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return currentPixels() != nil },
							Then: func(*core.Scope) core.Node {
								return core.Image{
									SourceFunc: func() core.ImageSource {
										rgba := currentPixels()
										if rgba == nil {
											return core.ImageSource{}
										}
										return core.ImageSource{Pixels: rgba, Version: 1}
									},
									ResizeMode: core.Contain,
									Style: core.Style{
										Width:  core.Pt(62),
										Height: core.Pt(62),
									},
								}
							},
							Else: func(*core.Scope) core.Node {
								return core.Show{
									When: func() bool { return res.Loading() },
									Then: func(*core.Scope) core.Node {
										return nsui.Spinner{
											Size:      16,
											LineWidth: 1.8,
											Tint:      func() core.Color { return a.palette().Overlay1 },
										}
									},
									Else: func(*core.Scope) core.Node {
										return core.Icon{
											SVG: lucide.Image(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 22, Color: a.palette().Overlay0}
											},
										}
									},
								}
							},
						},
					},
				}
			},
		}
	}

	stickerTab := func(tabCx *core.Scope) core.Node {
		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(stickerPacks, stickerQuery.Get(), 4, true)
		}, func(a, b []pickerGridRow) bool {
			if len(a) != len(b) {
				return false
			}
			for i := range a {
				if a[i].key != b[i].key {
					return false
				}
			}
			return true
		})
		return core.View{
			Style: core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			},
			Children: []core.Node{
				core.View{
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Padding:      edgesXY(10, 8),
							Borders:      core.Edges{Bottom: 1},
							BorderColors: core.EdgeColors{Bottom: p.CardBorder},
							FlexShrink:   core.NoShrink,
						}
					},
					Children: []core.Node{
						core.View{
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          6,
									Height:       core.Pt(32),
									Padding:      edgesXY(10, 0),
									CornerRadius: 8,
									Background:   p.CardBG,
									BorderWidth:  1,
									BorderColor:  p.CardBorder,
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
									Value:       stickerQuery.Get,
									Placeholder: "Filter stickers...",
									Label:       "Search stickers",
									OnChange:    func(s string) { stickerQuery.Set(s) },
									StyleFunc: func() core.Style {
										p := a.palette()
										return core.Style{
											FlexGrow:       1,
											MinWidth:       core.Pt(0),
											FontSize:       13,
											Color:          p.Text,
											SelectionColor: p.SelectionBG,
										}
									},
								},
							},
						},
					},
				},
				core.Show{
					When: func() bool { return len(rowsMemo.Get()) == 0 },
					Then: func(*core.Scope) core.Node {
						emptyMsg := "No sticker packs available"
						if len(stickerPacks) > 0 {
							emptyMsg = "No matching stickers"
						}
						return core.View{
							Style: core.Style{
								FlexGrow:       1,
								Padding:        core.All(24),
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							},
							Children: []core.Node{
								core.Text{
									Content: emptyMsg,
									StyleFunc: func() core.Style {
										return core.Style{FontSize: 13, Color: a.palette().Subtext0}
									},
								},
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.List{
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
							Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
							Row: func(rowCx *core.Scope, r core.ListRow) core.Node {
								rowAt := func() pickerGridRow {
									rows := rowsMemo.Get()
									if idx := r.Index(); idx >= 0 && idx < len(rows) {
										return rows[idx]
									}
									return pickerGridRow{}
								}
								return core.Show{
									When: func() bool { return rowAt().header != "" },
									Then: func(*core.Scope) core.Node {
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
													ContentFunc: func() string { return rowAt().header },
													MaxLines:    1,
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
									},
									Else: func(gridCx *core.Scope) core.Node {
										tiles := make([]core.Node, 4)
										for col := range 4 {
											c := col
											tiles[c] = stickerTile(gridCx, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
												row := rowAt()
												if row.header != "" || c >= len(row.items) {
													return state.CustomEmojiPack{}, state.CustomEmoji{}, false
												}
												return row.pack, row.items[c], true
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
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		},
		Children: children,
	}
}

// messageReactionMenuBar renders the 2x4 quick-reaction emoji grid at the top
// of a message right-click menu (7 common reactions + a circular "..." button
// that swaps the menu in place into the full emoji & custom reaction picker).
func (a *App) messageReactionMenuBar(
	cx *core.Scope,
	msgAt func() *state.Message,
	reactWith func(key string),
	openMore func(),
) core.Node {
	emojiBtn := func(emoji string) core.Node {
		return base.MenuItem{
			Label:    "React " + emoji,
			OnSelect: func() { reactWith(emoji) },
			StyleFunc: func() core.Style {
				p := a.palette()
				bg := core.Transparent
				if messageHasOwnReaction(msgAt(), emoji) {
					bg = p.ActiveBG
				}
				return core.Style{
					Width:          core.Pt(38),
					Height:         core.Pt(38),
					CornerRadius:   999,
					Background:     bg,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Cursor:         core.CursorPointer,
					Hover:          &core.Style{Background: p.HoverBG},
				}
			},
			Children: []core.Node{
				core.Text{
					Content: emoji,
					Style:   core.Style{FontSize: 20},
				},
			},
		}
	}

	row1 := make([]core.Node, 0, len(quickReactionRow1))
	for _, em := range quickReactionRow1 {
		row1 = append(row1, emojiBtn(em))
	}
	row2 := make([]core.Node, 0, len(quickReactionRow2)+1)
	for _, em := range quickReactionRow2 {
		row2 = append(row2, emojiBtn(em))
	}
	row2 = append(row2, base.MenuItem{
		Label:           "More reactions",
		NoCloseOnSelect: true,
		OnSelect:        openMore,
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Width:          core.Pt(38),
				Height:         core.Pt(38),
				CornerRadius:   999,
				Background:     p.Surface0,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Background: p.Surface1},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: lucide.Ellipsis(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize: 16,
						Color:    a.palette().Text,
					}
				},
			},
		},
	})

	return core.View{
		Style: core.Style{
			Direction: core.Column,
			Padding:   edgesXY(6, 4),
			Gap:       6,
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

	closeMenu := func() {
		menuOpen.Set(false)
		showPicker.Set(false)
	}

	normalItems := make([]core.Node, 0, 2+len(items))
	normalItems = append(normalItems,
		a.messageReactionMenuBar(cx, msgAt, reactWith, func() {
			showPicker.Set(true)
		}),
		a.adwContextMenuSeparator(),
	)
	normalItems = append(normalItems, items...)

	return base.ContextMenu{
		Open: menuOpen.Get,
		OnOpenChange: func(open bool, r base.Reason) {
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
				Else: func(*core.Scope) core.Node {
					return core.Group(normalItems)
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
		core.Style{},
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
							return fmt.Sprintf("Reacted by · %d", n)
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
					return "Remove Reaction"
				}
				return "Add Reaction"
			},
			func() {
				a.toggleMessageReaction(msgAt(), reactionAt().Key)
			},
		),
		// Custom mxc:// reaction pack actions
		core.Show{
			When: func() bool {
				r := reactionAt()
				return isMXCReactionKey(r.Key) && !getDetails().InPersonal
			},
			Then: func(*core.Scope) core.Node {
				return a.adwContextMenuItem(lucide.Plus, "Save to Personal Pack", func() {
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
				return a.adwContextMenuItem(lucide.Layers, "Add Pack", func() {
					d := getDetails()
					if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
						return
					}
					ref := *d.SourcePack
					a.showToast("Adding emoji pack...")
					go func() {
						err := a.matrix.SubscribeToRoomPack(context.Background(), ref)
						cx.Post(func() {
							if err != nil {
								a.showToast("Could not add pack: " + err.Error())
								return
							}
							a.showToast("Added emoji pack")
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
				return a.adwContextMenuItem(lucide.ArrowUpRight, "Open Pack Room", func() {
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
						a.selectRoom(rid)
					} else {
						a.openJoinRoom(string(rid))
					}
				})
			},
		},
		a.adwContextMenuSeparator(),
		a.adwContextMenuItemFunc(
			lucide.Copy,
			func() string {
				if isMXCReactionKey(reactionAt().Key) {
					return "Copy Image URL"
				}
				return "Copy Emoji"
			},
			func() {
				if k := reactionAt().Key; k != "" {
					cx.SetClipboard(k)
					if isMXCReactionKey(k) {
						a.showToast("Copied image URL")
					} else {
						a.showToast("Copied reaction")
					}
				}
			},
		),
	)
}
