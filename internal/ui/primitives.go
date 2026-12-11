// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
	"mvdan.cc/xurls/v2"

	"crychic/internal/config"
	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

// lightboxTarget holds the image currently open in the full-size preview dialog.
type lightboxTarget struct {
	EventID   id.EventID
	RoomID    id.RoomID
	UploadID  int    // > 0 when previewing a pending composer image upload
	LocalPath string // local file path when previewing a pending upload
	MXC       id.ContentURIString
	EncFile   *event.EncryptedFileInfo
	Caption   string
	Filename  string
	MIME      string
	IsSticker bool
	IsVideo   bool
	// Thumb names the picture the timeline shows for the message, which
	// stands in while the viewer loads its own.
	Thumb           matrix.MediaRef
	Size            int64
	Width           int
	Height          int
	Sender          id.UserID
	SenderName      string
	SenderAbbr      string
	SenderAvatarMXC id.ContentURIString
	SenderColorIdx  int
	Timestamp       time.Time
}

func lightboxTargetFromMessage(m *state.Message) *lightboxTarget {
	if m == nil {
		return nil
	}
	return &lightboxTarget{
		EventID:         m.EventID,
		RoomID:          m.RoomID,
		MXC:             m.MediaMXC,
		EncFile:         m.MediaFile,
		Caption:         m.Body,
		Filename:        m.MediaFilename,
		MIME:            m.MediaMime,
		IsSticker:       m.IsSticker,
		IsVideo:         isVideoMessage(m),
		Thumb:           messageMediaRef(m, inlineImageMaxEdge),
		Size:            m.MediaSize,
		Width:           m.MediaWidth,
		Height:          m.MediaHeight,
		Sender:          m.Sender,
		SenderName:      m.SenderName,
		SenderAbbr:      m.SenderAbbr,
		SenderAvatarMXC: m.SenderAvatarMXC,
		SenderColorIdx:  m.SenderColorIdx,
		Timestamp:       m.Timestamp,
	}
}

func coreAppearance(mode config.AppearanceMode) core.Appearance {
	switch mode {
	case config.AppearanceLight:
		return core.AppearanceLight
	case config.AppearanceDark:
		return core.AppearanceDark
	default:
		return core.AppearanceSystem
	}
}

func (a *App) initThemeSignals(cx *core.Scope, prefs config.Preferences) {
	a.appearance = core.NewSignal(cx, prefs.Appearance)
	a.colorScheme = core.NewSignal(cx, prefs.ColorScheme)
	a.accentColor = core.NewSignal(cx, prefs.Accent)
}

func (a *App) isDark() bool {
	if a.appearance != nil {
		switch a.appearance.Get() {
		case config.AppearanceLight:
			return false
		case config.AppearanceDark:
			return true
		}
	}
	a.scopeMu.RLock()
	rcx := a.rootCx
	a.scopeMu.RUnlock()
	if rcx != nil {
		return rcx.Dark()
	}
	return true
}

func (a *App) palette() Palette {
	scheme := config.SchemeCatppuccin
	if a.colorScheme != nil {
		scheme = a.colorScheme.Get()
	}
	accent := config.AccentDefault
	if a.accentColor != nil {
		accent = a.accentColor.Get()
	}
	return PaletteForScheme(scheme, a.isDark(), accent)
}

// languageDisplayName names lang in itself, or "Follow system" in the active language for "".
func (a *App) languageDisplayName(cx *core.Scope, lang string) string {
	if lang == "" {
		return locales.LanguageSystem(cx)
	}
	return locales.In(lang).LanguageName()
}

func (a *App) tooltip(text string) core.Node {
	if text == "" {
		return nil
	}
	return a.tooltipBubble(text, nil)
}

func (a *App) tooltipFunc(text func() string) core.Node {
	if text == nil {
		return nil
	}
	return a.tooltipBubble("", text)
}

func (a *App) tooltipBubble(text string, textFunc func() string) core.Node {
	return core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			return core.Style{
				Background:   p.PopoverBG,
				BorderWidth:  1,
				BorderColor:  p.CardBorder,
				CornerRadius: 6,
				BorderCurve:  core.BorderCurveContinuous,
				Padding:      core.Symmetric(4, 8),
				MaxWidth:     core.Pt(280),
				Shadows: []core.BoxShadow{
					{Offset: core.Point{Y: 2}, Blur: 8, Color: p.ShadowColor},
				},
			}
		},
		Children: []core.Node{
			core.Text{
				Content:     text,
				ContentFunc: textFunc,
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Color:      p.Text,
						FontSize:   12,
						FontWeight: core.FontWeightMedium,
					}
				},
			},
		},
	}
}

func (a *App) sectionHeader(cx *core.Scope, title func() string, collapsed func() bool, setCollapsed func(bool)) core.Node {
	return core.View{
		OnPress: func(core.PressEvent) {
			setCollapsed(!collapsed())
		},
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Edges{Left: 10, Top: 12, Right: 8, Bottom: 5},
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: title,
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   12,
						FontWeight: core.FontWeightBold,
						Color:      a.palette().Overlay1,
					}
				},
			},
			core.Dynamic(func(cx *core.Scope) core.Node {
				ic := lucide.ChevronDown()
				if collapsed() {
					ic = lucide.ChevronRight()
				}
				return core.Icon{
					SVG: ic,
					StyleFunc: func() core.Style {
						return core.Style{FontSize: 13, Color: a.palette().Overlay1}
					},
				}
			}),
		},
	}
}

func formatSidebarTimestamp(msgs locales.Messages, t time.Time) string {
	return formatSidebarTimestampAt(msgs, t, time.Now())
}

func formatSidebarTimestampAt(msgs locales.Messages, t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	local := t.Local()
	nowLocal := now.Local()
	y1, m1, d1 := local.Date()
	y2, m2, d2 := nowLocal.Date()
	if y1 == y2 && m1 == m2 && d1 == d2 {
		return msgs.TimeShort(local)
	}
	yesterday := nowLocal.AddDate(0, 0, -1)
	yy, ym, yd := yesterday.Date()
	if y1 == yy && m1 == ym && d1 == yd {
		return msgs.DateYesterday()
	}
	if nowLocal.Sub(local) > 0 && nowLocal.Sub(local) < 6*24*time.Hour {
		return msgs.DateWeekdayShort(local)
	}
	if y1 == y2 {
		return msgs.DateMonthDay(local)
	}
	return msgs.DateYearMonthDay(local)
}

func (a *App) adwIconButtonFunc(cx *core.Scope, svg func() *core.SVG, tip func() string, active func() bool, onPress func()) core.Node {
	return core.View{
		LabelFunc: tip,
		Tooltip:   a.tooltipFunc(tip),
		OnPress:   func(core.PressEvent) { onPress() },
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if active != nil && active() {
				bg = p.ActiveBG
			}
			return core.Style{
				Width:          core.Pt(32),
				Height:         core.Pt(32),
				CornerRadius:   7,
				Background:     bg,
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
				Hover:          &core.Style{Background: p.HoverBG},
			}
		},
		Children: []core.Node{
			core.Icon{
				SVG: svg(),
				StyleFunc: func() core.Style {
					p := a.palette()
					c := p.Subtext1
					if active != nil && active() {
						c = p.Text
					}
					return core.Style{FontSize: 16, Color: c}
				},
			},
		},
	}
}

type adwPopupSpec struct {
	Open         func() bool
	OnOpenChange func(open bool, reason base.Reason)
	Title        string
	TitleFunc    func() string
	Label        string
	LabelFunc    func() string
	Width        core.Points
	Height       core.Points
	Immersive    bool
	HeaderExtra  []core.Node
	Overlay      []core.Node
	Body         []core.Node
	Footer       []core.Node
}

// adwPopup renders a unified modal popup following the Downloads dialog chrome:
// Bare nsui.Dialog, SidebarBG matte surface, 48pt header bar (or immersive
// floating close button), and an optional bottom action bar.
func (a *App) adwPopup(cx *core.Scope, spec adwPopupSpec) core.Node {
	label := spec.Label
	labelFunc := spec.LabelFunc
	if labelFunc == nil && label == "" {
		if spec.TitleFunc != nil {
			labelFunc = spec.TitleFunc
		} else {
			label = spec.Title
		}
	}
	closeDialog := func() {
		if spec.OnOpenChange != nil {
			spec.OnOpenChange(false, 0)
		}
	}

	var children []core.Node
	if spec.Immersive {
		stageChildren := make([]core.Node, 0, len(spec.Body)+len(spec.Overlay)+1)
		stageChildren = append(stageChildren, spec.Body...)
		stageChildren = append(stageChildren, spec.Overlay...)
		stageChildren = append(stageChildren, core.View{
			Style: core.Style{
				Position: core.Absolute,
				Top:      core.Pt(8),
				Right:    core.Pt(10),
			},
			Children: []core.Node{a.adwCloseButton(cx, closeDialog)},
		})
		children = append(children, core.View{
			Style: core.Style{
				FlexGrow:   1,
				FlexShrink: core.Shrink(1),
				FlexBasis:  core.Pt(0),
				MinHeight:  core.Pt(0),
				Position:   core.Relative,
				Direction:  core.Column,
			},
			Children: stageChildren,
		})
	} else {
		headerRight := make([]core.Node, 0, len(spec.HeaderExtra)+1)
		headerRight = append(headerRight, spec.HeaderExtra...)
		headerRight = append(headerRight, a.adwCloseButton(cx, closeDialog))

		children = make([]core.Node, 0, 1+len(spec.Body)+1)
		children = append(children,
			core.View{
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						Height:         core.Pt(48),
						FlexShrink:     core.NoShrink,
						Direction:      core.Row,
						AlignItems:     core.AlignCenter,
						JustifyContent: core.JustifySpaceBetween,
						Padding:        core.Edges{Left: 16, Right: 8},
						Gap:            8,
						Borders:        core.Edges{Bottom: 1},
						BorderColor:    p.Hairline,
					}
				},
				Children: []core.Node{
					core.Text{
						Content:     spec.Title,
						ContentFunc: spec.TitleFunc,
						MaxLines:    1,
						StyleFunc: func() core.Style {
							return core.Style{
								FlexGrow:   1,
								MinWidth:   core.Pt(0),
								FontSize:   14.5,
								FontWeight: core.FontWeightBold,
								Color:      a.palette().Text,
							}
						},
					},
					core.View{
						Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
						Children: headerRight,
					},
				},
			},
		)
		children = append(children, spec.Body...)
	}
	if len(spec.Footer) > 0 {
		children = append(children, core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					FlexShrink:     core.NoShrink,
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyEnd,
					Gap:            8,
					Padding:        core.Edges{Left: 16, Top: 10, Right: 16, Bottom: 12},
					Borders:        core.Edges{Top: 1},
					BorderColor:    a.palette().Hairline,
				}
			},
			Children: spec.Footer,
		})
	}

	return base.Dialog{
		Open:         spec.Open,
		OnOpenChange: spec.OnOpenChange,
		Animation:    core.ModalNone,
		Label:        label,
		LabelFunc:    labelFunc,
		BackdropStyle: core.Style{
			Background: core.RGBA(0x000000, 0.28),
			Transition: core.Transition{
				Duration:   170 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionOpacity,
			},
		},
		BackdropStartingStyle: core.Style{Opacity: core.Alpha(0)},
		BackdropEndingStyle:   core.Style{Opacity: core.Alpha(0)},
		LayerStyle: core.Style{
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
			Padding:        core.All(24),
		},
		PopupStyle: core.Style{
			Overflow: core.Hidden,
			Transition: core.Transition{
				Duration:   200 * time.Millisecond,
				Easing:     snappyCurve,
				Properties: core.TransitionOpacity | core.TransitionTransform,
			},
		},
		StartingStyle: core.Style{
			Opacity:   core.Alpha(0),
			Transform: core.Transform{Scale: 0.92, TranslateY: 14},
		},
		EndingStyle: core.Style{
			Opacity:   core.Alpha(0),
			Transform: core.Transform{Scale: 0.96, TranslateY: 6},
		},
		PopupStyleFunc: func() core.Style {
			p := a.palette()
			win := cx.Env().Window()
			maxW := max(core.Points(240), win.Width-48)
			maxH := max(core.Points(200), win.Height-48)
			st := core.Style{
				Width:        core.Pt(spec.Width),
				MaxWidth:     core.Pt(maxW),
				MaxHeight:    core.Pt(maxH),
				FlexShrink:   core.NoShrink,
				Direction:    core.Column,
				CornerRadius: 16,
				BorderCurve:  core.BorderCurveContinuous,
				BorderWidth:  1,
				Background:   p.SidebarBG,
				BorderColor:  p.CardBorder,
				Color:        p.Text,
				Shadows:      []core.BoxShadow{{Offset: core.Point{Y: 12}, Blur: 32, Color: p.ShadowColor}},
			}
			if spec.Height > 0 {
				st.Height = core.Pt(spec.Height)
			}
			return st
		},
		Children: children,
	}
}

// formatRoomSubtitle collapses multi-line room topics into a single line
// joined by " | " so the header bar subtitle never wraps across lines.
func formatRoomSubtitle(topic string) string {
	if topic == "" {
		return ""
	}
	normalized := strings.ReplaceAll(topic, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if !strings.ContainsRune(normalized, '\n') {
		return strings.TrimSpace(normalized)
	}
	rawLines := strings.Split(normalized, "\n")
	parts := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return strings.Join(parts, " | ")
}

func isImageMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.MediaMXC != "" && (m.MsgType == string(event.MsgImage) || m.IsSticker)
}

func isVideoMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.MediaMXC != "" && m.MsgType == string(event.MsgVideo)
}

// isViewerMessage reports whether m opens in the media viewer, which steps
// through a room's pictures and videos.
func isViewerMessage(m *state.Message) bool {
	return isVideoMessage(m) || (isImageMessage(m) && !m.IsSticker)
}

func isMXCReactionKey(key string) bool {
	return strings.HasPrefix(key, "mxc://") && len(key) > len("mxc://")
}

func isAttachmentMessage(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.MediaMXC == "" {
		return false
	}
	switch m.MsgType {
	case string(event.MsgFile), string(event.MsgAudio):
		return true
	default:
		return false
	}
}

func isLocationMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.Location != nil
}

func formatCoordinates(loc *state.Location) string {
	return strconv.FormatFloat(loc.Latitude, 'f', -1, 64) + ", " + strconv.FormatFloat(loc.Longitude, 'f', -1, 64)
}

// locationMapURL links to OpenStreetMap because desktop systems rarely
// register a handler for geo: URIs.
func locationMapURL(loc *state.Location) string {
	lat := strconv.FormatFloat(loc.Latitude, 'f', -1, 64)
	lon := strconv.FormatFloat(loc.Longitude, 'f', -1, 64)
	return "https://www.openstreetmap.org/?mlat=" + lat + "&mlon=" + lon + "#map=16/" + lat + "/" + lon
}

// serverNoticeCard returns what a notice card shows: the reached limit and an
// administrator contact that is safe to open.
func serverNoticeCard(msgs locales.Messages, n *state.ServerNotice) (limit, contact string) {
	if n == nil {
		return "", ""
	}
	if n.Type == state.ServerNoticeUsageLimitReached {
		if n.LimitType == state.LimitTypeMonthlyActiveUser {
			limit = msgs.MsgServerNoticeMonthlyActiveUserLimit()
		} else {
			limit = msgs.MsgServerNoticeUsageLimit()
		}
	}
	if isSafeExternalURL(n.AdminContact) {
		contact = strings.TrimSpace(n.AdminContact)
	}
	return limit, contact
}

func attachmentTitle(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return msgs.PreviewFile()
	}
	if m.MediaFilename != "" {
		return m.MediaFilename
	}
	if m.Body != "" {
		return formatRoomSubtitle(m.Body)
	}
	switch m.MsgType {
	case string(event.MsgAudio):
		return msgs.PreviewAudio()
	case string(event.MsgVideo):
		return msgs.PreviewVideo()
	default:
		return msgs.MsgAttachmentTitle()
	}
}

func attachmentMeta(msgs locales.Messages, m *state.Message) string {
	if m == nil {
		return ""
	}
	sizeStr := formatByteSize(m.MediaSize)
	if sizeStr != "" && m.MediaMime != "" {
		return sizeStr + " · " + m.MediaMime
	}
	if sizeStr != "" {
		return sizeStr
	}
	if m.MediaMime != "" {
		return m.MediaMime
	}
	switch m.MsgType {
	case string(event.MsgAudio):
		return msgs.MsgAudioFile()
	case string(event.MsgVideo):
		return msgs.MsgVideoFile()
	default:
		return msgs.MsgFileAttachment()
	}
}

func formatByteSize(n int64) string {
	if n <= 0 {
		return ""
	}
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.1f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func showMessageBodyText(m *state.Message) bool {
	if m == nil {
		return false
	}
	if isLocationMessage(m) {
		return false
	}
	if !isImageMessage(m) && !isVideoMessage(m) && !isAttachmentMessage(m) {
		return true
	}
	// For media/attachments, only show caption text if it differs from the raw filename.
	return m.Body != "" && m.MediaFilename != "" && m.Body != m.MediaFilename
}

// inlineImageBoxSize computes a deterministic, aspect-ratio-preserving box size
// so images reserve their exact space before decoding (zero layout shift).
func inlineImageBoxSize(w, h int, isSticker bool) (core.Points, core.Points) {
	maxW, maxH := float32(360), float32(300)
	defW, defH := core.Points(240), core.Points(160)
	if isSticker {
		maxW, maxH = 180, 180
		defW, defH = 160, 160
	}
	if w <= 0 || h <= 0 {
		return defW, defH
	}
	fw, fh := float32(w), float32(h)
	scale := float32(1.0)
	if fw > maxW {
		scale = maxW / fw
	}
	if fh*scale > maxH {
		scale = maxH / fh
	}
	outW := fw * scale
	outH := fh * scale
	if outW < 80 {
		outW = 80
	}
	if outH < 60 {
		outH = 60
	}
	return core.Points(outW), core.Points(outH)
}

// plainURLRe matches http(s) URLs in plain text. xurls handles trailing
// sentence punctuation and unbalanced brackets, which the previous
// hand-written regex plus trimming loop got wrong for cases like
// "(see https://example.org/a_(b))".
var plainURLRe = func() *regexp.Regexp {
	re, err := xurls.StrictMatchingScheme(`https?`)
	if err != nil {
		panic(err)
	}
	return re
}()

func isFormattedMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.DecryptionError == "" && m.FormattedBody != ""
}

func plainTextHasLink(body string) bool {
	if strings.Contains(body, "http://") || strings.Contains(body, "https://") {
		return true
	}
	segs := matrix.SplitBareMatrixRefs(body)
	return len(segs) > 1 || segs[0].Room != "" || segs[0].User != ""
}

func usesRichMessageBody(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.DecryptionError != "" {
		return false
	}
	return isEmoteMessage(m) || m.FormattedBody != "" || plainTextHasLink(m.Body)
}

func isEmoteMessage(m *state.Message) bool {
	return m != nil && m.MsgType == string(event.MsgEmote)
}

// emoteReplacesHeader reports whether m's row drops the sender header
// because its emote names the sender. A forwarded emote names the original
// sender instead, so its row keeps the header naming who forwarded it.
func emoteReplacesHeader(m *state.Message) bool {
	return isEmoteMessage(m) && m.Forward == nil
}

func noticeFontStyle(m *state.Message) core.FontStyle {
	if m != nil && !m.IsRedacted && m.DecryptionError == "" && m.MsgType == string(event.MsgNotice) {
		return core.FontStyleItalic
	}
	return core.FontStyleNormal
}

const emoteActionToken = "\uE003"

// emoteActor is who an m.emote acts out. An empty UserID is a generic label
// that links to no one.
type emoteActor struct {
	UserID id.UserID
	Name   string
	// RoomID is where UserID's name is looked up; empty for the message's
	// own room.
	RoomID id.RoomID
}

// messageEmoteActor is m's sender, or for a forward the original sender, or
// the generic label when the forward does not name one (MSC4553).
func messageEmoteActor(msgs locales.Messages, m *state.Message) emoteActor {
	fw := m.Forward
	switch {
	case fw == nil:
		return emoteActor{UserID: m.Sender, Name: statusActorFallback(m)}
	case fw.Sender == "":
		return emoteActor{Name: msgs.MsgForwardGenericActor()}
	case fw.SenderName != "":
		return emoteActor{UserID: fw.Sender, Name: fw.SenderName, RoomID: fw.RoomID}
	default:
		return emoteActor{UserID: fw.Sender, Name: string(fw.Sender), RoomID: fw.RoomID}
	}
}

// emoteDocument wraps an m.emote body in the localized emote template, with
// the actor as an "mx_emote_actor" pill so any word order works.
func emoteDocument(template string, actor emoteActor, doc textview.Document) textview.Document {
	before, after, _ := strings.Cut(template, emoteActionToken)
	prefix := emoteTemplateInlines(before, actor)
	suffix := emoteTemplateInlines(after, actor)
	blocks := slices.Clone(doc.Blocks)
	if len(prefix) > 0 {
		if p, ok := firstParagraph(blocks); ok {
			p.Content = append(prefix, p.Content...)
			blocks[0] = p
		} else {
			blocks = append([]textview.Block{textview.Paragraph{Content: prefix}}, blocks...)
		}
	}
	if len(suffix) > 0 {
		last := len(blocks) - 1
		if p, ok := lastParagraph(blocks); ok {
			p.Content = append(slices.Clone(p.Content), suffix...)
			blocks[last] = p
		} else {
			blocks = append(blocks, textview.Paragraph{Content: suffix})
		}
	}
	doc.Blocks = blocks
	return doc
}

func firstParagraph(blocks []textview.Block) (textview.Paragraph, bool) {
	if len(blocks) == 0 {
		return textview.Paragraph{}, false
	}
	p, ok := blocks[0].(textview.Paragraph)
	return p, ok
}

func lastParagraph(blocks []textview.Block) (textview.Paragraph, bool) {
	if len(blocks) == 0 {
		return textview.Paragraph{}, false
	}
	p, ok := blocks[len(blocks)-1].(textview.Paragraph)
	return p, ok
}

func emoteTemplateInlines(s string, actor emoteActor) []textview.Inline {
	var out []textview.Inline
	before, after, found := strings.Cut(s, pillTokenA)
	if before != "" {
		out = append(out, textview.Text{Text: before})
	}
	if !found {
		return out
	}
	if actor.UserID == "" {
		out = append(out, textview.Text{Text: actor.Name})
	} else {
		attrs := map[string]string{"user_id": string(actor.UserID)}
		if actor.RoomID != "" {
			attrs["room_id"] = string(actor.RoomID)
		}
		out = append(out, textview.Custom{
			Name:       "mx_emote_actor",
			Text:       actor.Name,
			Attributes: attrs,
		})
	}
	if after != "" {
		out = append(out, textview.Text{Text: after})
	}
	return out
}

// plainTextLinksDocument turns a plain-text message containing http(s) URLs into
// a textview.Document with clickable links without interpreting Markdown syntax.
func plainTextLinksDocument(body string) textview.Document {
	lines := strings.Split(body, "\n")
	inlines := make([]textview.Inline, 0, len(lines)*2)
	for li, line := range lines {
		if li > 0 {
			inlines = append(inlines, textview.Break{})
		}
		if line == "" {
			continue
		}
		inlines = appendURLLinks(inlines, line)
	}
	return textview.Document{
		Blocks: []textview.Block{textview.Paragraph{Content: inlines}},
	}
}

// appendURLLinks appends s to out with its bare http(s) URLs as links.
func appendURLLinks(out []textview.Inline, s string) []textview.Inline {
	matches := plainURLRe.FindAllStringIndex(s, -1)
	if len(matches) == 0 {
		return append(out, textview.Text{Text: s})
	}
	pos := 0
	for _, loc := range matches {
		start, end := loc[0], loc[1]
		if start > pos {
			out = append(out, textview.Text{Text: s[pos:start]})
		}
		if end > start {
			u := s[start:end]
			out = append(out, textview.Link{
				URL:     u,
				Content: []textview.Inline{textview.Text{Text: u}},
			})
		}
		pos = end
	}
	if pos < len(s) {
		out = append(out, textview.Text{Text: s[pos:]})
	}
	return out
}

func isSafeExternalURL(rawURL string) bool {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "http", "https", "mailto":
		return true
	default:
		return false
	}
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	if maxLen <= 1 {
		return "…"
	}
	return string(r[:maxLen-1]) + "…"
}

// formatLinkHoverTooltip returns a clear security tooltip showing the exact
// destination site and URL that clicking the link will open.
func formatLinkHoverTooltip(msgs locales.Messages, rawURL string) string {
	trimmed := strings.TrimSpace(rawURL)
	u, err := url.Parse(trimmed)
	if err != nil || u.Scheme == "" {
		return truncateRunes(trimmed, 100)
	}
	scheme := strings.ToLower(u.Scheme)
	if (scheme == "http" || scheme == "https") && u.Host != "" {
		cleanOrigin := u.Scheme + "://" + u.Host
		if trimmed == cleanOrigin || trimmed == cleanOrigin+"/" {
			return msgs.MsgOpenTarget(trimmed)
		}
		return msgs.MsgOpenHostURL(u.Host, truncateRunes(trimmed, 100))
	}
	return msgs.MsgOpenTarget(truncateRunes(trimmed, 100))
}

func formatLinkMenuOpenLabel(msgs locales.Messages, rawURL string) string {
	return msgs.MsgOpenTarget(truncateRunes(strings.TrimSpace(rawURL), 48))
}

func inlinePlainText(inlines []textview.Inline) string {
	var b strings.Builder
	var walk func(items []textview.Inline)
	walk = func(items []textview.Inline) {
		for _, item := range items {
			switch v := item.(type) {
			case textview.Text:
				b.WriteString(v.Text)
			case textview.Code:
				b.WriteString(v.Code)
			case textview.Keyboard:
				b.WriteString(v.Text)
			case textview.Math:
				b.WriteString(v.TeX)
			case textview.Break:
				b.WriteByte(' ')
			case textview.Image:
				b.WriteString(v.Alt)
			case textview.Strong:
				walk(v.Content)
			case textview.Emphasis:
				walk(v.Content)
			case textview.Strikethrough:
				walk(v.Content)
			case textview.Underline:
				walk(v.Content)
			case textview.Mark:
				walk(v.Content)
			case textview.Superscript:
				walk(v.Content)
			case textview.Subscript:
				walk(v.Content)
			case textview.Small:
				walk(v.Content)
			case textview.Link:
				walk(v.Content)
			case textview.Custom:
				if len(v.Content) > 0 {
					walk(v.Content)
				} else {
					b.WriteString(v.Text)
				}
			}
		}
	}
	walk(inlines)
	return b.String()
}

// rewriteDocumentLinks converts every textview.Link (from both bare URLs and
// Matrix HTML/Markdown links) into a Custom "link" node, which linkCustomSpan
// renders as one span with a destination-URL tooltip.
func rewriteDocumentLinks(doc textview.Document) textview.Document {
	doc.Blocks = rewriteBlocksLinks(doc.Blocks)
	if len(doc.Footnotes) > 0 {
		out := make([]textview.Footnote, len(doc.Footnotes))
		for i, fn := range doc.Footnotes {
			fn.Children = rewriteBlocksLinks(fn.Children)
			out[i] = fn
		}
		doc.Footnotes = out
	}
	return doc
}

func rewriteBlocksLinks(blocks []textview.Block) []textview.Block {
	if len(blocks) == 0 {
		return blocks
	}
	out := make([]textview.Block, len(blocks))
	for i, blk := range blocks {
		switch b := blk.(type) {
		case textview.Paragraph:
			b.Content = rewriteInlinesLinks(b.Content)
			out[i] = b
		case textview.Heading:
			b.Content = rewriteInlinesLinks(b.Content)
			out[i] = b
		case textview.Blockquote:
			b.Children = rewriteBlocksLinks(b.Children)
			out[i] = b
		case textview.List:
			items := make([]textview.ListItem, len(b.Items))
			for j, it := range b.Items {
				it.Children = rewriteBlocksLinks(it.Children)
				items[j] = it
			}
			b.Items = items
			out[i] = b
		case textview.Table:
			head := make([]textview.TableCell, len(b.Head))
			for j, c := range b.Head {
				c.Content = rewriteInlinesLinks(c.Content)
				head[j] = c
			}
			b.Head = head
			rows := make([][]textview.TableCell, len(b.Rows))
			for rIdx, row := range b.Rows {
				rOut := make([]textview.TableCell, len(row))
				for cIdx, c := range row {
					c.Content = rewriteInlinesLinks(c.Content)
					rOut[cIdx] = c
				}
				rows[rIdx] = rOut
			}
			b.Rows = rows
			out[i] = b
		case textview.Details:
			b.Summary = rewriteInlinesLinks(b.Summary)
			b.Children = rewriteBlocksLinks(b.Children)
			out[i] = b
		case textview.Custom:
			b.Children = rewriteBlocksLinks(b.Children)
			b.Content = rewriteInlinesLinks(b.Content)
			out[i] = b
		default:
			out[i] = blk
		}
	}
	return out
}

// matrixLinkInline renders a parsed Matrix link as a user or room pill.
func matrixLinkInline(link matrix.MatrixLink, text, label string) textview.Inline {
	if link.User != "" {
		return textview.Custom{
			Name: "mx_mention",
			Text: text,
			Attributes: map[string]string{
				"user_id": string(link.User),
				"label":   label,
			},
		}
	}
	attrs := map[string]string{
		"target": link.Room,
		"label":  label,
	}
	if link.Event != "" {
		attrs["event_id"] = string(link.Event)
	}
	if len(link.Via) > 0 {
		attrs["via"] = strings.Join(link.Via, ",")
	}
	return textview.Custom{Name: "mx_room", Text: text, Attributes: attrs}
}

// linkInline renders link as a user or room pill when it is a Matrix link,
// else as a Custom "link" node.
func linkInline(v textview.Link) textview.Inline {
	label := inlinePlainText(v.Content)
	if label == "" {
		label = v.URL
	}
	if link, ok := matrix.ParseMatrixLink(v.URL); ok {
		return matrixLinkInline(link, label, label)
	}
	return textview.Custom{
		Name:       "link",
		Text:       label,
		Attributes: map[string]string{"url": v.URL},
	}
}

// appendBareMatrixRefs appends text to out with its bare Matrix references
// as pills.
func appendBareMatrixRefs(out []textview.Inline, text string) []textview.Inline {
	for _, seg := range matrix.SplitBareMatrixRefs(text) {
		switch {
		case seg.User != "":
			out = append(out, matrixLinkInline(seg.MatrixLink, seg.Text, string(seg.User)))
		case seg.Room != "":
			out = append(out, matrixLinkInline(seg.MatrixLink, seg.Text, seg.Room))
		case seg.Text != "":
			out = append(out, textview.Text{Text: seg.Text})
		}
	}
	return out
}

func rewriteInlinesLinks(inlines []textview.Inline) []textview.Inline {
	if len(inlines) == 0 {
		return inlines
	}
	out := make([]textview.Inline, 0, len(inlines))
	for _, in := range inlines {
		switch v := in.(type) {
		case textview.Text:
			// HTML bodies keep bare URLs as text, as composers that add
			// HTML only for mentions or formatting send them.
			for _, part := range appendURLLinks(nil, v.Text) {
				switch p := part.(type) {
				case textview.Link:
					out = append(out, linkInline(p))
				case textview.Text:
					out = appendBareMatrixRefs(out, p.Text)
				}
			}
		case textview.Link:
			out = append(out, linkInline(v))
		case textview.Image:
			if isMXCReactionKey(v.Src) {
				alt := strings.TrimSpace(v.Alt)
				if alt == "" {
					alt = strings.TrimSpace(v.Title)
				}
				if alt == "" {
					alt = ":emoji:"
				}
				title := strings.TrimSpace(v.Title)
				if title == "" {
					title = alt
				}
				out = append(out, textview.Custom{
					Name: "mx_emoticon",
					Text: alt,
					Attributes: map[string]string{
						"src":   v.Src,
						"alt":   alt,
						"title": title,
					},
				})
			} else {
				out = append(out, in)
			}
		case textview.Strong:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Emphasis:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Strikethrough:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Underline:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Mark:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Superscript:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Subscript:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		case textview.Small:
			v.Content = rewriteInlinesLinks(v.Content)
			out = append(out, v)
		default:
			out = append(out, in)
		}
	}
	return out
}

// messageCodeBlockMaxLines is how many lines of a code block show before it
// scrolls.
const messageCodeBlockMaxLines = 16

func (a *App) messageTextViewStyle(part textview.Part, m *state.Message) core.Style {
	p := a.palette()
	textColor := p.Text
	if m != nil {
		if m.IsRedacted || m.DecryptionError != "" {
			textColor = p.Overlay1
		} else if m.IsPending {
			textColor = p.Subtext0
		}
	}
	codeBase := core.Style{
		FontFamily:   "monospace",
		FontSize:     13,
		LineHeight:   19,
		Background:   p.HoverBG,
		CornerRadius: 4,
		Color:        textColor,
	}
	switch part {
	case textview.PartRoot:
		return core.Style{
			FlexGrow:       1,
			MinWidth:       core.Pt(0),
			FontSize:       14,
			LineHeight:     21,
			FontStyle:      noticeFontStyle(m),
			Color:          textColor,
			Gap:            6,
			SelectionColor: p.SelectionBG,
		}
	case textview.PartHeading:
		return core.Style{FontWeight: core.FontWeightSemibold, Color: textColor, Margin: core.Edges{Top: 4}}
	case textview.PartHeading1:
		return core.Style{FontSize: 19, LineHeight: 25, FontWeight: core.FontWeightBold}
	case textview.PartHeading2:
		return core.Style{FontSize: 17, LineHeight: 23, FontWeight: core.FontWeightBold}
	case textview.PartHeading3:
		return core.Style{FontSize: 15.5, LineHeight: 22, FontWeight: core.FontWeightSemibold}
	case textview.PartHeading4:
		return core.Style{FontSize: 14.5, LineHeight: 21, FontWeight: core.FontWeightSemibold}
	case textview.PartHeading5:
		return core.Style{FontSize: 14, LineHeight: 21, FontWeight: core.FontWeightSemibold}
	case textview.PartHeading6:
		return core.Style{FontSize: 14, LineHeight: 21, FontWeight: core.FontWeightSemibold, Color: p.Subtext0}
	case textview.PartBlockquote:
		return core.Style{
			Gap:          4,
			Padding:      core.Edges{Left: 10},
			Borders:      core.Edges{Left: 3},
			BorderColors: core.EdgeColors{Left: p.Surface1},
			Color:        p.Subtext1,
		}
	case textview.PartList:
		return core.Style{Gap: 3}
	case textview.PartListItem:
		return core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 6}
	case textview.PartListMarker:
		return core.Style{Color: p.Subtext0, MinWidth: core.Pt(14)}
	case textview.PartListItemContent:
		return core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}
	case textview.PartCodeBlock:
		return core.Style{
			Background:   p.CardBG,
			CornerRadius: 8,
			BorderWidth:  1,
			BorderColor:  p.CardBorder,
		}
	case textview.PartCodeBlockHeader:
		return core.Style{Direction: core.Row, Gap: 4, Padding: core.All(4), Top: core.Pt(0), Right: core.Pt(0)}
	case textview.PartCodeBlockAction:
		return core.Style{
			FontSize:     11.5,
			Padding:      edgesXY(8, 2),
			CornerRadius: 5,
			Background:   p.HoverBG,
			Color:        p.Subtext1,
			Hover:        &core.Style{Color: p.Text},
		}
	case textview.PartCodeBlockScroll:
		return core.Style{Padding: edgesXY(12, 10)}
	case textview.PartCodeBlockCode:
		return core.Style{FontFamily: "monospace", FontSize: 13, LineHeight: 19, Color: textColor}
	case textview.PartCode:
		return codeBase
	case textview.PartKeyboard:
		return codeBase.Merge(core.Style{Background: p.CardBG, BorderWidth: 1, BorderColor: p.CardBorder})
	case textview.PartStrong:
		return core.Style{FontWeight: core.FontWeightBold}
	case textview.PartEmphasis:
		return core.Style{FontStyle: core.FontStyleItalic}
	case textview.PartStrikethrough:
		return core.Style{TextDecoration: core.TextDecorationLineThrough}
	case textview.PartUnderline:
		return core.Style{TextDecoration: core.TextDecorationUnderline}
	case textview.PartMark:
		return core.Style{Background: p.SelectionBG}
	case textview.PartLink:
		return core.Style{
			Color:          p.Blue,
			TextDecoration: core.TextDecorationUnderline,
			Cursor:         core.CursorPointer,
		}
	case textview.PartTable:
		return core.Style{BorderWidth: 1, BorderColor: p.CardBorder, CornerRadius: 8, Overflow: core.Hidden}
	case textview.PartTableRow:
		return core.Style{Borders: core.Edges{Top: 1}, BorderColors: core.EdgeColors{Top: p.Hairline}}
	case textview.PartTableHead:
		return core.Style{Background: p.CardBG, Borders: core.Edges{}}
	case textview.PartTableCell:
		return core.Style{Padding: edgesXY(10, 6)}
	case textview.PartTableHeaderCell:
		return core.Style{FontWeight: core.FontWeightSemibold}
	case textview.PartRule:
		return core.Style{Height: core.Pt(1), Background: p.Hairline, Margin: edgesXY(0, 6)}
	default:
		return core.Style{}
	}
}
