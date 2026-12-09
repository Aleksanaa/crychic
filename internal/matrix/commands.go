// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"encoding/json"
	"strings"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/format"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// SlashCommand describes a supported composer slash command for autocomplete
// and execution. Usage and descriptions are localized in the UI layer by Name.
type SlashCommand struct {
	Name      string // without leading slash, e.g. "me"
	TakesArgs bool
}

// SlashCommands is the ordered catalog of supported slash commands.
var SlashCommands = []SlashCommand{
	{Name: "me", TakesArgs: true},
	{Name: "notice", TakesArgs: true},
	{Name: "plain", TakesArgs: true},
	{Name: "html", TakesArgs: true},
	{Name: "rawmsg", TakesArgs: true},
	{Name: "shrug", TakesArgs: true},
	{Name: "tableflip", TakesArgs: true},
	{Name: "unflip", TakesArgs: true},
	{Name: "join", TakesArgs: true},
	{Name: "leave", TakesArgs: false},
	{Name: "invite", TakesArgs: true},
	{Name: "kick", TakesArgs: true},
	{Name: "ban", TakesArgs: true},
	{Name: "unban", TakesArgs: true},
	{Name: "topic", TakesArgs: true},
	{Name: "roomname", TakesArgs: true},
	{Name: "nick", TakesArgs: true},
	{Name: "myroomnick", TakesArgs: true},
	{Name: "discardsession", TakesArgs: false},
}

// FilterSlashCommands returns slash commands matching query (prefix matches on
// Name first, then substring matches on Name).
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
		} else if strings.Contains(name, q) {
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

// CommandFeedbackKind identifies the localized toast shown after a slash command succeeds.
type CommandFeedbackKind uint8

const (
	CmdFeedbackNone CommandFeedbackKind = iota
	CmdFeedbackJoined
	CmdFeedbackLeft
	CmdFeedbackInvited
	CmdFeedbackKicked
	CmdFeedbackBanned
	CmdFeedbackUnbanned
	CmdFeedbackTopicUpdated
	CmdFeedbackRoomNameUpdated
	CmdFeedbackDisplayNameUpdated
	CmdFeedbackRoomDisplayNameUpdated
	CmdFeedbackOutboundSessionReset
)

// CommandResult describes the outcome of executing a slash command.
type CommandResult struct {
	Handled        bool
	FeedbackKind   CommandFeedbackKind
	FeedbackTarget string
	JoinedRoom     id.RoomID
	LeftRoom       bool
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
		return nil, &CommandError{Kind: CmdErrUsage, Cmd: "rawmsg"}
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args), &obj); err != nil {
		return nil, &CommandError{Kind: CmdErrRawMsgJSON, Cmd: "rawmsg", Err: err}
	}
	if obj == nil {
		return nil, &CommandError{Kind: CmdErrRawMsgJSON, Cmd: "rawmsg"}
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
		return CommandResult{Handled: true}, ErrClientUnavailable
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
			if pos, ok := s.upsertSingleEvent(roomID, evt); ok {
				s.SaveReadPositionAsync(roomID, pos)
			}
			s.notify()
		}
		return CommandResult{Handled: true}, nil
	}
	sendCustomMsg := func(msgType event.MessageType, body string, formatted bool) (CommandResult, error) {
		body = strings.TrimSpace(body)
		if body == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: name}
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
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "html"}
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
			if pos, ok := s.upsertSingleEvent(roomID, evt); ok {
				s.SaveReadPositionAsync(roomID, pos)
			}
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
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "join"}
		}
		rid, err := s.JoinRoom(ctx, target, nil)
		if err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackJoined, FeedbackTarget: target, JoinedRoom: rid}, nil
	case "leave":
		if roomID == "" {
			return CommandResult{Handled: true}, ErrNoRoomSelected
		}
		if err := s.LeaveRoom(ctx, roomID); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackLeft, LeftRoom: true}, nil
	case "invite":
		target, _ := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "invite"}
		}
		if _, err := s.client.Client.InviteUser(ctx, roomID, &mautrix.ReqInviteUser{UserID: id.UserID(target)}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackInvited, FeedbackTarget: target}, nil
	case "kick":
		target, reason := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "kick"}
		}
		if _, err := s.client.Client.KickUser(ctx, roomID, &mautrix.ReqKickUser{UserID: id.UserID(target), Reason: reason}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackKicked, FeedbackTarget: target}, nil
	case "ban":
		target, reason := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "ban"}
		}
		if _, err := s.client.Client.BanUser(ctx, roomID, &mautrix.ReqBanUser{UserID: id.UserID(target), Reason: reason}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackBanned, FeedbackTarget: target}, nil
	case "unban":
		target, _ := splitFirstArg(args)
		if target == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "unban"}
		}
		if _, err := s.client.Client.UnbanUser(ctx, roomID, &mautrix.ReqUnbanUser{UserID: id.UserID(target)}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackUnbanned, FeedbackTarget: target}, nil
	case "topic":
		if _, err := s.client.SetState(ctx, roomID, event.StateTopic, "", &event.TopicEventContent{Topic: args}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackTopicUpdated}, nil
	case "roomname":
		if args == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "roomname"}
		}
		if _, err := s.client.SetState(ctx, roomID, event.StateRoomName, "", &event.RoomNameEventContent{Name: args}); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackRoomNameUpdated}, nil
	case "nick":
		if args == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "nick"}
		}
		if err := s.client.Client.SetDisplayName(ctx, args); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackDisplayNameUpdated}, nil
	case "myroomnick":
		if args == "" {
			return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUsage, Cmd: "myroomnick"}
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
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackRoomDisplayNameUpdated}, nil
	case "discardsession":
		if s.client.CryptoStore == nil {
			return CommandResult{Handled: true}, ErrCryptoStoreUnavailable
		}
		if err := s.client.CryptoStore.RemoveOutboundGroupSession(ctx, roomID); err != nil {
			return CommandResult{Handled: true}, err
		}
		return CommandResult{Handled: true, FeedbackKind: CmdFeedbackOutboundSessionReset}, nil
	default:
		return CommandResult{Handled: true}, &CommandError{Kind: CmdErrUnknown, Cmd: name}
	}
}
