// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

func newReportTestApp(t *testing.T) (*App, *nsgotest.App) {
	t.Helper()
	a, app := newMutualRoomsUITestApp(t, "")
	a.store.WithLock(func(s *state.Store) {
		s.Members["!r1:example.org"] = []state.Member{{UserID: "@alice:example.org", DisplayName: "Alice", Abbr: "A"}}
		s.Rooms["!s1:example.org"] = &state.Room{ID: "!s1:example.org", Name: "Gamma", IsSpace: true}
	})
	a.NotifyStateChanged()
	app.Advance(0)
	return a, app
}

func TestReportDialogNamesTargetWithPill(t *testing.T) {
	for _, tc := range []struct {
		name   string
		open   func(a *App)
		pillID string
		label  string
		desc   string // the pill shows as U+FFFC in the description text
	}{
		{"user", func(a *App) { a.openReportUser("@alice:example.org") }, "report-user-pill", "Alice", "\uFFFC will be reported to your homeserver administrators for review."},
		{"message", func(a *App) {
			a.openReportMessage(&state.Message{RoomID: "!r1:example.org", EventID: "$e1", Sender: "@alice:example.org"})
		}, "report-user-pill", "Alice", "\uFFFC's message will be sent to your homeserver administrators for review."},
		{"room", func(a *App) { a.openReportRoom("!r2:example.org", false) }, "report-room-pill", "Beta", "\uFFFC will be reported to your homeserver administrators for review."},
		{"space", func(a *App) { a.openReportRoom("!s1:example.org", true) }, "report-room-pill", "Gamma", "\uFFFC will be reported to your homeserver administrators for review."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, app := newReportTestApp(t)
			tc.open(a)
			app.Advance(0)
			if n := len(app.Query("id:" + tc.pillID)); n != 1 {
				t.Fatalf("%s pills = %d, want 1", tc.pillID, n)
			}
			texts := app.Texts()
			if !slices.Contains(texts, tc.label) {
				t.Fatalf("pill label %q missing from %q", tc.label, texts)
			}
			if !slices.Contains(texts, tc.desc) {
				t.Fatalf("description %q missing from %q", tc.desc, texts)
			}
			for _, raw := range []string{"@alice:example.org", "!r2:example.org", "!s1:example.org"} {
				if slices.Contains(texts, raw) {
					t.Fatalf("raw ID %q shown as text", raw)
				}
			}
		})
	}
}

// The pill opens User Details above the report dialog, and closing the
// details returns to the dialog.
func TestReportDialogUserPillOpensDetailsAboveDialog(t *testing.T) {
	a, app := newReportTestApp(t)
	a.openReportUser("@alice:example.org")
	app.Advance(0)
	app.Press("id:report-user-pill")
	app.Advance(0)
	if got := a.userDetailsID.Get(); got != id.UserID("@alice:example.org") {
		t.Fatalf("userDetailsID = %q", got)
	}
	app.Key("escape")
	app.Advance(0)
	if a.userDetailsID.Get() != "" || a.reportTarget.Get() == nil {
		t.Fatalf("escape: details=%q report open=%v, want details closed and report open", a.userDetailsID.Get(), a.reportTarget.Get() != nil)
	}
}
