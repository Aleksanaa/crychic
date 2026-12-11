// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"strings"

	"maunium.net/go/mautrix/event"
)

// replySnippetMaxRunes caps a reply preview, which shows one line anyway.
const replySnippetMaxRunes = 140

// ReplySnippet flattens body into the one-line preview shown above a reply.
// A redacted message has none.
func ReplySnippet(body string, isRedacted bool) string {
	if isRedacted {
		return ""
	}
	clean := event.TrimReplyFallbackText(body)
	clean = strings.ReplaceAll(clean, "\r\n", "\n")
	clean = strings.ReplaceAll(clean, "\r", "\n")
	var nonEmpty []string
	for p := range strings.SplitSeq(clean, "\n") {
		if t := strings.TrimSpace(p); t != "" {
			nonEmpty = append(nonEmpty, t)
		}
	}
	snippet := strings.Join(nonEmpty, " ")
	runes := []rune(snippet)
	if len(runes) > replySnippetMaxRunes {
		return string(runes[:replySnippetMaxRunes]) + "…"
	}
	return snippet
}

// ReplyRefFromMessage summarizes target as the message a reply points to.
func ReplyRefFromMessage(target *Message) *ReplyRef {
	snippet := ReplySnippet(target.Body, target.IsRedacted)
	if target.Location != nil {
		snippet = target.Location.Description
	}
	return &ReplyRef{
		EventID:         target.EventID,
		Sender:          target.Sender,
		SenderName:      target.SenderName,
		SenderAbbr:      target.SenderAbbr,
		SenderAvatarMXC: target.SenderAvatarMXC,
		Snippet:         snippet,
		MsgType:         target.MsgType,
		IsSticker:       target.IsSticker,
		IsRedacted:      target.IsRedacted,
		ColorIndex:      target.SenderColorIdx,
		Resolved:        true,
	}
}
