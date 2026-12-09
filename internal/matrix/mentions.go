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
	// Room v12 IDs carry no server part.
	mxRoomIDRe = regexp.MustCompile(`![a-zA-Z0-9._=\-/+]+(?::[a-zA-Z0-9.-]+(?::[0-9]+)?)?`)
)

// MatrixLink is a parsed matrix: URI or matrix.to-style permalink. Exactly
// one of User or Room is set; Event is set only together with Room.
type MatrixLink struct {
	User  id.UserID
	Room  string // #alias:server or !id, with or without a server part
	Event id.EventID
	Via   []string
}

// permalinkHosts lists the hosts that serve matrix.to-format permalinks.
var permalinkHosts = []string{"matrix.to", "link.sable.moe"}

func isPermalinkURL(u *url.URL) bool {
	if u.Scheme != "https" && u.Scheme != "http" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, h := range permalinkHosts {
		if host == h {
			return true
		}
	}
	return false
}

// ParseMatrixLink parses a matrix: URI (matrix:u/, matrix:r/, matrix:roomid/,
// optionally with /e/<event>) or a permalink on one of permalinkHosts.
func ParseMatrixLink(raw string) (MatrixLink, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return MatrixLink{}, false
	}
	var uri *id.MatrixURI
	switch {
	case u.Scheme == "matrix":
		uri, err = id.ProcessMatrixURI(u)
		if err != nil {
			return MatrixLink{}, false
		}
		// mautrix only reads the event segment under matrix:roomid/, but the
		// matrix: URI scheme allows it under matrix:r/ too.
		if parts := strings.Split(u.Opaque, "/"); len(parts) == 4 && uri.Sigil2 == 0 {
			if uri.Sigil1 != '#' || (parts[2] != "e" && parts[2] != "event") {
				return MatrixLink{}, false
			}
			ev, err := url.PathUnescape(parts[3])
			if err != nil {
				return MatrixLink{}, false
			}
			uri.Sigil2, uri.MXID2 = '$', ev
		}
	case isPermalinkURL(u):
		// ProcessMatrixToURL only accepts matrix.to hosts; the format is the same.
		mt := *u
		mt.Host = "matrix.to"
		uri, err = id.ProcessMatrixToURL(&mt)
		if err != nil {
			return MatrixLink{}, false
		}
	default:
		return MatrixLink{}, false
	}

	link := MatrixLink{Via: uri.Via}
	switch uri.Sigil2 {
	case 0:
	case '$':
		if uri.Sigil1 == '@' || uri.MXID2 == "" || strings.ContainsAny(uri.MXID2, " \t\n\r/") {
			return MatrixLink{}, false
		}
		link.Event = id.EventID("$" + uri.MXID2)
	default:
		return MatrixLink{}, false
	}
	switch uri.Sigil1 {
	case '@':
		if !fullMatch(mxUserIDRe, "@"+uri.MXID1) {
			return MatrixLink{}, false
		}
		link.User = id.UserID("@" + uri.MXID1)
	case '#':
		if !fullMatch(mxRoomAliasRe, "#"+uri.MXID1) {
			return MatrixLink{}, false
		}
		link.Room = "#" + uri.MXID1
	case '!':
		if !fullMatch(mxRoomIDRe, "!"+uri.MXID1) {
			return MatrixLink{}, false
		}
		link.Room = "!" + uri.MXID1
	default:
		return MatrixLink{}, false
	}
	return link, true
}

func fullMatch(re *regexp.Regexp, s string) bool {
	loc := re.FindStringIndex(s)
	return loc != nil && loc[0] == 0 && loc[1] == len(s)
}

const matrixURIScheme = "matrix:"

// MatrixTextSegment is either a plain text chunk or a bare Matrix reference:
// a #alias:server token or a matrix: URI.
type MatrixTextSegment struct {
	Text string
	MatrixLink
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
// Matrix references (#alias:server and matrix: URIs). Invalid matrix: URIs
// stay plain text.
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
				return MatrixTextSegment{Text: raw, MatrixLink: MatrixLink{Room: raw}}, true
			}
		}
	case strings.HasPrefix(s, matrixURIScheme):
		end := strings.IndexAny(s, " \t\n\r<>\"")
		if end < 0 {
			end = len(s)
		}
		raw := trimRoomAliasTrailing(s[:end])
		if link, ok := ParseMatrixLink(raw); ok {
			return MatrixTextSegment{Text: raw, MatrixLink: link}, true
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
