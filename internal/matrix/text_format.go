// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// BuildTextContentFull constructs a Matrix m.text message payload, rendering
// Markdown, expanding MSC2545 :shortcode: custom emojis, and converting
// @user:server mentions into matrix.to HTML pills + m.mentions.user_ids.
func BuildTextContentFull(text string, formatted bool, packs []state.CustomEmojiPack, members []state.Member) *event.MessageEventContent {
	if !formatted {
		return &event.MessageEventContent{
			MsgType: event.MsgText,
			Body:    text,
		}
	}
	emotes := CustomEmojiMap(packs)
	mdInput := text
	var replacements []emotePlaceholder
	if len(emotes) > 0 && strings.Contains(mdInput, ":") {
		var emoteReps []emotePlaceholder
		mdInput, emoteReps = protectCustomEmotesForMarkdown(mdInput, emotes)
		replacements = append(replacements, emoteReps...)
	}
	var mentioned []id.UserID
	if strings.Contains(mdInput, "@") {
		var mentionReps []emotePlaceholder
		mdInput, mentionReps, mentioned = protectUserMentionsForMarkdown(mdInput, members)
		replacements = append(replacements, mentionReps...)
	}
	if strings.Contains(mdInput, "#") && strings.Contains(mdInput, ":") {
		var roomReps []emotePlaceholder
		mdInput, roomReps = protectRoomMentionsForMarkdown(mdInput)
		replacements = append(replacements, roomReps...)
	}
	rendered := format.RenderMarkdown(mdInput, true, false)
	if rendered.MsgType == "" {
		rendered.MsgType = event.MsgText
	}
	rendered.Body = text
	if len(replacements) > 0 {
		if rendered.Format == event.FormatHTML && rendered.FormattedBody != "" {
			rendered.FormattedBody = restoreCustomEmotePlaceholders(rendered.FormattedBody, replacements)
		} else {
			escaped := strings.ReplaceAll(html.EscapeString(mdInput), "\n", "<br/>")
			rendered.Format = event.FormatHTML
			rendered.FormattedBody = restoreCustomEmotePlaceholders(escaped, replacements)
		}
	}
	if len(mentioned) > 0 {
		if rendered.Mentions == nil {
			rendered.Mentions = &event.Mentions{}
		}
		rendered.Mentions.UserIDs = append(rendered.Mentions.UserIDs, mentioned...)
	}
	return &rendered
}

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
	slices.Sort(shortcodes)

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

	slices.SortStableFunc(emojis, func(a, b state.CustomEmoji) int {
		if a.HasOrder != b.HasOrder {
			if a.HasOrder {
				return -1
			}
			return 1
		}
		if a.HasOrder && a.Order != b.Order {
			return cmp.Compare(a.Order, b.Order)
		}
		return strings.Compare(strings.ToLower(a.Shortcode), strings.ToLower(b.Shortcode))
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
		slices.Sort(keys)
		out[rid] = keys
	}
	return out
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
			if q := QualifiedEmojiShortcode(p, em.Shortcode); q != "" {
				if _, exists := out[q]; !exists {
					out[q] = em
				}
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

// ImageSourcePackRef is an MSC4459 image pack reference linking an mxc:// URI
// back to its source room state pack.
type ImageSourcePackRef struct {
	RoomID    id.RoomID `json:"room_id"`
	Via       []string  `json:"via,omitempty"`
	StateKey  string    `json:"state_key"`
	Shortcode string    `json:"shortcode,omitempty"`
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

// SanitizeEmojiShortcode normalizes a user-provided custom emoji shortcode.
func SanitizeEmojiShortcode(raw string) string {
	s := strings.TrimSpace(raw)
	s = strings.Trim(s, ":")
	s = strings.ReplaceAll(s, " ", "_")
	return s
}

func sanitizePackShortcodePrefix(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	prevUnderscore := true
	for _, r := range strings.TrimSpace(raw) {
		switch r {
		case ' ', '\t', '\r', '\n', ':', '`', '<', '>', '_':
			if !prevUnderscore {
				b.WriteByte('_')
				prevUnderscore = true
			}
		default:
			b.WriteRune(r)
			prevUnderscore = false
		}
	}
	return strings.Trim(b.String(), "_")
}

// QualifiedEmojiShortcode prefixes shortcode with the sanitized pack name
// (e.g. pack "suzume" + "11" -> "suzume_11") so identical shortcodes across
// different packs never collide when inserted into messages.
func QualifiedEmojiShortcode(pack state.CustomEmojiPack, shortcode string) string {
	sc := SanitizeEmojiShortcode(shortcode)
	if sc == "" {
		return ""
	}
	prefix := sanitizePackShortcodePrefix(pack.Name)
	if prefix == "" {
		return sc
	}
	if strings.HasPrefix(strings.ToLower(sc), strings.ToLower(prefix)+"_") {
		return sc
	}
	return prefix + "_" + sc
}
