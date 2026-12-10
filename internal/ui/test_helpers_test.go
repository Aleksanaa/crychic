// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// requireTexts fails unless every wanted string matches a rendered text node exactly.
func requireTexts(t *testing.T, app *nsgotest.App, want ...string) {
	t.Helper()
	texts := app.Texts()
	for _, w := range want {
		if !slices.Contains(texts, w) {
			t.Fatalf("expected %q in texts %v", w, texts)
		}
	}
}
