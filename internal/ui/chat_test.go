// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import "testing"

func TestFormatRoomSubtitle(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"whitespace only", " \n\t\r\n ", ""},
		{"single line", "General discussion", "General discussion"},
		{"single line trimmed", "  General discussion  ", "General discussion"},
		{"unix newlines", "Welcome\nRules: be nice\nhttps://example.org", "Welcome | Rules: be nice | https://example.org"},
		{"crlf newlines", "Line 1\r\nLine 2", "Line 1 | Line 2"},
		{"blank lines skipped", "\nLine 1\n\n  \nLine 2\n", "Line 1 | Line 2"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := formatRoomSubtitle(tc.in); got != tc.want {
				t.Fatalf("formatRoomSubtitle(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
