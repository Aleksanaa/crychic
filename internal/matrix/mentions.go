// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

var (
	mxUserIDRe    = regexp.MustCompile(`@[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.-]+(?::[0-9]+)?`)
	mxRoomAliasRe = regexp.MustCompile(`#[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.-]+(?::[0-9]+)?`)
	mxRoomIDRe    = regexp.MustCompile(`![a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.-]+(?::[0-9]+)?`)
)

// ParseMatrixRoomLink extracts a Matrix room/space alias (#alias:server) or
// room ID (!id:server) from a matrix.to or matrix:r/ / matrix:roomid/ link.
// Event/message links (containing a /$event or /e/event segment) return false.
func ParseMatrixRoomLink(rawURL string) (string, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", false
	}
	var candidate string
	switch {
	case strings.HasPrefix(u, "https://matrix.to/#/"):
		candidate = strings.TrimPrefix(u, "https://matrix.to/#/")
	case strings.HasPrefix(u, "http://matrix.to/#/"):
		candidate = strings.TrimPrefix(u, "http://matrix.to/#/")
	case strings.HasPrefix(u, "matrix:r/"):
		rest := strings.TrimPrefix(u, "matrix:r/")
		if q := strings.IndexAny(rest, "?#"); q >= 0 {
			rest = rest[:q]
		}
		if strings.Contains(rest, "/") {
			return "", false
		}
		if dec, err := url.PathUnescape(rest); err == nil {
			rest = dec
		}
		if rest != "" && !strings.HasPrefix(rest, "#") {
			candidate = "#" + rest
		} else {
			candidate = rest
		}
	case strings.HasPrefix(u, "matrix:roomid/"):
		rest := strings.TrimPrefix(u, "matrix:roomid/")
		if q := strings.IndexAny(rest, "?#"); q >= 0 {
			rest = rest[:q]
		}
		if strings.Contains(rest, "/") {
			return "", false
		}
		if dec, err := url.PathUnescape(rest); err == nil {
			rest = dec
		}
		if rest != "" && !strings.HasPrefix(rest, "!") {
			candidate = "!" + rest
		} else {
			candidate = rest
		}
	default:
		return "", false
	}
	if q := strings.IndexByte(candidate, '?'); q >= 0 {
		candidate = candidate[:q]
	}
	// Reject event links like https://matrix.to/#/!room:server/$event.
	if strings.Contains(candidate, "/") {
		return "", false
	}
	if dec, err := url.PathUnescape(candidate); err == nil {
		candidate = dec
	}
	switch {
	case strings.HasPrefix(candidate, "#") && strings.Contains(candidate, ":"):
		if mxRoomAliasRe.MatchString(candidate) && mxRoomAliasRe.FindString(candidate) == candidate {
			return candidate, true
		}
	case strings.HasPrefix(candidate, "!") && strings.Contains(candidate, ":"):
		if mxRoomIDRe.MatchString(candidate) && mxRoomIDRe.FindString(candidate) == candidate {
			return candidate, true
		}
	}
	return "", false
}

const matrixURIScheme = "matrix:"

// MatrixTextSegment is either a plain text chunk or a bare Matrix reference:
// a #alias:server token or a matrix:u/, matrix:r/ or matrix:roomid/ URI.
type MatrixTextSegment struct {
	Text string
	Room string    // #alias:server or !id:server when the segment refers to a room/space
	User id.UserID // non-empty when the segment refers to a user
}

func isRoomAliasBoundaryBefore(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '(' || b == '[' || b == '"' || b == '\'' || b == ',' || b == ';'
}

func trimRoomAliasTrailing(raw string) string {
	for len(raw) > 0 {
		last := raw[len(raw)-1]
		if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' || last == ')' || last == ']' {
			raw = raw[:len(raw)-1]
		} else {
			break
		}
	}
	return raw
}

// SplitBareMatrixRefs splits plain text into alternating text chunks and bare
// Matrix references (#alias:server, matrix:u/, matrix:r/, matrix:roomid/).
// Unsupported matrix: URIs such as event links stay plain text.
func SplitBareMatrixRefs(text string) []MatrixTextSegment {
	if !strings.Contains(text, ":") || (!strings.Contains(text, "#") && !strings.Contains(text, matrixURIScheme)) {
		return []MatrixTextSegment{{Text: text}}
	}
	var out []MatrixTextSegment
	pos := 0
	n := len(text)
	for i := 0; i < n; {
		if i == 0 || isRoomAliasBoundaryBefore(text[i-1]) {
			if seg, ok := bareMatrixRefAt(text[i:]); ok {
				if i > pos {
					out = append(out, MatrixTextSegment{Text: text[pos:i]})
				}
				out = append(out, seg)
				i += len(seg.Text)
				pos = i
				continue
			}
		}
		i++
	}
	if len(out) == 0 {
		return []MatrixTextSegment{{Text: text}}
	}
	if pos < n {
		out = append(out, MatrixTextSegment{Text: text[pos:]})
	}
	return out
}

// bareMatrixRefAt matches a bare Matrix reference at the start of s.
func bareMatrixRefAt(s string) (MatrixTextSegment, bool) {
	switch {
	case s[0] == '#':
		if loc := mxRoomAliasRe.FindStringIndex(s); loc != nil && loc[0] == 0 {
			raw := trimRoomAliasTrailing(s[:loc[1]])
			if strings.Contains(raw, ":") && len(raw) > 3 && mxRoomAliasRe.FindString(raw) == raw {
				return MatrixTextSegment{Text: raw, Room: raw}, true
			}
		}
	case strings.HasPrefix(s, matrixURIScheme):
		end := strings.IndexAny(s, " \t\n\r<>\"")
		if end < 0 {
			end = len(s)
		}
		raw := trimRoomAliasTrailing(s[:end])
		if uid, ok := ParseMatrixUserLink(raw); ok {
			return MatrixTextSegment{Text: raw, User: uid}, true
		}
		if room, ok := ParseMatrixRoomLink(raw); ok {
			return MatrixTextSegment{Text: raw, Room: room}, true
		}
	}
	return MatrixTextSegment{}, false
}

func formatRoomMentionLink(alias string) string {
	href := "https://matrix.to/#/" + alias
	return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(alias) + `</a>`
}

// protectRoomMentionsForMarkdown replaces bare #alias:server tokens outside
// Markdown backtick code spans with placeholders so underscores/punctuation
// inside room aliases are never mangled by Markdown, expanding them into
// matrix.to HTML links.
func protectRoomMentionsForMarkdown(text string) (string, []emotePlaceholder) {
	if !strings.Contains(text, "#") || !strings.Contains(text, ":") {
		return text, nil
	}
	var b strings.Builder
	b.Grow(len(text) + 32)
	var reps []emotePlaceholder
	n := len(text)
	inCodeTicks := 0

	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			count := j - i
			b.WriteString(text[i:j])
			if inCodeTicks == 0 {
				inCodeTicks = count
			} else if count == inCodeTicks {
				inCodeTicks = 0
			}
			i = j
			continue
		}
		if inCodeTicks == 0 && text[i] == '#' && (i == 0 || isRoomAliasBoundaryBefore(text[i-1])) {
			if loc := mxRoomAliasRe.FindStringIndex(text[i:]); loc != nil && loc[0] == 0 {
				raw := trimRoomAliasTrailing(text[i : i+loc[1]])
				if strings.Contains(raw, ":") && len(raw) > 3 && mxRoomAliasRe.FindString(raw) == raw {
					tok := fmt.Sprintf("CRYCHICROOM%dX", len(reps))
					for strings.Contains(text, tok) {
						tok += "Z"
					}
					reps = append(reps, emotePlaceholder{
						token:   tok,
						imgHTML: formatRoomMentionLink(raw),
					})
					b.WriteString(tok)
					i += len(raw)
					continue
				}
			}
		}
		b.WriteByte(text[i])
		i++
	}
	if len(reps) == 0 {
		return text, nil
	}
	return b.String(), reps
}

// ParseMatrixUserLink extracts a Matrix user ID from a matrix.to or matrix:u/
// mention link, e.g. "https://matrix.to/#/@alice:example.org" or
// "matrix:u/alice:example.org".
func ParseMatrixUserLink(rawURL string) (id.UserID, bool) {
	u := strings.TrimSpace(rawURL)
	if u == "" {
		return "", false
	}
	var candidate string
	switch {
	case strings.HasPrefix(u, "https://matrix.to/#/"):
		candidate = strings.TrimPrefix(u, "https://matrix.to/#/")
	case strings.HasPrefix(u, "http://matrix.to/#/"):
		candidate = strings.TrimPrefix(u, "http://matrix.to/#/")
	case strings.HasPrefix(u, "matrix:u/"):
		rest := strings.TrimPrefix(u, "matrix:u/")
		if q := strings.IndexAny(rest, "?#"); q >= 0 {
			rest = rest[:q]
		}
		if dec, err := url.PathUnescape(rest); err == nil {
			rest = dec
		}
		if rest != "" && !strings.HasPrefix(rest, "@") {
			candidate = "@" + rest
		} else {
			candidate = rest
		}
	default:
		return "", false
	}
	if q := strings.IndexAny(candidate, "?/#"); q >= 0 {
		candidate = candidate[:q]
	}
	if dec, err := url.PathUnescape(candidate); err == nil {
		candidate = dec
	}
	if !strings.HasPrefix(candidate, "@") || !strings.Contains(candidate, ":") {
		return "", false
	}
	if !mxUserIDRe.MatchString(candidate) || mxUserIDRe.FindString(candidate) != candidate {
		return "", false
	}
	return id.UserID(candidate), true
}

func formatUserMentionLink(uid id.UserID, displayName string) string {
	label := strings.TrimSpace(displayName)
	if label == "" {
		label = string(uid)
	}
	href := "https://matrix.to/#/" + string(uid)
	return `<a href="` + html.EscapeString(href) + `">` + html.EscapeString(label) + `</a>`
}

// protectUserMentionsForMarkdown replaces @user:server tokens outside Markdown
// backtick code spans with alphanumeric placeholders so underscores/punctuation
// inside Matrix user IDs are never mangled by Markdown, and returns the unique
// list of mentioned user IDs along with HTML link replacements.
func protectUserMentionsForMarkdown(text string, members []state.Member) (string, []emotePlaceholder, []id.UserID) {
	if !strings.Contains(text, "@") {
		return text, nil, nil
	}
	memberNames := make(map[id.UserID]string, len(members))
	for _, m := range members {
		if m.UserID != "" {
			memberNames[m.UserID] = m.DisplayName
		}
	}

	var b strings.Builder
	b.Grow(len(text) + 32)
	var reps []emotePlaceholder
	var mentioned []id.UserID
	seen := make(map[id.UserID]struct{})
	n := len(text)
	inCodeTicks := 0

	for i := 0; i < n; {
		if text[i] == '`' {
			j := i
			for j < n && text[j] == '`' {
				j++
			}
			count := j - i
			b.WriteString(text[i:j])
			if inCodeTicks == 0 {
				inCodeTicks = count
			} else if count == inCodeTicks {
				inCodeTicks = 0
			}
			i = j
			continue
		}
		if inCodeTicks == 0 && text[i] == '@' {
			// Require start-of-string or non-identifier boundary before '@' so
			// emails like foo@bar.com are not mistaken for Matrix user IDs.
			prevOK := i == 0 || text[i-1] == ' ' || text[i-1] == '\t' || text[i-1] == '\n' || text[i-1] == '\r' || text[i-1] == '(' || text[i-1] == '[' || text[i-1] == '"' || text[i-1] == '\''
			if prevOK {
				if loc := mxUserIDRe.FindStringIndex(text[i:]); loc != nil && loc[0] == 0 {
					rawID := text[i : i+loc[1]]
					// Trim trailing sentence punctuation like '.' or ','
					for len(rawID) > 0 {
						last := rawID[len(rawID)-1]
						if last == '.' || last == ',' || last == ';' || last == ':' || last == '!' || last == '?' {
							rawID = rawID[:len(rawID)-1]
						} else {
							break
						}
					}
					if strings.Contains(rawID, ":") && len(rawID) > 3 {
						uid := id.UserID(rawID)
						if _, dup := seen[uid]; !dup {
							seen[uid] = struct{}{}
							mentioned = append(mentioned, uid)
						}
						tok := fmt.Sprintf("CRYCHICMENTION%dX", len(reps))
						for strings.Contains(text, tok) {
							tok += "Z"
						}
						reps = append(reps, emotePlaceholder{
							token:   tok,
							imgHTML: formatUserMentionLink(uid, memberNames[uid]),
						})
						b.WriteString(tok)
						i += len(rawID)
						continue
					}
				}
			}
		}
		b.WriteByte(text[i])
		i++
	}
	if len(reps) == 0 {
		return text, nil, nil
	}
	return b.String(), reps, mentioned
}
