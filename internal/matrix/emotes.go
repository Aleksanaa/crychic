// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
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
