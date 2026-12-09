// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"strings"
	"unicode"
)

// matchWords turns what the user typed into an FTS5 query matching every word
// in it, so punctuation such as '-' or ':' stays text instead of query syntax.
func matchWords(query string) string {
	var b strings.Builder
	for _, w := range strings.FieldsFunc(query, func(r rune) bool { return !isWordRune(r) }) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteByte('"')
		b.WriteString(w)
		b.WriteByte('"')
	}
	return b.String()
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}
