// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package ui

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"maunium.net/go/mautrix/id"

	"crychic/internal/state"
)

const (
	// chatGroupWindow is the maximum time from the head message of a continuous
	// same-sender group within which subsequent messages collapse under it.
	chatGroupWindow = 2 * time.Minute

	// chatStatusGroupThreshold is the maximum number of consecutive room status
	// events rendered individually; longer runs collapse into one expandable row.
	chatStatusGroupThreshold = 3

	chatStatusKeyPrefix      = "status:"
	chatStatusGroupKeyPrefix = "status-group:"
	chatUnreadDividerKey     = "unread-divider"
	chatDayDividerKeyPrefix  = "day:"
)

// chatRowKind classifies a compiled display row in a chat timeline.
type chatRowKind uint8

const (
	chatRowMessage chatRowKind = iota
	chatRowStatus
	chatRowStatusGroup
	chatRowUnreadDivider
	chatRowDayDivider
)

// chatUnreadDivider marks where the room's unread messages began when the
// user entered it: after AfterID, or, when AfterID is outside the loaded
// window, after the last message sent at or before AfterTS.
type chatUnreadDivider struct {
	AfterID id.EventID
	AfterTS time.Time
}

// chatTimelineSource is the raw store snapshot fed into buildChatTimelineModel.
type chatTimelineSource struct {
	RoomID         id.RoomID
	FocusedSession uint64
	FocusTargetID  id.EventID
	Rev            uint64
	HasMoreOlder   bool
	HasEndFooter   bool
	Raw            []*state.Message
	UnreadDivider  chatUnreadDivider
	// Threads holds the summaries of thread roots, keyed by root event ID.
	Threads map[id.EventID]state.ThreadSummary
	// ThreadUnread holds the unread counts of threads, keyed by root event ID.
	ThreadUnread map[id.EventID]state.UnreadCounts
	// Loc is the time zone days are split in; time.Local when nil.
	Loc *time.Location
}

// chatRow is a single immutable display entry inside a chatTimelineModel.
type chatRow struct {
	Key           string
	Kind          chatRowKind
	Msg           *state.Message
	StatusItems   []*state.Message
	Compact       bool
	GroupHead     int        // row index of the group head, or -1 for status/status-group rows
	AnchorEventID id.EventID // real persistable Matrix event ID for scroll anchors
	ReadEventID   id.EventID // real persistable Matrix event ID for read-position watermarks
	ReadMsg       *state.Message
	Thread        *state.ThreadSummary // non-nil on thread roots with known replies
	ThreadUnread  state.UnreadCounts
	// Reply summarizes the replied-to message when it is in the window, so
	// its edits and redactions show without rewriting the reply.
	Reply *state.ReplyRef
}

// chatTimelineModel is the single immutable display projection shared by
// layout, virtualization, sticky avatars, scrolling, and row rendering.
type chatTimelineModel struct {
	Source           chatTimelineSource
	Rows             []chatRow
	KeyToRow         map[string]int
	EventToRow       map[id.EventID]int
	LatestReal       *state.Message
	UnreadDividerRow int // -1 when the window shows no unread divider
}

// chatRowSnapshot is an immutable value snapshot delivered to one mounted row's
// reactive signal. Copying rendered fields isolates the UI from in-place
// mutations in state.Store and enables exact O(1) per-row change detection.
type chatRowSnapshot struct {
	Key          string
	Kind         chatRowKind
	Compact      bool
	Msg          *state.Message
	StatusItems  []*state.Message
	Day          int64
	Thread       *state.ThreadSummary
	ThreadUnread state.UnreadCounts
}

// chatHeadSnapshot is the comparable sender-avatar snapshot for a mounted
// message group's sticky avatar.
type chatHeadSnapshot struct {
	HeadKey   string
	RoomID    id.RoomID
	Sender    id.UserID
	Abbr      string
	AvatarMXC id.ContentURIString
	ColorIdx  int
}

// chatGroupItem is the plain-value descriptor fed to the outer core.Each of
// mounted message groups so NSGo skips untouched groups on window updates.
type chatGroupItem struct {
	Key       string
	HasAvatar bool
}

func chatMessageKey(m *state.Message) string {
	if m == nil {
		return ""
	}
	if m.TransactionID != "" {
		return "txn:" + m.TransactionID
	}
	return string(m.EventID)
}

func isRealPersistableEvent(m *state.Message) bool {
	return m != nil && !m.IsPending && m.EventID != "" && !strings.HasPrefix(string(m.EventID), "~")
}

// canCompactChatMessage reports whether cur can visually collapse under a
// preceding same-sender group head (headSender, headTS). Replies never compact.
func canCompactChatMessage(cur *state.Message, headSender id.UserID, headTS time.Time) bool {
	if cur == nil || cur.IsStatus || cur.ReplyTo != nil || cur.Sender == "" || headSender == "" || cur.Sender != headSender {
		return false
	}
	if headTS.IsZero() || cur.Timestamp.IsZero() {
		return false
	}
	d := cur.Timestamp.Sub(headTS)
	return d >= 0 && d <= chatGroupWindow
}

// buildChatTimelineModel compiles raw Matrix messages into a single immutable
// display model with status-run collapsing, 2-minute sender compaction, and
// bidirectional real EventID lookup.
func buildChatTimelineModel(src chatTimelineSource) *chatTimelineModel {
	m := &chatTimelineModel{
		Source:           src,
		UnreadDividerRow: -1,
	}
	raw := src.Raw
	if len(raw) == 0 {
		m.KeyToRow = make(map[string]int)
		m.EventToRow = make(map[id.EventID]int)
		return m
	}

	// Track latest real message across raw events (even if the tail is inside a
	// collapsed status group).
	for i := len(raw) - 1; i >= 0; i-- {
		if raw[i] != nil {
			m.LatestReal = raw[i]
			break
		}
	}

	rows := make([]chatRow, 0, len(raw))
	keyToRow := make(map[string]int, len(raw))
	eventToRow := make(map[id.EventID]int, len(raw))
	replyTargets := loadedReplyTargets(raw)

	var headSender id.UserID
	var headTS time.Time
	headIdx := -1
	dividerAt := unreadDividerRawIndex(src)
	dayMarks := dayDividerMarks(src)
	nextDay := func() int {
		if len(dayMarks) == 0 {
			return -1
		}
		return dayMarks[0].Raw
	}

	for i := 0; i < len(raw); {
		if len(dayMarks) > 0 && dayMarks[0].Raw == i {
			day := time.Unix(dayMarks[0].Day, 0)
			dayMarks = dayMarks[1:]
			key := chatDayDividerKeyPrefix + strconv.FormatInt(day.Unix(), 10)
			keyToRow[key] = len(rows)
			rows = append(rows, chatRow{Key: key, Kind: chatRowDayDivider, GroupHead: -1})
			headSender, headTS, headIdx = "", time.Time{}, -1
		}
		if i == dividerAt && m.UnreadDividerRow < 0 {
			m.UnreadDividerRow = len(rows)
			rows = append(rows, chatRow{Key: chatUnreadDividerKey, Kind: chatRowUnreadDivider, GroupHead: -1})
			keyToRow[chatUnreadDividerKey] = m.UnreadDividerRow
			headSender, headTS, headIdx = "", time.Time{}, -1
		}
		cur := raw[i]
		if cur == nil {
			i++
			continue
		}
		if cur.IsStatus {
			headSender = ""
			headTS = time.Time{}
			headIdx = -1

			// Call lifecycle events stay individually visible so missed or active
			// calls are never buried inside a collapsed "room updates" group.
			if cur.StatusKind.IsCall() {
				rowIdx := len(rows)
				var realID id.EventID
				var readMsg *state.Message
				if isRealPersistableEvent(cur) {
					realID = cur.EventID
					readMsg = cur
				}
				key := chatMessageKey(cur)
				if key != "" {
					key = chatStatusKeyPrefix + key
				}
				row := chatRow{
					Key:           key,
					Kind:          chatRowStatus,
					Msg:           cur,
					GroupHead:     -1,
					AnchorEventID: realID,
					ReadEventID:   realID,
					ReadMsg:       readMsg,
				}
				rows = append(rows, row)
				if row.Key != "" {
					keyToRow[row.Key] = rowIdx
				}
				if cur.EventID != "" {
					eventToRow[cur.EventID] = rowIdx
				}
				i++
				continue
			}

			j := i + 1
			for j < len(raw) && j != dividerAt && j != nextDay() && raw[j] != nil && raw[j].IsStatus && !raw[j].StatusKind.IsCall() {
				j++
			}
			run := raw[i:j]

			if len(run) > chatStatusGroupThreshold {
				items := append([]*state.Message(nil), run...)
				keySuffix := string(run[0].EventID)
				if keySuffix == "" {
					keySuffix = chatMessageKey(run[0])
				}
				var anchorID id.EventID
				for _, it := range items {
					if isRealPersistableEvent(it) {
						anchorID = it.EventID
						break
					}
				}
				var readID id.EventID
				var readMsg *state.Message
				for k := len(items) - 1; k >= 0; k-- {
					if isRealPersistableEvent(items[k]) {
						readID = items[k].EventID
						readMsg = items[k]
						break
					}
				}
				rowIdx := len(rows)
				row := chatRow{
					Key:           chatStatusGroupKeyPrefix + keySuffix,
					Kind:          chatRowStatusGroup,
					StatusItems:   items,
					GroupHead:     -1,
					AnchorEventID: anchorID,
					ReadEventID:   readID,
					ReadMsg:       readMsg,
				}
				rows = append(rows, row)
				if row.Key != "" {
					keyToRow[row.Key] = rowIdx
				}
				for _, it := range items {
					if it != nil && it.EventID != "" {
						eventToRow[it.EventID] = rowIdx
					}
				}
			} else {
				for _, it := range run {
					rowIdx := len(rows)
					var realID id.EventID
					var readMsg *state.Message
					if isRealPersistableEvent(it) {
						realID = it.EventID
						readMsg = it
					}
					key := chatMessageKey(it)
					if key != "" {
						key = chatStatusKeyPrefix + key
					}
					row := chatRow{
						Key:           key,
						Kind:          chatRowStatus,
						Msg:           it,
						GroupHead:     -1,
						AnchorEventID: realID,
						ReadEventID:   realID,
						ReadMsg:       readMsg,
					}
					rows = append(rows, row)
					if row.Key != "" {
						keyToRow[row.Key] = rowIdx
					}
					if it.EventID != "" {
						eventToRow[it.EventID] = rowIdx
					}
				}
			}
			i = j
			continue
		}

		rowIdx := len(rows)
		compact := false
		groupHead := rowIdx
		if cur.Sender != "" && !cur.Timestamp.IsZero() {
			compact = canCompactChatMessage(cur, headSender, headTS)
			if compact {
				groupHead = headIdx
			} else {
				headSender = cur.Sender
				headTS = cur.Timestamp
				headIdx = rowIdx
				groupHead = rowIdx
				// An emote head that names its sender shows no header, so follow-ups start
				// their own group to keep the sender name visible.
				if emoteReplacesHeader(cur) {
					headSender = ""
				}
			}
		} else {
			headSender = ""
			headTS = time.Time{}
			headIdx = -1
		}

		var realID id.EventID
		var readMsg *state.Message
		if isRealPersistableEvent(cur) {
			realID = cur.EventID
			readMsg = cur
		}
		row := chatRow{
			Key:           chatMessageKey(cur),
			Kind:          chatRowMessage,
			Msg:           cur,
			Compact:       compact,
			GroupHead:     groupHead,
			AnchorEventID: realID,
			ReadEventID:   realID,
			ReadMsg:       readMsg,
		}
		if cur.ReplyTo != nil {
			if target := replyTargets[cur.ReplyTo.EventID]; target != nil {
				row.Reply = state.ReplyRefFromMessage(target)
			}
		}
		if sum, ok := src.Threads[cur.EventID]; ok && cur.EventID != "" {
			row.Thread = &sum
			row.ThreadUnread = src.ThreadUnread[cur.EventID]
			// The summary sits under the root, so the next message starts a new group.
			headSender, headTS, headIdx = "", time.Time{}, -1
		}
		rows = append(rows, row)
		if row.Key != "" {
			keyToRow[row.Key] = rowIdx
		}
		if cur.EventID != "" {
			eventToRow[cur.EventID] = rowIdx
		}
		i++
	}

	m.Rows = rows
	m.KeyToRow = keyToRow
	m.EventToRow = eventToRow
	return m
}

// loadedReplyTargets indexes raw by event ID when some message in it is a reply.
func loadedReplyTargets(raw []*state.Message) map[id.EventID]*state.Message {
	if !slices.ContainsFunc(raw, func(m *state.Message) bool { return m != nil && m.ReplyTo != nil }) {
		return nil
	}
	byID := make(map[id.EventID]*state.Message, len(raw))
	for _, m := range raw {
		if m != nil && m.EventID != "" {
			byID[m.EventID] = m
		}
	}
	return byID
}

// chatDayMark is where a day divider goes: before raw index Raw, for the
// local day starting at Unix seconds Day.
type chatDayMark struct {
	Raw int
	Day int64
}

// dayDividerMarks lists, in raw order, the first event of each new local day
// that has at least one user message: a day of only room updates gets no
// divider, so dividers never stand alone above status noise. The window's
// first day gets none, since nothing above it needs separating. It converts a
// timestamp to a local date only when it leaves the current day, so a window
// costs one comparison per event and one date lookup per day.
func dayDividerMarks(src chatTimelineSource) []chatDayMark {
	loc := src.Loc
	if loc == nil {
		loc = time.Local
	}
	var out []chatDayMark
	var dayStart, dayEnd time.Time
	start := -1
	seenDay, hasUser := false, false
	flush := func() {
		if start >= 0 && hasUser && seenDay {
			out = append(out, chatDayMark{Raw: start, Day: dayStart.Unix()})
		}
	}
	for i, msg := range src.Raw {
		if msg == nil || msg.Timestamp.IsZero() {
			continue
		}
		ts := msg.Timestamp
		if start < 0 || ts.Before(dayStart) || !ts.Before(dayEnd) {
			flush()
			seenDay = start >= 0
			y, mo, d := ts.In(loc).Date()
			dayStart = time.Date(y, mo, d, 0, 0, 0, 0, loc)
			dayEnd = dayStart.AddDate(0, 0, 1)
			start, hasUser = i, false
		}
		if !msg.IsStatus {
			hasUser = true
		}
	}
	flush()
	return out
}

// unreadDividerRawIndex returns the index of the first raw message below
// src's unread divider, or -1 when the divider falls outside the window or
// has nothing below it.
func unreadDividerRawIndex(src chatTimelineSource) int {
	d, raw := src.UnreadDivider, src.Raw
	after := -1
	if d.AfterID != "" {
		after = state.MessageIndexInSlice(raw, d.AfterID)
	}
	if after < 0 {
		if d.AfterTS.IsZero() {
			return -1
		}
		for i, m := range raw {
			if m != nil && !m.IsPending && !m.Timestamp.After(d.AfterTS) {
				after = i
			}
		}
		// Every loaded message is newer: the divider sits above the window
		// unless the window already starts at the beginning of the room.
		if after < 0 && src.HasMoreOlder {
			return -1
		}
	}
	if after+1 >= len(raw) {
		return -1
	}
	return after + 1
}

// Len returns the number of compiled display rows.
func (m *chatTimelineModel) Len() int {
	if m == nil {
		return 0
	}
	return len(m.Rows)
}

// IndexByKey returns the display row index for a stable row key, or -1.
func (m *chatTimelineModel) IndexByKey(key string) int {
	if m == nil || key == "" {
		return -1
	}
	if idx, ok := m.KeyToRow[key]; ok {
		return idx
	}
	return -1
}

// normalizeAnchorEventID strips any legacy persisted "status-group:" prefix so
// saved read positions from older builds still resolve to real Matrix events.
func normalizeAnchorEventID(evID id.EventID) id.EventID {
	s := string(evID)
	if strings.HasPrefix(s, chatStatusGroupKeyPrefix) {
		return id.EventID(strings.TrimPrefix(s, chatStatusGroupKeyPrefix))
	}
	if strings.HasPrefix(s, chatStatusKeyPrefix) {
		return id.EventID(strings.TrimPrefix(s, chatStatusKeyPrefix))
	}
	return evID
}

// IndexByEventID returns the display row index containing eventID (including
// events collapsed inside a status group and legacy "status-group:" IDs), or -1.
func (m *chatTimelineModel) IndexByEventID(eventID id.EventID) int {
	if m == nil || eventID == "" {
		return -1
	}
	if idx, ok := m.EventToRow[eventID]; ok {
		return idx
	}
	if norm := normalizeAnchorEventID(eventID); norm != eventID {
		if idx, ok := m.EventToRow[norm]; ok {
			return idx
		}
	}
	return -1
}

func cloneMessageSnapshot(src *state.Message) *state.Message {
	if src == nil {
		return nil
	}
	cp := *src
	if src.ReplyTo != nil {
		rcp := *src.ReplyTo
		cp.ReplyTo = &rcp
	}
	if len(src.Reactions) > 0 {
		cp.Reactions = slices.Clone(src.Reactions)
	} else {
		cp.Reactions = nil
	}
	if len(src.Receipts) > 0 {
		cp.Receipts = slices.Clone(src.Receipts)
	} else {
		cp.Receipts = nil
	}
	return &cp
}

func snapshotChatRow(r chatRow) chatRowSnapshot {
	snap := chatRowSnapshot{
		Key:     r.Key,
		Kind:    r.Kind,
		Compact: r.Compact,
		Day:     dayDividerUnix(r),
	}
	if r.Thread != nil {
		sum := *r.Thread
		snap.Thread = &sum
		snap.ThreadUnread = r.ThreadUnread
	}
	if r.Msg != nil {
		snap.Msg = cloneMessageSnapshot(r.Msg)
		if r.Reply != nil {
			reply := *r.Reply
			snap.Msg.ReplyTo = &reply
		}
	}
	if len(r.StatusItems) > 0 {
		snap.StatusItems = make([]*state.Message, len(r.StatusItems))
		for i, it := range r.StatusItems {
			snap.StatusItems[i] = cloneMessageSnapshot(it)
		}
	}
	return snap
}

func snapshotChatHead(r chatRow) chatHeadSnapshot {
	h := chatHeadSnapshot{HeadKey: r.Key}
	if m := r.Msg; m != nil {
		h.RoomID = m.RoomID
		h.Sender = m.Sender
		h.Abbr = m.SenderAbbr
		h.AvatarMXC = m.SenderAvatarMXC
		h.ColorIdx = m.SenderColorIdx
	} else {
		h.Abbr = "?"
	}
	return h
}

func messageSnapshotsEqual(a, b *state.Message) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	if a.EventID != b.EventID ||
		a.RowID != b.RowID ||
		a.TimelineRowID != b.TimelineRowID ||
		a.TransactionID != b.TransactionID ||
		a.RoomID != b.RoomID ||
		a.Sender != b.Sender ||
		a.SenderName != b.SenderName ||
		a.SenderAbbr != b.SenderAbbr ||
		a.SenderAvatarMXC != b.SenderAvatarMXC ||
		a.SenderColorIdx != b.SenderColorIdx ||
		!a.Timestamp.Equal(b.Timestamp) ||
		a.SenderDeviceInsecure != b.SenderDeviceInsecure ||
		a.Body != b.Body ||
		a.FormattedBody != b.FormattedBody ||
		a.MsgType != b.MsgType ||
		a.MediaMXC != b.MediaMXC ||
		a.MediaMime != b.MediaMime ||
		a.MediaFilename != b.MediaFilename ||
		a.MediaWidth != b.MediaWidth ||
		a.MediaHeight != b.MediaHeight ||
		a.MediaSize != b.MediaSize ||
		a.MediaFile != b.MediaFile ||
		a.MediaThumbMXC != b.MediaThumbMXC ||
		a.MediaThumbFile != b.MediaThumbFile ||
		a.MediaThumbMime != b.MediaThumbMime ||
		a.MediaDuration != b.MediaDuration ||
		a.IsSticker != b.IsSticker ||
		a.IsEdited != b.IsEdited ||
		!a.EditedAt.Equal(b.EditedAt) ||
		a.IsRedacted != b.IsRedacted ||
		a.RedactedBySender != b.RedactedBySender ||
		a.RedactedByName != b.RedactedByName ||
		a.RedactedReason != b.RedactedReason ||
		a.IsPending != b.IsPending ||
		a.SendError != b.SendError ||
		a.DecryptionError != b.DecryptionError ||
		a.IsStatus != b.IsStatus ||
		a.StatusKind != b.StatusKind ||
		a.StatusTarget != b.StatusTarget ||
		a.StatusTargetName != b.StatusTargetName ||
		a.StatusValue != b.StatusValue ||
		a.StatusPrevValue != b.StatusPrevValue ||
		a.StatusReason != b.StatusReason {
		return false
	}
	if (a.Forward == nil) != (b.Forward == nil) || (a.Forward != nil && *a.Forward != *b.Forward) {
		return false
	}
	if (a.ReplyTo == nil) != (b.ReplyTo == nil) {
		return false
	}
	if a.ReplyTo != nil && *a.ReplyTo != *b.ReplyTo {
		return false
	}
	if !slices.Equal(a.Reactions, b.Reactions) {
		return false
	}
	if !slices.Equal(a.Receipts, b.Receipts) {
		return false
	}
	return true
}

func chatRowSnapshotEqual(a, b chatRowSnapshot) bool {
	if a.Key != b.Key || a.Kind != b.Kind || a.Compact != b.Compact || a.Day != b.Day {
		return false
	}
	if (a.Thread == nil) != (b.Thread == nil) || (a.Thread != nil && *a.Thread != *b.Thread) || a.ThreadUnread != b.ThreadUnread {
		return false
	}
	if !messageSnapshotsEqual(a.Msg, b.Msg) {
		return false
	}
	if len(a.StatusItems) != len(b.StatusItems) {
		return false
	}
	for i := range a.StatusItems {
		if !messageSnapshotsEqual(a.StatusItems[i], b.StatusItems[i]) {
			return false
		}
	}
	return true
}

// dayDividerUnix is a day divider row's local midnight in Unix seconds, read
// from its key so ordinary rows carry no extra field; 0 for other rows.
func dayDividerUnix(r chatRow) int64 {
	if r.Kind != chatRowDayDivider {
		return 0
	}
	v, _ := strconv.ParseInt(strings.TrimPrefix(r.Key, chatDayDividerKeyPrefix), 10, 64)
	return v
}
