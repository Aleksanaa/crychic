// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "testing"

func TestPickerGridForGrowsThenAddsColumns(t *testing.T) {
	// The popover keeps its grid whatever its width.
	if g := pickerGridFor(false, 500, 72, 4, 4, 1); g != (pickerGrid{cols: 4, tile: 72}) {
		t.Fatalf("popover grid = %+v", g)
	}
	// Stickers: tiles grow until a fifth fits at 72, then never past five.
	if g := pickerGridFor(true, 360, 72, 4, 4, 1); g.cols != 4 || g.tile <= 72 {
		t.Fatalf("sticker grid at 360 = %+v, want 4 grown tiles", g)
	}
	if g := pickerGridFor(true, 400, 72, 4, 4, 1); g.cols != 5 {
		t.Fatalf("sticker grid at 400 = %+v, want 5 columns", g)
	}
	if g := pickerGridFor(true, 520, 72, 4, 4, 1); g.cols != 5 || g.tile <= 72 {
		t.Fatalf("sticker grid at 520 = %+v, want 5 grown tiles", g)
	}
	// Inline: at most three more columns than the popover's seven.
	if g := pickerGridFor(true, 520, 40, 2, 7, 3); g.cols != 10 {
		t.Fatalf("inline grid at 520 = %+v, want 10 columns", g)
	}
	// Narrower than the popover: the columns stay and the tiles shrink.
	if g := pickerGridFor(true, 240, 72, 4, 4, 1); g.cols != 4 || g.tile >= 72 {
		t.Fatalf("sticker grid at 240 = %+v, want 4 shrunk tiles", g)
	}
}
