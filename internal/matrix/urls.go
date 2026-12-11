// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"regexp"

	"mvdan.cc/xurls/v2"
)

// PlainURLRe matches http(s) URLs in plain text. xurls handles trailing
// sentence punctuation and unbalanced brackets, which the previous
// hand-written regex plus trimming loop got wrong for cases like
// "(see https://example.org/a_(b))".
var PlainURLRe = func() *regexp.Regexp {
	re, err := xurls.StrictMatchingScheme(`https?`)
	if err != nil {
		panic(err)
	}
	return re
}()
