// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"sort"
	"strings"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

var (
	accountDataImagePack      = event.Type{Type: "m.image_pack", Class: event.AccountDataEventType}
	accountDataUserEmotes     = event.Type{Type: "im.ponies.user_emotes", Class: event.AccountDataEventType}
	accountDataImagePackRooms = event.Type{Type: "m.image_pack.rooms", Class: event.AccountDataEventType}
	accountDataEmoteRooms     = event.Type{Type: "im.ponies.emote_rooms", Class: event.AccountDataEventType}

	stateImagePack  = event.Type{Type: "m.room.image_pack", Class: event.StateEventType}
	stateRoomEmotes = event.Type{Type: "im.ponies.room_emotes", Class: event.StateEventType}
)

type rawImagePack struct {
	Pack struct {
		DisplayName string              `json:"display_name"`
		AvatarURL   id.ContentURIString `json:"avatar_url"`
		Usage       []string            `json:"usage"`
	} `json:"pack"`
	Images map[string]struct {
		URL   id.ContentURIString `json:"url"`
		Body  string              `json:"body"`
		Usage []string            `json:"usage"`
		Order *int                `json:"fi.mau.msc4389.order"`
	} `json:"images"`
}

type rawImagePackRooms struct {
	Rooms map[id.RoomID]map[string]json.RawMessage `json:"rooms"`
}

// ParseImagePack parses a Matrix MSC2545 image pack JSON payload into a
// CustomEmojiPack containing its emoticon entries. Returns nil if the payload
// is invalid or contains no usable custom emojis.
func ParseImagePack(raw json.RawMessage, packID, fallbackName string) *state.CustomEmojiPack {
	if len(raw) == 0 {
		return nil
	}
	var parsed rawImagePack
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil
	}
	if len(parsed.Images) == 0 {
		return nil
	}

	defaultIsEmoticon := len(parsed.Pack.Usage) == 0 || slices.Contains(parsed.Pack.Usage, "emoticon")
	seenURL := make(map[id.ContentURIString]struct{}, len(parsed.Images))
	emojis := make([]state.CustomEmoji, 0, len(parsed.Images))

	// Sort shortcodes first so duplicate URLs pick a deterministic canonical shortcode.
	shortcodes := make([]string, 0, len(parsed.Images))
	for sc := range parsed.Images {
		shortcodes = append(shortcodes, sc)
	}
	sort.Strings(shortcodes)

	for _, sc := range shortcodes {
		img := parsed.Images[sc]
		if !strings.HasPrefix(string(img.URL), "mxc://") {
			continue
		}
		isEmoticon := defaultIsEmoticon
		if len(img.Usage) > 0 {
			isEmoticon = slices.Contains(img.Usage, "emoticon")
		}
		if !isEmoticon {
			continue
		}
		if _, dup := seenURL[img.URL]; dup {
			continue
		}
		seenURL[img.URL] = struct{}{}
		body := strings.TrimSpace(img.Body)
		if body == "" {
			body = sc
		}
		ce := state.CustomEmoji{
			Shortcode: sc,
			Body:      body,
			URL:       img.URL,
		}
		if img.Order != nil {
			ce.Order = *img.Order
			ce.HasOrder = true
		}
		emojis = append(emojis, ce)
	}
	if len(emojis) == 0 {
		return nil
	}

	sort.SliceStable(emojis, func(i, j int) bool {
		if emojis[i].HasOrder != emojis[j].HasOrder {
			return emojis[i].HasOrder
		}
		if emojis[i].HasOrder && emojis[i].Order != emojis[j].Order {
			return emojis[i].Order < emojis[j].Order
		}
		return strings.ToLower(emojis[i].Shortcode) < strings.ToLower(emojis[j].Shortcode)
	})

	name := strings.TrimSpace(parsed.Pack.DisplayName)
	if name == "" {
		name = strings.TrimSpace(fallbackName)
	}
	if name == "" {
		name = "Custom Emojis"
	}
	avatar := parsed.Pack.AvatarURL
	if !strings.HasPrefix(string(avatar), "mxc://") {
		avatar = emojis[0].URL
	}
	return &state.CustomEmojiPack{
		ID:        packID,
		Name:      name,
		AvatarMXC: avatar,
		Emojis:    emojis,
	}
}

// ParseImagePackRooms extracts watched room/state_key pairs from a Matrix
// m.image_pack.rooms or im.ponies.emote_rooms account data payload.
func ParseImagePackRooms(raw json.RawMessage) map[id.RoomID][]string {
	if len(raw) == 0 {
		return nil
	}
	var parsed rawImagePackRooms
	if err := json.Unmarshal(raw, &parsed); err != nil || len(parsed.Rooms) == 0 {
		return nil
	}
	out := make(map[id.RoomID][]string, len(parsed.Rooms))
	for rid, packs := range parsed.Rooms {
		if rid == "" || len(packs) == 0 {
			continue
		}
		keys := make([]string, 0, len(packs))
		for stateKey := range packs {
			keys = append(keys, stateKey)
		}
		sort.Strings(keys)
		out[rid] = keys
	}
	return out
}

// GetCustomEmojiPacks returns the available MSC2545 custom emoji packs for the
// current user and room: personal account pack, current room packs, and
// globally watched room packs.
func (s *Service) GetCustomEmojiPacks(ctx context.Context, roomID id.RoomID) []state.CustomEmojiPack {
	if s == nil || s.client == nil || s.client.DB == nil {
		return nil
	}

	userID := s.client.Account.UserID
	var packs []state.CustomEmojiPack
	seenPack := make(map[string]struct{})

	roomNameOf := func(rid id.RoomID) string {
		var name string
		s.store.WithRLock(func(st *state.Store) {
			if r, ok := st.Rooms[rid]; ok && r != nil {
				name = r.Name
			}
		})
		if name == "" {
			name = string(rid)
		}
		return name
	}

	addRoomPackEvent := func(rid id.RoomID, stateKey string, content json.RawMessage) {
		dedupKey := string(rid) + "\x00" + stateKey
		if _, dup := seenPack[dedupKey]; dup {
			return
		}
		fallback := roomNameOf(rid)
		if stateKey != "" {
			fallback = fallback + " - " + stateKey
		}
		pack := ParseImagePack(content, "room:"+dedupKey, fallback)
		if pack == nil {
			return
		}
		seenPack[dedupKey] = struct{}{}
		packs = append(packs, *pack)
	}

	// 1. Personal account pack (m.image_pack, fallback im.ponies.user_emotes).
	if userID != "" {
		ad, _ := s.client.DB.AccountData.GetGlobal(ctx, userID, accountDataImagePack)
		if ad == nil || len(ad.Content) == 0 {
			ad, _ = s.client.DB.AccountData.GetGlobal(ctx, userID, accountDataUserEmotes)
		}
		if ad != nil && len(ad.Content) > 0 {
			if pack := ParseImagePack(ad.Content, "user", "Personal"); pack != nil {
				packs = append(packs, *pack)
			}
		}
	}

	// 2. Current room packs (m.room.image_pack takes priority over im.ponies.room_emotes).
	if roomID != "" {
		if evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID); err == nil {
			var legacy []*database.Event
			for _, ev := range evts {
				if ev == nil || ev.RedactedBy != "" || ev.StateKey == nil {
					continue
				}
				switch ev.Type {
				case stateImagePack.Type:
					addRoomPackEvent(roomID, *ev.StateKey, ev.Content)
				case stateRoomEmotes.Type:
					legacy = append(legacy, ev)
				}
			}
			for _, ev := range legacy {
				addRoomPackEvent(roomID, *ev.StateKey, ev.Content)
			}
		}
	}

	// 3. Globally watched room packs (m.image_pack.rooms, fallback im.ponies.emote_rooms).
	if userID != "" {
		ad, _ := s.client.DB.AccountData.GetGlobal(ctx, userID, accountDataImagePackRooms)
		if ad == nil || len(ad.Content) == 0 {
			ad, _ = s.client.DB.AccountData.GetGlobal(ctx, userID, accountDataEmoteRooms)
		}
		if ad != nil && len(ad.Content) > 0 {
			watched := ParseImagePackRooms(ad.Content)
			if len(watched) > 0 {
				var keys []database.RoomStateGUID
				for rid, stateKeys := range watched {
					for _, sk := range stateKeys {
						if _, dup := seenPack[string(rid)+"\x00"+sk]; dup {
							continue
						}
						keys = append(keys,
							database.RoomStateGUID{RoomID: rid, Type: stateImagePack, StateKey: sk},
							database.RoomStateGUID{RoomID: rid, Type: stateRoomEmotes, StateKey: sk},
						)
					}
				}
				if len(keys) > 0 {
					if evts, err := s.client.DB.CurrentState.GetMany(ctx, keys); err == nil {
						var legacy []*database.Event
						for _, ev := range evts {
							if ev == nil || ev.RedactedBy != "" || ev.StateKey == nil {
								continue
							}
							if ev.Type == stateImagePack.Type {
								addRoomPackEvent(ev.RoomID, *ev.StateKey, ev.Content)
							} else if ev.Type == stateRoomEmotes.Type {
								legacy = append(legacy, ev)
							}
						}
						for _, ev := range legacy {
							addRoomPackEvent(ev.RoomID, *ev.StateKey, ev.Content)
						}
					}
				}
			}
		}
	}

	return packs
}

// CustomEmojiMap builds a shortcode -> CustomEmoji lookup table from packs,
// giving earlier packs priority on shortcode collisions.
func CustomEmojiMap(packs []state.CustomEmojiPack) map[string]state.CustomEmoji {
	if len(packs) == 0 {
		return nil
	}
	out := make(map[string]state.CustomEmoji)
	for _, p := range packs {
		for _, em := range p.Emojis {
			if em.Shortcode == "" || !strings.HasPrefix(string(em.URL), "mxc://") {
				continue
			}
			if _, exists := out[em.Shortcode]; !exists {
				out[em.Shortcode] = em
			}
		}
	}
	return out
}

type emotePlaceholder struct {
	token   string
	imgHTML string
}

func formatCustomEmoteImgTag(sc string, em state.CustomEmoji) string {
	title := em.Body
	if title == "" {
		title = sc
	}
	var b strings.Builder
	b.WriteString(`<img data-mx-emoticon height="32" src="`)
	b.WriteString(html.EscapeString(string(em.URL)))
	b.WriteString(`" alt=":`)
	b.WriteString(html.EscapeString(sc))
	b.WriteString(`:" title="`)
	b.WriteString(html.EscapeString(title))
	b.WriteString(`"/>`)
	return b.String()
}

// protectCustomEmotesForMarkdown replaces :shortcode: tokens outside Markdown
// backtick code spans/fences with alphanumeric placeholders so underscores or
// punctuation inside shortcodes (e.g. :szm_loser: :szm_winner:) are never
// mangled into <em> tags by Markdown rendering.
func protectCustomEmotesForMarkdown(text string, emotes map[string]state.CustomEmoji) (string, []emotePlaceholder) {
	if len(emotes) == 0 || !strings.Contains(text, ":") {
		return text, nil
	}
	var b strings.Builder
	b.Grow(len(text) + 32)
	var reps []emotePlaceholder
	n := len(text)
	inCodeTicks := 0

	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			count := j - i
			b.WriteString(text[i:j])
			if inCodeTicks == 0 {
				inCodeTicks = count
			} else if count == inCodeTicks {
				inCodeTicks = 0
			}
			i = j
			continue
		}
		if inCodeTicks == 0 && text[i] == ':' {
			j := i + 1
			for j < n && text[j] != ':' && text[j] != '`' && text[j] != ' ' && text[j] != '\t' && text[j] != '\n' && text[j] != '\r' {
				j++
			}
			if j < n && text[j] == ':' && j > i+1 {
				sc := text[i+1 : j]
				if em, ok := emotes[sc]; ok {
					tok := fmt.Sprintf("CRYCHICEMOTE%dX", len(reps))
					for strings.Contains(text, tok) {
						tok += "Z"
					}
					reps = append(reps, emotePlaceholder{
						token:   tok,
						imgHTML: formatCustomEmoteImgTag(sc, em),
					})
					b.WriteString(tok)
					i = j + 1
					continue
				}
			}
		}
		b.WriteByte(text[i])
		i++
	}
	if len(reps) == 0 {
		return text, nil
	}
	return b.String(), reps
}

func restoreCustomEmotePlaceholders(htmlStr string, reps []emotePlaceholder) string {
	out := htmlStr
	for _, r := range reps {
		out = strings.ReplaceAll(out, r.token, r.imgHTML)
	}
	return out
}

// ExpandCustomEmotesHTML replaces :shortcode: tokens in an HTML fragment with
// MSC2545 <img data-mx-emoticon .../> tags, skipping HTML tags and <code>/<pre>
// sections. Returns the updated HTML and whether any replacement occurred.
func ExpandCustomEmotesHTML(htmlStr string, emotes map[string]state.CustomEmoji) (string, bool) {
	if len(emotes) == 0 || !strings.Contains(htmlStr, ":") {
		return htmlStr, false
	}
	var b strings.Builder
	b.Grow(len(htmlStr) + 64)

	changed := false
	codeDepth := 0
	n := len(htmlStr)
	for i := 0; i < n; {
		if htmlStr[i] == '<' {
			end := strings.IndexByte(htmlStr[i:], '>')
			if end < 0 {
				b.WriteString(htmlStr[i:])
				break
			}
			tag := htmlStr[i : i+end+1]
			b.WriteString(tag)
			i += end + 1

			lower := strings.ToLower(strings.TrimSpace(tag[1 : len(tag)-1]))
			isClosing := strings.HasPrefix(lower, "/")
			if isClosing {
				lower = strings.TrimSpace(lower[1:])
			}
			tagName := lower
			if sp := strings.IndexAny(lower, " \t\r\n/"); sp >= 0 {
				tagName = lower[:sp]
			}
			if tagName == "code" || tagName == "pre" {
				if isClosing {
					if codeDepth > 0 {
						codeDepth--
					}
				} else if !strings.HasSuffix(strings.TrimSpace(tag), "/>") {
					codeDepth++
				}
			}
			continue
		}

		if codeDepth == 0 && htmlStr[i] == ':' {
			// Scan candidate shortcode up to next ':', '<', or whitespace.
			j := i + 1
			for j < n && htmlStr[j] != ':' && htmlStr[j] != '<' && htmlStr[j] != ' ' && htmlStr[j] != '\t' && htmlStr[j] != '\n' && htmlStr[j] != '\r' {
				j++
			}
			if j < n && htmlStr[j] == ':' && j > i+1 {
				sc := htmlStr[i+1 : j]
				if em, ok := emotes[sc]; ok {
					title := em.Body
					if title == "" {
						title = sc
					}
					b.WriteString(`<img data-mx-emoticon height="32" src="`)
					b.WriteString(html.EscapeString(string(em.URL)))
					b.WriteString(`" alt=":`)
					b.WriteString(html.EscapeString(sc))
					b.WriteString(`:" title="`)
					b.WriteString(html.EscapeString(title))
					b.WriteString(`"/>`)
					changed = true
					i = j + 1
					continue
				}
			}
		}

		b.WriteByte(htmlStr[i])
		i++
	}
	if !changed {
		return htmlStr, false
	}
	return b.String(), true
}
