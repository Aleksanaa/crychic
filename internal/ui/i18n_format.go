// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

const (
	pillTokenA = "\uE001"
	pillTokenB = "\uE002"
)

func statusActorFallback(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return string(m.Sender)
}

func statusTargetFallback(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.StatusTargetName != "" {
		return m.StatusTargetName
	}
	return string(m.StatusTarget)
}

func formatStatusWithTokens(msgs locales.Messages, m *state.Message, actor, target string) string {
	if m == nil {
		return ""
	}
	reason := m.StatusReason
	switch m.StatusKind {
	case state.StatusMemberJoined:
		if reason != "" {
			return msgs.StatusMemberJoinedReason(actor, reason)
		}
		return msgs.StatusMemberJoined(actor)
	case state.StatusMemberLeft:
		if reason != "" {
			return msgs.StatusMemberLeftReason(actor, reason)
		}
		return msgs.StatusMemberLeft(actor)
	case state.StatusMemberInvited:
		if reason != "" {
			return msgs.StatusMemberInvitedReason(actor, target, reason)
		}
		return msgs.StatusMemberInvited(actor, target)
	case state.StatusMemberKicked:
		if reason != "" {
			return msgs.StatusMemberKickedReason(actor, target, reason)
		}
		return msgs.StatusMemberKicked(actor, target)
	case state.StatusMemberBanned:
		if reason != "" {
			return msgs.StatusMemberBannedReason(actor, target, reason)
		}
		return msgs.StatusMemberBanned(actor, target)
	case state.StatusMemberUnbanned:
		if reason != "" {
			return msgs.StatusMemberUnbannedReason(actor, target, reason)
		}
		return msgs.StatusMemberUnbanned(actor, target)
	case state.StatusMemberInviteWithdrawn:
		if reason != "" {
			return msgs.StatusMemberInviteWithdrawnReason(actor, target, reason)
		}
		return msgs.StatusMemberInviteWithdrawn(actor, target)
	case state.StatusMemberInviteRejected:
		if reason != "" {
			return msgs.StatusMemberInviteRejectedReason(actor, reason)
		}
		return msgs.StatusMemberInviteRejected(actor)
	case state.StatusMemberKnocked:
		if reason != "" {
			return msgs.StatusMemberKnockedReason(actor, reason)
		}
		return msgs.StatusMemberKnocked(actor)
	case state.StatusMemberKnockRetracted:
		if reason != "" {
			return msgs.StatusMemberKnockRetractedReason(actor, reason)
		}
		return msgs.StatusMemberKnockRetracted(actor)
	case state.StatusDisplayNameSet:
		return msgs.StatusDisplayNameSet(actor, m.StatusValue)
	case state.StatusDisplayNameChanged:
		return msgs.StatusDisplayNameChanged(actor, m.StatusPrevValue, m.StatusValue)
	case state.StatusDisplayNameRemoved:
		return msgs.StatusDisplayNameRemoved(actor)
	case state.StatusRoomCreated:
		return msgs.StatusRoomCreated(actor)
	case state.StatusSpaceCreated:
		return msgs.StatusSpaceCreated(actor)
	case state.StatusRoomNameChanged:
		return msgs.StatusRoomNameChanged(actor, m.StatusValue)
	case state.StatusRoomNameRemoved:
		return msgs.StatusRoomNameRemoved(actor)
	case state.StatusTopicChanged:
		return msgs.StatusTopicChanged(actor, m.StatusValue)
	case state.StatusTopicRemoved:
		return msgs.StatusTopicRemoved(actor)
	case state.StatusAvatarChanged:
		return msgs.StatusAvatarChanged(actor)
	case state.StatusAvatarRemoved:
		return msgs.StatusAvatarRemoved(actor)
	case state.StatusEncryptionEnabled:
		return msgs.StatusEncryptionEnabled(actor)
	case state.StatusJoinRuleUpdated:
		return msgs.StatusJoinRuleUpdated(actor)
	case state.StatusJoinRuleChanged:
		val := strings.ToLower(formatJoinRuleLabel(msgs, event.JoinRule(m.StatusValue)))
		if val == "" {
			return msgs.StatusJoinRuleUpdated(actor)
		}
		return msgs.StatusJoinRuleChanged(actor, val)
	case state.StatusHistoryVisUpdated:
		return msgs.StatusHistoryVisUpdated(actor)
	case state.StatusHistoryVisChanged:
		val := strings.ToLower(formatHistoryVisibilityLabel(msgs, event.HistoryVisibility(m.StatusValue)))
		if val == "" {
			return msgs.StatusHistoryVisUpdated(actor)
		}
		return msgs.StatusHistoryVisChanged(actor, val)
	case state.StatusGuestAccessAllowed:
		return msgs.StatusGuestAccessAllowed(actor)
	case state.StatusGuestAccessDisallowed:
		return msgs.StatusGuestAccessDisallowed(actor)
	case state.StatusCanonicalAliasSet:
		return msgs.StatusCanonicalAliasSet(actor, m.StatusValue)
	case state.StatusCanonicalAliasRemoved:
		return msgs.StatusCanonicalAliasRemoved(actor)
	case state.StatusPowerLevelsUpdated:
		return msgs.StatusPowerLevelsUpdated(actor)
	case state.StatusPinnedEventsUpdated:
		return msgs.StatusPinnedEventsUpdated(actor)
	case state.StatusRoomUpgraded:
		if m.StatusValue != "" {
			return msgs.StatusRoomUpgradedBody(actor, m.StatusValue)
		}
		return msgs.StatusRoomUpgraded(actor)
	case state.StatusServerACLUpdated:
		return msgs.StatusServerACLUpdated(actor)
	case state.StatusSpaceChildAdded:
		return msgs.StatusSpaceChildAdded(actor)
	case state.StatusSpaceChildRemoved:
		return msgs.StatusSpaceChildRemoved(actor)
	case state.StatusGenericUpdated:
		return msgs.StatusGenericUpdated(actor, m.StatusValue)
	case state.StatusCallVoiceInvite:
		return msgs.StatusCallVoiceInvite(actor)
	case state.StatusCallVideoInvite:
		return msgs.StatusCallVideoInvite(actor)
	case state.StatusCallAnswered:
		return msgs.StatusCallAnswered(actor)
	case state.StatusCallEnded:
		return msgs.StatusCallEnded(actor)
	case state.StatusCallMissed:
		return msgs.StatusCallMissed(actor)
	case state.StatusCallConnectionFailed:
		return msgs.StatusCallConnectionFailed(actor)
	case state.StatusCallBusy:
		return msgs.StatusCallBusy(actor)
	case state.StatusCallFailed:
		return msgs.StatusCallFailed(actor)
	case state.StatusCallRejected:
		return msgs.StatusCallRejected(actor)
	default:
		return m.Body
	}
}

func formatStatusPlainText(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	text := formatStatusWithTokens(msgs, m, statusActorFallback(m), statusTargetFallback(m))
	return strings.TrimSpace(text)
}

// buildStatusSpans formats a localized status line and splices clickable user
// pills at the exact {actor} and {target} positions for any language word order.
func buildStatusSpans(msgs locales.Messages, m *state.Message, actorPill, targetPill core.Node) []core.Span {
	if m == nil {
		return nil
	}
	actorArg := ""
	if m.Sender != "" && actorPill != nil {
		actorArg = pillTokenA
	} else {
		actorArg = statusActorFallback(m)
	}
	targetArg := ""
	if m.StatusTarget != "" && targetPill != nil {
		targetArg = pillTokenB
	} else {
		targetArg = statusTargetFallback(m)
	}

	templated := formatStatusWithTokens(msgs, m, actorArg, targetArg)
	if actorArg == "" {
		templated = strings.TrimLeft(templated, " ")
	}
	if templated == "" {
		return nil
	}

	return spliceTemplateSpans(templated,
		pillSlot{Token: pillTokenA, Text: statusActorFallback(m), Pill: actorPill},
		pillSlot{Token: pillTokenB, Text: statusTargetFallback(m), Pill: targetPill},
	)
}

// pillSlot is a pill that replaces Token in a localized template.
type pillSlot struct {
	Token string
	Text  string
	Pill  core.Node
}

// userWithIDSpans renders a template whose {user} is a pill for uid. The
// Matrix ID follows the pill when name differs from it, because display
// names can impersonate.
func userWithIDSpans(msgs locales.Messages, template func(user string) string, uid id.UserID, name string, pill core.Node) []core.Span {
	slot := pillTokenA
	if name != "" && name != string(uid) {
		slot = msgs.UserNameWithID(pillTokenA, string(uid))
	} else {
		name = string(uid)
	}
	return spliceTemplateSpans(template(slot), pillSlot{Token: pillTokenA, Text: name, Pill: pill})
}

// spliceTemplateSpans splits templated at each slot's token and puts the
// slot's pill there, so pills follow each language's word order.
func spliceTemplateSpans(templated string, slots ...pillSlot) []core.Span {
	var spans []core.Span
	for templated != "" {
		next, slot := -1, -1
		for i, s := range slots {
			if at := strings.Index(templated, s.Token); at >= 0 && (next < 0 || at < next) {
				next, slot = at, i
			}
		}
		if next < 0 {
			spans = append(spans, core.Span{Content: templated})
			break
		}
		if next > 0 {
			spans = append(spans, core.Span{Content: templated[:next]})
		}
		s := slots[slot]
		spans = append(spans, core.Span{
			Content:    s.Text,
			Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: s.Pill,
		})
		templated = templated[next+len(s.Token):]
	}
	return spans
}

func formatRedactedMessage(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return msgs.MsgDeletedGeneric()
	}
	return formatRedactedWithNames(msgs, m, m.RedactedByName, m.SenderName)
}

// buildRedactedSpans formats the deleted-message line with the redactor and
// the original sender as pills.
func buildRedactedSpans(msgs locales.Messages, m *state.Message, redactorPill, senderPill core.Node) []core.Span {
	if m == nil {
		return []core.Span{{Content: msgs.MsgDeletedGeneric()}}
	}
	return spliceTemplateSpans(formatRedactedWithNames(msgs, m, pillTokenA, pillTokenB),
		pillSlot{Token: pillTokenA, Text: m.RedactedByName, Pill: redactorPill},
		pillSlot{Token: pillTokenB, Text: m.SenderName, Pill: senderPill},
	)
}

// formatRedactedWithNames picks the deleted-message wording from m and fills
// it with redactor and sender, which stand for m's redactor and sender.
func formatRedactedWithNames(msgs locales.Messages, m *state.Message, redactor, sender string) string {
	reason := strings.TrimSpace(m.RedactedReason)
	switch {
	case m.RedactedBySender != "" && m.RedactedByName != "":
		if m.Sender == "" || m.RedactedBySender == m.Sender || m.SenderName == "" {
			if reason != "" {
				return msgs.MsgDeletedSelfReason(redactor, reason)
			}
			return msgs.MsgDeletedSelf(redactor)
		}
		if reason != "" {
			return msgs.MsgDeletedOtherReason(redactor, sender, reason)
		}
		return msgs.MsgDeletedOther(redactor, sender)
	case m.SenderName != "":
		if reason != "" {
			return msgs.MsgDeletedSelfReason(sender, reason)
		}
		return msgs.MsgDeletedSelf(sender)
	default:
		if reason != "" {
			return msgs.MsgDeletedGenericReason(reason)
		}
		return msgs.MsgDeletedGeneric()
	}
}

func formatMessageBodyText(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.IsRedacted {
		return formatRedactedMessage(msgs, m)
	}
	if m.DecryptionError != "" {
		return msgs.MsgUnableToDecryptDetail(m.DecryptionError)
	}
	return m.Body
}

func formatMessagePreview(msgs locales.Messages, p state.MessagePreview) (sender, text string) {
	if p.SenderSelf {
		sender = msgs.PreviewYou()
	} else {
		sender = p.SenderName
	}
	switch p.Kind {
	case state.PreviewNone:
		return "", ""
	case state.PreviewStatus:
		return "", formatStatusPlainText(msgs, p.Status)
	case state.PreviewRedacted:
		return sender, msgs.MsgDeletedGeneric()
	case state.PreviewDecryptionError:
		return sender, msgs.MsgUnableToDecrypt()
	case state.PreviewSticker:
		return sender, msgs.PreviewSticker()
	case state.PreviewImage:
		return sender, msgs.PreviewPhoto()
	case state.PreviewVideo:
		return sender, msgs.PreviewVideo()
	case state.PreviewAudio:
		return sender, msgs.PreviewAudio()
	case state.PreviewFile:
		if p.Text != "" {
			return sender, p.Text
		}
		return sender, msgs.PreviewFile()
	case state.PreviewEmote:
		if p.Forwarded {
			// The emote acts out the original sender, under the forwarder.
			who := p.EmoteActorName
			if who == "" {
				who = msgs.MsgForwardGenericActor()
			}
			if p.Text == "" {
				return sender, ""
			}
			return sender, msgs.PreviewEmote(who, p.Text)
		}
		who := sender
		if who == "" {
			who = p.EmoteActorName
		}
		if who != "" && p.Text != "" {
			return "", msgs.PreviewEmote(who, p.Text)
		}
		return "", p.Text
	case state.PreviewLocation:
		return sender, formatLocationPreview(msgs, p.Text)
	case state.PreviewMessage:
		return sender, msgs.PreviewMessage()
	case state.PreviewLoadingPinned:
		return "", msgs.PreviewLoadingPinned()
	case state.PreviewText:
		return sender, p.Text
	default:
		return sender, p.Text
	}
}

func formatLocationPreview(msgs locales.Messages, description string) string {
	if description == "" {
		return msgs.PreviewLocation()
	}
	return msgs.PreviewLocationDescription(description)
}

func formatReplySenderName(msgs locales.Messages, ref *state.ReplyRef) string {
	if ref == nil {
		return ""
	}
	if ref.SenderName != "" {
		return ref.SenderName
	}
	return msgs.PreviewReply()
}

func formatReplyRefSnippet(msgs locales.Messages, ref *state.ReplyRef) string {
	if ref == nil {
		return ""
	}
	if ref.IsRedacted {
		return msgs.MsgDeletedGeneric()
	}
	if ref.MsgType == string(event.MsgLocation) {
		return formatLocationPreview(msgs, ref.Snippet)
	}
	if ref.Snippet != "" {
		return ref.Snippet
	}
	if ref.IsSticker {
		return msgs.PreviewSticker()
	}
	switch ref.MsgType {
	case string(event.MsgImage):
		return msgs.PreviewImage()
	case string(event.MsgVideo):
		return msgs.PreviewVideo()
	case string(event.MsgAudio):
		return msgs.PreviewAudio()
	case string(event.MsgFile):
		return msgs.PreviewFile()
	}
	if !ref.Resolved {
		return msgs.PreviewOriginalMessage()
	}
	return msgs.PreviewMessage()
}

func formatPinnedSnippet(msgs locales.Messages, pm state.PinnedMessage) string {
	if pm.Preview.Kind != state.PreviewNone {
		_, text := formatMessagePreview(msgs, pm.Preview)
		return text
	}
	if pm.Snippet != "" {
		return pm.Snippet
	}
	return msgs.PreviewMessage()
}

func memberRoleTier(powerLevel int) int {
	switch {
	case powerLevel >= 100:
		return 2
	case powerLevel >= 50:
		return 1
	default:
		return 0
	}
}

func memberRoleKey(tier int) string {
	switch tier {
	case 2:
		return "hdr:admin"
	case 1:
		return "hdr:mod"
	default:
		return "hdr:member"
	}
}

func formatMemberRoleHeader(msgs locales.Messages, tier int) string {
	switch tier {
	case 2:
		return msgs.MemberRoleAdmins()
	case 1:
		return msgs.MemberRoleModerators()
	default:
		return msgs.MemberRoleMembers()
	}
}

func formatPowerLevelRole(msgs locales.Messages, level int) string {
	s := strconv.Itoa(level)
	switch {
	case level >= 100:
		return msgs.RoleAdminLevel(s)
	case level >= 50:
		return msgs.RoleModeratorLevel(s)
	default:
		return msgs.RoleMemberLevel(s)
	}
}

func formatJoinRuleLabel(msgs locales.Messages, r event.JoinRule) string {
	switch r {
	case event.JoinRulePublic:
		return msgs.JoinRulePublic()
	case event.JoinRuleInvite:
		return msgs.JoinRuleInvite()
	case event.JoinRuleKnock:
		return msgs.JoinRuleKnock()
	case event.JoinRuleRestricted:
		return msgs.JoinRuleRestricted()
	case event.JoinRuleKnockRestricted:
		return msgs.JoinRuleKnockRestricted()
	case event.JoinRulePrivate:
		return msgs.JoinRulePrivate()
	default:
		return string(r)
	}
}

func formatHistoryVisibilityLabel(msgs locales.Messages, v event.HistoryVisibility) string {
	switch v {
	case event.HistoryVisibilityWorldReadable:
		return msgs.HistoryVisWorldReadable()
	case event.HistoryVisibilityShared:
		return msgs.HistoryVisShared()
	case event.HistoryVisibilityInvited:
		return msgs.HistoryVisInvited()
	case event.HistoryVisibilityJoined:
		return msgs.HistoryVisJoined()
	default:
		return string(v)
	}
}

func formatGuestAccessLabel(msgs locales.Messages, g event.GuestAccess) string {
	switch g {
	case event.GuestAccessCanJoin:
		return msgs.GuestAccessAllowed()
	case event.GuestAccessForbidden:
		return msgs.GuestAccessForbidden()
	default:
		return ""
	}
}

func formatEncryptionLabel(msgs locales.Messages, alg id.Algorithm) string {
	if alg == "" || alg == id.AlgorithmMegolmV1 {
		return msgs.EncryptionE2EE()
	}
	return msgs.EncryptionE2EEAlg(string(alg))
}

func formatVerificationCancelReason(msgs locales.Messages, kind state.VerificationCancelKind) string {
	switch kind {
	case state.VerifyCancelTimeout:
		return msgs.VerifyCancelTimeout()
	case state.VerifyCancelMismatch:
		return msgs.VerifyCancelMismatch()
	case state.VerifyCancelUser:
		return msgs.VerifyCancelUser()
	case state.VerifyCancelUnsupported:
		return msgs.VerifyCancelUnsupported()
	case state.VerifyCancelKeyTransfer:
		return msgs.VerifyCancelKeyTransfer()
	default:
		return msgs.VerifyCancelOther()
	}
}

// formatSASEmojiName maps the 64 Matrix spec SAS emoji English names to
// localized display labels, preserving unrecognized names verbatim.
func formatSASEmojiName(msgs locales.Messages, specName string) string {
	switch specName {
	case "Dog":
		return msgs.SasEmojiDog()
	case "Cat":
		return msgs.SasEmojiCat()
	case "Lion":
		return msgs.SasEmojiLion()
	case "Horse":
		return msgs.SasEmojiHorse()
	case "Unicorn":
		return msgs.SasEmojiUnicorn()
	case "Pig":
		return msgs.SasEmojiPig()
	case "Elephant":
		return msgs.SasEmojiElephant()
	case "Rabbit":
		return msgs.SasEmojiRabbit()
	case "Panda":
		return msgs.SasEmojiPanda()
	case "Rooster":
		return msgs.SasEmojiRooster()
	case "Penguin":
		return msgs.SasEmojiPenguin()
	case "Turtle":
		return msgs.SasEmojiTurtle()
	case "Fish":
		return msgs.SasEmojiFish()
	case "Octopus":
		return msgs.SasEmojiOctopus()
	case "Butterfly":
		return msgs.SasEmojiButterfly()
	case "Flower":
		return msgs.SasEmojiFlower()
	case "Tree":
		return msgs.SasEmojiTree()
	case "Cactus":
		return msgs.SasEmojiCactus()
	case "Mushroom":
		return msgs.SasEmojiMushroom()
	case "Globe":
		return msgs.SasEmojiGlobe()
	case "Moon":
		return msgs.SasEmojiMoon()
	case "Cloud":
		return msgs.SasEmojiCloud()
	case "Fire":
		return msgs.SasEmojiFire()
	case "Banana":
		return msgs.SasEmojiBanana()
	case "Apple":
		return msgs.SasEmojiApple()
	case "Strawberry":
		return msgs.SasEmojiStrawberry()
	case "Corn":
		return msgs.SasEmojiCorn()
	case "Pizza":
		return msgs.SasEmojiPizza()
	case "Cake":
		return msgs.SasEmojiCake()
	case "Heart":
		return msgs.SasEmojiHeart()
	case "Smiley":
		return msgs.SasEmojiSmiley()
	case "Robot":
		return msgs.SasEmojiRobot()
	case "Hat":
		return msgs.SasEmojiHat()
	case "Glasses":
		return msgs.SasEmojiGlasses()
	case "Spanner":
		return msgs.SasEmojiSpanner()
	case "Santa":
		return msgs.SasEmojiSanta()
	case "Thumbs Up":
		return msgs.SasEmojiThumbsUp()
	case "Umbrella":
		return msgs.SasEmojiUmbrella()
	case "Hourglass":
		return msgs.SasEmojiHourglass()
	case "Clock":
		return msgs.SasEmojiClock()
	case "Gift":
		return msgs.SasEmojiGift()
	case "Light Bulb":
		return msgs.SasEmojiLightBulb()
	case "Book":
		return msgs.SasEmojiBook()
	case "Pencil":
		return msgs.SasEmojiPencil()
	case "Paperclip":
		return msgs.SasEmojiPaperclip()
	case "Scissors":
		return msgs.SasEmojiScissors()
	case "Lock":
		return msgs.SasEmojiLock()
	case "Key":
		return msgs.SasEmojiKey()
	case "Hammer":
		return msgs.SasEmojiHammer()
	case "Telephone":
		return msgs.SasEmojiTelephone()
	case "Flag":
		return msgs.SasEmojiFlag()
	case "Train":
		return msgs.SasEmojiTrain()
	case "Bicycle":
		return msgs.SasEmojiBicycle()
	case "Aeroplane":
		return msgs.SasEmojiAeroplane()
	case "Rocket":
		return msgs.SasEmojiRocket()
	case "Trophy":
		return msgs.SasEmojiTrophy()
	case "Ball":
		return msgs.SasEmojiBall()
	case "Guitar":
		return msgs.SasEmojiGuitar()
	case "Trumpet":
		return msgs.SasEmojiTrumpet()
	case "Bell":
		return msgs.SasEmojiBell()
	case "Anchor":
		return msgs.SasEmojiAnchor()
	case "Headphones":
		return msgs.SasEmojiHeadphones()
	case "Folder":
		return msgs.SasEmojiFolder()
	case "Pin":
		return msgs.SasEmojiPin()
	default:
		return specName
	}
}

func formatSlashCommandMeta(msgs locales.Messages, name string) (usage, desc string) {
	switch name {
	case "me":
		return msgs.CmdUsageMe(), msgs.CmdDescMe()
	case "notice":
		return msgs.CmdUsageMessage(), msgs.CmdDescNotice()
	case "plain":
		return msgs.CmdUsageMessage(), msgs.CmdDescPlain()
	case "html":
		return msgs.CmdUsageHTML(), msgs.CmdDescHTML()
	case "rawmsg":
		return msgs.CmdUsageJSON(), msgs.CmdDescRawMsg()
	case "shrug":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescShrug()
	case "tableflip":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescTableflip()
	case "unflip":
		return msgs.CmdUsageOptMessage(), msgs.CmdDescUnflip()
	case "join":
		return msgs.CmdUsageRoom(), msgs.CmdDescJoin()
	case "leave":
		return "", msgs.CmdDescLeave()
	case "invite":
		return msgs.CmdUsageUser(), msgs.CmdDescInvite()
	case "kick":
		return msgs.CmdUsageUserReason(), msgs.CmdDescKick()
	case "ban":
		return msgs.CmdUsageUserReason(), msgs.CmdDescBan()
	case "unban":
		return msgs.CmdUsageUser(), msgs.CmdDescUnban()
	case "topic":
		return msgs.CmdUsageText(), msgs.CmdDescTopic()
	case "roomname":
		return msgs.CmdUsageName(), msgs.CmdDescRoomName()
	case "nick":
		return msgs.CmdUsageName(), msgs.CmdDescNick()
	case "myroomnick":
		return msgs.CmdUsageName(), msgs.CmdDescMyRoomNick()
	case "discardsession":
		return "", msgs.CmdDescDiscardSession()
	default:
		return "", ""
	}
}

func formatCommandFeedback(msgs locales.Messages, res matrix.CommandResult) string {
	switch res.FeedbackKind {
	case matrix.CmdFeedbackJoined:
		return msgs.CmdFeedbackJoined(res.FeedbackTarget)
	case matrix.CmdFeedbackLeft:
		return msgs.CmdFeedbackLeft()
	case matrix.CmdFeedbackInvited:
		return msgs.CmdFeedbackInvited(res.FeedbackTarget)
	case matrix.CmdFeedbackKicked:
		return msgs.CmdFeedbackKicked(res.FeedbackTarget)
	case matrix.CmdFeedbackBanned:
		return msgs.CmdFeedbackBanned(res.FeedbackTarget)
	case matrix.CmdFeedbackUnbanned:
		return msgs.CmdFeedbackUnbanned(res.FeedbackTarget)
	case matrix.CmdFeedbackTopicUpdated:
		return msgs.CmdFeedbackTopicUpdated()
	case matrix.CmdFeedbackRoomNameUpdated:
		return msgs.CmdFeedbackRoomNameUpdated()
	case matrix.CmdFeedbackDisplayNameUpdated:
		return msgs.CmdFeedbackDisplayNameUpdated()
	case matrix.CmdFeedbackRoomDisplayNameUpdated:
		return msgs.CmdFeedbackRoomDisplayNameUpdated()
	case matrix.CmdFeedbackOutboundSessionReset:
		return msgs.CmdFeedbackOutboundSessionReset()
	default:
		return ""
	}
}

// formatMatrixError localizes known common client-side errors while passing
// homeserver/Matrix error text through verbatim.
func formatMatrixError(msgs locales.Messages, err error) string {
	if err == nil {
		return ""
	}
	var cmdErr *matrix.CommandError
	if errors.As(err, &cmdErr) {
		switch cmdErr.Kind {
		case matrix.CmdErrUsage:
			usage, _ := formatSlashCommandMeta(msgs, cmdErr.Cmd)
			if usage == "" {
				usage = msgs.CmdUsageMessage()
			}
			return msgs.ErrCmdUsage(cmdErr.Cmd, usage)
		case matrix.CmdErrUnknown:
			return msgs.ErrCmdUnknown(cmdErr.Cmd)
		case matrix.CmdErrRawMsgJSON:
			if cmdErr.Err != nil {
				return msgs.ErrCmdRawMsgJSONDetail(cmdErr.Err.Error())
			}
			return msgs.ErrCmdRawMsgJSON()
		}
	}
	var botErr *matrix.BotCommandError
	if errors.As(err, &botErr) {
		cmd := botErr.Command.Command
		switch botErr.Kind {
		case matrix.BotCmdErrArgs, matrix.BotCmdErrAmbiguousAliases:
			return msgs.ErrCmdUsage(cmd+string(botErr.Command.Bot), botCommandUsage(botErr.Command))
		case matrix.BotCmdErrAmbiguous:
			return msgs.ErrBotCmdAmbiguous(cmd, string(botErr.Command.Bot))
		}
	}
	var tooLarge *matrix.UploadTooLargeError
	if errors.As(err, &tooLarge) {
		return msgs.ErrUploadTooLarge(formatByteSize(tooLarge.Size), formatByteSize(tooLarge.Limit))
	}
	var authErr *matrix.AuthServerError
	if errors.As(err, &authErr) {
		switch authErr.Kind {
		case matrix.AuthServerUnreachable:
			detail := ""
			if authErr.Err != nil {
				detail = authErr.Err.Error()
			}
			return msgs.ErrAuthUnreachable(authErr.Server, detail)
		case matrix.AuthServerNoLoginMethod:
			return msgs.ErrAuthNoLoginMethod(authErr.Server)
		}
	}
	switch {
	case errors.Is(err, matrix.ErrDeviceCodeExpired):
		return msgs.LoginDeviceCodeExpired()
	case errors.Is(err, matrix.ErrDeviceCodeDenied):
		return msgs.LoginDeviceCodeDenied()
	case errors.Is(err, matrix.ErrAuthEnterHomeserver):
		return msgs.LoginErrEnterHomeserver()
	case errors.Is(err, matrix.ErrAuthBrowserUnsupported):
		return msgs.ErrAuthBrowserUnsupported()
	case errors.Is(err, matrix.ErrAuthDeviceUnsupported):
		return msgs.ErrAuthDeviceUnsupported()
	case errors.Is(err, matrix.ErrRoomNameRequired):
		return msgs.CreateRoomNameRequired()
	case errors.Is(err, matrix.ErrRoomCreationUncertain):
		return msgs.CreateRoomUncertain()
	case errors.Is(err, matrix.ErrClientUnavailable):
		return msgs.ErrClientUnavailable()
	case errors.Is(err, matrix.ErrDirectoryTimeout):
		return msgs.ErrDirectoryTimeout()
	case errors.Is(err, matrix.ErrNoRoomSelected):
		return msgs.ErrNoRoomSelected()
	case errors.Is(err, matrix.ErrCryptoStoreUnavailable):
		return msgs.ErrCryptoStoreUnavailable()
	case errors.Is(err, matrix.ErrNotLoggedIn):
		return msgs.ErrNotLoggedIn()
	case errors.Is(err, matrix.ErrVerifyInProgress):
		return msgs.ErrVerifyInProgress()
	case errors.Is(err, matrix.ErrVerifyNoRequest):
		return msgs.ErrVerifyNoRequest()
	case errors.Is(err, matrix.ErrVerifyNothingConfirm):
		return msgs.ErrVerifyNothingConfirm()
	case errors.Is(err, matrix.ErrVerifyEmojiUnavailable):
		return msgs.ErrVerifyEmojiUnavailable()
	case errors.Is(err, matrix.ErrNotifyRulesNotLoaded):
		return msgs.ErrNotifyRulesNotLoaded()
	case errors.Is(err, matrix.ErrMediaTooLarge):
		return msgs.ErrMediaTooLarge()
	case errors.Is(err, matrix.ErrImageTooLarge):
		return msgs.ErrImageTooLarge()
	case errors.Is(err, matrix.ErrNotifyKeywordSlash):
		return msgs.SettingsNotifKeywordSlash()
	case errors.Is(err, matrix.ErrReportUnsupported):
		return msgs.ErrReportUnsupported()
	case errors.Is(err, matrix.ErrInviteBlocked), matrix.IsInviteBlockedError(err):
		return msgs.ErrInviteBlocked()
	case errors.Is(err, matrix.ErrInvalidTimeZone):
		return msgs.ErrInvalidTimeZone()
	case errors.Is(err, matrix.ErrTimeZoneUnsupported):
		return msgs.ErrTimeZoneUnsupported()
	case errors.Is(err, matrix.ErrIgnoreSelf):
		return msgs.ErrIgnoreSelf()
	case errors.Is(err, matrix.ErrCannotLeaveServerNoticeRoom):
		return msgs.ErrCannotLeaveServerNoticeRoom()
	case errors.Is(err, matrix.ErrJumpDateNoMessages):
		return msgs.ErrJumpDateNoMessages()
	case errors.Is(err, matrix.ErrJumpDateUnsupported):
		return msgs.ErrJumpDateUnsupported()
	case errors.Is(err, matrix.ErrCannotForward):
		return msgs.ErrCannotForward()
	case errors.Is(err, matrix.ErrForwardTooLarge):
		return msgs.ErrForwardTooLarge()
	case errors.Is(err, matrix.ErrNoRoomKeys):
		return msgs.ErrNoRoomKeys()
	case errors.Is(err, matrix.ErrKeyFileInvalid):
		return msgs.ErrKeyFileInvalid()
	case errors.Is(err, matrix.ErrKeyFilePassphrase):
		return msgs.ErrKeyFilePassphrase()
	default:
		return err.Error()
	}
}

// formatUserLocalTime formats a validated IANA time zone and the user's current
// local clock time in the active UI locale. Invalid or empty values return ok=false.
func formatUserLocalTime(msgs locales.Messages, tz string, now time.Time) (clockText, zoneText string, ok bool) {
	loc, valid := matrix.ParseTimeZone(tz)
	if !valid {
		return "", "", false
	}
	inLoc := now.In(loc)
	if inLoc.Year() == now.Year() && inLoc.YearDay() == now.YearDay() {
		clockText = msgs.TimeShort(inLoc)
	} else {
		clockText = msgs.DetailsLocalTimeWeekday(inLoc)
	}
	_, offsetSec := inLoc.Zone()
	offset := matrix.FormatUTCOffset(offsetSec)
	if tz == offset {
		zoneText = tz
	} else {
		zoneText = msgs.DetailsTimeZoneOffset(tz, offset)
	}
	return clockText, zoneText, true
}

func formatTrustStateLabel(msgs locales.Messages, t id.TrustState) string {
	switch t {
	case id.TrustStateVerified, id.TrustStateCrossSignedVerified:
		return msgs.TrustVerified()
	case id.TrustStateCrossSignedTOFU:
		return msgs.TrustTOFU()
	case id.TrustStateCrossSignedUntrusted:
		return msgs.TrustKeyChanged()
	case id.TrustStateBlacklisted:
		return msgs.TrustBlocked()
	default:
		return msgs.TrustUnverified()
	}
}
