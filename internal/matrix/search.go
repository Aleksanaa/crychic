// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/liustack/sqlite"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"maunium.net/go/mautrix/id"
)

// gomuks' event_search keeps a run of Chinese, Japanese or Korean between
// spaces and punctuation as one token, so no word inside it can be found.
// crychic_search indexes the messages that hold such text again, with each
// run split into overlapping pairs of characters, and its own triggers keep
// it in step with gomuks' event table.

// searchIndexVersion names the shape of crychic_search and of searchText: a
// database with another version rebuilds the index.
const searchIndexVersion = 1

var searchIndexSchema = []string{
	`CREATE VIRTUAL TABLE crychic_search USING fts5 (
		body,
		tokenize='porter unicode61 remove_diacritics 2',
		content='',
		contentless_delete=1,
		detail=full
	)`,
	`CREATE TRIGGER crychic_search_insert
		AFTER INSERT ON event
		WHEN COALESCE(NEW.decrypted_type, NEW.type) IN ('m.room.message', 'm.sticker')
			AND NEW.state_key IS NULL
			AND crychic_search_text(COALESCE(NEW.decrypted, NEW.content) ->> '$.body') <> ''
	BEGIN
		INSERT INTO crychic_search(rowid, body)
		VALUES (NEW.rowid, crychic_search_text(COALESCE(NEW.decrypted, NEW.content) ->> '$.body'));
	END`,
	`CREATE TRIGGER crychic_search_decrypted
		AFTER UPDATE ON event
		WHEN NEW.type = 'm.room.encrypted'
			AND OLD.decrypted IS NULL
			AND OLD.decrypted_type IS NULL
			AND NEW.decrypted_type IN ('m.room.message', 'm.sticker')
			AND NEW.state_key IS NULL
			AND crychic_search_text(NEW.decrypted ->> '$.body') <> ''
	BEGIN
		INSERT INTO crychic_search(rowid, body)
		VALUES (NEW.rowid, crychic_search_text(NEW.decrypted ->> '$.body'));
	END`,
	`CREATE TRIGGER crychic_search_delete
		AFTER DELETE ON event
		WHEN COALESCE(OLD.decrypted_type, OLD.type) IN ('m.room.message', 'm.sticker')
			AND OLD.state_key IS NULL
	BEGIN
		DELETE FROM crychic_search WHERE rowid = OLD.rowid;
	END`,
	`INSERT INTO crychic_search(rowid, body)
	SELECT rowid, text FROM (
		SELECT rowid, crychic_search_text(COALESCE(decrypted, content) ->> '$.body') AS text
		FROM event
		WHERE COALESCE(decrypted_type, type) IN ('m.room.message', 'm.sticker')
			AND state_key IS NULL
	) WHERE text <> ''`,
}

// searchTextFunction is crychic_search_text, which crychic_search's triggers
// call on every connection that writes events.
func searchTextFunction() sqlite.Option {
	return sqlite.WithFunction("crychic_search_text", 1, func(args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return searchText(v), nil
		case []byte:
			return searchText(string(v)), nil
		}
		return "", nil
	}, sqlite.Deterministic, sqlite.Innocuous)
}

// ensureSearchIndex builds crychic_search, filling it from the events already
// stored, unless the database has the current version with all its triggers.
// A gomuks migration that rebuilds the event table drops them.
func ensureSearchIndex(ctx context.Context, db *sql.DB) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS crychic_search_version (version INTEGER NOT NULL)`); err != nil {
		return err
	}
	var version, objects int
	err = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(version), 0) FROM crychic_search_version`).Scan(&version)
	if err != nil {
		return err
	}
	err = tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name IN
		('crychic_search', 'crychic_search_insert', 'crychic_search_decrypted', 'crychic_search_delete')`).Scan(&objects)
	if err != nil {
		return err
	}
	if version == searchIndexVersion && objects == 4 {
		return nil
	}
	for _, stmt := range []string{
		`DROP TRIGGER IF EXISTS crychic_search_insert`,
		`DROP TRIGGER IF EXISTS crychic_search_decrypted`,
		`DROP TRIGGER IF EXISTS crychic_search_delete`,
		`DROP TABLE IF EXISTS crychic_search`,
		`DELETE FROM crychic_search_version`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	for _, stmt := range searchIndexSchema {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("build search index: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO crychic_search_version (version) VALUES (?)`, searchIndexVersion); err != nil {
		return err
	}
	return tx.Commit()
}

// searchEventRowIDs returns the newest messages, at most limit, that hold
// every word and every run of Chinese, Japanese or Korean in query, in roomID
// or, when it is empty, in any room.
func searchEventRowIDs(ctx context.Context, db *sql.DB, query string, roomID id.RoomID, limit int) ([]database.EventRowID, error) {
	match, cjk := matchQuery(query)
	if match == "" {
		return nil, nil
	}
	// A query of words alone may stand in gomuks' index, or, for a word
	// written against CJK text without a space, only in crychic_search.
	cond := `rowid IN (SELECT rowid FROM crychic_search WHERE crychic_search MATCH ?)`
	args := []any{match}
	if !cjk {
		cond = `(` + cond + ` OR rowid IN (SELECT rowid FROM event_search WHERE event_search MATCH ?))`
		args = append(args, match)
	}
	q := `SELECT rowid FROM event WHERE ` + cond + `
		AND redacted_by IS NULL AND unsigned ->> 'io.element.synapse.soft_failed' IS NULL`
	if roomID != "" {
		q += ` AND room_id = ?`
		args = append(args, roomID)
	}
	q += ` ORDER BY timestamp DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []database.EventRowID
	for rows.Next() {
		var rowID database.EventRowID
		if err := rows.Scan(&rowID); err != nil {
			return nil, err
		}
		ids = append(ids, rowID)
	}
	return ids, rows.Err()
}

// searchText is what crychic_search indexes of a message body: nothing when
// it has no Chinese, Japanese or Korean, else the body with each such run
// replaced by its overlapping pairs and then its last character, so that a
// phrase of pairs finds any part of a run and a prefix any one character.
func searchText(body string) string {
	if !strings.ContainsFunc(body, isCJK) {
		return ""
	}
	var b strings.Builder
	eachRun(body, func(run string, cjk bool) {
		if !cjk {
			b.WriteString(run)
			return
		}
		b.WriteByte(' ')
		if utf8.RuneCountInString(run) > 1 {
			writePairs(&b, run)
			b.WriteByte(' ')
		}
		last, _ := utf8.DecodeLastRuneInString(run)
		b.WriteRune(last)
		b.WriteByte(' ')
	})
	return b.String()
}

// matchQuery turns what the user typed into an FTS5 query matching every
// word in it, so punctuation such as '-' or ':' stays text instead of query
// syntax, and every run of Chinese, Japanese or Korean as the phrase of its
// pairs, or a single character as a prefix. cjk reports whether it had such
// a run.
func matchQuery(query string) (match string, cjk bool) {
	var b strings.Builder
	eachRun(query, func(run string, isCJKRun bool) {
		if isCJKRun {
			cjk = true
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('"')
			if utf8.RuneCountInString(run) == 1 {
				b.WriteString(run)
				b.WriteString(`"*`)
				return
			}
			writePairs(&b, run)
			b.WriteByte('"')
			return
		}
		for _, w := range strings.FieldsFunc(run, func(r rune) bool { return !isWordRune(r) }) {
			if b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteByte('"')
			b.WriteString(w)
			b.WriteByte('"')
		}
	})
	return b.String(), cjk
}

// writePairs writes the overlapping pairs of characters of run, which has
// at least two, separated by spaces.
func writePairs(b *strings.Builder, run string) {
	prev, size := utf8.DecodeRuneInString(run)
	first := true
	for _, r := range run[size:] {
		if !first {
			b.WriteByte(' ')
		}
		first = false
		b.WriteRune(prev)
		b.WriteRune(r)
		prev = r
	}
}

// eachRun calls f with each maximal run of s that is all CJK or has none.
func eachRun(s string, f func(run string, cjk bool)) {
	start := 0
	inCJK := false
	for i, r := range s {
		if c := isCJK(r); c != inCJK {
			if i > start {
				f(s[start:i], inCJK)
			}
			start, inCJK = i, c
		}
	}
	if start < len(s) {
		f(s[start:], inCJK)
	}
}

// isCJK reports whether r belongs to a script written without spaces between
// words, or, for Korean, with particles joined to them.
func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul) ||
		r == 'ー' // the Katakana prolonged sound mark, of the Common script
}

func isWordRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r)
}
