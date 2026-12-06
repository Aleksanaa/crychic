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

var mxUserIDRe = regexp.MustCompile(`@[a-zA-Z0-9._=\-/+]+:[a-zA-Z0-9.-]+(?::[0-9]+)?`)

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
