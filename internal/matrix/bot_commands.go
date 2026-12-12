// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json"
	"slices"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"
)

// BotCommand is a command a bot in the room describes with an MSC4391
// command description state event.
type BotCommand struct {
	Bot     id.UserID
	eventID id.EventID
	*cmdschema.EventContent
}

// Description is the command's plain text description, or "" when it has
// none.
func (c BotCommand) Description() string {
	if c.EventContent == nil {
		return ""
	}
	return extensibleText(c.EventContent.Description)
}

func extensibleText(c *event.ExtensibleTextContainer) string {
	if c == nil {
		return ""
	}
	for _, t := range c.Text {
		if t.MimeType == "" || t.MimeType == "text/plain" {
			return t.Body
		}
	}
	return ""
}

// parseBotCommandDescription validates the schema and binds the command to its sender.
func parseBotCommandDescription(sender id.UserID, stateKey string, content json.RawMessage) (*cmdschema.EventContent, bool) {
	if sender == "" || len(content) == 0 {
		return nil, false
	}
	var ec cmdschema.EventContent
	if err := json.Unmarshal(content, &ec); err != nil || !ec.IsValid() {
		return nil, false
	}
	if ec.StateKey(sender) != stateKey {
		return nil, false
	}
	return &ec, true
}

// botCommandCache holds the valid command descriptions of each loaded room,
// keyed by state key.
type botCommandCache map[id.RoomID]map[string]BotCommand

// apply records the current command description event under stateKey,
// dropping the previous one when the new one is invalid or redacted.
func (c botCommandCache) apply(roomID id.RoomID, ev *database.Event) {
	stateKey := *ev.StateKey
	ec, ok := parseBotCommandDescription(ev.Sender, stateKey, ev.Content)
	ok = ok && ev.RedactedBy == ""
	if !ok {
		if room := c[roomID]; room != nil {
			delete(room, stateKey)
			if len(room) == 0 {
				delete(c, roomID)
			}
		}
		return
	}
	if c[roomID] == nil {
		c[roomID] = make(map[string]BotCommand)
	}
	c[roomID][stateKey] = BotCommand{Bot: ev.Sender, eventID: ev.ID, EventContent: ec}
}

func (c botCommandCache) redact(roomID id.RoomID, eventID id.EventID) {
	for key, cmd := range c[roomID] {
		if cmd.eventID == eventID {
			delete(c[roomID], key)
		}
	}
}

// forRoom lists the room's commands whose bot is joined, sorted by
// command then bot. Commands of a bot that left are hidden.
func (c botCommandCache) forRoom(roomID id.RoomID, joined func(id.UserID) bool) []BotCommand {
	room := c[roomID]
	if len(room) == 0 {
		return nil
	}
	out := make([]BotCommand, 0, len(room))
	for _, cmd := range room {
		if joined(cmd.Bot) {
			out = append(out, cmd)
		}
	}
	slices.SortFunc(out, func(a, b BotCommand) int {
		return cmp.Or(cmp.Compare(a.Command, b.Command), cmp.Compare(a.Bot, b.Bot))
	})
	return out
}

// BotCommands lists the commands that joined bots describe in roomID. Only
// rooms that are loaded have their commands known.
func (s *Service) BotCommands(roomID id.RoomID) []BotCommand {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	members := s.memberNames[roomID]
	return s.botCommands.forRoom(roomID, func(bot id.UserID) bool {
		return members[bot].Membership == string(event.MembershipJoin)
	})
}
