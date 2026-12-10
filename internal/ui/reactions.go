// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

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

const (
	customEmojiThumbMaxEdge = 64
	stickerThumbMaxEdge     = 160
	pickerRecentPackKey     = "__recent__"
	maxRecentStickers       = 8
	maxRecentInlineEmoji    = 7
	maxRecentReactions      = 9
)

var defaultQuickReactions = []string{"👍", "👎", "😄", "🎉", "😕", "❤️", "🚀", "👀", "🔥"}

func quickReactionFontSize(key string) core.Points {
	runes := []rune(key)
	if len(runes) <= 1 {
		return 16
	}
	if len(runes) > 4 {
		return 11
	}
	for _, r := range runes {
		if r < 0x80 {
			return 11
		}
	}
	return 16
}

func formatReactionKeyText(key string) string {
	if !strings.ContainsAny(key, "\r\n") {
		return key
	}
	r := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ")
	return r.Replace(key)
}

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
	OnSelectCustom   func(pack state.CustomEmojiPack, em state.CustomEmoji)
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
	key       string
	packKey   string
	header    string
	pack      state.CustomEmojiPack
	items     []state.CustomEmoji
	itemPacks []state.CustomEmojiPack
}

func pickerPackKey(pack state.CustomEmojiPack) string {
	if pack.ID != "" {
		return pack.ID
	}
	if pack.RoomID != "" || pack.StateKey != "" {
		return string(pack.RoomID) + ":" + pack.StateKey
	}
	return pack.Name
}

func pickerPackIconURL(pack state.CustomEmojiPack) id.ContentURIString {
	if pack.AvatarMXC != "" {
		return pack.AvatarMXC
	}
	for _, em := range pack.Emojis {
		if em.URL != "" {
			return em.URL
		}
	}
	return ""
}

func pickerQueryTokens(query string) []string {
	fields := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		f = strings.Trim(f, ":")
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func pickerItemMatchesTokens(packName string, em state.CustomEmoji, tokens []string, matchPackName bool) bool {
	if len(tokens) == 0 {
		return true
	}
	sc := strings.ToLower(em.Shortcode)
	body := strings.ToLower(em.Body)
	pn := ""
	if matchPackName {
		pn = strings.ToLower(packName)
	}
	for _, tok := range tokens {
		if !strings.Contains(sc, tok) && !strings.Contains(body, tok) && (!matchPackName || !strings.Contains(pn, tok)) {
			return false
		}
	}
	return true
}

func buildPickerGridRows(packs []state.CustomEmojiPack, recent []config.RecentCustomItem, query string, cols int, matchPackName bool) []pickerGridRow {
	tokens := pickerQueryTokens(query)
	q := strings.Join(tokens, " ")
	if cols <= 0 {
		cols = 1
	}
	var rows []pickerGridRow
	if len(tokens) == 0 && len(recent) > 0 {
		recentPack := state.CustomEmojiPack{ID: pickerRecentPackKey, Name: "Recent"}
		rows = append(rows, pickerGridRow{
			key:     "hdr:recent",
			packKey: pickerRecentPackKey,
			header:  "Recent",
			pack:    recentPack,
		})
		for start := 0; start < len(recent); start += cols {
			end := min(start+cols, len(recent))
			chunk := make([]state.CustomEmoji, 0, end-start)
			chunkPacks := make([]state.CustomEmojiPack, 0, end-start)
			for _, rec := range recent[start:end] {
				chunk = append(chunk, recentItemToCustomEmoji(rec))
				chunkPacks = append(chunkPacks, recentItemToPack(rec))
			}
			rows = append(rows, pickerGridRow{
				key:       fmt.Sprintf("row:recent:%d:%s:%s", start, chunk[0].Shortcode, chunk[0].URL),
				packKey:   pickerRecentPackKey,
				pack:      recentPack,
				items:     chunk,
				itemPacks: chunkPacks,
			})
		}
	}
	for pi, pack := range packs {
		pk := pickerPackKey(pack)
		var matched []state.CustomEmoji
		for _, em := range pack.Emojis {
			if pickerItemMatchesTokens(pack.Name, em, tokens, matchPackName) {
				matched = append(matched, em)
			}
		}
		if len(matched) == 0 {
			continue
		}
		rows = append(rows, pickerGridRow{
			key:     fmt.Sprintf("hdr:%d:%s:%s", pi, pack.RoomID, pack.StateKey),
			packKey: pk,
			header:  pack.Name,
			pack:    pack,
		})
		for start := 0; start < len(matched); start += cols {
			end := min(start+cols, len(matched))
			chunk := matched[start:end]
			rows = append(rows, pickerGridRow{
				key:     fmt.Sprintf("row:%d:%s:%d:%s", pi, q, start, chunk[0].Shortcode),
				packKey: pk,
				pack:    pack,
				items:   chunk,
			})
		}
	}
	return rows
}

func recentItemToCustomEmoji(r config.RecentCustomItem) state.CustomEmoji {
	return state.CustomEmoji{
		Shortcode: r.Shortcode,
		Body:      r.Body,
		URL:       id.ContentURIString(r.URL),
		MIME:      r.MIME,
		Width:     r.Width,
		Height:    r.Height,
		Size:      r.Size,
	}
}

func recentItemToPack(r config.RecentCustomItem) state.CustomEmojiPack {
	return state.CustomEmojiPack{
		Name:     r.PackName,
		RoomID:   id.RoomID(r.PackRoom),
		StateKey: r.PackKey,
	}
}

func upsertRecentCustomItem(list []config.RecentCustomItem, item config.RecentCustomItem, limit int) []config.RecentCustomItem {
	if limit <= 0 || (item.URL == "" && item.Shortcode == "") {
		return list
	}
	out := make([]config.RecentCustomItem, 0, min(len(list)+1, limit))
	out = append(out, item)
	for _, existing := range list {
		if len(out) >= limit {
			break
		}
		same := (item.URL != "" && existing.URL == item.URL) ||
			(item.URL == "" && existing.Shortcode == item.Shortcode)
		if same {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func (a *App) recordRecentSticker(pack state.CustomEmojiPack, em state.CustomEmoji) {
	item := config.RecentCustomItem{
		Shortcode: em.Shortcode,
		Body:      em.Body,
		URL:       string(em.URL),
		MIME:      em.MIME,
		Width:     em.Width,
		Height:    em.Height,
		Size:      em.Size,
		PackRoom:  string(pack.RoomID),
		PackKey:   pack.StateKey,
		PackName:  pack.Name,
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.RecentStickers = upsertRecentCustomItem(p.RecentStickers, item, maxRecentStickers)
	})
}

func upsertRecentReaction(list []string, key string, limit int) []string {
	key = strings.TrimSpace(key)
	if limit <= 0 || key == "" {
		return list
	}
	out := make([]string, 0, min(len(list)+1, limit))
	out = append(out, key)
	for _, existing := range list {
		if len(out) >= limit {
			break
		}
		if existing == "" || existing == key {
			continue
		}
		out = append(out, existing)
	}
	return out
}

func (a *App) recordRecentReaction(key string) {
	var updated []string
	a.prefsStore.Save(func(p *config.Preferences) {
		p.RecentReactions = upsertRecentReaction(p.RecentReactions, key, maxRecentReactions)
		updated = append([]string(nil), p.RecentReactions...)
	})
	if a.recentReactions != nil {
		a.recentReactions.Set(updated)
	}
}

func (a *App) quickReactionKeys() []string {
	var recent []string
	if a.recentReactions != nil {
		recent = a.recentReactions.Get()
	} else {
		recent = a.prefsStore.Get().RecentReactions
	}
	out := make([]string, 0, maxRecentReactions)
	seen := make(map[string]struct{}, maxRecentReactions)
	add := func(k string) {
		if k == "" || len(out) >= maxRecentReactions {
			return
		}
		if _, ok := seen[k]; ok {
			return
		}
		seen[k] = struct{}{}
		out = append(out, k)
	}
	for _, k := range recent {
		add(k)
	}
	for _, k := range a.syncedRecentEmoji() {
		if _, ok := base.EmojiByString(k); ok {
			add(k)
		}
	}
	for _, k := range defaultQuickReactions {
		add(k)
	}
	return out
}

// syncedRecentEmoji returns the account's recent emoji, which may include
// values the picker does not recognise. Callers read it once so remote
// updates do not reshuffle an open picker or menu.
func (a *App) syncedRecentEmoji() []string {
	if a.store == nil {
		return nil
	}
	var out []string
	a.store.WithRLock(func(st *state.Store) { out = slices.Clone(st.Account.RecentEmoji) })
	return out
}

// recordEmojiUse records the emoji in keys, in order, in the account's recent
// emoji. Keys that are not emoji (custom or freeform reactions) are ignored.
func (a *App) recordEmojiUse(keys ...string) {
	if a.matrix == nil {
		return
	}
	var uses []string
	for _, k := range keys {
		if em, ok := base.EmojiByString(k); ok {
			uses = append(uses, em.Emoji)
		}
	}
	a.matrix.RecordEmojiUse(uses...)
}

// maxEmojiRunes bounds the longest emoji sequence (ZWJ with skin tones).
const maxEmojiRunes = 12

// emojisInText returns the emoji in text in order of appearance, matching the
// longest known sequence at each position.
func emojisInText(text string) []string {
	runes := []rune(text)
	var out []string
	for i := 0; i < len(runes); {
		step := 1
		for l := min(maxEmojiRunes, len(runes)-i); l > 0; l-- {
			cand := runes[i : i+l]
			// Plain ASCII and Latin-1 text such as digits or "©" also matches
			// emoji table entries; only count sequences with an emoji code point
			// or presentation selector.
			if !slices.ContainsFunc(cand, func(r rune) bool { return r >= 0x2000 }) {
				continue
			}
			if em, ok := base.EmojiByString(string(cand)); ok {
				out = append(out, em.Emoji)
				step = l
				break
			}
		}
		i += step
	}
	return out
}

func (a *App) recordRecentInlineEmoji(pack state.CustomEmojiPack, em state.CustomEmoji) {
	item := config.RecentCustomItem{
		Shortcode: em.Shortcode,
		Body:      em.Body,
		URL:       string(em.URL),
		MIME:      em.MIME,
		Width:     em.Width,
		Height:    em.Height,
		Size:      em.Size,
		PackRoom:  string(pack.RoomID),
		PackKey:   pack.StateKey,
		PackName:  pack.Name,
	}
	a.prefsStore.Save(func(p *config.Preferences) {
		p.RecentInlineEmoji = upsertRecentCustomItem(p.RecentInlineEmoji, item, maxRecentInlineEmoji)
	})
}

func emojiCategoryName(c base.EmojiCategory) string {
	switch c {
	case base.EmojiRecent:
		return "recent"
	case base.EmojiPeople:
		return "people"
	case base.EmojiAnimals:
		return "animals"
	case base.EmojiFood:
		return "food"
	case base.EmojiTravel:
		return "travel"
	case base.EmojiActivities:
		return "activities"
	case base.EmojiObjects:
		return "objects"
	case base.EmojiSymbols:
		return "symbols"
	case base.EmojiFlags:
		return "flags"
	default:
		return "smileys"
	}
}

func parseEmojiCategory(s string) base.EmojiCategory {
	switch s {
	case "recent":
		return base.EmojiRecent
	case "people":
		return base.EmojiPeople
	case "animals":
		return base.EmojiAnimals
	case "food":
		return base.EmojiFood
	case "travel":
		return base.EmojiTravel
	case "activities":
		return base.EmojiActivities
	case "objects":
		return base.EmojiObjects
	case "symbols":
		return base.EmojiSymbols
	case "flags":
		return base.EmojiFlags
	default:
		return base.EmojiSmileys
	}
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
	showInlineTab := opts.AllowCustomPacks && (len(inlinePacks) > 0 || len(a.prefsStore.Get().RecentInlineEmoji) > 0)
	showTabs := showStickerTab || showInlineTab

	recentEmoji := a.syncedRecentEmoji()
	activeTab := core.NewSignal(cx, "emoji") // "emoji", "sticker", or "inline"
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
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		},
		Children: []core.Node{
			nsui.EmojiPicker{
				AutoFocus:       true,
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

	customEmojiTile := func(tileCx *core.Scope, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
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
					Width:          core.Pt(40),
					Height:         core.Pt(40),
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
					Style: core.Style{Width: core.Pt(28), Height: core.Pt(28)},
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
							AutoFocus:       true,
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

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(inlinePacks, recentInline, customQuery.Get(), 7, true)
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
			Style: core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			},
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
								return "grid"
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
								tiles := make([]core.Node, 7)
								for col := range 7 {
									c := col
									tiles[c] = customEmojiTile(rowCx, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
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

	stickerTile := func(tileCx *core.Scope, itemAt func() (state.CustomEmojiPack, state.CustomEmoji, bool)) core.Node {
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
					Width:          core.Pt(72),
					Height:         core.Pt(72),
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
					Style: core.Style{Width: core.Pt(62), Height: core.Pt(62)},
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

		rowsMemo := core.NewMemoFunc(tabCx, func() []pickerGridRow {
			return buildPickerGridRows(stickerPacks, recentStickers, stickerQuery.Get(), 4, true)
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
			Style: core.Style{
				Direction: core.Column,
				Width:     core.Pt(320),
				Height:    core.Pt(360),
			},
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
								return "grid"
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
								tiles := make([]core.Node, 4)
								for col := range 4 {
									c := col
									tiles[c] = stickerTile(rowCx, func() (state.CustomEmojiPack, state.CustomEmoji, bool) {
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
		Style: core.Style{
			Direction: core.Column,
			Width:     core.Pt(320),
		},
		Children: children,
	}
}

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

	closeMenu := func() {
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
		a.messageReactionMenuBar(cx, msgAt, reactWith, func() {
			showPicker.Set(true)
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
