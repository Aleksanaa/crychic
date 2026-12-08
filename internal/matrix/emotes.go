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
	"maunium.net/go/mautrix"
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
		Info  struct {
			MimeType string `json:"mimetype"`
			Width    int    `json:"w"`
			Height   int    `json:"h"`
			Size     int64  `json:"size"`
		} `json:"info"`
		Order *int `json:"fi.mau.msc4389.order"`
	} `json:"images"`
}

type rawImagePackRooms struct {
	Rooms map[id.RoomID]map[string]json.RawMessage `json:"rooms"`
}

// ParseImagePack parses a Matrix MSC2545 image pack JSON payload into a
// CustomEmojiPack containing its emoticon entries. Returns nil if the payload
// is invalid or contains no usable custom emojis.
func ParseImagePack(raw json.RawMessage, packID, fallbackName string) *state.CustomEmojiPack {
	return ParseImagePackForUsage(raw, packID, fallbackName, "emoticon")
}

// ParseStickerPack parses a Matrix MSC2545 image pack JSON payload into a
// CustomEmojiPack containing its sticker entries.
func ParseStickerPack(raw json.RawMessage, packID, fallbackName string) *state.CustomEmojiPack {
	return ParseImagePackForUsage(raw, packID, fallbackName, "sticker")
}

// ParseImagePackForUsage parses an MSC2545 image pack JSON payload filtered to
// entries matching usage ("emoticon" or "sticker").
func ParseImagePackForUsage(raw json.RawMessage, packID, fallbackName, usage string) *state.CustomEmojiPack {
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

	defaultMatches := usage == "" || len(parsed.Pack.Usage) == 0 || slices.Contains(parsed.Pack.Usage, usage)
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
		matches := defaultMatches
		if usage != "" && len(img.Usage) > 0 {
			matches = slices.Contains(img.Usage, usage)
		}
		if !matches {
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
			MIME:      img.Info.MimeType,
			Width:     img.Info.Width,
			Height:    img.Info.Height,
			Size:      img.Info.Size,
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
		if usage == "sticker" {
			name = "Stickers"
		} else {
			name = "Custom Emojis"
		}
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

// GetCustomEmojiPacks returns the available MSC2545 inline custom emoji packs
// for the current user and room: personal account pack, current room packs,
// and globally watched room packs.
func (s *Service) GetCustomEmojiPacks(ctx context.Context, roomID id.RoomID) []state.CustomEmojiPack {
	return s.getImagePacksForUsage(ctx, roomID, "emoticon")
}

// GetStickerPacks returns the available MSC2545 sticker packs for the current
// user and room: personal account pack, current room packs, and globally
// watched room packs.
func (s *Service) GetStickerPacks(ctx context.Context, roomID id.RoomID) []state.CustomEmojiPack {
	return s.getImagePacksForUsage(ctx, roomID, "sticker")
}

func (s *Service) getImagePacksForUsage(ctx context.Context, roomID id.RoomID, usage string) []state.CustomEmojiPack {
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
		pack := ParseImagePackForUsage(content, "room:"+dedupKey, fallback, usage)
		if pack == nil {
			return
		}
		pack.RoomID = rid
		pack.StateKey = stateKey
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
			if pack := ParseImagePackForUsage(ad.Content, "user", "Personal", usage); pack != nil {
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

// ImageSourcePackRef is an MSC4459 image pack reference linking an mxc:// URI
// back to its source room state pack.
type ImageSourcePackRef struct {
	RoomID    id.RoomID `json:"room_id"`
	Via       []string  `json:"via,omitempty"`
	StateKey  string    `json:"state_key"`
	Shortcode string    `json:"shortcode,omitempty"`
}

// ReactionSender identifies a user who reacted with a given key on a message.
type ReactionSender struct {
	UserID      id.UserID
	DisplayName string
	Abbr        string
	AvatarMXC   id.ContentURIString
	ColorIndex  int
}

// ReactionDetails summarizes who reacted with a key on a message and any
// discovered MSC4459 / local image pack metadata for custom mxc:// reactions.
type ReactionDetails struct {
	Key        string
	Senders    []ReactionSender
	SourcePack *ImageSourcePackRef
	InPersonal bool
	Subscribed bool
}

// ParseImageSourcePack extracts an MSC4459 source pack reference for mxc from
// an event's JSON content (checking both stable m.image_source_packs and
// unstable com.beeper.msc4459.image_source_packs).
func ParseImageSourcePack(raw json.RawMessage, mxc string) *ImageSourcePackRef {
	if len(raw) == 0 || mxc == "" {
		return nil
	}
	var payload struct {
		Stable   map[string]ImageSourcePackRef `json:"m.image_source_packs"`
		Unstable map[string]ImageSourcePackRef `json:"com.beeper.msc4459.image_source_packs"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	if ref, ok := payload.Stable[mxc]; ok && ref.RoomID != "" {
		cp := ref
		return &cp
	}
	if ref, ok := payload.Unstable[mxc]; ok && ref.RoomID != "" {
		cp := ref
		return &cp
	}
	return nil
}

// findCustomEmojiSourcePack searches locally known room packs for mxc and
// returns an MSC4459 reference if found.
func (s *Service) findCustomEmojiSourcePack(ctx context.Context, roomID id.RoomID, mxc id.ContentURIString) *ImageSourcePackRef {
	if s == nil || !strings.HasPrefix(string(mxc), "mxc://") {
		return nil
	}
	packs := s.GetCustomEmojiPacks(ctx, roomID)
	for _, p := range packs {
		if p.RoomID == "" {
			continue
		}
		for _, em := range p.Emojis {
			if em.URL == mxc {
				return &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}
	return nil
}

// GetReactionDetails returns the users who reacted with key on (roomID, eventID)
// plus MSC4459 / local image pack status for custom mxc:// reactions.
func (s *Service) GetReactionDetails(ctx context.Context, roomID id.RoomID, eventID id.EventID, key string) ReactionDetails {
	out := ReactionDetails{Key: key}
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" || eventID == "" || key == "" {
		return out
	}

	evts, err := s.client.DB.Event.GetRelatedEvents(ctx, roomID, eventID, event.RelAnnotation, event.EventReaction.Type)
	if err != nil {
		return out
	}

	isCustom := strings.HasPrefix(key, "mxc://")
	seen := make(map[id.UserID]struct{})
	for _, ev := range evts {
		if ev == nil || ev.RedactedBy != "" || ev.Sender == "" {
			continue
		}
		raw := ev.Content
		if len(ev.Decrypted) > 0 {
			raw = ev.Decrypted
		}
		var rc struct {
			RelatesTo struct {
				Key string `json:"key"`
			} `json:"m.relates_to"`
		}
		if json.Unmarshal(raw, &rc) != nil || rc.RelatesTo.Key != key {
			continue
		}
		if isCustom && out.SourcePack == nil {
			if ref := ParseImageSourcePack(raw, key); ref != nil {
				out.SourcePack = ref
			}
		}
		if _, dup := seen[ev.Sender]; dup {
			continue
		}
		seen[ev.Sender] = struct{}{}
		ud := s.GetUserDetails(ctx, ev.Sender, roomID)
		sender := ReactionSender{
			UserID:      ev.Sender,
			DisplayName: string(ev.Sender),
			Abbr:        state.AbbrFor(string(ev.Sender)),
			ColorIndex:  state.ColorIndexFor(string(ev.Sender)),
		}
		if ud != nil {
			sender.DisplayName = ud.DisplayName
			sender.Abbr = ud.Abbr
			sender.AvatarMXC = ud.AvatarMXC
			sender.ColorIndex = ud.ColorIndex
		}
		out.Senders = append(out.Senders, sender)
	}

	if !isCustom {
		return out
	}

	mxc := id.ContentURIString(key)
	packs := s.GetCustomEmojiPacks(ctx, roomID)
	for _, p := range packs {
		for _, em := range p.Emojis {
			if em.URL != mxc {
				continue
			}
			if p.ID == "user" {
				out.InPersonal = true
			}
			if p.RoomID != "" && out.SourcePack == nil {
				out.SourcePack = &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}

	if out.SourcePack != nil && s.client.Account != nil && s.client.Account.UserID != "" {
		uid := s.client.Account.UserID
		for _, evType := range []event.Type{accountDataImagePackRooms, accountDataEmoteRooms} {
			if ad, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, evType); ad != nil && len(ad.Content) > 0 {
				watched := ParseImagePackRooms(ad.Content)
				if keys, ok := watched[out.SourcePack.RoomID]; ok && slices.Contains(keys, out.SourcePack.StateKey) {
					out.Subscribed = true
					break
				}
			}
		}
	}

	return out
}

// GetStickerEventDetails inspects a received m.sticker event to find any
// MSC4459 or local room pack source and whether the sticker is already saved
// in the user's personal pack or subscribed globally.
func (s *Service) GetStickerEventDetails(ctx context.Context, roomID id.RoomID, eventID id.EventID, mxc id.ContentURIString) ReactionDetails {
	out := ReactionDetails{Key: string(mxc)}
	if s == nil || s.client == nil || s.client.DB == nil || !strings.HasPrefix(string(mxc), "mxc://") {
		return out
	}
	if roomID != "" && eventID != "" {
		if ev, err := s.client.DB.Event.GetByID(ctx, roomID, eventID); err == nil && ev != nil {
			raw := ev.Content
			if len(ev.Decrypted) > 0 {
				raw = ev.Decrypted
			}
			if ref := ParseImageSourcePack(raw, string(mxc)); ref != nil {
				out.SourcePack = ref
			}
		}
	}

	packs := s.GetStickerPacks(ctx, roomID)
	for _, p := range packs {
		for _, em := range p.Emojis {
			if em.URL != mxc {
				continue
			}
			if p.ID == "user" {
				out.InPersonal = true
			}
			if p.RoomID != "" && out.SourcePack == nil {
				out.SourcePack = &ImageSourcePackRef{
					RoomID:    p.RoomID,
					StateKey:  p.StateKey,
					Shortcode: em.Shortcode,
				}
			}
		}
	}

	if out.SourcePack != nil && s.client.Account != nil && s.client.Account.UserID != "" {
		uid := s.client.Account.UserID
		for _, evType := range []event.Type{accountDataImagePackRooms, accountDataEmoteRooms} {
			if ad, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, evType); ad != nil && len(ad.Content) > 0 {
				watched := ParseImagePackRooms(ad.Content)
				if keys, ok := watched[out.SourcePack.RoomID]; ok && slices.Contains(keys, out.SourcePack.StateKey) {
					out.Subscribed = true
					break
				}
			}
		}
	}

	return out
}

// SanitizeEmojiShortcode normalizes a user-provided custom emoji shortcode.
func SanitizeEmojiShortcode(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, ":")
	s = strings.ReplaceAll(s, " ", "_")
	return s
}

// SaveEmojiToPersonalPack adds mxc under shortcode to the user's personal
// MSC2545 image pack (im.ponies.user_emotes, and m.image_pack if present).
func (s *Service) SaveEmojiToPersonalPack(ctx context.Context, shortcode string, mxc id.ContentURIString) error {
	return s.saveImageToPersonalPack(ctx, shortcode, mxc, []string{"emoticon"}, nil)
}

// SaveStickerToPersonalPack adds mxc under shortcode with usage=["sticker"] to
// the user's personal MSC2545 image pack.
func (s *Service) SaveStickerToPersonalPack(ctx context.Context, shortcode string, mxc id.ContentURIString, info map[string]any) error {
	return s.saveImageToPersonalPack(ctx, shortcode, mxc, []string{"sticker"}, info)
}

func (s *Service) saveImageToPersonalPack(ctx context.Context, shortcode string, mxc id.ContentURIString, usage []string, info map[string]any) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.DB == nil {
		return fmt.Errorf("client unavailable")
	}
	sc := SanitizeEmojiShortcode(shortcode)
	if sc == "" {
		return fmt.Errorf("shortcode cannot be empty")
	}
	if !strings.HasPrefix(string(mxc), "mxc://") {
		return fmt.Errorf("invalid image URL")
	}
	uid := s.client.Account.UserID

	updatePack := func(evType event.Type, existing json.RawMessage) error {
		doc := make(map[string]any)
		if len(existing) > 0 {
			_ = json.Unmarshal(existing, &doc)
		}
		images, _ := doc["images"].(map[string]any)
		if images == nil {
			images = make(map[string]any)
		}
		entry := map[string]any{
			"url":   string(mxc),
			"body":  sc,
			"usage": usage,
		}
		if len(info) > 0 {
			entry["info"] = info
		}
		images[sc] = entry
		doc["images"] = images
		if _, hasPack := doc["pack"]; !hasPack {
			doc["pack"] = map[string]any{
				"display_name": "Personal",
			}
		}
		return s.client.Client.SetAccountData(ctx, evType.Type, doc)
	}

	adStable, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataImagePack)
	adLegacy, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataUserEmotes)

	var legacyRaw json.RawMessage
	if adLegacy != nil && len(adLegacy.Content) > 0 {
		legacyRaw = adLegacy.Content
	} else if adStable != nil && len(adStable.Content) > 0 {
		legacyRaw = adStable.Content
	}
	if err := updatePack(accountDataUserEmotes, legacyRaw); err != nil {
		return err
	}
	if adStable != nil && len(adStable.Content) > 0 {
		_ = updatePack(accountDataImagePack, adStable.Content)
	}
	return nil
}

// SubscribeToRoomPack joins ref.RoomID if needed and adds (ref.RoomID, ref.StateKey)
// to the user's globally enabled image pack rooms account data.
func (s *Service) SubscribeToRoomPack(ctx context.Context, ref ImageSourcePackRef) error {
	if s == nil || s.client == nil || s.client.Client == nil || s.client.DB == nil {
		return fmt.Errorf("client unavailable")
	}
	if ref.RoomID == "" {
		return fmt.Errorf("missing pack room ID")
	}
	uid := s.client.Account.UserID

	// Join the pack room first if not already joined.
	var joined bool
	s.store.WithRLock(func(st *state.Store) {
		_, joined = st.Rooms[ref.RoomID]
	})
	if !joined {
		req := &mautrix.ReqJoinRoom{Via: ref.Via}
		if _, err := s.client.Client.JoinRoom(ctx, string(ref.RoomID), req); err != nil {
			return fmt.Errorf("join pack room: %w", err)
		}
	}

	updateRooms := func(evType event.Type, existing json.RawMessage) error {
		doc := make(map[string]any)
		if len(existing) > 0 {
			_ = json.Unmarshal(existing, &doc)
		}
		rooms, _ := doc["rooms"].(map[string]any)
		if rooms == nil {
			rooms = make(map[string]any)
		}
		roomPacks, _ := rooms[string(ref.RoomID)].(map[string]any)
		if roomPacks == nil {
			roomPacks = make(map[string]any)
		}
		roomPacks[ref.StateKey] = map[string]any{}
		rooms[string(ref.RoomID)] = roomPacks
		doc["rooms"] = rooms
		return s.client.Client.SetAccountData(ctx, evType.Type, doc)
	}

	adStable, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataImagePackRooms)
	adLegacy, _ := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataEmoteRooms)

	var legacyRaw json.RawMessage
	if adLegacy != nil && len(adLegacy.Content) > 0 {
		legacyRaw = adLegacy.Content
	} else if adStable != nil && len(adStable.Content) > 0 {
		legacyRaw = adStable.Content
	}
	if err := updateRooms(accountDataEmoteRooms, legacyRaw); err != nil {
		return err
	}
	if adStable != nil && len(adStable.Content) > 0 {
		_ = updateRooms(accountDataImagePackRooms, adStable.Content)
	}
	return nil
}

// RoomEmotePackStatus describes an MSC2545 pack published in a room and whether
// it is currently watched globally by the user.
type RoomEmotePackStatus struct {
	StateKey  string
	Name      string
	AvatarMXC id.ContentURIString
	Count     int
	Watched   bool
}

// GetRoomEmotePacks returns the MSC2545 image packs published in roomID along
// with whether each pack is currently watched globally.
func (s *Service) GetRoomEmotePacks(ctx context.Context, roomID id.RoomID) []RoomEmotePackStatus {
	if s == nil || s.client == nil || s.client.DB == nil || roomID == "" || s.client.Account == nil {
		return nil
	}
	uid := s.client.Account.UserID
	watched := make(map[string]bool)
	for _, evType := range []event.Type{accountDataImagePackRooms, accountDataEmoteRooms} {
		if ad, err := s.client.DB.AccountData.GetGlobal(ctx, uid, evType); err == nil && ad != nil && len(ad.Content) > 0 {
			for rid, keys := range ParseImagePackRooms(ad.Content) {
				if rid == roomID {
					for _, k := range keys {
						watched[k] = true
					}
				}
			}
		}
	}

	evts, err := s.client.DB.CurrentState.GetAllExceptMembers(ctx, roomID)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []RoomEmotePackStatus
	for _, evt := range evts {
		if evt == nil || (evt.Type != stateImagePack.Type && evt.Type != stateRoomEmotes.Type) {
			continue
		}
		stateKey := ""
		if evt.StateKey != nil {
			stateKey = *evt.StateKey
		}
		if seen[stateKey] {
			continue
		}
		seen[stateKey] = true
		p := ParseImagePackForUsage(evt.Content, "room:"+string(roomID)+":"+stateKey, "", "")
		if p == nil || len(p.Emojis) == 0 {
			continue
		}
		name := p.Name
		if name == "" {
			if stateKey != "" {
				name = stateKey
			} else {
				name = "Room Emoji Pack"
			}
		}
		out = append(out, RoomEmotePackStatus{
			StateKey:  stateKey,
			Name:      name,
			AvatarMXC: p.AvatarMXC,
			Count:     len(p.Emojis),
			Watched:   watched[stateKey],
		})
	}
	return out
}

// SetRoomPackWatched enables or disables global watching of (roomID, stateKey)
// in m.image_pack.rooms and im.ponies.emote_rooms account data.
func (s *Service) SetRoomPackWatched(ctx context.Context, roomID id.RoomID, stateKey string, watched bool) error {
	if watched {
		return s.SubscribeToRoomPack(ctx, ImageSourcePackRef{RoomID: roomID, StateKey: stateKey})
	}
	if s == nil || s.client == nil || s.client.Client == nil || s.client.DB == nil || s.client.Account == nil {
		return fmt.Errorf("client unavailable")
	}
	uid := s.client.Account.UserID
	removeFrom := func(evType event.Type, existing json.RawMessage) error {
		doc := make(map[string]any)
		if len(existing) > 0 {
			_ = json.Unmarshal(existing, &doc)
		}
		rooms, _ := doc["rooms"].(map[string]any)
		if rooms == nil {
			return nil
		}
		if roomPacks, ok := rooms[string(roomID)].(map[string]any); ok {
			delete(roomPacks, stateKey)
			if len(roomPacks) == 0 {
				delete(rooms, string(roomID))
			} else {
				rooms[string(roomID)] = roomPacks
			}
			doc["rooms"] = rooms
			return s.client.Client.SetAccountData(ctx, evType.Type, doc)
		}
		return nil
	}
	if adLegacy, err := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataEmoteRooms); err == nil && adLegacy != nil && len(adLegacy.Content) > 0 {
		if err := removeFrom(accountDataEmoteRooms, adLegacy.Content); err != nil {
			return fmt.Errorf("update im.ponies.emote_rooms: %w", err)
		}
	}
	if adStable, err := s.client.DB.AccountData.GetGlobal(ctx, uid, accountDataImagePackRooms); err == nil && adStable != nil && len(adStable.Content) > 0 {
		if err := removeFrom(accountDataImagePackRooms, adStable.Content); err != nil {
			return fmt.Errorf("update m.image_pack.rooms: %w", err)
		}
	}
	return nil
}
