// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"testing"

	"github.com/liustack/sqlite"
)

func TestMatchWords(t *testing.T) {
	db, err := sqlite.Open("file:" + t.TempDir() + "/fts.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE VIRTUAL TABLE s USING fts5(body, tokenize='porter unicode61 remove_diacritics 2')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO s(rowid, body) VALUES (1, 'the foo-bar release'), (2, 'ping @alice:example.org'), (3, 'say "hi" OR leave')`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		query, match string
		rows         int
	}{
		{"foo-bar", `"foo" "bar"`, 1},
		{"@alice:example.org", `"alice" "example" "org"`, 1},
		{`"hi" OR`, `"hi" "OR"`, 1},
		{"releases", `"releases"`, 1},
		{" -:* ", "", 0},
	} {
		if got := matchWords(tc.query); got != tc.match {
			t.Errorf("matchWords(%q) = %q, want %q", tc.query, got, tc.match)
			continue
		}
		if tc.match == "" {
			continue
		}
		var n int
		if err := db.QueryRow(`SELECT count(*) FROM s WHERE s MATCH ?`, tc.match).Scan(&n); err != nil {
			t.Errorf("MATCH %q: %v", tc.match, err)
		} else if n != tc.rows {
			t.Errorf("MATCH %q found %d rows, want %d", tc.match, n, tc.rows)
		}
	}
}
