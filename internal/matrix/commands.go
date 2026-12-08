// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// SlashCommand describes a supported composer slash command for autocomplete
// and execution.
type SlashCommand struct {
	Name        string // without leading slash, e.g. "me"
	Usage       string // optional argument hint, e.g. "<action>"
	Description string
	TakesArgs   bool
}

// SlashCommands is the ordered catalog of supported slash commands.
var SlashCommands = []SlashCommand{
	{Name: "me", Usage: "<action>", Description: "Send an action message", TakesArgs: true},
	{Name: "notice", Usage: "<message>", Description: "Send a notice message", TakesArgs: true},
	{Name: "plain", Usage: "<message>", Description: "Send an unformatted plain-text message", TakesArgs: true},
	{Name: "html", Usage: "<html>", Description: "Send a message written in HTML", TakesArgs: true},
	{Name: "rawmsg", Usage: "<json>", Description: "Send a message from raw JSON content", TakesArgs: true},
	{Name: "shrug", Usage: "[message]", Description: `Send a message ending with ¯\_(ツ)_/¯`, TakesArgs: true},
	{Name: "tableflip", Usage: "[message]", Description: "Send a message ending with (╯°□°)╯︵ ┻━┻", TakesArgs: true},
	{Name: "unflip", Usage: "[message]", Description: "Send a message ending with ┬─┬ノ( º _ ºノ)", TakesArgs: true},
	{Name: "join", Usage: "<room>", Description: "Join a room by #alias:server or !room_id", TakesArgs: true},
	{Name: "leave", Usage: "", Description: "Leave the current room", TakesArgs: false},
	{Name: "invite", Usage: "<@user:server>", Description: "Invite a user to this room", TakesArgs: true},
	{Name: "kick", Usage: "<@user:server> [reason]", Description: "Kick a user from this room", TakesArgs: true},
	{Name: "ban", Usage: "<@user:server> [reason]", Description: "Ban a user from this room", TakesArgs: true},
	{Name: "unban", Usage: "<@user:server>", Description: "Unban a user from this room", TakesArgs: true},
	{Name: "topic", Usage: "<text>", Description: "Set this room's topic", TakesArgs: true},
	{Name: "roomname", Usage: "<name>", Description: "Set this room's name", TakesArgs: true},
	{Name: "nick", Usage: "<name>", Description: "Change your global display name", TakesArgs: true},
	{Name: "myroomnick", Usage: "<name>", Description: "Change your display name in this room", TakesArgs: true},
	{Name: "discardsession", Usage: "", Description: "Reset outbound encryption session for this room", TakesArgs: false},
}

// FilterSlashCommands returns slash commands matching query (prefix matches first,
// then substring matches on name or description).
func FilterSlashCommands(query string) []SlashCommand {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		out := make([]SlashCommand, len(SlashCommands))
		copy(out, SlashCommands)
		return out
	}
	var prefix, other []SlashCommand
	for _, cmd := range SlashCommands {
		name := strings.ToLower(cmd.Name)
		if strings.HasPrefix(name, q) {
			prefix = append(prefix, cmd)
		} else if strings.Contains(name, q) || strings.Contains(strings.ToLower(cmd.Description), q) {
			other = append(other, cmd)
		}
	}
	return append(prefix, other...)
}

// ParseSlashCommand splits a leading-slash message into (name, args, isCommand).
// Messages starting with "//" are escaped literal text and return isCommand=false.
func ParseSlashCommand(text string) (name, args string, isCommand bool) {
	trimmed := strings.TrimSpace(text)
	if !strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, "//") {
		return "", "", false
	}
	rest := trimmed[1:]
	if rest == "" {
		return "", "", false
	}
	if idx := strings.IndexAny(rest, " \t\n"); idx >= 0 {
		return strings.ToLower(rest[:idx]), strings.TrimSpace(rest[idx+1:]), true
	}
	return strings.ToLower(rest), "", true
}

// CommandResult describes the outcome of executing a slash command.
type CommandResult struct {
	Handled    bool
	Feedback   string
	JoinedRoom id.RoomID
	LeftRoom   bool
}

// BuildHTMLContent builds a text message whose formatted body is html as
// written, with the plain-text body and mentions derived from it.
func BuildHTMLContent(html string) *event.MessageEventContent {
	body, mentions := format.HTMLToMarkdownFull(nil, html)
	if strings.TrimSpace(body) == "" {
		body = html
	}
	return &event.MessageEventContent{
		MsgType:       event.MsgText,
		Body:          body,
		Format:        event.FormatHTML,
		FormattedBody: html,
		Mentions:      mentions,
	}
}

// ParseRawMessageContent validates that args is a JSON object and returns it
// unchanged for use as m.room.message content.
func ParseRawMessageContent(args string) (json.RawMessage, error) {
	if strings.TrimSpace(args) == "" {
		return nil, errors.New("usage: /rawmsg <json>")
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &obj); err != nil {
		return nil, fmt.Errorf("/rawmsg expects a JSON object: %w", err)
	}
	if obj == nil {
		return nil, errors.New("/rawmsg expects a JSON object")
	}
	return json.RawMessage(args), nil
}

func splitFirstArg(args string) (first, rest string) {
	args = strings.TrimSpace(args)
	if args == "" {
		return "", ""
	}
	if idx := strings.IndexAny(args, " \t"); idx >= 0 {
		return strings.TrimSpace(args[:idx]), strings.TrimSpace(args[idx+1:])
	}
	return args, ""
}

// ExecuteSlashCommand runs a Matrix slash command if text starts with a single "/".
// Returns Handled=false when text is a regular message (or escaped with "//").
func (s *Service) ExecuteSlashCommand(ctx context.Context, roomID id.RoomID, text string, replyTo *state.ReplyRef) (CommandResult, error) {
	name, args, isCmd := ParseSlashCommand(text)
	if !isCmd {
		return CommandResult{Handled: false}, nil
	}
	if s == nil || s.client == nil || s.client.Client == nil {
		return CommandResult{Handled: true}, errors.New("client unavailable")
	}

	var relatesTo *event.RelatesTo
	if replyTo != nil && replyTo.EventID != "" {
		relatesTo = &event.RelatesTo{InReplyTo: &event.InReplyTo{EventID: replyTo.EventID}}
	}
	sendContent := func(content *event.MessageEventContent) (CommandResult, error) {
		evt, err := s.client.SendMessage(ctx, roomID, content, nil, "", relatesTo, nil, nil)
		if err != nil {
			return CommandResult{Handled: true}, err
		}
		if evt != nil {
			s.ingestSingleEvent(roomID, evt)
			s.notify()
		}
		return CommandResult{Handled: true}, nil
	}
	sendCustomMsg := func(msgType event.MessageType, body string, formatted bool) (CommandResult, error) {
		body = strings.TrimSpace(body)
		if body == "" {
			return CommandResult{Handled: true}, fmt.Errorf("usage: /%s <message>", name)
		}
		var packs []state.CustomEmojiPack
		if formatted && strings.Contains(body, ":") {
			packs = s.GetCustomEmojiPacks(ctx, roomID)
		}
		var members []state.Member
		if formatted && strings.Contains(body, "@") {
			members = s.roomMembersSnapshot(roomID)
		}
		content := BuildTextContentFull(body, formatted, packs, members)
		content.MsgType = msgType
		return sendContent(content)
	}

	switch name {
	case "me":
		return sendCustomMsg(event.MsgEmote, args, true)
	case "notice":
		return sendCustomMsg(event.MsgNotice, args, true)
	case "plain":
		return sendCustomMsg(event.MsgText, args, false)
	case "html":
		if args == "" {
			return CommandResult{Handled: true}, errors.New("usage: /html <html>")
		}
		return sendContent(BuildHTMLContent(args))
	case "rawmsg":
		content, err := ParseRawMessageContent(args)
		if err != nil {
			return CommandResult{Handled: true}, err
		}
		evt, err := s.client.Send(ctx, roomID, event.EventMessage, content, false, false)
		if err != nil {
			return CommandResult{Handled: true}, err
		}
		if evt != nil {
			s.ingestSingleEvent(roomID, evt)
			s.notify()
		}
		return CommandResult{Handled: true}, nil
	case "shrug":
		const shrug = `¯\_(ツ)_/¯`
		if args != "" {
			return sendCustomMsg(event.MsgText, args+" "+shrug, false)
		}
		return sendCustomMsg(event.MsgText, shrug, false)
	case "tableflip":
		const flip = `(╯°□°)╯︵ ┻━┻`
		if args != "" {
			return sendCustomMsg(event.MsgText, args+" "+flip, false)
		}
		return sendCustomMsg(event.MsgText, flip, false)
	case "unflip":
		const unflip = `┬─┬ノ( º _ ºノ)`
		if args != "" {
			return sendCustomMsg(event.MsgText, args+" "+unflip, false)
		}
		return sendCustomMsg(event.MsgText, unflip, false)
	case "join":
		target, _ := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, errors.New("usage: /join <room>")
		}
		rid, err := s.JoinRoom(ctx, target)
		if err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Joined " + target, JoinedRoom: rid}, nil
	case "leave":
		if roomID == "" {
			return CommandResult{Handled: true}, errors.New("no room selected")
		}
		if err := s.LeaveRoom(ctx, roomID); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Left room", LeftRoom: true}, nil
	case "invite":
		target, _ := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, errors.New("usage: /invite <@user:server>")
		}
		if _, err := s.client.Client.InviteUser(ctx, roomID, &mautrix.ReqInviteUser{UserID: id.UserID(target)}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Invited " + target}, nil
	case "kick":
		target, reason := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, errors.New("usage: /kick <@user:server> [reason]")
		}
		if _, err := s.client.Client.KickUser(ctx, roomID, &mautrix.ReqKickUser{UserID: id.UserID(target), Reason: reason}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Kicked " + target}, nil
	case "ban":
		target, reason := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, errors.New("usage: /ban <@user:server> [reason]")
		}
		if _, err := s.client.Client.BanUser(ctx, roomID, &mautrix.ReqBanUser{UserID: id.UserID(target), Reason: reason}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Banned " + target}, nil
	case "unban":
		target, _ := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, errors.New("usage: /unban <@user:server>")
		}
		if _, err := s.client.Client.UnbanUser(ctx, roomID, &mautrix.ReqUnbanUser{UserID: id.UserID(target)}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Unbanned " + target}, nil
	case "topic":
		if _, err := s.client.SetState(ctx, roomID, event.StateTopic, "", &event.TopicEventContent{Topic: args}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Room topic updated"}, nil
	case "roomname":
		if args == "" {
			return CommandResult{Handled: true}, errors.New("usage: /roomname <name>")
		}
		if _, err := s.client.SetState(ctx, roomID, event.StateRoomName, "", &event.RoomNameEventContent{Name: args}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Room name updated"}, nil
	case "nick":
		if args == "" {
			return CommandResult{Handled: true}, errors.New("usage: /nick <name>")
		}
		if err := s.client.Client.SetDisplayName(ctx, args); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Display name updated"}, nil
	case "myroomnick":
		if args == "" {
			return CommandResult{Handled: true}, errors.New("usage: /myroomnick <name>")
		}
		self := s.selfUserID()
		var member event.MemberEventContent
		if s.client.ClientStore != nil {
			if existing, err := s.client.ClientStore.GetMember(ctx, roomID, self); err == nil && existing != nil {
				member = *existing
			}
		}
		if member.Membership == "" {
			member.Membership = event.MembershipJoin
		}
		member.Displayname = args
		if _, err := s.client.SetState(ctx, roomID, event.StateMember, string(self), &member); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Room display name updated"}, nil
	case "discardsession":
		if s.client.CryptoStore == nil {
			return CommandResult{Handled: true}, errors.New("encryption store unavailable")
		}
		if err := s.client.CryptoStore.RemoveOutboundGroupSession(ctx, roomID); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, Feedback: "Outbound encryption session reset"}, nil
	default:
		return CommandResult{Handled: true}, fmt.Errorf("unknown command /%s (use // to send a literal slash)", name)
	}
}
