// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json"
	"fmt"
	"html"
	"slices"
	"sort"
	"strings"

	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// SendText sends a text/markdown message with optimistic UI insertion.
// BuildTextContent constructs a Matrix m.text message payload, rendering
// Markdown to org.matrix.custom.html when formatted is true (and leaving plain
// messages unformatted if no Markdown syntax was present).
func BuildTextContent(text string, formatted bool) *event.MessageEventContent {
	return BuildTextContentWithEmotes(text, formatted, nil)
}

// BuildTextContentWithEmotes constructs a Matrix m.text message payload,
// rendering Markdown and expanding MSC2545 :shortcode: custom emojis into
// <img data-mx-emoticon .../> tags when formatted is true.
func BuildTextContentWithEmotes(text string, formatted bool, packs []state.CustomEmojiPack) *event.MessageEventContent {
	return BuildTextContentFull(text, formatted, packs, nil)
}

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
