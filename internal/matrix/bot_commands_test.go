// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"encoding/json"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"net/http"
	"testing"

	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/event/cmdschema"
	"maunium.net/go/mautrix/id"
)

const testBotRoom = id.RoomID("!room:example.org")

func botCommandContent(t *testing.T, ec *cmdschema.EventContent) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(ec)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func banCommand() *cmdschema.EventContent {
	return &cmdschema.EventContent{
		Command: "ban",
		Parameters: []*cmdschema.Parameter{
			{Key: "target_room", Schema: cmdschema.PrimitiveTypeRoomID.Schema(), Description: event.MakeExtensibleText("The room ID")},
			{Key: "timeout_seconds", Schema: cmdschema.PrimitiveTypeInteger.Schema()},
			{Key: "apply_to_policy", Schema: cmdschema.PrimitiveTypeBoolean.Schema(), Optional: true},
			{Key: "target_users", Schema: cmdschema.Array(cmdschema.PrimitiveTypeUserID.Schema())},
		},
		Description: event.MakeExtensibleFormattedText("Ban users", "<b>Ban</b> users"),
	}
}

func TestParseBotCommandDescription(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	ban := banCommand()
	dup := &cmdschema.EventContent{Command: "dup", Parameters: []*cmdschema.Parameter{
		{Key: "a", Schema: cmdschema.PrimitiveTypeString.Schema()},
		{Key: "a", Schema: cmdschema.PrimitiveTypeString.Schema()},
	}}
	nestedArray := json.RawMessage(`{"command":"nest","parameters":[{"key":"a","schema":{"schema_type":"array","items":{"schema_type":"array","items":{"schema_type":"primitive","type":"string"}}}}]}`)
	nestKey := (&cmdschema.EventContent{Command: "nest"}).StateKey(bot)
	tests := []struct {
		name     string
		stateKey string
		content  json.RawMessage
		ok       bool
	}{
		{"valid", ban.StateKey(bot), botCommandContent(t, ban), true},
		{"state key of another bot", ban.StateKey("@other:example.org"), botCommandContent(t, ban), false},
		{"state key of another command", (&cmdschema.EventContent{Command: "kick"}).StateKey(bot), botCommandContent(t, ban), false},
		{"duplicate parameter keys", dup.StateKey(bot), botCommandContent(t, dup), false},
		{"array of arrays", nestKey, nestedArray, false},
		{"redacted", ban.StateKey(bot), json.RawMessage(`{}`), false},
		{"not JSON", ban.StateKey(bot), json.RawMessage(`{`), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ec, ok := parseBotCommandDescription(bot, tt.stateKey, tt.content)
			if ok != tt.ok {
				t.Fatalf("ok = %v, want %v", ok, tt.ok)
			}
			if ok && ec.Command != "ban" {
				t.Fatalf("command = %q", ec.Command)
			}
		})
	}
}

func newBotCommandTestService() *Service {
	return &Service{
		memberNames: make(map[id.RoomID]map[id.UserID]memberMeta),
		botCommands: make(botCommandCache),
	}
}

func applyTestState(s *Service, evtType event.Type, sender id.UserID, stateKey string, content json.RawMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cacheStateEventLocked(testBotRoom, &database.Event{
		RoomID:   testBotRoom,
		Type:     evtType.Type,
		Sender:   sender,
		StateKey: &stateKey,
		Content:  content,
	})
}

func setTestMembership(s *Service, user id.UserID, membership event.Membership) {
	applyTestState(s, event.StateMember, user, string(user), json.RawMessage(`{"membership":"`+string(membership)+`"}`))
}

func TestBotCommandsFollowRoomState(t *testing.T) {
	const alpha, beta = id.UserID("@alpha:example.org"), id.UserID("@beta:example.org")
	s := newBotCommandTestService()
	ban := banCommand()
	help := &cmdschema.EventContent{Command: "help"}
	applyTestState(s, event.StateMSC4391BotCommand, beta, ban.StateKey(beta), botCommandContent(t, ban))
	applyTestState(s, event.StateMSC4391BotCommand, alpha, ban.StateKey(alpha), botCommandContent(t, ban))
	// A description put under another bot's state key is ignored, until
	// that bot replaces it with its own.
	applyTestState(s, event.StateMSC4391BotCommand, beta, help.StateKey(alpha), botCommandContent(t, help))
	applyTestState(s, event.StateMSC4391BotCommand, alpha, help.StateKey(alpha), botCommandContent(t, help))

	if got := s.BotCommands(testBotRoom); len(got) != 0 {
		t.Fatalf("commands before the bots joined = %v", got)
	}
	setTestMembership(s, alpha, event.MembershipJoin)
	setTestMembership(s, beta, event.MembershipJoin)

	got := s.BotCommands(testBotRoom)
	want := []struct {
		cmd string
		bot id.UserID
	}{{"ban", alpha}, {"ban", beta}, {"help", alpha}}
	if len(got) != len(want) {
		t.Fatalf("commands = %v", got)
	}
	for i, w := range want {
		if got[i].Command != w.cmd || got[i].Bot != w.bot {
			t.Fatalf("command %d = %s from %s, want %s from %s", i, got[i].Command, got[i].Bot, w.cmd, w.bot)
		}
	}
	if d := got[0].Description(); d != "Ban users" {
		t.Fatalf("description = %q", d)
	}

	setTestMembership(s, beta, event.MembershipLeave)
	applyTestState(s, event.StateMSC4391BotCommand, alpha, help.StateKey(alpha), json.RawMessage(`{}`))
	got = s.BotCommands(testBotRoom)
	if len(got) != 1 || got[0].Command != "ban" || got[0].Bot != alpha {
		t.Fatalf("commands after beta left and help was removed = %v", got)
	}
}

func TestBotCommandsIgnoreHistoricalState(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	s := newBotCommandTestService()
	s.store = state.NewStore()
	s.eventCache = newEventLRU(20)
	setTestMembership(s, bot, event.MembershipJoin)
	cmd := &cmdschema.EventContent{Command: "gif", Description: event.MakeExtensibleText("current")}
	key := cmd.StateKey(bot)
	applyTestState(s, event.StateMSC4391BotCommand, bot, key, botCommandContent(t, cmd))
	cmd.Description = event.MakeExtensibleText("historical")
	old := &database.Event{RoomID: testBotRoom, ID: "$old", RowID: 1, Type: event.StateMSC4391BotCommand.Type, Sender: bot, StateKey: &key, Content: botCommandContent(t, cmd)}
	s.ingestPagination(testBotRoom, &jsoncmd.PaginationResponse{Events: []*database.Event{old}})
	if got := s.BotCommands(testBotRoom)[0].Description(); got != "current" {
		t.Fatalf("description after pagination = %q", got)
	}
	applyTestState(s, event.StateMSC4391BotCommand, bot, key, json.RawMessage("{}"))
	s.cacheEvents(testBotRoom, []*database.Event{old})
	if got := s.BotCommands(testBotRoom); len(got) != 0 {
		t.Fatalf("deleted commands restored from history: %v", got)
	}
}

func TestBotCommandRedactionTargetsCurrentEvent(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	s := newBotCommandTestService()
	cmd := &cmdschema.EventContent{Command: "gif"}
	key := cmd.StateKey(bot)
	s.botCommands.apply(testBotRoom, &database.Event{ID: "$new", Sender: bot, StateKey: &key, Content: botCommandContent(t, cmd)})
	setTestMembership(s, bot, event.MembershipJoin)
	s.botCommands.redact(testBotRoom, "$old")
	if len(s.BotCommands(testBotRoom)) != 1 {
		t.Fatal("old redaction removed current command")
	}
	s.botCommands.redact(testBotRoom, "$new")
	if len(s.BotCommands(testBotRoom)) != 0 {
		t.Fatal("redacted command remains")
	}
}

func TestBotCommandSyncUsesStateIndex(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	s := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	cmd := &cmdschema.EventContent{Command: "gif", Description: event.MakeExtensibleText("current")}
	key := cmd.StateKey(bot)
	current := &database.Event{ID: "$current", RowID: 20, RoomID: testBotRoom, Sender: bot, StateKey: &key, Type: event.StateMSC4391BotCommand.Type, Content: botCommandContent(t, cmd)}
	setTestMembership(s, bot, event.MembershipJoin)
	cmd.Description = event.MakeExtensibleText("old")
	old := &database.Event{ID: "$old", RowID: 10, RoomID: testBotRoom, Sender: bot, StateKey: &key, Type: event.StateMSC4391BotCommand.Type, Content: botCommandContent(t, cmd)}
	s.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{testBotRoom: {
		Events: []*database.Event{current, old}, State: map[event.Type]map[string]database.EventRowID{event.StateMSC4391BotCommand: {key: 20}},
	}}})
	if got := s.BotCommands(testBotRoom); len(got) != 1 || got[0].Description() != "current" {
		t.Fatalf("current commands=%v", got)
	}
	old.RedactedBy = "$redaction"
	s.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{testBotRoom: {Events: []*database.Event{old}}}})
	if len(s.BotCommands(testBotRoom)) != 1 {
		t.Fatal("historical redaction removed current command")
	}
	current.RedactedBy = "$redaction2"
	s.applySyncComplete(&jsoncmd.SyncComplete{Rooms: map[id.RoomID]*jsoncmd.SyncRoom{testBotRoom: {Events: []*database.Event{current}}}})
	if len(s.BotCommands(testBotRoom)) != 0 {
		t.Fatal("current redaction left command visible")
	}
	s.botCommands.apply(testBotRoom, current)
	s.clearMemoryCaches()
	if len(s.botCommands) != 0 {
		t.Fatal("command cache survived reset")
	}
}
