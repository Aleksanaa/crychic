// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"testing"

	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
)

func testBanCommand(bot id.UserID) matrix.BotCommand {
	return matrix.BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{
		Command: "ban",
		Parameters: []*cmdschema.Parameter{
			{Key: "target_room", Schema: cmdschema.PrimitiveTypeRoomID.Schema()},
			{Key: "apply_to_policy", Schema: cmdschema.PrimitiveTypeBoolean.Schema(), Optional: true},
			{Key: "reason", Schema: cmdschema.PrimitiveTypeString.Schema(), Optional: true},
			{Key: "target_users", Schema: cmdschema.Array(cmdschema.PrimitiveTypeUserID.Schema())},
		},
	}}
}

func TestBotCommandUsage(t *testing.T) {
	got := botCommandUsage(testBanCommand("@bot:example.org"))
	const want = "[--apply_to_policy] [--reason={reason}] {target_room} <{target_users…}>"
	if got != want {
		t.Fatalf("usage = %q, want %q", got, want)
	}
}

func TestBotCommandErrors(t *testing.T) {
	ban := testBanCommand("@bot:example.org")
	en, zh := locales.In("en"), locales.In("zh-Hans")
	argsErr := &matrix.BotCommandError{Kind: matrix.BotCmdErrArgs, Command: ban, Err: errors.New("failed to parse target_room")}
	if got := formatMatrixError(en, argsErr); got != "Usage: /ban@bot:example.org [--apply_to_policy] [--reason={reason}] {target_room} <{target_users…}>" {
		t.Fatalf("en args err = %q", got)
	}
	ambiguous := &matrix.BotCommandError{Kind: matrix.BotCmdErrAmbiguous, Command: ban, Bots: []id.UserID{"@bot:example.org", "@other:example.org"}}
	if got := formatMatrixError(en, ambiguous); got != "Several bots offer /ban. Name one, as in /ban@bot:example.org" {
		t.Fatalf("en ambiguous err = %q", got)
	}
	if got := formatMatrixError(zh, ambiguous); got != "多个机器人提供 /ban，请指明其中一个，例如 /ban@bot:example.org" {
		t.Fatalf("zh ambiguous err = %q", got)
	}
}
