// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"errors"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

// unreadByThreadQuery counts the unread events of a room per thread, "main"
// for the main timeline. hicli's own counts ignore thread_id, so one thread's
// receipt would clear every other thread.
//
// An unthreaded receipt marks everything before it read, except that hicli
// also files the user's own messages as unthreaded receipts, overwriting the
// previous one; one on a thread event therefore only counts for that thread,
// and the user's own messages each read their own thread or main timeline.
// A thread the user never read or wrote in counts as read up to the main
// timeline's read position.
// Like hicli, a room without any receipt or message of the user has nothing
// unread.
const unreadByThreadQuery = `
	WITH own AS (
		SELECT th, MAX(upto) AS upto FROM (
			SELECT CASE
					WHEN rc.thread_id <> '' THEN rc.thread_id
					WHEN e.relation_type = 'm.thread' THEN e.relates_to
					ELSE ''
				END AS th,
				t.rowid AS upto
			FROM receipt rc
			JOIN event e ON e.room_id = rc.room_id AND e.event_id = rc.event_id
			JOIN timeline t ON t.event_rowid = e.rowid
			WHERE rc.room_id = ?1 AND rc.user_id = ?2 AND rc.receipt_type IN ('m.read', 'm.read.private')
			UNION ALL
			SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END,
				t.rowid
			FROM timeline t JOIN event e ON e.rowid = t.event_rowid
			WHERE t.room_id = ?1 AND e.sender = ?2 AND e.state_key IS NULL
				AND COALESCE(e.relation_type, '') IN ('', 'm.thread')
		)
		GROUP BY th
	),
	base AS (
		SELECT (SELECT upto FROM own WHERE th = '') AS all_upto,
			(SELECT upto FROM own WHERE th = 'main') AS main_upto,
			-- No unread event precedes the lowest read position, unless a
			-- thread falls back to the start of the room.
			CASE WHEN EXISTS (SELECT 1 FROM own WHERE th IN ('', 'main'))
				THEN (SELECT MIN(upto) FROM own) ELSE 0 END AS floor
	),
	pending AS (
		SELECT CASE WHEN e.relation_type = 'm.thread' THEN e.relates_to ELSE 'main' END AS th,
			t.rowid AS pos, e.unread_type AS ut
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ?1 AND t.rowid > (SELECT floor FROM base)
			AND e.unread_type > 0 AND e.redacted_by IS NULL
	)
	SELECT p.th,
		SUM((p.ut & 1) <> 0), SUM((p.ut & 2) <> 0), SUM((p.ut & 4) <> 0)
	FROM pending p
	CROSS JOIN base b
	LEFT JOIN own o ON o.th = p.th
	WHERE EXISTS (SELECT 1 FROM own)
		AND p.pos > MAX(COALESCE(b.all_upto, 0), COALESCE(o.upto, b.main_upto, 0))
	GROUP BY p.th`

// queryUnreadByThread returns roomID's unread counts per thread root, with
// the main timeline's under event.ReadReceiptThreadMain.
func queryUnreadByThread(ctx context.Context, db *sql.DB, roomID id.RoomID, self id.UserID) (map[string]state.UnreadCounts, error) {
	if db == nil || self == "" {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, unreadByThreadQuery, roomID, self)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make(map[string]state.UnreadCounts)
	for rows.Next() {
		var th string
		var c state.UnreadCounts
		if err := rows.Scan(&th, &c.Messages, &c.Notifications, &c.Highlights); err != nil {
			return nil, err
		}
		out[th] = c
	}
	return out, rows.Err()
}

// refreshUnreadCounts recomputes the unread counts of rooms from the local
// database: each room's badge counts its main timeline and all its threads.
func (s *Service) refreshUnreadCounts(ctx context.Context, rooms []id.RoomID) {
	if s.sqlDB == nil || len(rooms) == 0 {
		return
	}
	self := s.selfUserID()
	type result struct {
		room    id.RoomID
		total   state.UnreadCounts
		main    int
		threads map[id.EventID]state.UnreadCounts
	}
	results := make([]result, 0, len(rooms))
	for _, roomID := range rooms {
		byThread, err := queryUnreadByThread(ctx, s.sqlDB, roomID, self)
		if err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to count unread messages")
			continue
		}
		res := result{room: roomID, threads: make(map[id.EventID]state.UnreadCounts)}
		for th, c := range byThread {
			res.total = res.total.Add(c)
			if th == string(event.ReadReceiptThreadMain) {
				res.main = c.Messages
			} else {
				res.threads[id.EventID(th)] = c
			}
		}
		results = append(results, res)
	}
	s.store.WithLock(func(st *state.Store) {
		for _, res := range results {
			if r := st.Rooms[res.room]; r != nil {
				r.UnreadMessages = res.total.Messages
				r.UnreadNotifs = res.total.Notifications
				r.UnreadHighlights = res.total.Highlights
				r.UnreadMainMessages = res.main
			}
			st.SetThreadUnreadLocked(res.room, res.threads)
		}
		st.RebuildSpacesLocked()
	})
}

// threadedReceipts reports whether the server takes receipts with a
// thread_id (Matrix v1.4).
func (s *Service) threadedReceipts() bool {
	return s.client != nil && s.client.Client != nil && s.client.Client.SpecVersions != nil &&
		s.client.Client.SpecVersions.ContainsGreaterOrEqual(mautrix.SpecV14)
}

type receiptKey struct {
	room   id.RoomID
	thread string
	typ    event.ReceiptType
}

// sendReceipt sends the user's read receipt for eventID in threadID ("" for
// an unthreaded receipt) in the background. Re-entering a read room would
// otherwise resend the same receipt every time, so a repeat is skipped.
func (s *Service) sendReceipt(ctx context.Context, roomID id.RoomID, eventID id.EventID, threadID string) {
	if s == nil || roomID == "" || eventID == "" || s.client == nil || !s.client.IsLoggedIn() {
		return
	}
	key := receiptKey{roomID, threadID, s.readReceiptType()}
	s.mu.Lock()
	if s.sentReceipts[key] == eventID {
		s.mu.Unlock()
		return
	}
	s.sentReceipts[key] = eventID
	s.mu.Unlock()
	go func() {
		if err := s.client.MarkRead(ctx, roomID, eventID, key.typ, threadID); err != nil {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to send read receipt")
			s.mu.Lock()
			if s.sentReceipts[key] == eventID {
				delete(s.sentReceipts, key)
			}
			s.mu.Unlock()
		}
	}()
}

// MarkThreadRead sends a read receipt for eventID in the thread at root.
// Servers without threaded receipts would take it as reading the whole room,
// so none is sent to them.
func (s *Service) MarkThreadRead(ctx context.Context, roomID id.RoomID, root, eventID id.EventID) {
	if root == "" || !s.threadedReceipts() {
		return
	}
	s.sendReceipt(ctx, roomID, eventID, string(root))
}

// markRoomFullyRead sends an unthreaded receipt for the newest event of
// roomID, which reads its main timeline and every thread.
func (s *Service) markRoomFullyRead(ctx context.Context, roomID id.RoomID) {
	if s.sqlDB == nil {
		return
	}
	var evtID string
	err := s.sqlDB.QueryRowContext(ctx, `SELECT e.event_id
		FROM timeline t JOIN event e ON e.rowid = t.event_rowid
		WHERE t.room_id = ? AND e.event_id NOT LIKE '~%'
		ORDER BY t.rowid DESC LIMIT 1`, roomID).Scan(&evtID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			s.log.Warn().Err(err).Stringer("room_id", roomID).Msg("Failed to find the newest event")
		}
		return
	}
	s.sendReceipt(ctx, roomID, id.EventID(evtID), "")
}
