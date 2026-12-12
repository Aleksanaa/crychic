// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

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

// BotCommandErrorKind identifies why a slash command typed for a bot was not
// sent.
type BotCommandErrorKind uint8

const (
	// BotCmdErrArgs means the arguments do not fit the command description.
	BotCmdErrArgs BotCommandErrorKind = iota + 1
	// BotCmdErrAmbiguous means several bots describe the command, so it
	// must name one, as in /command@bot:example.org.
	BotCmdErrAmbiguous
	// BotCmdErrAmbiguousAliases means one bot advertises a shared alias.
	BotCmdErrAmbiguousAliases
)

// BotCommandError reports a slash command that matched a bot command but
// could not be sent. Command is the matched command, or the first of the
// ambiguous ones.
type BotCommandError struct {
	Kind    BotCommandErrorKind
	Command BotCommand
	Bots    []id.UserID
	Err     error
}

func (e *BotCommandError) Error() string {
	switch e.Kind {
	case BotCmdErrAmbiguous:
		return fmt.Sprintf("several bots offer /%s: %v", e.Command.Command, e.Bots)
	case BotCmdErrAmbiguousAliases:
		return fmt.Sprintf("several commands of %s share an alias for /%s", e.Command.Bot, e.Command.Command)
	default:
		return fmt.Sprintf("invalid arguments for /%s: %v", e.Command.Command, e.Err)
	}
}

func (e *BotCommandError) Unwrap() error { return e.Err }

// matchedName chooses a whole command name before parsing its arguments.
func matchedName(cmd BotCommand, input string) (name string, named bool, args string) {
	input = strings.TrimPrefix(input, "/")
	for _, candidate := range append([]string{cmd.Command}, cmd.Aliases...) {
		if candidate == "" || len(candidate) <= len(name) || !strings.HasPrefix(input, candidate) {
			continue
		}
		rest := input[len(candidate):]
		explicit := strings.HasPrefix(rest, cmd.Bot.String())
		if explicit {
			rest = strings.TrimPrefix(rest, cmd.Bot.String())
		}
		if rest == "" || strings.ContainsAny(rest[:1], " \t\n") {
			name, named, args = candidate, explicit, strings.TrimSpace(rest)
		}
	}
	return
}

// resolveBotCommand resolves the longest matching name and its owner.
func resolveBotCommand(cmds []BotCommand, input string, explicitOnly bool) (*event.MessageEventContent, error) {
	input = strings.TrimSpace(input)
	var matches []BotCommand
	var bestName, arguments string
	for _, cmd := range cmds {
		name, named, args := matchedName(cmd, input)
		if name == "" || (explicitOnly && !named) || len(name) < len(bestName) {
			continue
		}
		if len(name) > len(bestName) {
			matches = nil
			bestName, arguments = name, args
		}
		matches = append(matches, cmd)
	}
	if len(matches) == 0 {
		return nil, nil
	}
	// A canonical name takes precedence over aliases of the same bot.
	canonicalBots := make(map[id.UserID]bool)
	for _, cmd := range matches {
		if cmd.Command == bestName {
			canonicalBots[cmd.Bot] = true
		}
	}
	matches = slices.DeleteFunc(matches, func(cmd BotCommand) bool { return cmd.Command != bestName && canonicalBots[cmd.Bot] })
	if len(matches) > 1 {
		bots := make([]id.UserID, 0, len(matches))
		for _, cmd := range matches {
			if !slices.Contains(bots, cmd.Bot) {
				bots = append(bots, cmd.Bot)
			}
		}
		kind := BotCmdErrAmbiguous
		if len(bots) == 1 {
			kind = BotCmdErrAmbiguousAliases
		}
		return nil, &BotCommandError{Kind: kind, Command: matches[0], Bots: bots}
	}
	cmd := matches[0]
	normalized, err := normalizeBotArguments(cmd, arguments)
	if err != nil {
		return nil, &BotCommandError{Kind: BotCmdErrArgs, Command: cmd, Err: err}
	}
	args, err := cmd.ParseArguments(normalized)
	if err != nil {
		return nil, &BotCommandError{Kind: BotCmdErrArgs, Command: cmd, Err: err}
	}
	return &event.MessageEventContent{
		MsgType: event.MsgText, Body: input, Mentions: &event.Mentions{UserIDs: []id.UserID{cmd.Bot}},
		MSC4391BotCommand: &event.MSC4391BotCommandInput{Command: cmd.Command, Arguments: args},
	}, nil
}

func matchBotCommand(cmds []BotCommand, input string) (*event.MessageEventContent, error) {
	return resolveBotCommand(cmds, input, false)
}
