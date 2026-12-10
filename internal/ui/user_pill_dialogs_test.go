// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"crychic/internal/state"
)

func TestModerationConfirmNamesTargetWithPillAndID(t *testing.T) {
	for _, tc := range []struct {
		action, name, desc string
	}{
		{"ban", "Alice", "Ban \uFFFC (@alice:example.org) from this room? They will be removed and prevented from rejoining until unbanned."},
		{"kick", "Alice", "Remove \uFFFC (@alice:example.org) from this room? They can rejoin if invited or allowed by room rules."},
		{"kick", "@alice:example.org", "Remove \uFFFC from this room? They can rejoin if invited or allowed by room rules."},
	} {
		t.Run(tc.action+"/"+tc.name, func(t *testing.T) {
			a, app := newReportTestApp(t)
			a.modActionTarget.Set(&moderationTarget{RoomID: "!r1:example.org", UserID: "@alice:example.org", DisplayName: tc.name, Action: tc.action})
			app.Advance(0)
			app.Find("id:moderation-user-pill")
			if texts := app.Texts(); !slices.Contains(texts, tc.desc) {
				t.Fatalf("description %q missing from %q", tc.desc, texts)
			}
		})
	}
}

func TestIgnoreConfirmNamesTargetWithPill(t *testing.T) {
	a, app := newReportTestApp(t)
	a.ignoreTarget.Set("@alice:example.org")
	app.Advance(0)
	app.Find("id:ignore-user-pill")
	app.Find("text:You will no longer see messages or invites from \uFFFC.")
}

func TestDeleteDialogShowsSenderPill(t *testing.T) {
	a, app := newReportTestApp(t)
	a.deleteTarget.Set(&state.Message{RoomID: "!r1:example.org", EventID: "$e1", Sender: "@alice:example.org", Body: "hello"})
	app.Advance(0)
	pills := app.Query("id:delete-sender-pill")
	if len(pills) != 1 {
		t.Fatalf("sender pills = %d, want 1", len(pills))
	}
	if !slices.Contains(app.Texts(), "Alice") {
		t.Fatal("sender pill did not resolve the member name")
	}
	if w := pills[0].Bounds().Size.Width; w > 100 {
		t.Fatalf("sender pill stretched to %.1fpt", w)
	}
}
