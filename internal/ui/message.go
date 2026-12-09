// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/textview"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	nsui "github.com/nsgo-dev/nsgo/ui"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/locales"
	"crychic/internal/matrix"
	"crychic/internal/state"
)

func mediaImageSource(mi *matrix.MediaImage) core.ImageSource {
	if mi == nil {
		return core.ImageSource{}
	}
	if len(mi.Animated) > 0 {
		return core.ImageSource{Data: mi.Animated}
	}
	if mi.RGBA != nil {
		return core.ImageSource{Pixels: mi.RGBA, Version: 1}
	}
	return core.ImageSource{}
}

func wantsAnimatedMediaImage(m *state.Message) bool {
	if m == nil {
		return false
	}
	if m.IsSticker {
		return true
	}
	mime := strings.ToLower(strings.TrimSpace(m.MediaMime))
	return mime == "image/gif" || mime == "image/webp" || mime == "image/apng"
}

type imageResourceKey struct {
	mxc     id.ContentURIString
	encFile *event.EncryptedFileInfo
	anim    bool
}

func isImageMessage(m *state.Message) bool {
	return m != nil && !m.IsRedacted && m.MediaMXC != "" && (m.MsgType == string(event.MsgImage) || m.IsSticker)
}

func isMXCReactionKey(key string) bool {
	return strings.HasPrefix(key, "mxc://") && len(key) > len("mxc://")
}

func isAttachmentMessage(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.MediaMXC == "" {
		return false
	}
	switch m.MsgType {
	case string(event.MsgFile), string(event.MsgAudio), string(event.MsgVideo):
		return true
	default:
		return false
	}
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
	if !isImageMessage(m) && !isAttachmentMessage(m) {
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

// Message row geometry shared by the row and the sticky avatar layer, which
// places each group's avatar over the row gutter.
const (
	messageRowPadLeft      = core.Points(20)
	messageRowPadTop       = core.Points(8)
	messageRowPadBottom    = core.Points(2)
	messageAvatarSize      = core.Points(36)
	messageAvatarMarginTop = core.Points(2)
)

// messageGroupWindow is the maximum time from the first message in a
// continuous same-sender group within which subsequent messages are collapsed.
const messageGroupWindow = 2 * time.Minute

// isCompactMessage reports whether msgs[idx] should be visually collapsed under
// the preceding message: same non-empty sender, no reply header on msgs[idx],
// and within 2 minutes of the first message in the continuous group.
func isCompactMessage(msgs []*state.Message, idx int) bool {
	if idx <= 0 || idx >= len(msgs) {
		return false
	}
	m := msgs[idx]
	if m == nil || m.IsStatus || m.Sender == "" || m.ReplyTo != nil || m.Timestamp.IsZero() {
		return false
	}
	start := idx
	for start > 0 {
		prev := msgs[start-1]
		cur := msgs[start]
		if prev == nil || prev.IsStatus || prev.Sender != m.Sender || prev.Timestamp.IsZero() || cur.ReplyTo != nil {
			break
		}
		if cur.Timestamp.Sub(prev.Timestamp) > messageGroupWindow {
			break
		}
		start--
	}
	if start == idx {
		return false
	}
	headTS := msgs[start].Timestamp
	compact := false
	for k := start + 1; k <= idx; k++ {
		d := msgs[k].Timestamp.Sub(headTS)
		if d >= 0 && d <= messageGroupWindow {
			compact = true
		} else {
			headTS = msgs[k].Timestamp
			compact = false
		}
	}
	return compact
}

var plainURLRe = regexp.MustCompile(`https?://[^\s<>]+`)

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
	return m.FormattedBody != "" || plainTextHasLink(m.Body)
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
		matches := plainURLRe.FindAllStringIndex(line, -1)
		if len(matches) == 0 {
			inlines = append(inlines, textview.Text{Text: line})
			continue
		}
		pos := 0
		for _, loc := range matches {
			start, end := loc[0], loc[1]
			// Trim trailing sentence punctuation that is not part of the URL.
			for end > start {
				ch := line[end-1]
				if ch == '.' || ch == ',' || ch == ';' || ch == ':' || ch == '!' || ch == '?' || ch == ')' || ch == ']' {
					end--
				} else {
					break
				}
			}
			if start > pos {
				inlines = append(inlines, textview.Text{Text: line[pos:start]})
			}
			if end > start {
				u := line[start:end]
				inlines = append(inlines, textview.Link{
					URL:     u,
					Content: []textview.Inline{textview.Text{Text: u}},
				})
			}
			pos = end
		}
		if pos < len(line) {
			inlines = append(inlines, textview.Text{Text: line[pos:]})
		}
	}
	return textview.Document{
		Blocks: []textview.Block{textview.Paragraph{Content: inlines}},
	}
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

func rewriteInlinesLinks(inlines []textview.Inline) []textview.Inline {
	if len(inlines) == 0 {
		return inlines
	}
	out := make([]textview.Inline, 0, len(inlines))
	for _, in := range inlines {
		switch v := in.(type) {
		case textview.Text:
			segs := matrix.SplitBareMatrixRefs(v.Text)
			if len(segs) == 1 && segs[0].Room == "" && segs[0].User == "" {
				out = append(out, in)
				continue
			}
			for _, seg := range segs {
				switch {
				case seg.User != "":
					out = append(out, matrixLinkInline(seg.MatrixLink, seg.Text, string(seg.User)))
				case seg.Room != "":
					out = append(out, matrixLinkInline(seg.MatrixLink, seg.Text, seg.Room))
				case seg.Text != "":
					out = append(out, textview.Text{Text: seg.Text})
				}
			}
		case textview.Link:
			label := inlinePlainText(v.Content)
			if label == "" {
				label = v.URL
			}
			if link, ok := matrix.ParseMatrixLink(v.URL); ok {
				out = append(out, matrixLinkInline(link, label, label))
				continue
			}
			out = append(out, textview.Custom{
				Name:       "link",
				Text:       label,
				Attributes: map[string]string{"url": v.URL},
			})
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

// linkCustomSpan renders the custom nodes rewriteDocumentLinks makes: pills,
// emoticons and links. msgAt, when set, is the message holding them, and a
// link tells hoveredLink, when set, whether the pointer is on it, for the
// context menu around the text.
func (a *App) linkCustomSpan(cx *core.Scope, c textview.Custom, msgAt func() *state.Message, hoveredLink *core.Signal[string]) core.Span {
	if c.Name == "mx_mention" {
		uid := id.UserID(c.Attributes["user_id"])
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if fallbackLabel == "" {
			fallbackLabel = string(uid)
		}
		roomIDFn := func() id.RoomID {
			if msgAt != nil {
				if m := msgAt(); m != nil && m.RoomID != "" {
					return m.RoomID
				}
			}
			return a.selectedRoom.Get()
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: a.adwUserPill(cx, adwUserPillOptions{
				UserID:       func() id.UserID { return uid },
				RoomID:       roomIDFn,
				FallbackName: func() string { return fallbackLabel },
				LabelFormat:  func(name string) string { return locales.MsgMentionLabel(cx, name) },
			}),
		}
	}
	if c.Name == "mx_room" {
		target := strings.TrimSpace(c.Attributes["target"])
		eventID := id.EventID(c.Attributes["event_id"])
		var via []string
		if v := c.Attributes["via"]; v != "" {
			via = strings.Split(v, ",")
		}
		fallbackLabel := strings.TrimSpace(c.Attributes["label"])
		if _, isLink := matrix.ParseMatrixLink(fallbackLabel); fallbackLabel == "" || isLink || eventID != "" {
			fallbackLabel = target
		}
		return core.Span{
			Content: fallbackLabel,
			Style:   core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: a.adwRoomPill(cx, adwRoomPillOptions{
				Target:        func() string { return target },
				FallbackLabel: func() string { return fallbackLabel },
				EventID:       eventID,
				Via:           via,
			}),
		}
	}
	if c.Name == "mx_emoticon" {
		mxc := id.ContentURIString(c.Attributes["src"])
		alt := c.Attributes["alt"]
		if alt == "" {
			alt = c.Text
		}
		tip := c.Attributes["title"]
		if tip == "" {
			tip = alt
		}
		res := core.NewResource(
			cx,
			func() (id.ContentURIString, bool) {
				if a.matrix == nil || mxc == "" {
					return "", false
				}
				if a.matrix.Media().PeekMediaImage(mxc, customEmojiThumbMaxEdge) != nil {
					return "", false
				}
				return mxc, true
			},
			func(ctx context.Context, uri id.ContentURIString, _ core.ResourceInfo) (*matrix.MediaImage, error) {
				return a.matrix.Media().FetchMediaImage(ctx, uri, nil, customEmojiThumbMaxEdge)
			},
		)
		currentMedia := func() *matrix.MediaImage {
			if a.matrix == nil || mxc == "" {
				return nil
			}
			if mi := a.matrix.Media().PeekMediaImage(mxc, customEmojiThumbMaxEdge); mi != nil {
				return mi
			}
			if mi, ok := res.Get(); ok && mi != nil {
				return mi
			}
			return nil
		}
		attachment := core.View{
			Label:   alt,
			Tooltip: a.tooltip(tip),
			Style: core.Style{
				Width:          core.Pt(24),
				Height:         core.Pt(24),
				AlignItems:     core.AlignCenter,
				JustifyContent: core.JustifyCenter,
			},
			Children: []core.Node{
				core.Show{
					When: func() bool { return currentMedia() != nil },
					Then: func(*core.Scope) core.Node {
						return core.Image{
							SourceFunc: func() core.ImageSource {
								return mediaImageSource(currentMedia())
							},
							ResizeMode: core.Contain,
							Style: core.Style{
								Width:  core.Pct(100),
								Height: core.Pct(100),
							},
						}
					},
					Else: func(*core.Scope) core.Node {
						return core.Icon{
							SVG: lucide.Image(),
							StyleFunc: func() core.Style {
								return core.Style{FontSize: 15, Color: a.palette().Subtext0}
							},
						}
					},
				},
			},
		}
		return core.Span{
			Content:    alt,
			Style:      core.Style{VerticalAlign: core.VerticalAlignMiddle},
			Attachment: attachment,
		}
	}
	if c.Name != "link" {
		return core.Span{Content: c.Text}
	}
	rawURL := c.Attributes["url"]
	label := c.Text
	if label == "" {
		label = rawURL
	}
	span := core.Span{
		Content: label,
		StyleFunc: func() core.Style {
			return core.Style{
				Color:          a.palette().Blue,
				TextDecoration: core.TextDecorationUnderline,
				Cursor:         core.CursorPointer,
				Hover:          &core.Style{Opacity: core.Alpha(0.82)},
			}
		},
		Tooltip: a.tooltipFunc(func() string { return formatLinkHoverTooltip(locales.For(cx), rawURL) }),
	}
	if isSafeExternalURL(rawURL) {
		span.OnPress = func(core.PressEvent) { cx.OpenURL(rawURL, nil) }
	}
	if hoveredLink != nil {
		span.OnMouseEnter = func(core.MouseEvent) { hoveredLink.Set(rawURL) }
		span.OnMouseLeave = func(core.MouseEvent) { hoveredLink.Set("") }
	}
	return span
}

// linkMenuItems returns the context menu items for the link url returns,
// shown while it returns one.
func (a *App) linkMenuItems(url func() string) []core.Node {
	return []core.Node{
		core.Show{
			When: func() bool { return isSafeExternalURL(url()) },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ExternalLink, func() string { return formatLinkMenuOpenLabel(locales.For(menuCx), url()) }, func() {
					menuCx.OpenURL(url(), nil)
				})
			},
		},
		core.Show{
			When: func() bool { return url() != "" },
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyLink(menuCx) }, func() {
					menuCx.SetClipboard(url())
					a.showToast(locales.MsgCopiedLink(menuCx))
				})
			},
		},
	}
}

// adwLinkContextMenu wraps trigger, a text whose links report the one
// under the pointer to hoveredLink, in a menu for the link a secondary
// click lands on; elsewhere the click opens nothing.
func (a *App) adwLinkContextMenu(cx *core.Scope, trigger core.Node, hoveredLink *core.Signal[string]) core.Node {
	open := core.NewSignal(cx, false)
	menuLink := core.NewSignal(cx, "")
	menu := a.adwContextMenu(core.Style{}, func(o bool, _ base.Reason) {
		if o {
			link := hoveredLink.Get()
			if link == "" {
				return
			}
			menuLink.Set(link)
		}
		open.Set(o)
	}, trigger, a.linkMenuItems(menuLink.Get)...)
	menu.Open = open.Get
	return menu
}

// messageRow builds a reusable virtualized list cell once and binds all fields
// reactively so scrolling and history pagination never tear down rows or jump.
func (a *App) selfUserID() id.UserID {
	if a.store == nil {
		return ""
	}
	var uid id.UserID
	a.store.WithRLock(func(st *state.Store) {
		uid = st.Account.UserID
	})
	return uid
}

func (a *App) canEditMessage(m *state.Message) bool {
	return messageEditableBy(m, a.selfUserID())
}

func messageEditableBy(m *state.Message, uid id.UserID) bool {
	if m == nil || m.IsStatus || m.IsRedacted || m.IsPending || m.EventID == "" {
		return false
	}
	if isImageMessage(m) || isAttachmentMessage(m) {
		return false
	}
	return uid != "" && m.Sender == uid
}

// lastEditableMessage returns a copy of the newest loaded message in roomID
// that the user can edit, or nil.
func (a *App) lastEditableMessage(roomID id.RoomID) *state.Message {
	var found *state.Message
	a.store.WithRLock(func(st *state.Store) {
		uid := st.Account.UserID
		tl := st.Timelines[roomID]
		for i := len(tl) - 1; i >= 0; i-- {
			if messageEditableBy(tl[i], uid) {
				cp := *tl[i]
				found = &cp
				return
			}
		}
	})
	return found
}

func (a *App) canDeleteMessage(m *state.Message) bool {
	if m == nil || m.IsRedacted || m.IsPending || m.EventID == "" {
		return false
	}
	uid := a.selfUserID()
	if uid != "" && m.Sender == uid {
		return true
	}
	return a.matrix != nil && a.matrix.CanRedactMessage(context.Background(), m.RoomID, m.Sender)
}

func (a *App) startReplyToMessage(m *state.Message) {
	if m == nil {
		return
	}
	snippet := ""
	if !m.IsRedacted {
		snippet = formatRoomSubtitle(m.Body)
		if runes := []rune(snippet); len(runes) > 80 {
			snippet = string(runes[:80]) + "…"
		}
	}
	a.editingMsg.Set(nil)
	a.replyTo.Set(&state.ReplyRef{
		EventID:         m.EventID,
		Sender:          m.Sender,
		SenderName:      m.SenderName,
		SenderAbbr:      m.SenderAbbr,
		SenderAvatarMXC: m.SenderAvatarMXC,
		Snippet:         snippet,
		MsgType:         m.MsgType,
		IsSticker:       m.IsSticker,
		IsRedacted:      m.IsRedacted,
		ColorIndex:      m.SenderColorIdx,
		Resolved:        true,
	})
}

func (a *App) startEditMessage(m *state.Message) {
	if !a.canEditMessage(m) {
		return
	}
	a.replyTo.Set(nil)
	a.editingMsg.Set(&state.EditRef{
		EventID:  m.EventID,
		RoomID:   m.RoomID,
		OrigBody: m.Body,
	})
	a.composerText.Set(m.Body)
}

func (a *App) startDeleteMessage(m *state.Message) {
	if !a.canDeleteMessage(m) {
		return
	}
	cp := *m
	a.deleteTarget.Set(&cp)
}

func (a *App) toggleMessageReaction(cx *core.Scope, m *state.Message, key string) {
	if m != nil && a.matrix != nil && key != "" {
		roomID, evtID := m.RoomID, m.EventID
		go func() {
			if err := a.matrix.ToggleReaction(context.Background(), roomID, evtID, key); err != nil {
				errCopy := err
				cx.Post(func() {
					a.showToast(locales.MsgReactionUpdateFailed(cx, formatMatrixError(locales.For(cx), errCopy)))
				})
			}
		}()
	}
}

// resolveReplyTargetMessage resolves the replied-to message from the room's
// timeline when loaded, or synthesizes a lightweight fallback from ref.
// The second return value reports whether the full timeline message was found.
func (a *App) resolveReplyTargetMessage(roomID id.RoomID, ref *state.ReplyRef) (*state.Message, bool) {
	if ref == nil || ref.EventID == "" {
		return nil, false
	}
	if a.rev != nil {
		_ = a.rev.Get()
	}
	if roomID == "" && a.selectedRoom != nil {
		roomID = a.selectedRoom.Get()
	}
	if a.store != nil && roomID != "" {
		var found *state.Message
		a.store.WithRLock(func(st *state.Store) {
			for _, tl := range [][]*state.Message{st.ActiveTimelineLocked(roomID), st.Timelines[roomID]} {
				for i := len(tl) - 1; i >= 0; i-- {
					if tl[i] != nil && tl[i].EventID == ref.EventID {
						found = tl[i]
						return
					}
				}
			}
		})
		if found != nil {
			return found, true
		}
	}
	return &state.Message{
		EventID:         ref.EventID,
		RoomID:          roomID,
		Sender:          ref.Sender,
		SenderName:      ref.SenderName,
		SenderAbbr:      ref.SenderAbbr,
		SenderAvatarMXC: ref.SenderAvatarMXC,
		SenderColorIdx:  ref.ColorIndex,
		Body:            ref.Snippet,
	}, false
}

// adwReplySnippetContextMenu wraps a reply snippet control with a message
// context menu bound to the replied-to message's context.
func (a *App) adwReplySnippetContextMenu(
	cx *core.Scope,
	style core.Style,
	trigger core.Node,
	resolveTarget func() (*state.Message, bool),
) core.Node {
	targetMsgAt := func() *state.Message {
		m, _ := resolveTarget()
		return m
	}
	return a.adwMessageContextMenu(
		cx,
		style,
		nil,
		trigger,
		targetMsgAt,
		func(key string) {
			a.toggleMessageReaction(cx, targetMsgAt(), key)
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && m.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.MsgJumpToMessage(menuCx) }, func() {
					if m := targetMsgAt(); m != nil && m.EventID != "" {
						a.jumpToMessage(m.RoomID, m.EventID)
					}
				})
			},
		},
		a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, func() {
			a.startReplyToMessage(targetMsgAt())
		}),
		core.Show{
			When: func() bool {
				m, full := resolveTarget()
				return full && a.canEditMessage(m)
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Pencil, func() string { return locales.MsgEdit(menuCx) }, func() {
					if m, full := resolveTarget(); full {
						a.startEditMessage(m)
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && m.Body != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(menuCx) }, func() {
					if m := targetMsgAt(); m != nil && m.Body != "" {
						menuCx.SetClipboard(m.Body)
						a.showToast(locales.MsgCopiedMessage(menuCx))
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && matrix.FormatMessageLink(m.RoomID, m.EventID) != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
					if m := targetMsgAt(); m != nil {
						if link := matrix.FormatMessageLink(m.RoomID, m.EventID); link != "" {
							menuCx.SetClipboard(link)
							a.showToast(locales.MsgCopiedMessageLink(menuCx))
						}
					}
				})
			},
		},
		core.Show{
			When: func() bool {
				m := targetMsgAt()
				return m != nil && m.EventID != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
					a.openMessageProperties(targetMsgAt())
				})
			},
		},
		core.Show{
			When: func() bool {
				return a.canDeleteMessage(targetMsgAt())
			},
			Then: func(menuCx *core.Scope) core.Node {
				return core.Group{
					a.adwContextMenuSeparator(),
					a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(menuCx) }, func() {
						a.startDeleteMessage(targetMsgAt())
					}),
				}
			},
		},
	)
}

// messageSenderAvatar renders the clickable sender avatar of a message group.
func (a *App) messageSenderAvatar(cx *core.Scope, msgAt func() *state.Message) core.Node {
	senderIDFn := func() id.UserID {
		if m := msgAt(); m != nil {
			return m.Sender
		}
		return ""
	}
	msgRoomIDFn := func() id.RoomID {
		if m := msgAt(); m != nil {
			return m.RoomID
		}
		return ""
	}
	return a.adwUserContextMenu(
		cx,
		core.Style{},
		senderIDFn,
		msgRoomIDFn,
		core.View{
			LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
			OnPress: func(core.PressEvent) {
				if m := msgAt(); m != nil && m.Sender != "" {
					a.openUserDetails(cx, m.Sender, m.RoomID)
				}
			},
			Style: core.Style{
				CornerRadius: 999,
				Hover:        &core.Style{Opacity: core.Alpha(0.88)},
			},
			Children: []core.Node{
				a.adwAvatarWithPresence(
					cx,
					senderIDFn,
					func() id.ContentURIString {
						if m := msgAt(); m != nil {
							return m.SenderAvatarMXC
						}
						return ""
					},
					func() string {
						if m := msgAt(); m != nil {
							return m.SenderAbbr
						}
						return "?"
					},
					func() int {
						if m := msgAt(); m != nil {
							return m.SenderColorIdx
						}
						return 0
					},
					messageAvatarSize, 14,
					func() core.Color { return a.palette().ViewBG },
				),
			},
		},
	)
}

const statusGroupCollapseThreshold = 3

// groupConsecutiveStatusMessages collapses runs of more than 3 consecutive
// room status events into a single expandable summary item keyed by the first
// event in the run.
func groupConsecutiveStatusMessages(msgs []*state.Message) []*state.Message {
	if len(msgs) <= statusGroupCollapseThreshold {
		return append([]*state.Message(nil), msgs...)
	}
	out := make([]*state.Message, 0, len(msgs))
	for i := 0; i < len(msgs); {
		m := msgs[i]
		if m == nil || !m.IsStatus {
			out = append(out, m)
			i++
			continue
		}
		j := i + 1
		for j < len(msgs) && msgs[j] != nil && msgs[j].IsStatus {
			j++
		}
		run := msgs[i:j]
		if len(run) > statusGroupCollapseThreshold {
			groupCopy := append([]*state.Message(nil), run...)
			first, last := run[0], run[len(run)-1]
			out = append(out, &state.Message{
				EventID:     id.EventID("status-group:" + string(first.EventID)),
				RowID:       first.RowID,
				RoomID:      first.RoomID,
				Timestamp:   last.Timestamp,
				IsStatus:    true,
				StatusGroup: groupCopy,
			})
		} else {
			out = append(out, run...)
		}
		i = j
	}
	return out
}

type statusGroupActor struct {
	UserID     id.UserID
	AvatarMXC  id.ContentURIString
	Abbr       string
	ColorIndex int
}

func uniqueStatusGroupActors(items []*state.Message, limit int) []statusGroupActor {
	seen := make(map[id.UserID]struct{}, limit)
	out := make([]statusGroupActor, 0, limit)
	for _, it := range items {
		if it == nil || it.Sender == "" {
			continue
		}
		if _, ok := seen[it.Sender]; ok {
			continue
		}
		seen[it.Sender] = struct{}{}
		abbr := it.SenderAbbr
		if abbr == "" {
			abbr = state.AbbrFor(it.SenderName)
		}
		out = append(out, statusGroupActor{
			UserID:     it.Sender,
			AvatarMXC:  it.SenderAvatarMXC,
			Abbr:       abbr,
			ColorIndex: it.SenderColorIdx,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}

func (a *App) statusLineNode(cx *core.Scope, m *state.Message, roomIDFn func() id.RoomID) core.Node {
	if m == nil {
		return core.View{}
	}
	var actorPill, targetPill core.Node
	if m.Sender != "" {
		senderID := m.Sender
		senderFallback := statusActorFallback(m)
		actorPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return senderID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return senderFallback },
		})
	}
	if m.StatusTarget != "" {
		targetID := m.StatusTarget
		targetFallback := statusTargetFallback(m)
		targetPill = a.adwUserPill(cx, adwUserPillOptions{
			UserID:       func() id.UserID { return targetID },
			RoomID:       roomIDFn,
			FallbackName: func() string { return targetFallback },
		})
	}

	var tip core.Node
	if !m.Timestamp.IsZero() {
		ts := m.Timestamp.Local()
		tip = a.tooltipFunc(func() string { return locales.DateTimeFull(cx, ts) })
	}

	return core.View{
		TestID:  "status-message-row",
		Tooltip: tip,
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 12, Right: 12, Top: 4, Bottom: 4},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Text{
				SpansFunc: func() []core.Span {
					return buildStatusSpans(locales.For(cx), m, actorPill, targetPill)
				},
				StyleFunc: func() core.Style {
					return core.Style{
						MaxWidth:   core.Pct(100),
						FontSize:   12.5,
						LineHeight: 20,
						Color:      a.palette().Subtext0,
						TextAlign:  core.TextAlignCenter,
					}
				},
			},
		},
	}
}

func (a *App) statusGroupRow(cx *core.Scope, msgAt func() *state.Message) core.Node {
	expanded := core.NewSignal(cx, false)
	roomIDFn := func() id.RoomID {
		if cur := msgAt(); cur != nil && cur.RoomID != "" {
			return cur.RoomID
		}
		return a.selectedRoom.Get()
	}
	groupItemsFn := func() []*state.Message {
		if cur := msgAt(); cur != nil {
			return cur.StatusGroup
		}
		return nil
	}
	actorsFn := func() []statusGroupActor {
		return uniqueStatusGroupActors(groupItemsFn(), 3)
	}
	summaryTextFn := func() string {
		return locales.MsgRoomUpdates(cx, len(groupItemsFn()))
	}
	avatarStack := func(stackCx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.NoShrink},
			Children: []core.Node{
				core.Each(actorsFn, func(ac statusGroupActor) id.UserID { return ac.UserID }, func(itemCx *core.Scope, item func() statusGroupActor, idxFn func() int) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							marginLeft := core.Points(0)
							if idxFn() > 0 {
								marginLeft = -4
							}
							return core.Style{
								Width:        core.Pt(17),
								Height:       core.Pt(17),
								CornerRadius: 999,
								BorderWidth:  1.5,
								BorderColor:  p.Surface0,
								Margin:       core.Edges{Left: marginLeft},
								Overflow:     core.Hidden,
							}
						},
						Children: []core.Node{
							a.adwAvatar(
								itemCx,
								func() id.ContentURIString { return item().AvatarMXC },
								func() string { return item().Abbr },
								func() int { return item().ColorIndex },
								14, 999, 8.5,
							),
						},
					}
				}),
			},
		}
	}
	hairline := func() core.Node {
		return core.View{
			StyleFunc: func() core.Style {
				return core.Style{
					Height:     core.Pt(1),
					FlexGrow:   1,
					MaxWidth:   core.Pt(72),
					Background: a.palette().Surface1,
					Opacity:    core.Alpha(0.7),
				}
			},
		}
	}

	return core.View{
		TestID: "status-group-row",
		Style: core.Style{
			Width:          core.Pct(100),
			Padding:        core.Edges{Left: 24, Right: 24, Top: 6, Bottom: 6},
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifyCenter,
		},
		Children: []core.Node{
			core.Show{
				When: func() bool { return !expanded.Get() },
				Then: func(cCx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Width:          core.Pct(100),
							Direction:      core.Row,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
							Gap:            10,
						},
						Children: []core.Node{
							hairline(),
							core.View{
								TestID:    "status-group-toggle",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgExpandRoomUpdates(cCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(true) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Direction:    core.Row,
										AlignItems:   core.AlignCenter,
										Gap:          6,
										Padding:      edgesXY(10, 4),
										CornerRadius: 999,
										Background:   p.Surface0,
										Cursor:       core.CursorPointer,
										Hover:        &core.Style{Background: p.Surface1},
									}
								},
								Children: []core.Node{
									avatarStack(cCx),
									core.Text{
										ContentFunc: summaryTextFn,
										MaxLines:    1,
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize: 12.5,
												Color:    a.palette().Subtext0,
											}
										},
									},
									core.Icon{
										SVG: lucide.ChevronDown(),
										StyleFunc: func() core.Style {
											return core.Style{
												FontSize:   12,
												Color:      a.palette().Subtext0,
												FlexShrink: core.NoShrink,
											}
										},
									},
								},
							},
							hairline(),
						},
					}
				},
				Else: func(eCx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:        core.Pct(100),
								MaxWidth:     core.Pt(560),
								CornerRadius: 12,
								Background:   a.palette().Surface0,
								Padding:      core.Edges{Left: 8, Right: 8, Top: 6, Bottom: 8},
								Gap:          2,
							}
						},
						Children: []core.Node{
							core.View{
								TestID:    "status-group-collapse",
								Role:      core.RoleButton,
								LabelFunc: func() string { return locales.MsgCollapseRoomUpdates(eCx) },
								OnPress:   func(core.PressEvent) { expanded.Set(false) },
								StyleFunc: func() core.Style {
									p := a.palette()
									return core.Style{
										Width:          core.Pct(100),
										Direction:      core.Row,
										AlignItems:     core.AlignCenter,
										JustifyContent: core.JustifySpaceBetween,
										Padding:        edgesXY(8, 4),
										CornerRadius:   8,
										Cursor:         core.CursorPointer,
										Hover:          &core.Style{Background: p.HoverBG},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											avatarStack(eCx),
											core.Text{
												ContentFunc: summaryTextFn,
												MaxLines:    1,
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														FontWeight: core.FontWeightSemibold,
														Color:      a.palette().Subtext0,
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.MsgHide(eCx) },
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize: 12,
														Color:    a.palette().Subtext0,
													}
												},
											},
											core.Icon{
												SVG: lucide.ChevronUp(),
												StyleFunc: func() core.Style {
													return core.Style{
														FontSize:   12,
														Color:      a.palette().Subtext0,
														FlexShrink: core.NoShrink,
													}
												},
											},
										},
									},
								},
							},
							core.View{
								StyleFunc: func() core.Style {
									return core.Style{
										Width:      core.Pct(100),
										Height:     core.Pt(1),
										Background: a.palette().Surface1,
										Margin:     core.Edges{Top: 2, Bottom: 4},
										Opacity:    core.Alpha(0.7),
									}
								},
							},
							core.Each(groupItemsFn, func(it *state.Message) id.EventID { return it.EventID }, func(rowCx *core.Scope, itemFn func() *state.Message, _ func() int) core.Node {
								return a.statusLineNode(rowCx, itemFn(), roomIDFn)
							}),
						},
					}
				},
			},
		},
	}
}

func (a *App) statusMessageRow(cx *core.Scope, msgAt func() *state.Message) core.Node {
	m := msgAt()
	if m == nil {
		return core.View{}
	}
	if len(m.StatusGroup) > 0 {
		return a.statusGroupRow(cx, msgAt)
	}
	roomIDFn := func() id.RoomID {
		if cur := msgAt(); cur != nil && cur.RoomID != "" {
			return cur.RoomID
		}
		return a.selectedRoom.Get()
	}
	return core.View{
		Style: core.Style{
			Width:   core.Pct(100),
			Padding: core.Edges{Left: 12, Right: 12, Top: 1, Bottom: 1},
		},
		Children: []core.Node{
			a.statusLineNode(cx, m, roomIDFn),
		},
	}
}

// messageRow renders one timeline row. onHeadBodyLayout hears where a group
// head row's body, which its avatar aligns to, starts below any reply preview.
func (a *App) messageRow(cx *core.Scope, listFn func() []*state.Message, indexFn func() int, highlighter textview.Highlighter, onHeadBodyLayout func(core.Points)) core.Node {
	msgAt := func() *state.Message {
		list := listFn()
		idx := indexFn()
		if idx < 0 || idx >= len(list) {
			return nil
		}
		return list[idx]
	}
	if m := msgAt(); m != nil && m.IsStatus {
		return a.statusMessageRow(cx, msgAt)
	}
	isCompact := func() bool {
		return isCompactMessage(listFn(), indexFn())
	}

	canEditMsg := a.canEditMessage
	canDeleteMsg := a.canDeleteMessage
	editAction := func() { a.startEditMessage(msgAt()) }
	deleteAction := func() { a.startDeleteMessage(msgAt()) }

	retrySendAction := func() {
		m := msgAt()
		if m == nil || m.SendError == "" || m.TransactionID == "" || a.matrix == nil {
			return
		}
		roomID, txnID := m.RoomID, m.TransactionID
		go func() {
			if err := a.matrix.ResendMessage(context.Background(), roomID, txnID); err != nil {
				errCopy := err
				cx.Post(func() { a.showToast(locales.MsgRetryFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
			}
		}()
	}

	cancelSendAction := func() {
		m := msgAt()
		if m == nil || m.SendError == "" {
			return
		}
		roomID, evtID, txnID := m.RoomID, m.EventID, m.TransactionID
		if a.matrix != nil {
			go func() {
				if err := a.matrix.CancelFailedMessage(context.Background(), roomID, evtID, txnID); err != nil {
					errCopy := err
					cx.Post(func() { a.showToast(locales.MsgCancelFailed(cx, formatMatrixError(locales.For(cx), errCopy))) })
				}
			}()
			return
		}
		a.store.WithLock(func(st *state.Store) {
			tl := st.Timelines[roomID]
			out := tl[:0]
			for _, item := range tl {
				if item != nil && ((txnID != "" && item.TransactionID == txnID) || (evtID != "" && item.EventID == evtID)) {
					continue
				}
				out = append(out, item)
			}
			st.Timelines[roomID] = out
			st.TimelineRev[roomID]++
		})
		a.NotifyStateChanged()
	}

	retryMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != "" && m.TransactionID != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.RotateCw, func() string { return locales.MsgRetrySend(menuCx) }, retrySendAction)
		},
	}

	cancelFailedMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuDestructiveItemFunc(lucide.X, func() string { return locales.MsgCancelSend(menuCx) }, cancelSendAction)
		},
	}

	sendingBadge := func(showLabel bool) core.Node {
		children := []core.Node{
			nsui.Spinner{
				Size:      11,
				LineWidth: 1.5,
				Tint:      func() core.Color { return a.palette().Overlay1 },
			},
		}
		if showLabel {
			children = append(children, core.Text{
				ContentFunc: func() string { return locales.MsgSending(cx) },
				MaxLines:    1,
				StyleFunc: func() core.Style {
					return core.Style{
						// The label's baseline, not the spinner's bottom, lines the badge up with the header timestamp.
						AlignSelf:  core.AlignBaseline,
						FontSize:   11.5,
						Color:      a.palette().Overlay1,
						FlexShrink: core.NoShrink,
					}
				},
			})
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgSending(cx) },
			Tooltip:   a.tooltipFunc(func() string { return locales.MsgSendingEllipsis(cx) }),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        4,
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}

	sendErrorBar := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.SendError != "" && !m.IsRedacted
		},
		Then: func(errCx *core.Scope) core.Node {
			actionChip := func(icon func() *core.SVG, label func() string, destructive bool, onPress func()) core.Node {
				return core.View{
					LabelFunc: label,
					Role:      core.RoleButton,
					OnPress:   func(core.PressEvent) { onPress() },
					StyleFunc: func() core.Style {
						p := a.palette()
						return core.Style{
							Direction:    core.Row,
							AlignItems:   core.AlignCenter,
							Gap:          4,
							Padding:      edgesXY(8, 3),
							CornerRadius: 6,
							Background:   p.Surface0,
							Cursor:       core.CursorPointer,
							Hover:        &core.Style{Background: p.Surface1},
						}
					},
					Children: []core.Node{
						core.Icon{
							SVG: icon(),
							StyleFunc: func() core.Style {
								p := a.palette()
								c := p.Text
								if destructive {
									c = p.Red
								}
								return core.Style{FontSize: 11.5, Color: c, FlexShrink: core.NoShrink}
							},
						},
						core.Text{
							ContentFunc: label,
							MaxLines:    1,
							StyleFunc: func() core.Style {
								p := a.palette()
								c := p.Text
								if destructive {
									c = p.Red
								}
								return core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, Color: c}
							},
						},
					},
				}
			}
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        8,
					Margin:     core.Edges{Top: 4},
				},
				Children: []core.Node{
					core.View{
						Tooltip: a.tooltipFunc(func() string {
							if m := msgAt(); m != nil && m.SendError != "" {
								return m.SendError
							}
							return locales.MsgFailedToSend(errCx)
						}),
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        5,
							FlexShrink: core.Shrink(1),
							MinWidth:   core.Pt(0),
						},
						Children: []core.Node{
							core.Icon{
								SVG: lucide.CircleAlert(),
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 13, Color: a.palette().Red, FlexShrink: core.NoShrink}
								},
							},
							core.Text{
								ContentFunc: func() string { return locales.MsgFailedToSend(errCx) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   12,
										FontWeight: core.FontWeightMedium,
										Color:      a.palette().Red,
									}
								},
							},
						},
					},
					actionChip(lucide.RotateCw, func() string { return locales.MsgRetry(errCx) }, false, retrySendAction),
					actionChip(lucide.X, func() string { return locales.CommonCancel(errCx) }, true, cancelSendAction),
				},
			}
		},
	}

	editMenuItem := core.Show{
		When: func() bool { return canEditMsg(msgAt()) },
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Pencil, func() string { return locales.MsgEdit(menuCx) }, editAction)
		},
	}

	deleteMenuItem := core.Show{
		When: func() bool { return canDeleteMsg(msgAt()) },
		Then: func(menuCx *core.Scope) core.Node {
			return core.Group{
				a.adwContextMenuSeparator(),
				a.adwContextMenuDestructiveItemFunc(lucide.Trash, func() string { return locales.MsgDelete(menuCx) }, deleteAction),
			}
		},
	}

	copyMessageLinkMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && matrix.FormatMessageLink(m.RoomID, m.EventID) != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Link, func() string { return locales.MsgCopyMessageLink(menuCx) }, func() {
				if m := msgAt(); m != nil {
					if link := matrix.FormatMessageLink(m.RoomID, m.EventID); link != "" {
						menuCx.SetClipboard(link)
						a.showToast(locales.MsgCopiedMessageLink(menuCx))
					}
				}
			})
		},
	}

	propertiesMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.EventID != ""
		},
		Then: func(menuCx *core.Scope) core.Node {
			return a.adwContextMenuItemFunc(lucide.Info, func() string { return locales.MsgProperties(menuCx) }, func() {
				a.openMessageProperties(msgAt())
			})
		},
	}

	pinMenuItem := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && !m.IsRedacted && !m.IsPending && m.EventID != "" && a.canPinInRoom(m.RoomID)
		},
		Then: func(menuCx *core.Scope) core.Node {
			return core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && a.isMessagePinned(m.RoomID, m.EventID)
				},
				Then: func(*core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.PinOff, func() string { return locales.MsgUnpin(menuCx) }, func() {
						if m := msgAt(); m != nil {
							a.togglePinMessage(menuCx, m.RoomID, m.EventID)
						}
					})
				},
				Else: func(*core.Scope) core.Node {
					return a.adwContextMenuItemFunc(lucide.Pin, func() string { return locales.MsgPin(menuCx) }, func() {
						if m := msgAt(); m != nil {
							a.togglePinMessage(menuCx, m.RoomID, m.EventID)
						}
					})
				},
			}
		},
	}

	editedTooltip := func() string {
		if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
			return locales.MsgEditedAt(cx, locales.TimeShort(cx, m.EditedAt.Local()))
		}
		return locales.MsgEdited(cx)
	}

	editedBadge := func() core.Node {
		children := []core.Node{
			core.Icon{
				SVG: lucide.Pencil(),
				StyleFunc: func() core.Style {
					return core.Style{
						FontSize:   11,
						Color:      a.palette().Overlay1,
						FlexShrink: core.NoShrink,
					}
				},
			},
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && !m.EditedAt.IsZero()
				},
				Then: func(*core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string {
							if m := msgAt(); m != nil && !m.EditedAt.IsZero() {
								return locales.TimeShort(cx, m.EditedAt.Local())
							}
							return ""
						},
						MaxLines: 1,
						StyleFunc: func() core.Style {
							return core.Style{
								// The time's baseline, not the icon's bottom, lines the badge up with the header timestamp.
								AlignSelf:  core.AlignBaseline,
								FontSize:   11.5,
								Color:      a.palette().Overlay1,
								FlexShrink: core.NoShrink,
							}
						},
					}
				},
			},
		}
		return core.View{
			LabelFunc: func() string { return locales.MsgEdited(cx) },
			Tooltip:   a.tooltipFunc(editedTooltip),
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        3,
				FlexShrink: core.NoShrink,
			},
			Children: children,
		}
	}

	replyAction := func() { a.startReplyToMessage(msgAt()) }
	reactWith := func(key string) { a.toggleMessageReaction(cx, msgAt(), key) }
	senderIDFn := func() id.UserID {
		if m := msgAt(); m != nil {
			return m.Sender
		}
		return ""
	}
	msgRoomIDFn := func() id.RoomID {
		if m := msgAt(); m != nil {
			return m.RoomID
		}
		return ""
	}

	const maxReceipts = 3

	visibleReceipts := func() []state.Receipt {
		m := msgAt()
		if m == nil || len(m.Receipts) == 0 {
			return nil
		}
		if len(m.Receipts) > maxReceipts {
			return m.Receipts[:maxReceipts]
		}
		return m.Receipts
	}

	reactionsFn := func() []state.Reaction {
		m := msgAt()
		if m == nil || len(m.Reactions) == 0 {
			return nil
		}
		return m.Reactions
	}

	replyNode := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && m.ReplyTo != nil
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignCenter,
					Gap:        7,
					Margin:     core.Edges{Left: 18, Bottom: 4},
				},
				Children: []core.Node{
					// Curved reply spine
					core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Width:       core.Pt(22),
								Height:      core.Pt(10),
								Borders:     core.Edges{Left: 2, Top: 2},
								BorderColor: p.Surface1,
								CornerRadii: core.Corners{TopLeft: 7},
								Margin:      core.Edges{Top: 5},
								FlexShrink:  core.NoShrink,
							}
						},
					},
					// Individual interactive pill for the replied-to user
					core.Show{
						When: func() bool {
							m := msgAt()
							return m != nil && m.ReplyTo != nil && m.ReplyTo.Sender != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return a.adwUserPill(cx, adwUserPillOptions{
								UserID: func() id.UserID {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.Sender
									}
									return ""
								},
								RoomID: func() id.RoomID {
									if m := msgAt(); m != nil {
										return m.RoomID
									}
									return a.selectedRoom.Get()
								},
								FallbackName: func() string {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return formatReplySenderName(locales.For(cx), m.ReplyTo)
									}
									return ""
								},
								FallbackAbbr: func() string {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.SenderAbbr
									}
									return ""
								},
								FallbackMXC: func() id.ContentURIString {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.SenderAvatarMXC
									}
									return ""
								},
								FallbackColor: func() int {
									if m := msgAt(); m != nil && m.ReplyTo != nil {
										return m.ReplyTo.ColorIndex
									}
									return 0
								},
								LabelFormat: func(name string) string { return locales.MsgRepliedUserLabel(cx, name) },
							})
						},
					},
					// Clickable replied-to snippet (left-click jumps to original message;
					// right-click opens the replied-to message's context menu)
					a.adwReplySnippetContextMenu(
						cx,
						core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						core.View{
							LabelFunc: func() string { return locales.ChatJumpToReplied(cx) },
							Tooltip:   a.tooltipFunc(func() string { return locales.ChatJumpToMessage(cx) }),
							OnPress: func(core.PressEvent) {
								if m := msgAt(); m != nil && m.ReplyTo != nil && m.ReplyTo.EventID != "" {
									a.jumpToMessage(m.RoomID, m.ReplyTo.EventID)
								}
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								return core.Style{
									Width:        core.Pct(100),
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Padding:      edgesXY(6, 2),
									CornerRadius: 6,
									Cursor:       core.CursorPointer,
									Hover:        &core.Style{Background: p.HoverBG},
								}
							},
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string {
										if m := msgAt(); m != nil && m.ReplyTo != nil {
											return formatReplyRefSnippet(locales.For(cx), m.ReplyTo)
										}
										return ""
									},
									MaxLines: 1,
									StyleFunc: func() core.Style {
										return core.Style{
											FlexGrow: 1,
											MinWidth: core.Pt(0),
											FontSize: 12.5,
											Color:    a.palette().Subtext0,
										}
									},
								},
							},
						},
						func() (*state.Message, bool) {
							if m := msgAt(); m != nil && m.ReplyTo != nil {
								return a.resolveReplyTargetMessage(m.RoomID, m.ReplyTo)
							}
							return nil, false
						},
					),
				},
			}
		},
	}

	receiptsRow := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, AutoMargin: core.SideLeft},
		Children: []core.Node{
			core.Each(visibleReceipts, func(r state.Receipt) id.UserID { return r.UserID }, func(cx *core.Scope, item func() state.Receipt, idxFn func() int) core.Node {
				return core.View{
					StyleFunc: func() core.Style {
						p := a.palette()
						marginLeft := core.Points(0)
						if idxFn() > 0 {
							marginLeft = -4
						}
						return core.Style{
							Width:        core.Pt(17),
							Height:       core.Pt(17),
							CornerRadius: 999,
							BorderWidth:  1.5,
							BorderColor:  p.ViewBG,
							Margin:       core.Edges{Left: marginLeft},
							Overflow:     core.Hidden,
						}
					},
					Children: []core.Node{
						a.adwAvatar(
							cx,
							func() id.ContentURIString { return item().AvatarMXC },
							func() string { return item().Abbr },
							func() int { return item().ColorIndex },
							14, 999, 8.5,
						),
					},
				}
			}),
			core.Show{
				When: func() bool {
					m := msgAt()
					return m != nil && len(m.Receipts) > maxReceipts
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						StyleFunc: func() core.Style {
							p := a.palette()
							return core.Style{
								Height:         core.Pt(17),
								Padding:        edgesXY(5, 0),
								Margin:         core.Edges{Left: 3},
								CornerRadius:   999,
								Background:     p.CardBG,
								BorderWidth:    1,
								BorderColor:    p.CardBorder,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									if m := msgAt(); m != nil && len(m.Receipts) > maxReceipts {
										return fmt.Sprintf("+%d", len(m.Receipts)-maxReceipts)
									}
									return ""
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Color:      a.palette().Subtext0,
										FontSize:   10,
										FontWeight: core.FontWeightSemibold,
									}
								},
							},
						},
					}
				},
			},
		},
	}

	const customReactionMaxEdge = 64
	reactionsRow := core.Show{
		When: func() bool {
			m := msgAt()
			return m != nil && len(m.Reactions) > 0
		},
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{
					Direction: core.Row,
					Wrap:      core.Wrap,
					Gap:       6,
					Margin:    core.Edges{Top: 5},
				},
				Children: []core.Node{
					core.Each(reactionsFn, func(r state.Reaction) string { return r.Key }, func(cx *core.Scope, item func() state.Reaction, _ func() int) core.Node {
						isCustom := func() bool { return isMXCReactionKey(item().Key) }
						res := core.NewResource(
							cx,
							func() (id.ContentURIString, bool) {
								r := item()
								if !isMXCReactionKey(r.Key) || a.matrix == nil {
									return "", false
								}
								mxc := id.ContentURIString(r.Key)
								if a.matrix.Media().PeekMediaImage(mxc, customReactionMaxEdge) != nil {
									return "", false
								}
								return mxc, true
							},
							func(ctx context.Context, mxc id.ContentURIString, _ core.ResourceInfo) (*matrix.MediaImage, error) {
								return a.matrix.Media().FetchMediaImage(ctx, mxc, nil, customReactionMaxEdge)
							},
						)
						currentMedia := func() *matrix.MediaImage {
							r := item()
							if !isMXCReactionKey(r.Key) || a.matrix == nil {
								return nil
							}
							mxc := id.ContentURIString(r.Key)
							if mi := a.matrix.Media().PeekMediaImage(mxc, customReactionMaxEdge); mi != nil {
								return mi
							}
							if mi, ok := res.Get(); ok && mi != nil {
								return mi
							}
							return nil
						}

						pill := core.View{
							LabelFunc: func() string {
								r := item()
								if isMXCReactionKey(r.Key) {
									return locales.MsgCustomReactionCount(cx, strconv.Itoa(r.Count))
								}
								return locales.MsgReactionCount(cx, r.Key, strconv.Itoa(r.Count))
							},
							OnPress: func(core.PressEvent) {
								a.toggleMessageReaction(cx, msgAt(), item().Key)
							},
							StyleFunc: func() core.Style {
								p := a.palette()
								r := item()
								bg := p.CardBG
								bc := p.CardBorder
								if r.Reacted {
									bg = p.ActiveBG
									bc = p.CardBorder
								}
								return core.Style{
									Direction:    core.Row,
									AlignItems:   core.AlignCenter,
									Gap:          4,
									Padding:      edgesXY(8, 2),
									CornerRadius: 999,
									Background:   bg,
									BorderWidth:  1,
									BorderColor:  bc,
									Hover:        &core.Style{Opacity: core.Alpha(0.88)},
								}
							},
							Children: []core.Node{
								core.Show{
									When: isCustom,
									Then: func(cx *core.Scope) core.Node {
										return core.View{
											Style: core.Style{
												Width:          core.Pt(18),
												Height:         core.Pt(18),
												AlignItems:     core.AlignCenter,
												JustifyContent: core.JustifyCenter,
											},
											Children: []core.Node{
												core.Show{
													When: func() bool { return currentMedia() != nil },
													Then: func(cx *core.Scope) core.Node {
														return core.Image{
															SourceFunc: func() core.ImageSource {
																return mediaImageSource(currentMedia())
															},
															ResizeMode: core.Contain,
															Style: core.Style{
																Width:  core.Pct(100),
																Height: core.Pct(100),
															},
														}
													},
													Else: func(cx *core.Scope) core.Node {
														return core.Show{
															When: func() bool { return res.Loading() },
															Then: func(cx *core.Scope) core.Node {
																return nsui.Spinner{
																	Size:      12,
																	LineWidth: 1.5,
																	Tint:      func() core.Color { return a.palette().Overlay1 },
																}
															},
															Else: func(cx *core.Scope) core.Node {
																return core.Icon{
																	SVG: lucide.Image(),
																	StyleFunc: func() core.Style {
																		return core.Style{FontSize: 13, Color: a.palette().Overlay0}
																	},
																}
															},
														}
													},
												},
											},
										}
									},
								},
								core.Text{
									ContentFunc: func() string {
										r := item()
										if isMXCReactionKey(r.Key) {
											return fmt.Sprintf("%d", r.Count)
										}
										return fmt.Sprintf("%s %d", r.Key, r.Count)
									},
									StyleFunc: func() core.Style {
										p := a.palette()
										c := p.Subtext1
										if item().Reacted {
											c = p.Text
										}
										return core.Style{
											FontSize:   12,
											FontWeight: core.FontWeightSemibold,
											Color:      c,
										}
									},
								},
							},
						}
						return a.adwReactionPillContextMenu(cx, pill, msgAt, item)
					}),
				},
			}
		},
	}

	// Inline image / sticker block (zero layout shift via precomputed aspect-ratio box)
	const inlineImageMaxEdge = 720
	inlineImageNode := core.Show{
		When: func() bool { return isImageMessage(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			res := core.NewResource(
				cx,
				func() (imageResourceKey, bool) {
					m := msgAt()
					if !isImageMessage(m) || a.matrix == nil {
						return imageResourceKey{}, false
					}
					anim := wantsAnimatedMediaImage(m)
					if anim {
						if a.matrix.Media().PeekMediaImage(m.MediaMXC, inlineImageMaxEdge) != nil {
							return imageResourceKey{}, false
						}
					} else if a.matrix.Media().PeekImage(m.MediaMXC, inlineImageMaxEdge) != nil {
						return imageResourceKey{}, false
					}
					return imageResourceKey{mxc: m.MediaMXC, encFile: m.MediaFile, anim: anim}, true
				},
				func(ctx context.Context, key imageResourceKey, _ core.ResourceInfo) (*matrix.MediaImage, error) {
					if key.anim {
						return a.matrix.Media().FetchMediaImage(ctx, key.mxc, key.encFile, inlineImageMaxEdge)
					}
					rgba, err := a.matrix.Media().FetchImage(ctx, key.mxc, key.encFile, inlineImageMaxEdge)
					if err != nil {
						return nil, err
					}
					return &matrix.MediaImage{RGBA: rgba}, nil
				},
			)

			currentMedia := func() *matrix.MediaImage {
				m := msgAt()
				if !isImageMessage(m) || a.matrix == nil {
					return nil
				}
				if wantsAnimatedMediaImage(m) {
					if mi := a.matrix.Media().PeekMediaImage(m.MediaMXC, inlineImageMaxEdge); mi != nil {
						return mi
					}
				} else if rgba := a.matrix.Media().PeekImage(m.MediaMXC, inlineImageMaxEdge); rgba != nil {
					return &matrix.MediaImage{RGBA: rgba}
				}
				if mi, ok := res.Get(); ok && mi != nil {
					return mi
				}
				return nil
			}

			isImageSaved := func() bool {
				m := msgAt()
				if m == nil || m.MediaMXC == "" {
					return false
				}
				dl, ok := a.downloadForMXC(m.MediaMXC)
				return ok && dl.Status == downloadDone && dl.Path != ""
			}

			stickerDetailsSig := core.NewSignal[*matrix.ReactionDetails](cx, nil)
			getStickerDetails := func() matrix.ReactionDetails {
				if d := stickerDetailsSig.Get(); d != nil {
					return *d
				}
				return matrix.ReactionDetails{}
			}
			refreshStickerDetails := func() {
				m := msgAt()
				if m == nil || !m.IsSticker || m.MediaMXC == "" {
					stickerDetailsSig.Set(nil)
					return
				}
				if a.reactionDetailsFn != nil {
					d := a.reactionDetailsFn(m.RoomID, m.EventID, string(m.MediaMXC))
					stickerDetailsSig.Set(&d)
					return
				}
				if a.matrix != nil {
					d := a.matrix.GetStickerEventDetails(context.Background(), m.RoomID, m.EventID, m.MediaMXC)
					stickerDetailsSig.Set(&d)
				}
			}

			return a.adwMessageContextMenu(
				cx,
				core.Style{AlignSelf: core.AlignStart},
				func(open bool, _ base.Reason) {
					if open {
						refreshStickerDetails()
					}
				},
				core.View{
					LabelFunc: func() string {
						if m := msgAt(); m != nil && m.IsSticker {
							return locales.MsgViewStickerLabel(cx)
						}
						return locales.AttachViewImageLabel(cx)
					},
					OnPress: func(core.PressEvent) {
						if m := msgAt(); isImageMessage(m) {
							a.lightbox.Set(lightboxTargetFromMessage(m))
						}
					},
					StyleFunc: func() core.Style {
						p := a.palette()
						m := msgAt()
						w, h := core.Points(240), core.Points(160)
						bg := p.CardBG
						bw := core.Points(1)
						if m != nil {
							w, h = inlineImageBoxSize(m.MediaWidth, m.MediaHeight, m.IsSticker)
							if m.IsSticker {
								bg = core.Transparent
								bw = 0
							}
						}
						return core.Style{
							Width:          core.Pt(w),
							Height:         core.Pt(h),
							Margin:         core.Edges{Top: 4, Bottom: 2},
							CornerRadius:   10,
							Overflow:       core.Hidden,
							Background:     bg,
							BorderWidth:    bw,
							BorderColor:    p.CardBorder,
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						}
					},
					Children: []core.Node{
						core.Show{
							When: func() bool { return currentMedia() != nil },
							Then: func(cx *core.Scope) core.Node {
								return core.Image{
									SourceFunc: func() core.ImageSource {
										return mediaImageSource(currentMedia())
									},
									ResizeMode: core.Contain,
									Style: core.Style{
										Width:  core.Pct(100),
										Height: core.Pct(100),
									},
								}
							},
							Else: func(cx *core.Scope) core.Node {
								return core.Show{
									When: func() bool { return res.Loading() },
									Then: func(cx *core.Scope) core.Node {
										return nsui.Spinner{
											Size:      20,
											LineWidth: 2,
											Tint:      func() core.Color { return a.palette().Overlay1 },
										}
									},
									Else: func(cx *core.Scope) core.Node {
										return core.Icon{
											SVG: lucide.Image(),
											StyleFunc: func() core.Style {
												return core.Style{FontSize: 22, Color: a.palette().Overlay0}
											},
										}
									},
								}
							},
						},
					},
				},
				msgAt,
				reactWith,
				a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
				a.adwContextMenuSeparator(),
				core.Show{
					When: func() bool {
						m := msgAt()
						return m != nil && m.IsSticker && m.MediaMXC != "" && !getStickerDetails().InPersonal
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Plus, func() string { return locales.ReactionSavePersonalPack(menuCx) }, func() {
							m := msgAt()
							if m == nil || m.MediaMXC == "" {
								return
							}
							suggested := ""
							if d := getStickerDetails(); d.SourcePack != nil && d.SourcePack.Shortcode != "" {
								suggested = d.SourcePack.Shortcode
							} else if b := strings.TrimSpace(m.Body); b != "" && !strings.Contains(b, "://") {
								suggested = matrix.SanitizeEmojiShortcode(b)
							}
							a.saveEmojiTarget.Set(&saveEmojiTarget{
								MXC:                m.MediaMXC,
								SuggestedShortcode: suggested,
								IsSticker:          true,
								MIME:               m.MediaMime,
								Width:              m.MediaWidth,
								Height:             m.MediaHeight,
								Size:               m.MediaSize,
							})
						})
					},
				},
				core.Show{
					When: func() bool {
						m := msgAt()
						d := getStickerDetails()
						return m != nil && m.IsSticker && d.SourcePack != nil && d.SourcePack.RoomID != "" && !d.Subscribed
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.Layers, func() string { return locales.ReactionAddPack(menuCx) }, func() {
							d := getStickerDetails()
							if d.SourcePack == nil || d.SourcePack.RoomID == "" || a.matrix == nil {
								return
							}
							ref := *d.SourcePack
							a.showToast(locales.MsgAddingStickerPack(cx))
							go func() {
								err := a.matrix.SubscribeToRoomPack(context.Background(), ref)
								cx.Post(func() {
									if err != nil {
										a.showToast(locales.ReactionAddPackFailed(cx, formatMatrixError(locales.For(cx), err)))
										return
									}
									a.showToast(locales.MsgAddedStickerPack(cx))
								})
							}()
						})
					},
				},
				core.Show{
					When: func() bool {
						m := msgAt()
						d := getStickerDetails()
						return m != nil && m.IsSticker && d.SourcePack != nil && d.SourcePack.RoomID != ""
					},
					Then: func(menuCx *core.Scope) core.Node {
						return a.adwContextMenuItemFunc(lucide.ArrowUpRight, func() string { return locales.ReactionOpenPackRoom(menuCx) }, func() {
							d := getStickerDetails()
							if d.SourcePack == nil || d.SourcePack.RoomID == "" {
								return
							}
							rid := d.SourcePack.RoomID
							var joined bool
							if a.store != nil {
								a.store.WithRLock(func(st *state.Store) {
									_, joined = st.Rooms[rid]
								})
							}
							if joined {
								a.selectRoom(rid)
							} else {
								a.openJoinRoom(string(rid), d.SourcePack.Via)
							}
						})
					},
				},
				a.adwContextMenuItemFunc(lucide.Maximize2, func() string {
					if m := msgAt(); m != nil && m.IsSticker {
						return locales.MsgViewSticker(cx)
					}
					return locales.AttachViewImage(cx)
				}, func() {
					if m := msgAt(); isImageMessage(m) {
						a.lightbox.Set(lightboxTargetFromMessage(m))
					}
				}),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isImageSaved() {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				copyMessageLinkMenuItem,
				propertiesMenuItem,
				deleteMenuItem,
			)
		},
	}

	// File / audio / video attachment card (zero layout shift with live ProgressRing)
	attachmentNode := core.Show{
		When: func() bool { return isAttachmentMessage(msgAt()) },
		Then: func(cx *core.Scope) core.Node {
			dlState := func() (downloadItem, bool) {
				m := msgAt()
				if m == nil {
					return downloadItem{}, false
				}
				return a.downloadForMXC(m.MediaMXC)
			}
			isDownloading := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadActive
			}
			isSaved := func() bool {
				dl, ok := dlState()
				return ok && dl.Status == downloadDone && dl.Path != ""
			}
			card := core.View{
				LabelFunc: func() string {
					if isSaved() {
						return locales.AttachOpenInAppLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloadingLabel(cx)
					}
					return locales.AttachDownloadLabel(cx)
				},
				Tooltip: a.tooltipFunc(func() string {
					if isSaved() {
						return locales.AttachOpenInAppLower(cx)
					}
					if isDownloading() {
						return locales.AttachDownloading(cx)
					}
					return locales.AttachDownload(cx)
				}),
				OnPress: func(core.PressEvent) {
					a.startOrOpenAttachment(cx, msgAt())
				},
				StyleFunc: func() core.Style {
					p := a.palette()
					return core.Style{
						MaxWidth:     core.Pt(360),
						Direction:    core.Row,
						AlignItems:   core.AlignCenter,
						Gap:          10,
						Padding:      edgesXY(11, 9),
						Margin:       core.Edges{Top: 4, Bottom: 2},
						CornerRadius: 10,
						Background:   p.CardBG,
						BorderWidth:  1,
						BorderColor:  p.CardBorder,
						Hover:        &core.Style{Background: p.HoverBG},
					}
				},
				Children: []core.Node{
					// Leading file-type icon
					core.View{
						StyleFunc: func() core.Style {
							return core.Style{
								Width:          core.Pt(36),
								Height:         core.Pt(36),
								CornerRadius:   8,
								Background:     a.palette().HoverBG,
								AlignItems:     core.AlignCenter,
								JustifyContent: core.JustifyCenter,
							}
						},
						Children: []core.Node{
							core.Icon{
								SVGFunc: func() *core.SVG {
									if m := msgAt(); m != nil {
										switch m.MsgType {
										case string(event.MsgAudio):
											return lucide.Music()
										case string(event.MsgVideo):
											return lucide.Film()
										}
									}
									return lucide.FileText()
								},
								StyleFunc: func() core.Style {
									return core.Style{FontSize: 17, Color: a.palette().Subtext1}
								},
							},
						},
					},
					// Filename + size/MIME metadata
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return attachmentTitle(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize:   13.5,
										FontWeight: core.FontWeightSemibold,
										Color:      a.palette().Text,
									}
								},
							},
							core.Text{
								ContentFunc: func() string { return attachmentMeta(locales.For(cx), msgAt()) },
								MaxLines:    1,
								StyleFunc: func() core.Style {
									return core.Style{
										FontSize: 11.5,
										Color:    a.palette().Subtext0,
									}
								},
							},
						},
					},
					// Trailing download icon / live circular progress ring / Open in another app
					core.View{
						Style: core.Style{
							Width:          core.Pt(28),
							Height:         core.Pt(28),
							AlignItems:     core.AlignCenter,
							JustifyContent: core.JustifyCenter,
						},
						Children: []core.Node{
							core.Show{
								When: isDownloading,
								Then: func(cx *core.Scope) core.Node {
									return nsui.ProgressRing{
										Value: func() float32 {
											dl, _ := dlState()
											return dl.progressPct()
										},
										Indeterminate: func() bool {
											dl, _ := dlState()
											return dl.Total <= 0
										},
										Size:      18,
										LineWidth: 2.2,
										Tint:      func() core.Color { return a.palette().Blue },
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: isSaved,
										Then: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.ExternalLink(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Text}
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return core.Icon{
												SVG: lucide.Download(),
												StyleFunc: func() core.Style {
													return core.Style{FontSize: 15, Color: a.palette().Subtext1}
												},
											}
										},
									}
								},
							},
						},
					},
				},
			}
			return a.adwMessageContextMenu(
				cx,
				core.Style{AlignSelf: core.AlignStart},
				nil,
				card,
				msgAt,
				reactWith,
				a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
				a.adwContextMenuSeparator(),
				a.adwContextMenuItemFunc(lucide.Download, func() string {
					if isSaved() {
						return locales.AttachOpenInApp(cx)
					}
					return locales.AttachDownload(cx)
				}, func() {
					a.startOrOpenAttachment(cx, msgAt())
				}),
				a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.AttachCopyFileName(cx) }, func() {
					if m := msgAt(); m != nil && m.Body != "" {
						cx.SetClipboard(m.Body)
						a.showToast(locales.AttachCopiedFileName(cx))
					}
				}),
				copyMessageLinkMenuItem,
				propertiesMenuItem,
				deleteMenuItem,
			)
		},
	}

	selectedText := core.NewSignal(cx, "")
	// hoveredLink is the link under the pointer, which the context menu
	// snapshots as it opens, as the pointer leaves the link for the menu.
	hoveredLink := core.NewSignal(cx, "")
	menuLink := core.NewSignal(cx, "")
	// Snapshot the selection when the context menu opens because
	// left-clicking a MenuItem clears the active text selection
	// on mouse-down before MenuItem.OnSelect runs on mouse-up.
	menuSelection := core.NewSignal(cx, "")

	rowView := core.View{
		StyleFunc: func() core.Style {
			p := a.palette()
			bg := core.Transparent
			if m := msgAt(); m != nil && m.EventID != "" && a.highlightedEvent != nil && a.highlightedEvent.Get() == m.EventID {
				bg = p.ActiveBG
			}
			pad := core.Edges{Left: messageRowPadLeft, Right: 20, Top: messageRowPadTop, Bottom: messageRowPadBottom}
			if isCompact() {
				pad.Top = 2
			}
			return core.Style{
				Width:      core.Pct(100),
				Position:   core.Relative,
				Padding:    pad,
				Background: bg,
				Hover:      &core.Style{Background: p.HoverBG},
				Transition: core.Transition{
					Duration:   220 * time.Millisecond,
					Easing:     snappyCurve,
					Properties: core.TransitionBackground,
				},
			}
		},
		Children: []core.Node{
			replyNode,
			core.View{
				OnLayout: func(b core.Bounds) {
					if !isCompact() {
						onHeadBodyLayout(b.Origin.Y)
					}
				},
				Style: core.Style{
					Direction:  core.Row,
					AlignItems: core.AlignStart,
					Gap:        12,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{
							Width:      core.Pt(messageAvatarSize),
							FlexShrink: core.NoShrink,
						},
					},
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
						Children: []core.Node{
							// Header: Sender + Timestamp (only for the first message in a group)
							core.Show{
								When: func() bool { return !isCompact() },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Direction:  core.Row,
											AlignItems: core.AlignBaseline,
											Gap:        8,
										},
										Children: []core.Node{
											a.adwUserContextMenu(
												cx,
												core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												senderIDFn,
												msgRoomIDFn,
												core.View{
													LabelFunc: func() string { return locales.MsgViewUserDetails(cx) },
													OnPress: func(core.PressEvent) {
														if m := msgAt(); m != nil && m.Sender != "" {
															a.openUserDetails(cx, m.Sender, m.RoomID)
														}
													},
													Style: core.Style{
														FlexShrink:   core.Shrink(1),
														MinWidth:     core.Pt(0),
														MaxWidth:     core.Pct(100),
														CornerRadius: 4,
														Hover:        &core.Style{Opacity: core.Alpha(0.82)},
													},
													Children: []core.Node{
														core.Text{
															ContentFunc: func() string {
																if m := msgAt(); m != nil {
																	return m.SenderName
																}
																return ""
															},
															MaxLines:      1,
															EllipsizeMode: core.EllipsizeTail,
															StyleFunc: func() core.Style {
																idx := 0
																if m := msgAt(); m != nil {
																	idx = m.SenderColorIdx
																}
																return core.Style{
																	FlexShrink: core.Shrink(1),
																	MinWidth:   core.Pt(0),
																	FontSize:   14,
																	FontWeight: core.FontWeightBold,
																	Color:      a.palette().UserColor(idx),
																}
															},
														},
													},
												},
											),
											core.Text{
												ContentFunc: func() string {
													if m := msgAt(); m != nil {
														return locales.TimeShort(cx, m.Timestamp.Local())
													}
													return ""
												},
												MaxLines: 1,
												StyleFunc: func() core.Style {
													return core.Style{
														FlexShrink: core.NoShrink,
														AutoMargin: core.SideLeft,
														FontSize:   11.5,
														Color:      a.palette().Overlay1,
													}
												},
											},
											core.Show{
												When: func() bool {
													m := msgAt()
													return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted
												},
												Then: func(*core.Scope) core.Node {
													return sendingBadge(true)
												},
											},
											core.Show{
												When: func() bool {
													m := msgAt()
													return m != nil && m.IsEdited && !m.IsRedacted
												},
												Then: func(*core.Scope) core.Node {
													return editedBadge()
												},
											},
										},
									}
								},
							},
							// Inline image / sticker or file attachment (when applicable)
							inlineImageNode,
							attachmentNode,
							// Body + Read Receipts
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignEnd,
									JustifyContent: core.JustifySpaceBetween,
									Gap:            12,
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return showMessageBodyText(msgAt()) },
										Then: func(cx *core.Scope) core.Node {
											return core.Show{
												When: func() bool { return usesRichMessageBody(msgAt()) },
												Then: func(cx *core.Scope) core.Node {
													return textview.TextView{
														DocumentFunc: func() textview.Document {
															m := msgAt()
															if m == nil {
																return textview.Document{}
															}
															if isFormattedMessage(m) {
																return rewriteDocumentLinks(textview.ParseHTML(m.FormattedBody))
															}
															return rewriteDocumentLinks(plainTextLinksDocument(m.Body))
														},
														CustomSpan: func(c textview.Custom) core.Span {
															return a.linkCustomSpan(cx, c, msgAt, hoveredLink)
														},
														Selectable: true,
														OnTextSelection: func(sel core.TextSelection) {
															selectedText.Set(sel.Text)
														},
														OpenLinks:   true,
														Highlighter: highlighter,
														StyleOf: func(part textview.Part) core.Style {
															return a.messageTextViewStyle(part, msgAt())
														},
													}
												},
												Else: func(cx *core.Scope) core.Node {
													return core.Show{
														When: func() bool {
															m := msgAt()
															return m != nil && m.IsRedacted
														},
														Then: func(redCx *core.Scope) core.Node {
															return core.View{
																Style: core.Style{
																	FlexGrow:   1,
																	MinWidth:   core.Pt(0),
																	Direction:  core.Row,
																	AlignItems: core.AlignCenter,
																	Gap:        6,
																},
																Children: []core.Node{
																	core.Icon{
																		SVG: lucide.Trash(),
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FontSize:   13,
																				Color:      a.palette().Overlay1,
																				FlexShrink: core.NoShrink,
																			}
																		},
																	},
																	core.Text{
																		ContentFunc: func() string {
																			if m := msgAt(); m != nil {
																				return formatRedactedMessage(locales.For(redCx), m)
																			}
																			return ""
																		},
																		StyleFunc: func() core.Style {
																			return core.Style{
																				FlexGrow:   1,
																				MinWidth:   core.Pt(0),
																				FontSize:   13.5,
																				LineHeight: 20,
																				FontStyle:  core.FontStyleItalic,
																				Color:      a.palette().Overlay1,
																			}
																		},
																	},
																},
															}
														},
														Else: func(bodyCx *core.Scope) core.Node {
															return core.View{
																Selectable: true,
																OnTextSelection: func(sel core.TextSelection) {
																	selectedText.Set(sel.Text)
																},
																Style: core.Style{
																	FlexGrow: 1,
																	MinWidth: core.Pt(0),
																	Cursor:   core.CursorText,
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string {
																			if m := msgAt(); m != nil {
																				return formatMessageBodyText(locales.For(bodyCx), m)
																			}
																			return ""
																		},
																		Selectable: core.SelectableOn,
																		StyleFunc: func() core.Style {
																			p := a.palette()
																			c := p.Text
																			if m := msgAt(); m != nil {
																				if m.DecryptionError != "" {
																					c = p.Overlay1
																				} else if m.IsPending {
																					c = p.Subtext0
																				}
																			}
																			return core.Style{
																				FlexGrow:       1,
																				FontSize:       14,
																				LineHeight:     21,
																				Color:          c,
																				SelectionColor: p.SelectionBG,
																				Cursor:         core.CursorText,
																			}
																		},
																	},
																},
															}
														},
													}
												},
											}
										},
									},
									core.Show{
										When: func() bool {
											m := msgAt()
											return m != nil && m.IsPending && m.SendError == "" && !m.IsRedacted && isCompact()
										},
										Then: func(*core.Scope) core.Node {
											return sendingBadge(false)
										},
									},
									core.Show{
										When: func() bool {
											m := msgAt()
											return m != nil && m.IsEdited && !m.IsRedacted && isCompact()
										},
										Then: func(*core.Scope) core.Node {
											return editedBadge()
										},
									},
									receiptsRow,
								},
							},
							sendErrorBar,
							reactionsRow,
						},
					},
				},
			},
		},
	}

	menuItems := append(a.linkMenuItems(menuLink.Get),
		core.Show{
			When: func() bool { return menuLink.Get() != "" },
			Then: func(*core.Scope) core.Node { return a.adwContextMenuSeparator() },
		},
		a.adwContextMenuItemFunc(lucide.Reply, func() string { return locales.MsgReply(cx) }, replyAction),
		retryMenuItem,
		cancelFailedMenuItem,
		editMenuItem,
		core.Show{
			When: func() bool {
				m := msgAt()
				return m != nil && m.Body != ""
			},
			Then: func(menuCx *core.Scope) core.Node {
				return a.adwContextMenuItemFunc(lucide.Copy, func() string { return locales.MsgCopyText(menuCx) }, func() {
					sel := menuSelection.Get()
					if sel == "" {
						sel = selectedText.Get()
					}
					if sel != "" {
						menuCx.SetClipboard(sel)
						a.showToast(locales.MsgCopied(menuCx))
						return
					}
					if m := msgAt(); m != nil && m.Body != "" {
						menuCx.SetClipboard(m.Body)
						a.showToast(locales.MsgCopiedMessage(menuCx))
					}
				})
			},
		},
		copyMessageLinkMenuItem,
		pinMenuItem,
		propertiesMenuItem,
		deleteMenuItem,
	)
	return a.adwMessageContextMenu(
		cx,
		core.Style{Width: core.Pct(100)},
		func(open bool, _ base.Reason) {
			if open {
				menuSelection.Set(selectedText.Get())
				menuLink.Set(hoveredLink.Get())
			}
		},
		rowView,
		msgAt,
		reactWith,
		menuItems...,
	)
}
