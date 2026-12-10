// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func loggedInStoreForI18nTest() *state.Store {
	st := state.NewStore()
	st.WithLock(func(s *state.Store) {
		s.Account = state.AccountState{
			Initialized: true,
			LoggedIn:    true,
			Verified:    true,
			UserID:      "@alice:example.org",
			DisplayName: "Alice",
		}
	})
	return st
}

func TestLanguageSettingLiveSwitchAndPersist(t *testing.T) {
	cfgDir := t.TempDir()
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{Config: cfgDir}, config.NewPrefsStore(cfgDir, config.DefaultPreferences()), st)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	// Sidebar chrome starts in English.
	app.Find("text:Outer Space")
	app.Find("text:Join room")
	app.Find("text:Search messages")
	app.Find("text:Rooms")

	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:Color Scheme")
	app.Find("text:Language")
	app.Find("text:Follow system")
	app.Find("text:Profile")
	app.Find("text:Notifications")
	app.Find("text:Storage")
	app.Find("text:Devices")
	app.Find("text:Log Out")

	// Open the language picker and switch to Simplified Chinese.
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:简体中文")
	app.Advance(0)

	// Open settings dialog and underlying sidebar both update live without closing.
	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
	app.Find("text:个人资料")
	app.Find("text:通知")
	app.Find("text:存储")
	app.Find("text:设备")
	app.Find("text:退出登录")
	app.Find("text:主页")
	app.Find("text:加入房间")
	app.Find("text:搜索消息")
	if !slices.Contains(app.Texts(), "房间") {
		t.Fatalf("expected sidebar section header 房间 in %v", app.Texts())
	}

	a.prefsStore.Flush()
	if got := config.LoadPreferences(cfgDir).Language; got != "zh-Hans" {
		t.Fatalf("persisted Language = %q, want zh-Hans", got)
	}

	// Switch back to following the OS language (en-US).
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:跟随系统")
	app.Advance(0)

	app.Find("text:Color Scheme")
	app.Find("text:Follow system")
	app.Find("text:Outer Space")
	app.Find("text:Rooms")
	a.prefsStore.Flush()
	if got := config.LoadPreferences(cfgDir).Language; got != "" {
		t.Fatalf("persisted Language after reset = %q, want empty", got)
	}
}

func TestLanguageFollowsSystemEnvironment(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-CN"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:跟随系统")
}

func TestLanguageRestoredFromPreferences(t *testing.T) {
	st := loggedInStoreForI18nTest()
	prefs := config.DefaultPreferences()
	prefs.Language = "zh-Hans"
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
}

func TestPseudoLocaleSmoke(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: i18n.PseudoAccents}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	want := locales.In(i18n.PseudoAccents).LanguageSystem()
	app.Find("text:" + want)
}

func TestLoginAndVerificationLocalized(t *testing.T) {
	t.Run("login homeserver step in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account.Initialized = true
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:选择主服务器")
		app.Find("text:自定义主服务器")
		app.Find("text:主要公共 Matrix 主服务器")
	})

	t.Run("incoming verification in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account = state.AccountState{
				Initialized: true,
				LoggedIn:    true,
				Verified:    false,
				UserID:      "@alice:example.org",
			}
			s.Verification = state.Verification{
				Phase:      state.VerificationIncoming,
				DeviceName: "Laptop",
			}
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:验证请求")
		app.Find("text:Laptop 请求验证当前设备")
		app.Find("text:拒绝")
		if !slices.Contains(app.Texts(), "接受") {
			t.Fatalf("expected accept button 接受 in %v", app.Texts())
		}
	})
}

func TestLocalizedSidebarTimestampAndPlurals(t *testing.T) {
	now := time.Date(2026, time.May, 15, 14, 30, 0, 0, time.Local)
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	if got := formatSidebarTimestampAt(en, now.AddDate(0, 0, -1), now); got != "Yesterday" {
		t.Fatalf("en yesterday = %q, want Yesterday", got)
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(0, 0, -1), now); got != "昨天" {
		t.Fatalf("zh yesterday = %q, want 昨天", got)
	}
	if got := formatSidebarTimestampAt(en, now, now); got == "" {
		t.Fatal("en today timestamp is empty")
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(0, -1, 0), now); got == "" {
		t.Fatal("zh same-year timestamp is empty")
	}
	if got := formatSidebarTimestampAt(zh, now.AddDate(-1, 0, 0), now); got == "" {
		t.Fatal("zh prior-year timestamp is empty")
	}

	if got := en.SettingsStorageCacheSummary(1, "0.50"); got != "1 item · 0.50 MiB" {
		t.Fatalf("en singular cache summary = %q", got)
	}
	if got := en.SettingsStorageCacheSummary(3, "1.25"); got != "3 items · 1.25 MiB" {
		t.Fatalf("en plural cache summary = %q", got)
	}
	if got := zh.SettingsStorageCacheSummary(3, "1.25"); got != "3 项 · 1.25 MiB" {
		t.Fatalf("zh cache summary = %q", got)
	}
}

func TestStructuredStatusSpansAndWordOrder(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	kick := &state.Message{
		Sender:           "@alice:example.org",
		SenderName:       "Alice",
		IsStatus:         true,
		StatusKind:       state.StatusMemberKicked,
		StatusTarget:     "@bob:example.org",
		StatusTargetName: "Bob",
		StatusReason:     "spam",
	}
	if got := formatStatusPlainText(en, kick); got != "Alice kicked Bob (spam)" {
		t.Fatalf("en kick = %q", got)
	}
	if got := formatStatusPlainText(zh, kick); got != "Alice 将 Bob 移出了房间（spam）" {
		t.Fatalf("zh kick = %q", got)
	}

	actorPill := core.View{TestID: "actor-pill"}
	targetPill := core.View{TestID: "target-pill"}
	zhSpans := buildStatusSpans(zh, kick, actorPill, targetPill)
	// Chinese puts target in the middle: [actor] " 将 " [target] " 移出了房间（spam）"
	if len(zhSpans) != 4 {
		t.Fatalf("expected 4 spans for zh kick, got %d: %+v", len(zhSpans), zhSpans)
	}
	if zhSpans[0].Attachment == nil || zhSpans[0].Content != "Alice" {
		t.Fatalf("span[0] should be actor pill, got %+v", zhSpans[0])
	}
	if zhSpans[1].Content != " 将 " {
		t.Fatalf("span[1] = %q, want %q", zhSpans[1].Content, " 将 ")
	}
	if zhSpans[2].Attachment == nil || zhSpans[2].Content != "Bob" {
		t.Fatalf("span[2] should be target pill, got %+v", zhSpans[2])
	}
	if zhSpans[3].Content != " 移出了房间（spam）" {
		t.Fatalf("span[3] = %q, want %q", zhSpans[3].Content, " 移出了房间（spam）")
	}

	// Verify en-XA pseudolocale preserves both pill attachments intact.
	pseudoSpans := buildStatusSpans(locales.In(i18n.PseudoAccents), kick, actorPill, targetPill)
	attachments := 0
	for _, sp := range pseudoSpans {
		if sp.Attachment != nil {
			attachments++
		}
	}
	if attachments != 2 {
		t.Fatalf("expected 2 pill attachments in en-XA, got %d: %+v", attachments, pseudoSpans)
	}
}

func TestLocalizedRedactionAndDecryptionAndPreviews(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	// Redaction variants
	ownDel := &state.Message{Sender: "@a:ex", SenderName: "Alice", IsRedacted: true, RedactedBySender: "@a:ex", RedactedByName: "Alice"}
	modDel := &state.Message{Sender: "@a:ex", SenderName: "Alice", IsRedacted: true, RedactedBySender: "@b:ex", RedactedByName: "Bob", RedactedReason: "off-topic"}
	if got := formatRedactedMessage(en, ownDel); got != "Alice deleted a message" {
		t.Fatalf("en ownDel = %q", got)
	}
	if got := formatRedactedMessage(zh, ownDel); got != "Alice 删除了一条消息" {
		t.Fatalf("zh ownDel = %q", got)
	}
	if got := formatRedactedMessage(en, modDel); got != "Bob deleted Alice's message (off-topic)" {
		t.Fatalf("en modDel = %q", got)
	}
	if got := formatRedactedMessage(zh, modDel); got != "Bob 删除了 Alice 的消息（off-topic）" {
		t.Fatalf("zh modDel = %q", got)
	}

	// Decryption error
	decErr := &state.Message{DecryptionError: "missing session"}
	if got := formatMessageBodyText(en, decErr); got != "Unable to decrypt message (missing session)" {
		t.Fatalf("en decErr = %q", got)
	}
	if got := formatMessageBodyText(zh, decErr); got != "无法解密消息（missing session）" {
		t.Fatalf("zh decErr = %q", got)
	}

	// Room & reply previews
	selfPhoto := state.MessagePreview{Kind: state.PreviewImage, SenderSelf: true}
	if s, txt := formatMessagePreview(en, selfPhoto); s != "You" || txt != "Photo" {
		t.Fatalf("en selfPhoto = (%q, %q)", s, txt)
	}
	if s, txt := formatMessagePreview(zh, selfPhoto); s != "你" || txt != "图片" {
		t.Fatalf("zh selfPhoto = (%q, %q)", s, txt)
	}

	imgReply := &state.ReplyRef{MsgType: string(event.MsgImage), Resolved: true}
	if got := formatReplyRefSnippet(zh, imgReply); got != "图片" {
		t.Fatalf("zh image reply = %q", got)
	}
	redactedReply := &state.ReplyRef{IsRedacted: true, Resolved: true}
	if got := formatReplyRefSnippet(zh, redactedReply); got != "消息已删除" {
		t.Fatalf("zh redacted reply = %q", got)
	}
	if _, txt := formatMessagePreview(en, state.MessagePreview{Kind: state.PreviewLocation, Text: "Office"}); txt != "Location: Office" {
		t.Fatalf("en location preview = %q", txt)
	}
	if got := formatReplyRefSnippet(zh, &state.ReplyRef{MsgType: string(event.MsgLocation), Resolved: true}); got != "位置" {
		t.Fatalf("zh location reply = %q", got)
	}
	loadingPin := state.PinnedMessage{Preview: state.MessagePreview{Kind: state.PreviewLoadingPinned}}
	if got := formatPinnedSnippet(zh, loadingPin); got != "正在加载置顶消息…" {
		t.Fatalf("zh loading pin = %q", got)
	}
}

func TestLocalizedRolesMetadataAndSASEmojis(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	if got := formatPowerLevelRole(en, 100); got != "Admin (100)" {
		t.Fatalf("en admin = %q", got)
	}
	if got := formatPowerLevelRole(zh, 50); got != "版主（50）" {
		t.Fatalf("zh mod = %q", got)
	}
	if got := formatJoinRuleLabel(zh, event.JoinRuleRestricted); got != "空间成员或受邀" {
		t.Fatalf("zh join rule = %q", got)
	}
	if got := formatHistoryVisibilityLabel(zh, event.HistoryVisibilityShared); got != "所有成员（共享）" {
		t.Fatalf("zh history vis = %q", got)
	}
	if got := formatGuestAccessLabel(zh, event.GuestAccessForbidden); got != "不允许" {
		t.Fatalf("zh guest access = %q", got)
	}
	if got := formatEncryptionLabel(zh, id.AlgorithmMegolmV1); got != "端到端加密" {
		t.Fatalf("zh e2ee = %q", got)
	}

	// All 64 Matrix spec SAS emoji names must be localized in zh-Hans.
	sasSpecNames := []string{
		"Dog", "Cat", "Lion", "Horse", "Unicorn", "Pig", "Elephant", "Rabbit",
		"Panda", "Rooster", "Penguin", "Turtle", "Fish", "Octopus", "Butterfly", "Flower",
		"Tree", "Cactus", "Mushroom", "Globe", "Moon", "Cloud", "Fire", "Banana",
		"Apple", "Strawberry", "Corn", "Pizza", "Cake", "Heart", "Smiley", "Robot",
		"Hat", "Glasses", "Spanner", "Santa", "Thumbs Up", "Umbrella", "Hourglass", "Clock",
		"Gift", "Light Bulb", "Book", "Pencil", "Paperclip", "Scissors", "Lock", "Key",
		"Hammer", "Telephone", "Flag", "Train", "Bicycle", "Aeroplane", "Rocket", "Trophy",
		"Ball", "Guitar", "Trumpet", "Bell", "Anchor", "Headphones", "Folder", "Pin",
	}
	if len(sasSpecNames) != 64 {
		t.Fatalf("expected 64 SAS emoji names, got %d", len(sasSpecNames))
	}
	for _, name := range sasSpecNames {
		if got := formatSASEmojiName(en, name); got != name {
			t.Fatalf("en SAS %q = %q", name, got)
		}
		zhGot := formatSASEmojiName(zh, name)
		if zhGot == "" || zhGot == name {
			t.Fatalf("zh-Hans SAS %q was not translated: got %q", name, zhGot)
		}
	}

	// Verification cancel reasons
	if got := formatVerificationCancelReason(zh, state.VerifyCancelTimeout); got != "验证已超时。" {
		t.Fatalf("zh cancel timeout = %q", got)
	}
	if got := formatVerificationCancelReason(zh, state.VerifyCancelKeyTransfer); !strings.Contains(got, "恢复密钥") {
		t.Fatalf("zh cancel key transfer = %q", got)
	}
}

func TestLocalizedSlashCommandsAndErrors(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	for _, cmd := range matrix.SlashCommands {
		enUsage, enDesc := formatSlashCommandMeta(en, cmd.Name)
		zhUsage, zhDesc := formatSlashCommandMeta(zh, cmd.Name)
		if enDesc == "" || zhDesc == "" || zhDesc == enDesc {
			t.Fatalf("command /%s missing translation: en=%q zh=%q", cmd.Name, enDesc, zhDesc)
		}
		if cmd.TakesArgs && (enUsage == "" || zhUsage == "") {
			t.Fatalf("command /%s missing usage: en=%q zh=%q", cmd.Name, enUsage, zhUsage)
		}
	}

	// Command feedback and structured errors
	if got := formatCommandFeedback(zh, matrix.CommandResult{FeedbackKind: matrix.CmdFeedbackKicked, FeedbackTarget: "@bob:ex"}); got != "已移出 @bob:ex" {
		t.Fatalf("zh kick feedback = %q", got)
	}
	if got := formatMatrixError(zh, &matrix.CommandError{Kind: matrix.CmdErrUsage, Cmd: "kick"}); got != "用法：/kick <@用户:服务器> [原因]" {
		t.Fatalf("zh usage err = %q", got)
	}
	if got := formatMatrixError(zh, &matrix.CommandError{Kind: matrix.CmdErrUnknown, Cmd: "nope"}); !strings.Contains(got, "未知命令 /nope") {
		t.Fatalf("zh unknown cmd err = %q", got)
	}
	if got := formatMatrixError(zh, &matrix.AuthServerError{Kind: matrix.AuthServerNoLoginMethod, Server: "example.org"}); got != "example.org 未提供支持的登录方式" {
		t.Fatalf("zh auth server err = %q", got)
	}
	// Homeserver error text passes through verbatim.
	rawServerErr := errors.New("M_FORBIDDEN: You are not allowed to post")
	if got := formatMatrixError(zh, rawServerErr); got != rawServerErr.Error() {
		t.Fatalf("raw server error altered: got %q, want %q", got, rawServerErr.Error())
	}
}

func TestStage3LiveSwitchStatusRedactedPreviewAndMembers(t *testing.T) {
	rid := id.RoomID("!stage3:example.org")
	now := time.Now()
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{
			ID:               rid,
			Name:             "General",
			Abbr:             "GE",
			Preview:          state.MessagePreview{Kind: state.PreviewImage, SenderSelf: true},
			SortingTimestamp: now,
		}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A", PowerLevel: 100, ColorIndex: 1},
			{UserID: "@bob:example.org", DisplayName: "Bob", Abbr: "B", PowerLevel: 50, ColorIndex: 2},
			{UserID: "@carol:example.org", DisplayName: "Carol", Abbr: "C", PowerLevel: 0, ColorIndex: 3},
		}
		s.MembersRev[rid] = 1
		s.Timelines[rid] = []*state.Message{
			{
				EventID:          "$st1",
				RoomID:           rid,
				Sender:           "@alice:example.org",
				SenderName:       "Alice",
				Timestamp:        now,
				IsStatus:         true,
				StatusKind:       state.StatusMemberKicked,
				StatusTarget:     "@bob:example.org",
				StatusTargetName: "Bob",
			},
			{
				EventID:          "$red1",
				RoomID:           rid,
				Sender:           "@carol:example.org",
				SenderName:       "Carol",
				Timestamp:        now.Add(time.Second),
				IsRedacted:       true,
				RedactedBySender: "@alice:example.org",
				RedactedByName:   "Alice",
			},
			{
				EventID:         "$dec1",
				RoomID:          rid,
				Sender:          "@bob:example.org",
				SenderName:      "Bob",
				Timestamp:       now.Add(2 * time.Second),
				DecryptionError: "unknown session",
			},
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	app.Find("text:You: Photo")
	app.Find("text:\uFFFC deleted \uFFFC's message")
	app.Find("text:Unable to decrypt message (unknown session)")
	app.Find("text:Admins")
	app.Find("text:Moderators")
	if !slices.Contains(app.Texts(), "Members") {
		t.Fatalf("expected Members header in %v", app.Texts())
	}
	if !slices.Contains(app.Texts(), "￼ kicked ￼") {
		t.Fatalf("expected English status line with pills in %v", app.Texts())
	}

	// Switch language live to zh-Hans via settings dialog.
	a.openSettingsTab("appearance")
	app.Advance(0)
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:简体中文")
	app.Advance(0)

	app.Find("text:你：图片")
	app.Find("text:\uFFFC 删除了 \uFFFC 的消息")
	app.Find("text:无法解密消息（unknown session）")
	app.Find("text:管理员")
	app.Find("text:版主")
	if !slices.Contains(app.Texts(), "成员") {
		t.Fatalf("expected 成员 header in %v", app.Texts())
	}
	if !slices.Contains(app.Texts(), "￼ 将 ￼ 移出了房间") {
		t.Fatalf("expected Chinese status line with pills in %v", app.Texts())
	}
}

func TestVerificationSASAndCancelLocalized(t *testing.T) {
	t.Run("SAS emojis localized in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account = state.AccountState{
				Initialized: true,
				LoggedIn:    true,
				Verified:    false,
				UserID:      "@alice:example.org",
			}
			s.Verification = state.Verification{
				Phase:      state.VerificationCompare,
				DeviceName: "Phone",
				Emojis: []state.SASEmoji{
					{Emoji: "🐶", Description: "Dog"},
					{Emoji: "👍", Description: "Thumbs Up"},
					{Emoji: "💡", Description: "Light Bulb"},
				},
			}
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:狗")
		app.Find("text:点赞")
		app.Find("text:灯泡")
	})

	t.Run("verification cancel reason localized in zh-Hans", func(t *testing.T) {
		st := state.NewStore()
		st.WithLock(func(s *state.Store) {
			s.Account = state.AccountState{
				Initialized: true,
				LoggedIn:    true,
				Verified:    false,
				UserID:      "@alice:example.org",
			}
			s.Verification = state.Verification{
				Phase:      state.VerificationCancelled,
				CancelKind: state.VerifyCancelMismatch,
			}
		})
		a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:设备信息不一致，未完成验证。")
	})
}

func TestVlistInvalidateHeightsPreservesScrollAnchor(t *testing.T) {
	rid := id.RoomID("!vlist-lang:example.org")
	msgs := make([]*state.Message, 200)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID: id.EventID(fmt.Sprintf("$m%d", i)),
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Body:    "Hello world",
		}
	}
	v := newChatView(nil)
	v.OnLayout(nil, core.Bounds{Size: core.Size{Width: 600, Height: 400}})
	v.installModel(buildChatTimelineModel(chatTimelineSource{RoomID: rid, Raw: msgs}), false)
	v.ScrollToIndexAt(12, 0, -15, false, false)
	v.ClearPin()

	// Record measured heights that differ from the estimate, one in the
	// mounted window and one far below it, then invalidate.
	v.publishWindow()
	mounted, unmounted := chatMessageKey(msgs[12]), chatMessageKey(msgs[190])
	v.OnRowMeasured(mounted, 0, 120)
	v.OnRowMeasured(unmounted, 0, 120)
	v.mu.Lock()
	anchorKey, anchorScreenY, ok := v.layout.TopAnchor(v.scrollY)
	if !ok {
		v.mu.Unlock()
		t.Fatal("expected valid top anchor before OnLanguageChanged")
	}
	v.mu.Unlock()

	v.OnLanguageChanged()

	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.layout.heights[mounted]; !ok {
		t.Fatal("mounted row lost its measured height; it reports again only if its frame changes")
	}
	if _, ok := v.layout.heights[unmounted]; ok {
		t.Fatal("unmounted row kept a height measured before the switch")
	}
	idx := v.model.IndexByKey(anchorKey)
	gotScreenY := v.layout.OffsetAt(idx) - v.scrollY
	if diff := gotScreenY - anchorScreenY; diff < -1 || diff > 1 {
		t.Fatalf("anchor screen Y shifted: before=%.1f after=%.1f", anchorScreenY, gotScreenY)
	}
}

func TestStage4ChatTimelineAndMenusLocalized(t *testing.T) {
	rid := id.RoomID("!stage4-chat:example.org")
	ts := time.Date(2026, time.May, 15, 14, 30, 0, 0, time.Local)
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{
			ID:          rid,
			Name:        "General",
			MemberCount: 1,
		}
		s.PinnedMessages[rid] = []state.PinnedMessage{
			{EventID: "$m1", Sender: "@bob:example.org", SenderName: "Bob", Preview: state.MessagePreview{Kind: state.PreviewText, Text: "First pin"}, Timestamp: ts, Resolved: true},
			{EventID: "$m2", Sender: "@carol:example.org", SenderName: "Carol", Preview: state.MessagePreview{Kind: state.PreviewText, Text: "Second pin"}, Timestamp: ts, Resolved: true},
		}
		s.Typing[rid] = []string{"Bob", "Carol"}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$m1",
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Body:       "Hello from Bob",
				Timestamp:  ts,
			},
			{
				EventID:    "$m2",
				RoomID:     rid,
				Sender:     "@carol:example.org",
				SenderName: "Carol",
				Body:       "Second pin",
				Timestamp:  ts.Add(time.Minute),
			},
		}
		s.TimelineRev[rid] = 1
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	enMsgs := locales.In("en")
	zhMsgs := locales.In("zh-Hans")

	app.Find("text:Bob and Carol are typing...")
	app.Find("text:Pinned message · 1 of 2")
	app.Find("text:" + enMsgs.TimeShort(ts))

	// Right-click message header timestamp to open message context menu in English.
	a.setShowMessageProperties(true)
	app.Advance(0)
	app.RightClick("text:" + enMsgs.TimeShort(ts))
	app.Advance(0)
	app.Find("text:Reply")
	app.Find("text:Copy Text")
	app.Find("text:Properties")
	app.Key("escape")
	app.Advance(0)

	// Switch language live to zh-Hans via settings dialog.
	a.openSettingsTab("appearance")
	app.Advance(0)
	app.Press("id:settings-language-select")
	app.Advance(0)
	app.Press("text:简体中文")
	app.Advance(0)
	app.Key("escape")
	app.Advance(0)

	app.Find("text:Bob 和 Carol 正在输入…")
	app.Find("text:置顶消息 · 第 1 / 2 条")
	app.Find("text:" + zhMsgs.TimeShort(ts))

	// Right-click message header timestamp to verify localized context menu.
	app.RightClick("text:" + zhMsgs.TimeShort(ts))
	app.Advance(0)
	app.Find("text:回复")
	app.Find("text:复制文本")
	app.Find("text:属性")
}

func TestStage4ModalsAndPanesLocalized(t *testing.T) {
	rid := id.RoomID("!stage4-modals:example.org")
	ts := time.Date(2026, time.May, 15, 14, 30, 45, 0, time.Local)
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{
			ID:          rid,
			Name:        "Lobby",
			MemberCount: 3,
		}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", PowerLevel: 100},
			{UserID: "@bob:example.org", DisplayName: "Bob", PowerLevel: 50},
			{UserID: "@carol:example.org", DisplayName: "Carol", PowerLevel: 0},
		}
	})

	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 720), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	app.Advance(0)

	requireText := func(want string) {
		t.Helper()
		if !slices.Contains(app.Texts(), want) {
			t.Fatalf("expected %q in rendered texts %v", want, app.Texts())
		}
	}

	// Empty timeline status page + members pane (default wide right pane).
	requireText("暂无消息")
	requireText("此房间中的消息会显示在这里。")
	requireText("成员")
	requireText("3 位成员")

	// Attachments pane.
	a.toggleRightPane("attachments")
	app.Advance(0)
	requireText("附件")
	requireText("媒体")
	requireText("文件")
	requireText("暂无媒体")

	// Search pane.
	a.toggleRightPane("search")
	app.Advance(0)
	requireText("搜索消息")
	requireText("本地")
	requireText("服务器")
	requireText("提及")

	// Downloads dialog.
	a.downloadsOpen.Set(true)
	app.Advance(0)
	requireText("下载")
	requireText("暂无下载")
	a.downloadsOpen.Set(false)
	app.Advance(0)

	// Join Room dialog.
	a.joinOpen.Set(true)
	app.Advance(0)
	requireText("加入房间")
	requireText("地址")
	requireText("取消")
	requireText("加入")
	a.joinOpen.Set(false)
	app.Advance(0)

	// Pinned Messages dialog (empty).
	a.pinnedOpen.Set(true)
	app.Advance(0)
	requireText("置顶消息")
	requireText("此房间暂无置顶消息。")
	a.pinnedOpen.Set(false)
	app.Advance(0)

	// Message Properties dialog.
	a.openMessageProperties(&state.Message{
		EventID:    "$evt1",
		RoomID:     rid,
		Sender:     "@bob:example.org",
		SenderName: "Bob",
		Body:       "Hello",
		Timestamp:  ts,
	})
	app.Advance(0)
	requireText("消息属性")
	requireText("事件 ID")
	requireText("房间 ID")
	requireText("发送者")
	requireText("时间戳")
	requireText("事件源码")
}

func TestStage4FormatHelpersLocalized(t *testing.T) {
	en := locales.In("en")
	zh := locales.In("zh-Hans")

	// Plurals: new messages & room updates.
	if got := formatNewMessagesLabel(en, 1); got != "1 new message" {
		t.Fatalf("en 1 new msg = %q", got)
	}
	if got := formatNewMessagesLabel(en, 4); got != "4 new messages" {
		t.Fatalf("en 4 new msgs = %q", got)
	}
	if got := formatNewMessagesLabel(zh, 4); got != "4 条新消息" {
		t.Fatalf("zh 4 new msgs = %q", got)
	}
	if got := en.MsgRoomUpdates(1); got != "1 room update" {
		t.Fatalf("en 1 room update = %q", got)
	}
	if got := zh.MsgRoomUpdates(5); got != "5 条房间动态" {
		t.Fatalf("zh 5 room updates = %q", got)
	}

	// Device trust state labels.
	trustCases := []struct {
		state id.TrustState
		en    string
		zh    string
	}{
		{id.TrustStateVerified, "Verified", "已验证"},
		{id.TrustStateCrossSignedVerified, "Verified", "已验证"},
		{id.TrustStateCrossSignedTOFU, "Trusted (TOFU)", "已信任（TOFU）"},
		{id.TrustStateCrossSignedUntrusted, "Key changed", "密钥已更改"},
		{id.TrustStateBlacklisted, "Blocked", "已屏蔽"},
		{id.TrustStateUnset, "Unverified", "未验证"},
	}
	for _, tc := range trustCases {
		if got := formatTrustStateLabel(en, tc.state); got != tc.en {
			t.Fatalf("en trust(%v) = %q, want %q", tc.state, got, tc.en)
		}
		if got := formatTrustStateLabel(zh, tc.state); got != tc.zh {
			t.Fatalf("zh trust(%v) = %q, want %q", tc.state, got, tc.zh)
		}
	}

	// Link hover & open labels.
	if got := formatLinkHoverTooltip(zh, "https://example.org/docs"); got != "打开 example.org\nhttps://example.org/docs" {
		t.Fatalf("zh link tooltip = %q", got)
	}
	if got := formatLinkMenuOpenLabel(zh, "https://example.org"); got != "打开 https://example.org" {
		t.Fatalf("zh link menu label = %q", got)
	}

	// Attachment title & meta fallbacks.
	audioMsg := &state.Message{MsgType: string(event.MsgAudio)}
	if got := attachmentTitle(zh, audioMsg); got != "音频" {
		t.Fatalf("zh audio title = %q", got)
	}
	if got := attachmentMeta(zh, audioMsg); got != "音频文件" {
		t.Fatalf("zh audio meta = %q", got)
	}
}

func TestStage5PickerRecentAndFilterLocalized(t *testing.T) {
	rid := id.RoomID("!stage5-picker:example.org")
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "Picker"}
	})
	prefs := config.DefaultPreferences()
	prefs.RecentStickers = []config.RecentCustomItem{
		{Shortcode: "wave", URL: "mxc://example.org/wave", PackName: "Cats"},
	}
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", prefs), st)
	a.SetInitialRoom(rid)
	a.stickerPacksFn = func(id.RoomID) []state.CustomEmojiPack {
		return []state.CustomEmojiPack{
			{
				ID:   "cats",
				Name: "Cats",
				Emojis: []state.CustomEmoji{
					{Shortcode: "wave", URL: "mxc://example.org/wave"},
				},
			},
		}
	}
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1100, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))
	app.Advance(0)

	app.Press("id:composer-emoji-button")
	app.Advance(0)
	app.Press("id:emoji-picker-tab-sticker")
	app.Advance(0)

	// Only a single localized sticker search input should exist, plus localized Recent header.
	if inputs := app.Query("label:搜索贴纸"); len(inputs) != 1 {
		t.Fatalf("expected 1 localized sticker search input, got %d", len(inputs))
	}
	if !slices.Contains(app.Texts(), "最近使用") {
		t.Fatalf("expected localized Recent section header in %v", app.Texts())
	}
	app.Type("label:搜索贴纸", "wave")
	app.Advance(0)
	if clears := app.Query("label:清除筛选"); len(clears) != 1 {
		t.Fatalf("expected localized Clear filter button, got %d", len(clears))
	}
}

func TestStage5PseudoLocaleAndNarrowLayout(t *testing.T) {
	rid := id.RoomID("!stage5-pseudo:example.org")
	ts := time.Date(2026, time.May, 15, 14, 30, 0, 0, time.Local)
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[rid] = &state.Room{ID: rid, Name: "General", MemberCount: 2}
		s.Members[rid] = []state.Member{
			{UserID: "@alice:example.org", DisplayName: "Alice", PowerLevel: 100},
			{UserID: "@bob:example.org", DisplayName: "Bob", PowerLevel: 0},
		}
		s.Typing[rid] = []string{"Bob"}
		s.Timelines[rid] = []*state.Message{
			{
				EventID:    "$m1",
				RoomID:     rid,
				Sender:     "@bob:example.org",
				SenderName: "Bob",
				Body:       "Hello from Bob",
				Timestamp:  ts,
			},
		}
		s.TimelineRev[rid] = 1
	})

	// 1. Wide en-XA pseudolocale check across main workspace and dialogs.
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(rid)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 720), nsgotest.Environment(core.Environment{Locale: "en-XA"}))
	app.Advance(0)

	pseudo := locales.In("en-XA")
	requireText := func(want string) {
		t.Helper()
		if !slices.Contains(app.Texts(), want) {
			t.Fatalf("expected en-XA text %q in %v", want, app.Texts())
		}
	}
	requireText(pseudo.SpaceHome())
	requireText(pseudo.ChatTypingOne("Bob"))
	requireText(pseudo.MembersTitle())
	requireText(pseudo.MembersCount(2))

	// Settings dialog under en-XA.
	a.openSettingsTab("appearance")
	app.Advance(0)
	requireText(pseudo.SettingsTabAppearance())
	requireText(pseudo.Language())
	app.Key("escape")
	app.Advance(0)

	// Join Room dialog under en-XA.
	a.joinOpen.Set(true)
	app.Advance(0)
	requireText(pseudo.RoomJoin())
	requireText(pseudo.ModalJoinDesc())
	a.joinOpen.Set(false)
	app.Advance(0)

	// 2. Narrow compact widths (<720pt) in both zh-Hans and en-XA.
	for _, tc := range []struct {
		locale string
		w, h   core.Points
	}{
		{"zh-Hans", 420, 720},
		{"en-XA", 420, 720},
		{"zh-Hans", 700, 600},
		{"en-XA", 700, 600},
	} {
		t.Run(tc.locale, func(t *testing.T) {
			na := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
			napp := nsgotest.Start(t, na.Root, nsgotest.Size(tc.w, tc.h), nsgotest.Environment(core.Environment{Locale: tc.locale}))
			na.mobilePane.Set("chat")
			napp.Advance(0)
			composer := napp.Find("id:chat-composer").WindowFrame()
			if composer.Size.Width <= 0 || composer.Origin.X+composer.Size.Width > tc.w+1 {
				t.Fatalf("composer overflow at %.0fx%.0f (%s): %+v", tc.w, tc.h, tc.locale, composer)
			}
			na.openSettingsTab("appearance")
			napp.Advance(0)
			if len(napp.Query("id:settings-language-select")) == 0 {
				napp.Press("text:" + locales.In(tc.locale).SettingsTabAppearance())
				napp.Advance(0)
			}
			langBtn := napp.Find("id:settings-language-select").WindowFrame()
			if langBtn.Size.Width <= 0 || langBtn.Origin.X+langBtn.Size.Width > tc.w+1 {
				t.Fatalf("language picker overflow at %.0fx%.0f (%s): %+v", tc.w, tc.h, tc.locale, langBtn)
			}
		})
	}
}

// TestPseudoLocaleCoversInvitesAndNotificationSettings renders the invite
// and notification screens in en-XA and fails on any visible text that did
// not come from the catalog or the fixture data.
func TestPseudoLocaleCoversInvitesAndNotificationSettings(t *testing.T) {
	now := time.Now()
	const (
		joined   = id.RoomID("!joined:example.org")
		roomInv  = id.RoomID("!inv:example.org")
		spaceInv = id.RoomID("!space:example.org")
	)
	st := loggedInStoreForI18nTest()
	st.WithLock(func(s *state.Store) {
		s.Rooms[joined] = &state.Room{ID: joined, Name: "General", SortingTimestamp: now}
		s.Invites[roomInv] = state.Invite{
			RoomID: roomInv, Name: "Book Club", Abbr: "B",
			Inviter: "@bob:example.org", InviterName: "Bob", ReceivedAt: now,
		}
		s.Invites[spaceInv] = state.Invite{
			RoomID: spaceInv, Name: "Guild", Abbr: "G", IsSpace: true,
			Inviter: "@carol:example.org", InviterName: "Carol", ReceivedAt: now,
		}
		s.RebuildSpacesLocked()
	})
	fixture := map[string]bool{
		"General": true, "Book Club": true, "Guild": true, "Bob": true, "Carol": true, "Alice": true,
		"B": true, "G": true, "A": true, "#": true, "example.org": true,
		// Theme names are product names and stay untranslated.
		"Catppuccin Mocha": true, "Catppuccin Latte": true,
	}
	byteSize := regexp.MustCompile(`^\d+(\.\d+)? (B|KB|MB|GB)$`)
	a := NewApp(config.Dirs{}, config.NewPrefsStore("", config.DefaultPreferences()), st)
	a.SetInitialRoom(joined)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 760), nsgotest.Environment(core.Environment{Locale: "en-XA"}))
	app.Advance(0)

	audit := func(screen string) {
		t.Helper()
		for _, s := range app.Texts() {
			s = strings.TrimSpace(s)
			if s == "" || fixture[s] || byteSize.MatchString(s) || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "@") || strings.HasPrefix(s, "!") {
				continue
			}
			if strings.IndexFunc(s, func(r rune) bool { return r < 0x80 && (r|0x20) >= 'a' && (r|0x20) <= 'z' }) < 0 {
				continue
			}
			t.Errorf("%s: text %q is not from the catalog", screen, s)
		}
	}

	audit("sidebar with invites")

	a.selectInvite(roomInv)
	app.Advance(0)
	audit("invite preview")

	a.blockInviteRoom.Set(roomInv)
	app.Advance(0)
	audit("decline and block dialog")
	a.blockInviteRoom.Set("")
	a.selectedInvite.Set("")
	app.Advance(0)

	for _, tab := range []string{"profile", "appearance", "notifications", "privacy", "storage", "devices", "development", "about"} {
		a.openSettingsTab(tab)
		app.Advance(0)
		audit("settings " + tab)
	}
	a.settingsOpen.Set(false)
	app.Advance(0)

	a.detailsData.Set(&matrix.RoomDetails{ID: joined, Name: "General"})
	a.detailsRoom.Set(joined)
	app.Advance(0)
	audit("room details")
}

func TestAuthCallbackCopyLocalized(t *testing.T) {
	zh := authCallbackCopyFor("zh-Hans", "")
	if zh.Lang != "zh-Hans" || zh.SignedInTitle != "已登录" || zh.Success == "" {
		t.Fatalf("explicit zh-Hans copy mismatch: %+v", zh)
	}
	fallback := authCallbackCopyFor("", "zh-CN")
	if fallback.Lang != "zh-Hans" || fallback.FailedTitle != "登录失败" || fallback.StateMismatch == "" {
		t.Fatalf("Accept-Language fallback copy mismatch: %+v", fallback)
	}
}
