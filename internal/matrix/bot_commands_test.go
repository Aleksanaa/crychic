// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"crychic/internal/state"
	"encoding/json"
	"go.mau.fi/gomuks/pkg/hicli/jsoncmd"
	"net/http"
	"errors"
	"strings"
	"testing"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"io"
	"time"
	"go.mau.fi/gomuks/pkg/hicli"
	"maunium.net/go/mautrix"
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

func TestBotCommandAliases(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	cmd := BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{Command: "room", Aliases: []string{"rooms", "room list"}}}
	for _, input := range []string{"/rooms", "/room list", "/rooms@bot:example.org"} {
		content, err := matchBotCommand([]BotCommand{cmd}, input)
		if err != nil || content == nil || content.MSC4391BotCommand.Command != "room" {
			t.Fatalf("%q = %v, %v", input, content, err)
		}
	}
	canonical := BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{Command: "rooms"}}
	content, err := matchBotCommand([]BotCommand{cmd, canonical}, "/rooms@bot:example.org")
	if err != nil || content.MSC4391BotCommand.Command != "rooms" {
		t.Fatalf("canonical match = %v, %v", content, err)
	}
	other := BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{Command: "other", Aliases: []string{"room list"}}}
	_, err = matchBotCommand([]BotCommand{cmd, other}, "/room list@bot:example.org")
	var botErr *BotCommandError
	if !errors.As(err, &botErr) || botErr.Kind != BotCmdErrAmbiguousAliases || len(botErr.Bots) != 1 {
		t.Fatalf("alias collision = %v", err)
	}
}

func TestBotCommandNamedOptions(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	cmd := BotCommand{Bot: bot, EventContent: &cmdschema.EventContent{Command: "search", Parameters: []*cmdschema.Parameter{
		{Key: "query", Schema: cmdschema.PrimitiveTypeString.Schema()},
		{Key: "reason", Optional: true, Schema: cmdschema.PrimitiveTypeString.Schema()},
	}}}
	for _, input := range []string{"/search cats --reason value", "/search cats --reason=value", "/search --reason=value cats"} {
		content, err := matchBotCommand([]BotCommand{cmd}, input)
		if err != nil {
			t.Fatal(err)
		}
		var args map[string]string
		if err = json.Unmarshal(content.MSC4391BotCommand.Arguments, &args); err != nil {
			t.Fatal(err)
		}
		if args["reason"] != "value" || args["query"] != "cats" {
			t.Fatalf("%q arguments = %v", input, args)
		}
	}
	ban := BotCommand{Bot: bot, EventContent: banCommand()}
	content, err := matchBotCommand([]BotCommand{ban}, "/ban !target:example.org 42 @a:example.org --apply_to_policy")
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	json.Unmarshal(content.MSC4391BotCommand.Arguments, &args)
	if args["apply_to_policy"] != true {
		t.Fatalf("arguments = %v", args)
	}
	cmd.TailParam = "query"
	content, err = matchBotCommand([]BotCommand{cmd}, "/search --reason=value cats --literal text")
	if err != nil {
		t.Fatal(err)
	}
	var tailArgs map[string]string
	if err := json.Unmarshal(content.MSC4391BotCommand.Arguments, &tailArgs); err != nil {
		t.Fatal(err)
	}
	if tailArgs["query"] != "cats --literal text" {
		t.Fatalf("tail argument = %v", tailArgs)
	}
	cmd.TailParam = ""
	for _, input := range []string{"/search cats --reason", "/search cats --unknown=value", "/search cats --reason=<value"} {
		if _, err := matchBotCommand([]BotCommand{cmd}, input); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestExplicitMultiwordBotCommandPrecedesBuiltin(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	s := newBotCommandTestService()
	s.store = state.NewStore()
	s.client = &hicli.HiClient{Client: &mautrix.Client{}}
	setTestMembership(s, bot, event.MembershipJoin)
	cmd := &cmdschema.EventContent{Command: "ban users", Parameters: []*cmdschema.Parameter{{Key: "count", Schema: cmdschema.PrimitiveTypeInteger.Schema()}}}
	applyTestState(s, event.StateMSC4391BotCommand, bot, cmd.StateKey(bot), botCommandContent(t, cmd))
	_, err := s.ExecuteSlashCommand(context.Background(), testBotRoom, "/ban users@bot:example.org invalid", Relation{})
	var botErr *BotCommandError
	if !errors.As(err, &botErr) || botErr.Kind != BotCmdErrArgs {
		t.Fatalf("explicit command dispatched incorrectly: %v", err)
	}
	_, err = s.ExecuteSlashCommand(context.Background(), testBotRoom, "/ban", Relation{})
	var builtinErr *CommandError
	if !errors.As(err, &builtinErr) || builtinErr.Kind != CmdErrUsage {
		t.Fatalf("builtin dispatch changed: %v", err)
	}
}

func TestBotCommandSendPreservesRelation(t *testing.T) {
	const bot = id.UserID("@bot:example.org")
	for _, thread := range []id.EventID{"", "$thread"} {
		t.Run(string(thread), func(t *testing.T) {
			sent := make(chan event.MessageEventContent, 1)
			unexpected := make(chan string, 1)
			svc := newHicliTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if strings.Contains(r.URL.Path, "/send/m.room.message/") {
					var content event.MessageEventContent
					if err := json.NewDecoder(r.Body).Decode(&content); err != nil {
						t.Error(err)
					}
					sent <- content
					io.WriteString(w, "{\"event_id\":\"$sent\"}")
					return
				}
				if strings.HasSuffix(r.URL.Path, "/ban") {
					unexpected <- r.URL.Path
				}
				io.WriteString(w, "{}")
			}))
			ctx := context.Background()
			if err := svc.client.DB.Room.CreateRow(ctx, testBotRoom); err != nil {
				t.Fatal(err)
			}
			svc.client.EventHandler = func(any) {}
			setTestMembership(svc, bot, event.MembershipJoin)
			cmd := &cmdschema.EventContent{Command: "ban users", Parameters: []*cmdschema.Parameter{{Key: "user", Schema: cmdschema.PrimitiveTypeUserID.Schema()}}}
			applyTestState(svc, event.StateMSC4391BotCommand, bot, cmd.StateKey(bot), botCommandContent(t, cmd))
			rel := Relation{Thread: thread, ReplyTo: &state.ReplyRef{EventID: "$reply", Sender: "@alice:example.org"}}
			_, err := svc.ExecuteSlashCommand(ctx, testBotRoom, "/ban users@bot:example.org @victim:example.org", rel)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case content := <-sent:
				if content.MSC4391BotCommand == nil || content.MSC4391BotCommand.Command != "ban users" {
					t.Fatalf("command=%+v", content)
				}
				if !content.Mentions.Has(bot) || !content.Mentions.Has("@alice:example.org") {
					t.Fatalf("mentions=%+v", content.Mentions)
				}
				if content.RelatesTo == nil || content.RelatesTo.InReplyTo == nil || content.RelatesTo.InReplyTo.EventID != "$reply" || content.RelatesTo.EventID != thread {
					t.Fatalf("relation=%+v", content.RelatesTo)
				}
			case path := <-unexpected:
				t.Fatalf("builtin called: %s", path)
			case <-time.After(5 * time.Second):
				t.Fatal("message send timed out")
			}
		})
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

func TestMatchBotCommand(t *testing.T) {
	const alpha, beta = id.UserID("@alpha:example.org"), id.UserID("@beta:example.org")
	ban := BotCommand{Bot: alpha, EventContent: banCommand()}
	rooms := BotCommand{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "rooms", Parameters: []*cmdschema.Parameter{
		{Key: "rest", Schema: cmdschema.PrimitiveTypeString.Schema(), Optional: true},
	}}}
	roomsAdd := BotCommand{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "rooms add", Parameters: []*cmdschema.Parameter{
		{Key: "room", Schema: cmdschema.PrimitiveTypeRoomAlias.Schema()},
	}}}
	gifAlpha := BotCommand{Bot: alpha, EventContent: &cmdschema.EventContent{Command: "gif"}}
	gifBeta := BotCommand{Bot: beta, EventContent: &cmdschema.EventContent{Command: "gif"}}
	cmds := []BotCommand{ban, gifAlpha, gifBeta, rooms, roomsAdd}

	t.Run("arguments", func(t *testing.T) {
		input := "/ban https://matrix.to/#/!target:example.org?via=second.example.org 42 --apply_to_policy @a:example.org @b:example.org"
		content, err := matchBotCommand(cmds, input)
		if err != nil {
			t.Fatal(err)
		}
		if content.Body != input || content.MsgType != event.MsgText {
			t.Fatalf("body %q, type %q", content.Body, content.MsgType)
		}
		if content.Mentions == nil || len(content.Mentions.UserIDs) != 1 || content.Mentions.UserIDs[0] != alpha {
			t.Fatalf("mentions = %+v, want only the bot", content.Mentions)
		}
		if content.MSC4391BotCommand.Command != "ban" {
			t.Fatalf("command = %q", content.MSC4391BotCommand.Command)
		}
		var args map[string]any
		if err := json.Unmarshal(content.MSC4391BotCommand.Arguments, &args); err != nil {
			t.Fatal(err)
		}
		want := map[string]any{
			"target_room":     map[string]any{"type": "room_id", "id": "!target:example.org", "via": []any{"second.example.org"}},
			"timeout_seconds": float64(42),
			"apply_to_policy": true,
			"target_users":    []any{"@a:example.org", "@b:example.org"},
		}
		gotJSON, _ := json.Marshal(args)
		wantJSON, _ := json.Marshal(want)
		if string(gotJSON) != string(wantJSON) {
			t.Fatalf("arguments = %s, want %s", gotJSON, wantJSON)
		}
		raw, _ := json.Marshal(content)
		if !json.Valid(raw) || !strings.Contains(string(raw), `"org.matrix.msc4391.command":{"command":"ban"`) {
			t.Fatalf("content = %s", raw)
		}
	})
	t.Run("bad arguments", func(t *testing.T) {
		_, err := matchBotCommand(cmds, "/ban not-a-room 42 @a:example.org")
		var botErr *BotCommandError
		if !errors.As(err, &botErr) || botErr.Kind != BotCmdErrArgs || botErr.Command.Command != "ban" {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("ambiguous", func(t *testing.T) {
		_, err := matchBotCommand(cmds, "/gif")
		var botErr *BotCommandError
		if !errors.As(err, &botErr) || botErr.Kind != BotCmdErrAmbiguous || len(botErr.Bots) != 2 {
			t.Fatalf("err = %v", err)
		}
	})
	t.Run("named bot", func(t *testing.T) {
		content, err := matchBotCommand(cmds, "/gif@beta:example.org")
		if err != nil {
			t.Fatal(err)
		}
		if !content.Mentions.Has(beta) || content.Mentions.Has(alpha) {
			t.Fatalf("mentions = %+v, want beta", content.Mentions)
		}
	})
	t.Run("longest name", func(t *testing.T) {
		content, err := matchBotCommand(cmds, "/rooms add #room:example.org")
		if err != nil {
			t.Fatal(err)
		}
		if content.MSC4391BotCommand.Command != "rooms add" {
			t.Fatalf("command = %q", content.MSC4391BotCommand.Command)
		}
		content, err = matchBotCommand(cmds, "/rooms list")
		if err != nil || content.MSC4391BotCommand.Command != "rooms" {
			t.Fatalf("command = %v, err = %v", content, err)
		}
	})
	t.Run("no match", func(t *testing.T) {
		for _, input := range []string{"/banana", "/kick @a:example.org", "/gif@gamma:example.org"} {
			if content, err := matchBotCommand(cmds, input); content != nil || err != nil {
				t.Fatalf("%q matched: %v, %v", input, content, err)
			}
		}
	})
}
