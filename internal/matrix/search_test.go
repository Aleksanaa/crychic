// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/liustack/sqlite"
	"go.mau.fi/gomuks/pkg/hicli/database"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/util/jsontime"
	"maunium.net/go/mautrix/id"
)

func TestSearchText(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"hello world", ""},
		{"北京大学", " 北京 京大 大学 学 "},
		{"用NSGo写", " 用 NSGo 写 "},
		{"好的，明天见", " 好的 的 ， 明天 天见 见 "},
		{"トフォリゲート", " トフ フォ ォリ リゲ ゲー ート ト "},
		{"서울에서 만나요", " 서울 울에 에서 서   만나 나요 요 "},
	} {
		if got := searchText(tc.body); got != tc.want {
			t.Errorf("searchText(%q) = %q, want %q", tc.body, got, tc.want)
		}
	}
}

func TestMatchQuery(t *testing.T) {
	for _, tc := range []struct {
		query, match string
		cjk          bool
	}{
		{"foo-bar", `"foo" "bar"`, false},
		{"@alice:example.org", `"alice" "example" "org"`, false},
		{`"hi" OR`, `"hi" "OR"`, false},
		{" -:* ", "", false},
		{"京大", `"京大"`, true},
		{"北京大", `"北京 京大"`, true},
		{"学", `"学"*`, true},
		{"用NSGo", `"用"* "NSGo"`, true},
		{"北京 release", `"北京" "release"`, true},
	} {
		match, cjk := matchQuery(tc.query)
		if match != tc.match || cjk != tc.cjk {
			t.Errorf("matchQuery(%q) = %q, %v, want %q, %v", tc.query, match, cjk, tc.match, tc.cjk)
		}
	}
}

// openSearchDB opens a gomuks database at its latest schema, as openClient
// does, with one room.
func openSearchDB(t *testing.T) (*sql.DB, *database.Database) {
	t.Helper()
	ctx := context.Background()
	sqlDB, err := sqlite.Open("file:"+t.TempDir()+"/matrix.db?_pragma=foreign_keys(ON)", searchTextFunction())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	rawDB, err := dbutil.NewWithDB(sqlDB, "sqlite3")
	if err != nil {
		t.Fatal(err)
	}
	db := database.New(rawDB)
	if err := db.Upgrade(ctx); err != nil {
		t.Fatal(err)
	}
	for _, room := range []id.RoomID{"!a:example.org", "!b:example.org"} {
		if _, err := sqlDB.Exec(`INSERT INTO room (room_id) VALUES (?)`, room); err != nil {
			t.Fatal(err)
		}
	}
	return sqlDB, db
}

func storeMessage(t *testing.T, db *database.Database, room id.RoomID, n int, body string) database.EventRowID {
	t.Helper()
	content, _ := json.Marshal(map[string]string{"msgtype": "m.text", "body": body})
	evt := &database.Event{
		RoomID:    room,
		ID:        id.EventID(fmt.Sprintf("$%d:example.org", n)),
		Sender:    "@alice:example.org",
		Type:      "m.room.message",
		Timestamp: jsontime.UM(time.UnixMilli(int64(n) * 1000)),
		Content:   content,
		Unsigned:  json.RawMessage("{}"),
	}
	rowID, err := db.Event.Upsert(context.Background(), evt)
	if err != nil {
		t.Fatal(err)
	}
	return rowID
}

func TestSearchIndex(t *testing.T) {
	ctx := context.Background()
	sqlDB, db := openSearchDB(t)

	// Messages stored before the index exists are filled in when it is built.
	beijing := storeMessage(t, db, "!a:example.org", 1, "我们明天去北京大学吃饭")
	english := storeMessage(t, db, "!a:example.org", 2, "plain english release notes")
	if _, err := sqlDB.Exec(`DROP TABLE crychic_search_version`); err == nil {
		t.Fatal("the index exists before ensureSearchIndex")
	}
	if err := ensureSearchIndex(ctx, sqlDB); err != nil {
		t.Fatal(err)
	}
	if err := ensureSearchIndex(ctx, sqlDB); err != nil {
		t.Fatalf("second ensureSearchIndex: %v", err)
	}
	glued := storeMessage(t, db, "!b:example.org", 3, "用NSGo写的客户端")
	later := storeMessage(t, db, "!a:example.org", 4, "北京见")

	search := func(query string, room id.RoomID) []database.EventRowID {
		t.Helper()
		ids, err := searchEventRowIDs(ctx, sqlDB, query, room, 50)
		if err != nil {
			t.Fatalf("search %q: %v", query, err)
		}
		return ids
	}
	for _, tc := range []struct {
		query string
		room  id.RoomID
		want  []database.EventRowID
	}{
		{"北京", "", []database.EventRowID{later, beijing}},
		{"北京", "!b:example.org", nil},
		{"京大", "", []database.EventRowID{beijing}},
		{"饭", "", []database.EventRowID{beijing}},
		{"去北京大学", "", []database.EventRowID{beijing}},
		{"北京大学 食堂", "", nil},
		{"nsgo", "", []database.EventRowID{glued}},
		{"客户端 nsgo", "", []database.EventRowID{glued}},
		{"releases", "", []database.EventRowID{english}},
		{"foo-bar", "", nil},
	} {
		if got := search(tc.query, tc.room); !slices.Equal(got, tc.want) {
			t.Errorf("search %q in %q = %v, want %v", tc.query, tc.room, got, tc.want)
		}
	}

	if _, err := sqlDB.Exec(`DELETE FROM event WHERE rowid = ?`, later); err != nil {
		t.Fatal(err)
	}
	if got := search("北京", ""); !slices.Equal(got, []database.EventRowID{beijing}) {
		t.Errorf("after deleting, search 北京 = %v, want [%d]", got, beijing)
	}

	// A lost trigger, as when gomuks rebuilds the event table, rebuilds the index.
	if _, err := sqlDB.Exec(`DROP TRIGGER crychic_search_insert`); err != nil {
		t.Fatal(err)
	}
	if err := ensureSearchIndex(ctx, sqlDB); err != nil {
		t.Fatal(err)
	}
	if got := search("北京", ""); !slices.Equal(got, []database.EventRowID{beijing}) {
		t.Errorf("after rebuilding, search 北京 = %v, want [%d]", got, beijing)
	}
}

func TestSearchFTSTokenizerMatchesGomuks(t *testing.T) {
	// crychic_search tokenizes words as gomuks' event_search does, so a word
	// query means the same in both.
	sqlDB, _ := openSearchDB(t)
	var gomuks, ours string
	q := `SELECT sql FROM sqlite_master WHERE name = ?`
	if err := sqlDB.QueryRow(q, "event_search").Scan(&gomuks); err != nil {
		t.Fatal(err)
	}
	if err := ensureSearchIndex(context.Background(), sqlDB); err != nil {
		t.Fatal(err)
	}
	if err := sqlDB.QueryRow(q, "crychic_search").Scan(&ours); err != nil {
		t.Fatal(err)
	}
	const tokenize = "tokenize='porter unicode61 remove_diacritics 2'"
	for name, s := range map[string]string{"event_search": gomuks, "crychic_search": ours} {
		if !strings.Contains(s, tokenize) {
			t.Errorf("%s is %s, want %s", name, s, tokenize)
		}
	}
}
