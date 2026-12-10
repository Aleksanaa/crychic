// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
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
	// Docked fills the right sidebar and leaves the focus where it is.
	Docked bool
	// NoAutoFocus leaves the focus where it is, as for a picker opened by hovering.
	NoAutoFocus     bool
	OnSelect        func(key string)
	OnSelectCustom  func(pack state.CustomEmojiPack, em state.CustomEmoji)
	OnSelectSticker func(pack state.CustomEmojiPack, em state.CustomEmoji)
	OnCancel        func()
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
