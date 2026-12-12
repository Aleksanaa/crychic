// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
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

func TestBotCommandSuggestions(t *testing.T) {
	const alpha, beta = id.UserID("@alpha:example.org"), id.UserID("@beta:example.org")
	rid := id.RoomID("!bots:example.org")
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account.LoggedIn = true
		s.Account.Verified = true
		s.Account.UserID = "@me:example.org"
		s.Rooms[rid] = &state.Room{ID: rid, Name: "BotRoom"}
		s.Members[rid] = []state.Member{
			{UserID: alpha, DisplayName: "Alpha Bot", Abbr: "AB"},
			{UserID: beta, DisplayName: "Beta Bot", Abbr: "BB"},
		}
	})
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	cmds := []matrix.BotCommand{
		testBanCommand(alpha),
		{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "gif", Description: event.MakeExtensibleText("Find a GIF"),
			Parameters: []*cmdschema.Parameter{{Key: "search", Schema: cmdschema.PrimitiveTypeString.Schema()}}}},
		{Bot: beta, EventContent: &cmdschema.EventContent{Command: "gif"}},
		{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "rooms add"}},
	}
	a.botCommandsFn = func(room id.RoomID) []matrix.BotCommand {
		if room != rid {
			t.Fatalf("bot commands asked for %s", room)
		}
		return cmds
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(900, 600))
	app.Advance(0)

	accept := func(typed string, tabs int) string {
		t.Helper()
		a.composer.text.Set("")
		app.Advance(0)
		app.Type("text:Message BotRoom", typed)
		app.Advance(0)
		if len(app.Query("id:composer-suggest-popup")) != 1 {
			t.Fatalf("no suggestions for %q", typed)
		}
		for range tabs {
			app.Key("tab")
			app.Advance(0)
		}
		app.Key("enter")
		app.Advance(0)
		return a.composer.text.Get()
	}

	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	if n := len(app.Query("label:/gif")); n != 2 {
		t.Fatalf("/gif rows = %d, want one per bot", n)
	}
	requireTexts(t, app, "{search}", "Alpha Bot · Find a GIF", "Beta Bot")

	if got := accept("/gi", 0); got != "/gif@alpha:example.org " {
		t.Fatalf("shared command inserted %q, want it to name the bot", got)
	}
	if got := accept("/rooms a", 0); got != "/rooms add " {
		t.Fatalf("unique command inserted %q", got)
	}
	// The built-in /ban comes first; the bot's /ban names the bot.
	if got := accept("/ban", 0); got != "/ban " {
		t.Fatalf("built-in /ban inserted %q", got)
	}
	if got := accept("/ban", 1); got != "/ban@alpha:example.org " {
		t.Fatalf("bot /ban inserted %q", got)
	}
	a.composer.text.Set("")
	app.Advance(0)
	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	app.Key("tab")
	app.Advance(0)
	cmds = append([]matrix.BotCommand{{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "giant"}}}, cmds...)
	a.NotifyStateChanged()
	app.Advance(0)
	app.Key("enter")
	app.Advance(0)
	if got := a.composer.text.Get(); got != "/gif@beta:example.org " {
		t.Fatalf("selection changed after refresh: %q", got)
	}
	a.composer.text.Set("")
	app.Advance(0)
	app.Type("text:Message BotRoom", "/gi")
	app.Advance(0)
	cmds = nil
	a.NotifyStateChanged()
	app.Advance(0)
	if got := len(app.Query("label:/gif")); got != 0 {
		t.Fatalf("deleted commands remain: %d", got)
	}
}
