// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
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
	a := NewApp(config.Dirs{Config: cfgDir}, config.DefaultPreferences(), st, nil)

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

	a.FlushPreferences()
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
	a.FlushPreferences()
	if got := config.LoadPreferences(cfgDir).Language; got != "" {
		t.Fatalf("persisted Language after reset = %q, want empty", got)
	}
}

func TestLanguageFollowsSystemEnvironment(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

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
	a := NewApp(config.Dirs{}, prefs, st, nil)

	app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	a.openSettingsTab("appearance")
	app.Advance(0)

	app.Find("text:配色方案")
	app.Find("text:语言")
	app.Find("text:简体中文")
}

func TestPseudoLocaleSmoke(t *testing.T) {
	st := loggedInStoreForI18nTest()
	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)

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
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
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
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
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
		s.SelectedRoom = rid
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

	a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
	app := nsgotest.Start(t, a.Root, nsgotest.Size(1280, 720), nsgotest.Environment(core.Environment{Locale: "en-US"}))
	app.Advance(0)

	app.Find("text:You: Photo")
	app.Find("text:Alice deleted Carol's message")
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
	app.Find("text:Alice 删除了 Carol 的消息")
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
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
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
		a := NewApp(config.Dirs{}, config.DefaultPreferences(), st, nil)
		app := nsgotest.Start(t, a.Root, nsgotest.Size(960, 680), nsgotest.Environment(core.Environment{Locale: "zh-Hans"}))

		app.Find("text:设备信息不一致，未完成验证。")
	})
}

func TestVlistInvalidateHeightsPreservesScrollAnchor(t *testing.T) {
	rid := id.RoomID("!vlist-lang:example.org")
	msgs := make([]*state.Message, 30)
	for i := range msgs {
		msgs[i] = &state.Message{
			EventID: id.EventID("$m" + string(rune('a'+i%26)) + string(rune('0'+i/26))),
			RoomID:  rid,
			Sender:  "@alice:example.org",
			Body:    "Hello world",
		}
	}
	v := newChatVirtualList(nil)
	v.OnViewportLayout(600, 400, false)
	v.SetMessages(rid, msgs, false)
	v.ScrollToIndexAt(12, 0, -15, false)
	v.ClearPin()

	// Record a measured height that differs from estimate, then invalidate.
	v.OnRowMeasured(messageRowKey(msgs[5]), v.offsets[5], 120, false)
	v.mu.Lock()
	anchorKey, anchorScreenY, ok := v.topAnchorLocked()
	if !ok {
		v.mu.Unlock()
		t.Fatal("expected valid top anchor before InvalidateHeights")
	}
	v.mu.Unlock()

	v.InvalidateHeights(false)

	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.heights) != 0 {
		t.Fatalf("expected heights cache cleared, got %d entries", len(v.heights))
	}
	idx := v.keyIndex[anchorKey]
	gotScreenY := v.offsets[idx] - v.scrollY
	if diff := gotScreenY - anchorScreenY; diff < -1 || diff > 1 {
		t.Fatalf("anchor screen Y shifted: before=%.1f after=%.1f", anchorScreenY, gotScreenY)
	}
}
