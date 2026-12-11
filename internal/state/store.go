// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package state

import (
	"cmp"
	"hash/fnv"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"maunium.net/go/mautrix/id"
)

const (
	SpaceIDHome id.RoomID = "__crychic_home__"
	SpaceIDDMs  id.RoomID = "__crychic_dms__"
)

// Store holds all client UI state guarded by an RWMutex for thread-safe
// background sync ingestion and lock-minimal UI reads.
type Store struct {
	mu sync.RWMutex

	Account      AccountState
	Verification Verification

	Spaces           []Space
	SpaceEdges       map[id.RoomID][]id.RoomID
	SpaceHierarchy   map[id.RoomID][]SpaceChildRoom
	Rooms            map[id.RoomID]*Room
	Invites          map[id.RoomID]Invite
	Timelines        map[id.RoomID][]*Message
	TimelineRev      map[id.RoomID]uint64
	FocusedTimelines map[id.RoomID]*FocusedTimeline
	focusedSeq       uint64
	ThreadTimelines  map[id.RoomID]*ThreadTimeline
	threadSeq        uint64
	Members          map[id.RoomID][]Member
	MembersRev       map[id.RoomID]uint64
	Typing           map[id.RoomID][]string
	Presence         map[id.UserID]PresenceState
	StatusMessages   map[id.UserID]string

	// Per-room persisted last read position
	ReadPositions map[id.RoomID]ReadPosition

	// Per-room latest read receipt per user (single source of truth; each user
	// can appear on at most one message in a room's main timeline).
	ReadReceipts map[id.RoomID]map[id.UserID]Receipt

	// Per-room pinned messages (most recently pinned first).
	PinnedMessages map[id.RoomID][]PinnedMessage

	// Per-room thread summaries keyed by thread root.
	Threads    map[id.RoomID]map[id.EventID]ThreadSummary
	ThreadsRev map[id.RoomID]uint64
	// Per-room unread counts of threads with unread replies, keyed by root.
	ThreadUnread map[id.RoomID]map[id.EventID]UnreadCounts

	// HomeHidesSpaceRooms leaves rooms listed in a joined space out of Home.
	HomeHidesSpaceRooms bool
}

// NewStore creates an initialized empty state store.
func NewStore() *Store {
	s := &Store{
		SpaceEdges:       make(map[id.RoomID][]id.RoomID),
		SpaceHierarchy:   make(map[id.RoomID][]SpaceChildRoom),
		Rooms:            make(map[id.RoomID]*Room),
		Invites:          make(map[id.RoomID]Invite),
		Timelines:        make(map[id.RoomID][]*Message),
		TimelineRev:      make(map[id.RoomID]uint64),
		FocusedTimelines: make(map[id.RoomID]*FocusedTimeline),
		ThreadTimelines:  make(map[id.RoomID]*ThreadTimeline),
		Members:          make(map[id.RoomID][]Member),
		MembersRev:       make(map[id.RoomID]uint64),
		Typing:           make(map[id.RoomID][]string),
		Presence:         make(map[id.UserID]PresenceState),
		StatusMessages:   make(map[id.UserID]string),
		ReadPositions:    make(map[id.RoomID]ReadPosition),
		ReadReceipts:     make(map[id.RoomID]map[id.UserID]Receipt),
		PinnedMessages:   make(map[id.RoomID][]PinnedMessage),
		Threads:          make(map[id.RoomID]map[id.EventID]ThreadSummary),
		ThreadsRev:       make(map[id.RoomID]uint64),
		ThreadUnread:     make(map[id.RoomID]map[id.EventID]UnreadCounts),
	}
	s.RebuildSpacesLocked()
	return s
}

// ColorIndexFor computes a deterministic palette index for any ID/name.
func ColorIndexFor(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() % 10)
}

// AbbrFor extracts a clean 1-2 rune abbreviation for avatars.
func AbbrFor(name string) string {
	s := strings.TrimSpace(name)
	s = strings.TrimLeft(s, "#@!«「『\"' ")
	if s == "" {
		return "?"
	}
	r, _ := utf8.DecodeRuneInString(s)
	if r == utf8.RuneError {
		return "?"
	}
	return strings.ToUpper(string(r))
}

// WithLock executes fn while holding the write lock.
func (s *Store) WithLock(fn func(st *Store)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(s)
}

// WithRLock executes fn while holding the read lock.
func (s *Store) WithRLock(fn func(st *Store)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	fn(s)
}

// Clear resets all Matrix data (e.g. on logout or ClearState sync).
func (s *Store) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Rooms = make(map[id.RoomID]*Room)
	s.Invites = make(map[id.RoomID]Invite)
	s.Timelines = make(map[id.RoomID][]*Message)
	s.TimelineRev = make(map[id.RoomID]uint64)
	s.FocusedTimelines = make(map[id.RoomID]*FocusedTimeline)
	s.ThreadTimelines = make(map[id.RoomID]*ThreadTimeline)
	s.Members = make(map[id.RoomID][]Member)
	s.MembersRev = make(map[id.RoomID]uint64)
	s.Typing = make(map[id.RoomID][]string)
	s.Presence = make(map[id.UserID]PresenceState)
	s.StatusMessages = make(map[id.UserID]string)
	s.SpaceEdges = make(map[id.RoomID][]id.RoomID)
	s.SpaceHierarchy = make(map[id.RoomID][]SpaceChildRoom)
	s.ReadPositions = make(map[id.RoomID]ReadPosition)
	s.ReadReceipts = make(map[id.RoomID]map[id.UserID]Receipt)
	s.PinnedMessages = make(map[id.RoomID][]PinnedMessage)
	s.Threads = make(map[id.RoomID]map[id.EventID]ThreadSummary)
	s.ThreadsRev = make(map[id.RoomID]uint64)
	s.ThreadUnread = make(map[id.RoomID]map[id.EventID]UnreadCounts)
	s.RebuildSpacesLocked()
}

// RebuildSpaces recomputes the far-left Space Rail entries from Rooms and SpaceEdges.
func (s *Store) RebuildSpaces() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.RebuildSpacesLocked()
}

// SetHomeHidesSpaceRooms sets whether Home leaves out rooms listed in a joined space.
func (s *Store) SetHomeHidesSpaceRooms(hide bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.HomeHidesSpaceRooms = hide
	s.RebuildSpacesLocked()
}

// RebuildSpacesLocked recomputes Space Rail entries while the caller holds s.mu.
func (s *Store) RebuildSpacesLocked() {
	var spaces []Space

	homeUnread := false
	dmUnread := false
	inAnySpace := s.roomsInAnySpaceLocked()

	for _, r := range s.Rooms {
		if r.IsSpace || !r.IsUnread() {
			continue
		}
		if s.inHomeLocked(r, inAnySpace) {
			homeUnread = true
		}
		if isDMsRoom(r) {
			dmUnread = true
		}
	}

	for _, inv := range s.Invites {
		if inv.IsSpace {
			continue
		}
		homeUnread = true
		if inv.IsDirect {
			dmUnread = true
		}
	}

	spaces = append(spaces,
		Space{ID: SpaceIDHome, Kind: SpaceHome, HasUnread: homeUnread},
		Space{ID: SpaceIDDMs, Kind: SpaceDMs, HasUnread: dmUnread},
	)

	for _, sp := range s.topLevelSpacesLocked() {
		unread := false
		for cid := range s.spaceRoomsLocked(sp.ID) {
			if cr, ok := s.Rooms[cid]; ok && cr.IsUnread() {
				unread = true
				break
			}
		}
		spaces = append(spaces, Space{
			ID:         sp.ID,
			Kind:       SpaceMatrix,
			Name:       sp.Name,
			Abbr:       sp.Abbr,
			AvatarMXC:  sp.AvatarMXC,
			HasUnread:  unread,
			ColorIndex: sp.ColorIndex,
		})
	}

	s.Spaces = spaces
}

// inHomeLocked reports whether the non-space room r is listed in Home.
func (s *Store) inHomeLocked(r *Room, inAnySpace map[id.RoomID]struct{}) bool {
	if !s.HomeHidesSpaceRooms {
		return true
	}
	_, inSpace := inAnySpace[r.ID]
	return !inSpace
}

// isDMsRoom reports whether r is listed under Direct Messages.
func isDMsRoom(r *Room) bool {
	return r.DMUserID != "" && !r.IsServerNotice
}

// joinedSpaceLocked reports whether roomID is a space the user has joined.
func (s *Store) joinedSpaceLocked(roomID id.RoomID) bool {
	r, ok := s.Rooms[roomID]
	return ok && r.IsSpace
}

// roomsInAnySpaceLocked returns the IDs listed as children of any joined space.
func (s *Store) roomsInAnySpaceLocked() map[id.RoomID]struct{} {
	in := make(map[id.RoomID]struct{})
	for spaceID, children := range s.SpaceEdges {
		if !s.joinedSpaceLocked(spaceID) {
			continue
		}
		for _, cid := range children {
			in[cid] = struct{}{}
		}
	}
	return in
}

// topLevelSpacesLocked returns the joined spaces that no other joined space
// lists as a child, sorted by name. A space reachable only through a cycle of
// sub-spaces is also returned, so every joined space stays reachable.
func (s *Store) topLevelSpacesLocked() []*Room {
	var spaces []*Room
	for _, r := range s.Rooms {
		if r.IsSpace {
			spaces = append(spaces, r)
		}
	}
	sortSpacesByName(spaces)

	hasParent := make(map[id.RoomID]struct{})
	for spaceID, children := range s.SpaceEdges {
		if !s.joinedSpaceLocked(spaceID) {
			continue
		}
		for _, cid := range children {
			if cid != spaceID && s.joinedSpaceLocked(cid) {
				hasParent[cid] = struct{}{}
			}
		}
	}

	roots := make(map[id.RoomID]struct{})
	reached := make(map[id.RoomID]struct{})
	addRoot := func(sp *Room) {
		roots[sp.ID] = struct{}{}
		reached[sp.ID] = struct{}{}
		stack := []id.RoomID{sp.ID}
		for len(stack) > 0 {
			cur := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			for _, cid := range s.SpaceEdges[cur] {
				if _, seen := reached[cid]; !seen && s.joinedSpaceLocked(cid) {
					reached[cid] = struct{}{}
					stack = append(stack, cid)
				}
			}
		}
	}
	for _, sp := range spaces {
		if _, ok := hasParent[sp.ID]; !ok {
			addRoot(sp)
		}
	}
	for _, sp := range spaces {
		if _, ok := reached[sp.ID]; !ok {
			addRoot(sp)
		}
	}
	return slices.DeleteFunc(spaces, func(sp *Room) bool {
		_, ok := roots[sp.ID]
		return !ok
	})
}

func sortSpacesByName(spaces []*Room) {
	slices.SortFunc(spaces, func(a, b *Room) int {
		if c := cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

// spaceRoomsLocked returns the IDs of the non-space children of spaceID and of
// all its joined sub-spaces, however deeply nested. Spaces in skip are not
// descended into, which keeps an ancestor out when sub-spaces form a cycle.
func (s *Store) spaceRoomsLocked(spaceID id.RoomID, skip ...id.RoomID) map[id.RoomID]struct{} {
	rooms := make(map[id.RoomID]struct{})
	visited := map[id.RoomID]struct{}{spaceID: {}}
	for _, sid := range skip {
		visited[sid] = struct{}{}
	}
	stack := []id.RoomID{spaceID}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		for _, cid := range s.SpaceEdges[cur] {
			if !s.joinedSpaceLocked(cid) {
				rooms[cid] = struct{}{}
				continue
			}
			if _, seen := visited[cid]; !seen {
				visited[cid] = struct{}{}
				stack = append(stack, cid)
			}
		}
	}
	return rooms
}

// RoomGroups holds the rooms under the selected rail entry, split the way the
// room sidebar lists them. Every list is sorted by latest activity.
type RoomGroups struct {
	ServerNotices []*Room
	Favourites    []*Room
	// Rooms holds the rooms that are neither favourite nor low priority. In a
	// Matrix space it holds only the rooms the space lists directly.
	Rooms []*Room
	// SubSpaces holds the selected space's non-empty first-level sub-spaces.
	SubSpaces []SubSpaceGroup
	// UnjoinedRooms holds rooms from the selected space's hierarchy that the
	// user has neither joined nor been invited to.
	UnjoinedRooms   []SpaceChildRoom
	HierarchyLoaded bool
	LowPriority     []*Room
}

// SubSpaceGroup holds the rooms of a first-level sub-space, including those of
// its own sub-spaces, that are neither favourite nor low priority.
type SubSpaceGroup struct {
	Space Room
	Rooms []*Room
}

// RoomGroupsForSpace returns the rooms under spaceID grouped for the room
// sidebar. A room listed in several groups appears in each.
func (s *Store) RoomGroupsForSpace(spaceID id.RoomID, filter RoomFilter, order RoomOrder) RoomGroups {
	s.mu.RLock()
	defer s.mu.RUnlock()

	selected := spaceID
	if selected == "" {
		selected = SpaceIDHome
	}
	favourites, rooms := s.roomsForSpaceLocked(selected, filter, order)
	var g RoomGroups
	for _, r := range favourites {
		if r.IsServerNotice {
			g.ServerNotices = append(g.ServerNotices, r)
		} else {
			g.Favourites = append(g.Favourites, r)
		}
	}
	var regular []*Room
	for _, r := range rooms {
		if r.IsServerNotice {
			g.ServerNotices = append(g.ServerNotices, r)
		} else if r.IsLowPriority {
			g.LowPriority = append(g.LowPriority, r)
		} else {
			regular = append(regular, r)
		}
	}
	if len(g.ServerNotices) > 1 {
		slices.SortFunc(g.ServerNotices, order.compare)
	}
	if selected == SpaceIDHome || selected == SpaceIDDMs {
		g.Rooms = regular
		return g
	}

	direct := make(map[id.RoomID]struct{})
	var subSpaces []*Room
	for _, cid := range s.SpaceEdges[selected] {
		if !s.joinedSpaceLocked(cid) {
			direct[cid] = struct{}{}
		} else if cid != selected {
			subSpaces = append(subSpaces, s.Rooms[cid])
		}
	}
	sortSpacesByName(subSpaces)

	for _, r := range regular {
		if _, ok := direct[r.ID]; ok {
			g.Rooms = append(g.Rooms, r)
		}
	}
	for _, sp := range subSpaces {
		in := s.spaceRoomsLocked(sp.ID, selected)
		group := SubSpaceGroup{Space: *sp}
		for _, r := range regular {
			if _, ok := in[r.ID]; ok {
				group.Rooms = append(group.Rooms, r)
			}
		}
		if len(group.Rooms) > 0 {
			g.SubSpaces = append(g.SubSpaces, group)
		}
	}
	if !filter.narrowsToActivity() {
		list, loaded := s.SpaceHierarchy[selected]
		g.HierarchyLoaded = loaded
		for _, ch := range list {
			if _, joined := s.Rooms[ch.ID]; joined {
				continue
			}
			if _, invited := s.Invites[ch.ID]; invited {
				continue
			}
			g.UnjoinedRooms = append(g.UnjoinedRooms, ch)
		}
		if order == RoomOrderName {
			slices.SortFunc(g.UnjoinedRooms, func(a, b SpaceChildRoom) int {
				return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
			})
		}
	}
	return g
}

// FindSpaceChildRoom looks up a cached space hierarchy room by room ID or
// canonical alias.
func (s *Store) FindSpaceChildRoom(target string) (SpaceChildRoom, bool) {
	if target == "" {
		return SpaceChildRoom{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, list := range s.SpaceHierarchy {
		for _, ch := range list {
			if string(ch.ID) == target || (ch.CanonicalAlias != "" && string(ch.CanonicalAlias) == target) {
				return ch, true
			}
		}
	}
	return SpaceChildRoom{}, false
}

// RoomsForSpace returns favourites and regular rooms under spaceID sorted by
// latest activity. In a Matrix space it includes the rooms of all its sub-spaces.
func (s *Store) RoomsForSpace(spaceID id.RoomID) (favourites []*Room, rooms []*Room) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if spaceID == "" {
		spaceID = SpaceIDHome
	}
	return s.roomsForSpaceLocked(spaceID, RoomFilter{}, RoomOrderActivity)
}

// RoomKind tells direct chats from group rooms.
type RoomKind uint8

const (
	RoomKindAll RoomKind = iota
	RoomKindDirect
	RoomKindGroup
)

func (k RoomKind) matches(direct bool) bool {
	switch k {
	case RoomKindDirect:
		return direct
	case RoomKindGroup:
		return !direct
	}
	return true
}

// RoomFilter narrows the rooms listed in the room sidebar. Kind applies in
// Home only.
type RoomFilter struct {
	UnreadOnly   bool
	MentionsOnly bool
	HideMuted    bool
	Kind         RoomKind
}

// narrowsToActivity reports whether only rooms with something new are kept,
// which leaves out rooms the user has not joined.
func (f RoomFilter) narrowsToActivity() bool {
	return f.UnreadOnly || f.MentionsOnly
}

func (f RoomFilter) keeps(r *Room, spaceID id.RoomID) bool {
	switch {
	case f.UnreadOnly && !r.IsUnread():
		return false
	case f.MentionsOnly && r.UnreadHighlights == 0:
		return false
	case f.HideMuted && r.NotifyLevel == RoomNotifyMute:
		return false
	case spaceID == SpaceIDHome && !f.Kind.matches(isDMsRoom(r)):
		return false
	}
	return true
}

func (s *Store) roomsForSpaceLocked(spaceID id.RoomID, filter RoomFilter, order RoomOrder) (favourites []*Room, rooms []*Room) {
	inAnySpace := s.roomsInAnySpaceLocked()

	var allowed map[id.RoomID]struct{}
	if spaceID != SpaceIDHome && spaceID != SpaceIDDMs {
		allowed = s.spaceRoomsLocked(spaceID)
	}

	for _, r := range s.Rooms {
		if r.IsSpace {
			continue
		}
		if !filter.keeps(r, spaceID) {
			continue
		}
		switch spaceID {
		case SpaceIDHome:
			if !s.inHomeLocked(r, inAnySpace) {
				continue
			}
		case SpaceIDDMs:
			if !isDMsRoom(r) {
				continue
			}
		default:
			if _, ok := allowed[r.ID]; !ok {
				continue
			}
		}
		cp := *r
		if cp.IsFavourite {
			favourites = append(favourites, &cp)
		} else {
			rooms = append(rooms, &cp)
		}
	}

	slices.SortFunc(favourites, order.compare)
	slices.SortFunc(rooms, order.compare)
	return favourites, rooms
}

// RoomOrder is the order of rooms within each room sidebar section.
type RoomOrder int

const (
	// RoomOrderActivity puts the latest activity first.
	RoomOrderActivity RoomOrder = iota
	// RoomOrderUnreadFirst puts unread rooms first, each part by latest activity.
	RoomOrderUnreadFirst
	// RoomOrderName sorts by name, ignoring case.
	RoomOrderName
)

func (o RoomOrder) compare(a, b *Room) int {
	switch o {
	case RoomOrderUnreadFirst:
		if c := compareUnreadFirst(a, b); c != 0 {
			return c
		}
	case RoomOrderName:
		return cmp.Or(compareRoomNames(a, b), compareRoomsByActivity(a, b))
	}
	return compareRoomsByActivity(a, b)
}

func compareUnreadFirst(a, b *Room) int {
	switch au, bu := a.IsUnread(), b.IsUnread(); {
	case au && !bu:
		return -1
	case bu && !au:
		return 1
	}
	return 0
}

func compareRoomNames(a, b *Room) int {
	return cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
}

func compareRoomsByActivity(a, b *Room) int {
	return cmp.Or(b.SortingTimestamp.Compare(a.SortingTimestamp), compareRoomNames(a, b), cmp.Compare(a.ID, b.ID))
}

// InvitesForSpace returns the pending room invites listed under spaceID,
// newest first. An invite does not say which space the room belongs to, so
// Home lists every room invite and Direct Messages the direct chat ones.
// Space invites are left out.
func (s *Store) InvitesForSpace(spaceID id.RoomID, kind RoomKind) []Invite {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if spaceID == "" {
		spaceID = SpaceIDHome
	}
	var out []Invite
	for _, inv := range s.Invites {
		if inv.IsSpace {
			continue
		}
		switch spaceID {
		case SpaceIDHome:
			if !kind.matches(inv.IsDirect) {
				continue
			}
		case SpaceIDDMs:
			if !inv.IsDirect {
				continue
			}
		default:
			continue
		}
		out = append(out, inv)
	}
	slices.SortFunc(out, func(a, b Invite) int {
		if c := b.ReceivedAt.Compare(a.ReceivedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.RoomID, b.RoomID)
	})
	return out
}

// SpaceInvites returns pending space invites, newest first.
func (s *Store) SpaceInvites() []Invite {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var out []Invite
	for _, inv := range s.Invites {
		if inv.IsSpace {
			out = append(out, inv)
		}
	}
	slices.SortFunc(out, func(a, b Invite) int {
		if c := b.ReceivedAt.Compare(a.ReceivedAt); c != 0 {
			return c
		}
		return cmp.Compare(a.RoomID, b.RoomID)
	})
	return out
}

// UpsertMessageLocked inserts or updates a message in a room's main timeline, keeping chronological order
// and preserving already-resolved sender profiles, receipts, and reactions so refreshes never flash uncached state.
func (s *Store) UpsertMessageLocked(roomID id.RoomID, msg *Message) {
	if tt := s.ThreadTimelines[roomID]; tt != nil && (msg.ThreadRoot == tt.RootID || (msg.ThreadRoot == "" && msg.EventID == tt.RootID)) {
		s.UpsertThreadMessageLocked(roomID, msg)
	}
	// Thread events live in their thread, never in the main timeline.
	if msg.ThreadRoot != "" {
		return
	}
	s.Timelines[roomID] = upsertSorted(s.Timelines[roomID], msg, compareTimelineMessages)
	s.TimelineRev[roomID]++
}

// upsertSorted replaces the message in list with msg's event or transaction
// ID, preserving already-resolved fields, or inserts msg in cmp order.
func upsertSorted(list []*Message, msg *Message, cmpFn func(a, b *Message) int) []*Message {
	for i, existing := range list {
		if (msg.EventID != "" && existing.EventID == msg.EventID) ||
			(msg.TransactionID != "" && existing.TransactionID == msg.TransactionID) {
			// Preserve already-resolved sender profile if incoming event doesn't have one yet.
			if (msg.SenderName == "" || msg.SenderName == string(msg.Sender)) &&
				existing.SenderName != "" && existing.SenderName != string(existing.Sender) {
				msg.SenderName = existing.SenderName
				msg.SenderAbbr = existing.SenderAbbr
			}
			if msg.SenderAvatarMXC == "" && existing.SenderAvatarMXC != "" {
				msg.SenderAvatarMXC = existing.SenderAvatarMXC
			}
			// Preserve resolved reply preview if the incoming update isn't resolved yet.
			if msg.ReplyTo != nil && !msg.ReplyTo.Resolved &&
				existing.ReplyTo != nil && existing.ReplyTo.Resolved &&
				existing.ReplyTo.EventID == msg.ReplyTo.EventID {
				msg.ReplyTo = existing.ReplyTo
			}
			// Preserve receipts and reactions if the incoming update doesn't carry them.
			if len(msg.Receipts) == 0 && len(existing.Receipts) > 0 {
				msg.Receipts = existing.Receipts
			}
			if len(msg.Reactions) == 0 && len(existing.Reactions) > 0 {
				msg.Reactions = existing.Reactions
			}
			list[i] = msg
			return list
		}
	}
	list = append(list, msg)
	slices.SortFunc(list, cmpFn)
	return list
}

// detachedCopy copies m with its own reaction and receipt slices, so a thread
// root shown in two timelines changes, and bumps the revision of, each.
func detachedCopy(m *Message) *Message {
	cp := *m
	cp.Reactions = slices.Clone(m.Reactions)
	cp.Receipts = slices.Clone(m.Receipts)
	if m.ReplyTo != nil {
		reply := *m.ReplyTo
		cp.ReplyTo = &reply
	}
	return &cp
}

func compareTimelineMessages(a, b *Message) int {
	if a.TimelineRowID != 0 && b.TimelineRowID != 0 && a.TimelineRowID != b.TimelineRowID {
		return cmp.Compare(a.TimelineRowID, b.TimelineRowID)
	}
	return compareThreadMessages(a, b)
}

// compareThreadMessages orders by timestamp alone, since thread replies
// fetched from the server have no timeline row to order them by.
func compareThreadMessages(a, b *Message) int {
	if c := a.Timestamp.Compare(b.Timestamp); c != 0 {
		return c
	}
	return cmp.Compare(string(a.EventID), string(b.EventID))
}

// OpenThreadLocked installs an empty thread timeline for rootID in roomID
// with a fresh session ID, seeded with the root when it is loaded.
func (s *Store) OpenThreadLocked(roomID id.RoomID, rootID id.EventID) *ThreadTimeline {
	s.threadSeq++
	tt := &ThreadTimeline{Session: s.threadSeq, RootID: rootID, Rev: 1}
	if idx := s.MessageIndexLocked(roomID, rootID); idx >= 0 {
		tt.Messages = []*Message{detachedCopy(s.Timelines[roomID][idx])}
	} else if ft := s.FocusedTimelines[roomID]; ft != nil {
		if idx := MessageIndexInSlice(ft.Messages, rootID); idx >= 0 {
			tt.Messages = []*Message{detachedCopy(ft.Messages[idx])}
		}
	}
	s.ThreadTimelines[roomID] = tt
	return tt
}

// UpsertThreadMessageLocked inserts or updates msg in roomID's open thread
// only, for replies and roots fetched outside the main timeline.
func (s *Store) UpsertThreadMessageLocked(roomID id.RoomID, msg *Message) {
	tt := s.ThreadTimelines[roomID]
	if tt == nil {
		return
	}
	tt.Messages = upsertSorted(tt.Messages, detachedCopy(msg), compareThreadMessages)
	tt.Rev++
}

// CloseThreadLocked drops roomID's open thread, returning true if one was open.
func (s *Store) CloseThreadLocked(roomID id.RoomID) bool {
	if _, ok := s.ThreadTimelines[roomID]; !ok {
		return false
	}
	delete(s.ThreadTimelines, roomID)
	return true
}

// SetThreadSummariesLocked replaces the summaries of roots in roomID with
// sums; roots missing from sums have no known replies and are removed.
func (s *Store) SetThreadSummariesLocked(roomID id.RoomID, roots []id.EventID, sums map[id.EventID]ThreadSummary) bool {
	byRoot := s.Threads[roomID]
	changed := false
	for _, root := range roots {
		next, ok := sums[root]
		prev, had := byRoot[root]
		switch {
		case ok && (!had || prev != next):
			if byRoot == nil {
				byRoot = make(map[id.EventID]ThreadSummary)
				s.Threads[roomID] = byRoot
			}
			byRoot[root] = next
			changed = true
		case !ok && had:
			delete(byRoot, root)
			changed = true
		}
	}
	if changed {
		s.ThreadsRev[roomID]++
	}
	return changed
}

// SetThreadUnreadLocked replaces the unread counts of roomID's threads.
func (s *Store) SetThreadUnreadLocked(roomID id.RoomID, counts map[id.EventID]UnreadCounts) {
	if maps.Equal(s.ThreadUnread[roomID], counts) {
		return
	}
	if len(counts) == 0 {
		delete(s.ThreadUnread, roomID)
	} else {
		s.ThreadUnread[roomID] = counts
	}
	s.ThreadsRev[roomID]++
}

// DropThreadsLocked forgets every thread summary of roomID.
func (s *Store) DropThreadsLocked(roomID id.RoomID) {
	if _, ok := s.Threads[roomID]; !ok {
		return
	}
	delete(s.Threads, roomID)
	s.ThreadsRev[roomID]++
}

// MessageIndexInSlice returns the index of eventID in msgs, or -1 if absent.
func MessageIndexInSlice(msgs []*Message, eventID id.EventID) int {
	if eventID == "" {
		return -1
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i] != nil && msgs[i].EventID == eventID {
			return i
		}
	}
	return -1
}

// MessageIndexLocked returns the timeline index of eventID in roomID, or -1 if not loaded.
func (s *Store) MessageIndexLocked(roomID id.RoomID, eventID id.EventID) int {
	return MessageIndexInSlice(s.Timelines[roomID], eventID)
}

// SetFocusedTimelineLocked installs ft as the active detached timeline for roomID
// with a fresh monotonic session ID.
func (s *Store) SetFocusedTimelineLocked(roomID id.RoomID, ft *FocusedTimeline) uint64 {
	if roomID == "" || ft == nil {
		return 0
	}
	if s.FocusedTimelines == nil {
		s.FocusedTimelines = make(map[id.RoomID]*FocusedTimeline)
	}
	s.focusedSeq++
	ft.Session = s.focusedSeq
	if ft.Rev == 0 {
		ft.Rev = 1
	}
	s.FocusedTimelines[roomID] = ft
	return ft.Session
}

// ClearFocusedTimelineLocked exits focused mode for roomID, returning true if one was active.
func (s *Store) ClearFocusedTimelineLocked(roomID id.RoomID) bool {
	if s.FocusedTimelines == nil {
		return false
	}
	if _, ok := s.FocusedTimelines[roomID]; !ok {
		return false
	}
	delete(s.FocusedTimelines, roomID)
	return true
}

// ActiveTimelineLocked returns the room's focused timeline when active, else its live timeline.
func (s *Store) ActiveTimelineLocked(roomID id.RoomID) []*Message {
	if ft := s.FocusedTimelines[roomID]; ft != nil {
		return ft.Messages
	}
	return s.Timelines[roomID]
}

// ForEachRoomTimelineLocked runs fn on roomID's live timeline and, if present,
// its focused and thread timelines, bumping the revision of whichever slice changed.
func (s *Store) ForEachRoomTimelineLocked(roomID id.RoomID, fn func([]*Message) bool) bool {
	anyChanged := false
	if tl := s.Timelines[roomID]; len(tl) > 0 && fn(tl) {
		s.TimelineRev[roomID]++
		anyChanged = true
	}
	if ft := s.FocusedTimelines[roomID]; ft != nil && len(ft.Messages) > 0 && fn(ft.Messages) {
		ft.Rev++
		anyChanged = true
	}
	if tt := s.ThreadTimelines[roomID]; tt != nil && len(tt.Messages) > 0 && fn(tt.Messages) {
		tt.Rev++
		anyChanged = true
	}
	return anyChanged
}

// PreserveResolvedMessageFields copies already-resolved sender profile, reply,
// receipt, and reaction fields from existing onto incoming when missing.
func PreserveResolvedMessageFields(existing, incoming *Message) {
	if existing == nil || incoming == nil {
		return
	}
	if (incoming.SenderName == "" || incoming.SenderName == string(incoming.Sender)) &&
		existing.SenderName != "" && existing.SenderName != string(existing.Sender) {
		incoming.SenderName = existing.SenderName
		incoming.SenderAbbr = existing.SenderAbbr
	}
	if incoming.SenderAvatarMXC == "" && existing.SenderAvatarMXC != "" {
		incoming.SenderAvatarMXC = existing.SenderAvatarMXC
	}
	if incoming.ReplyTo != nil && !incoming.ReplyTo.Resolved &&
		existing.ReplyTo != nil && existing.ReplyTo.Resolved &&
		existing.ReplyTo.EventID == incoming.ReplyTo.EventID {
		incoming.ReplyTo = existing.ReplyTo
	}
	if len(incoming.Receipts) == 0 && len(existing.Receipts) > 0 {
		incoming.Receipts = existing.Receipts
	}
	if len(incoming.Reactions) == 0 && len(existing.Reactions) > 0 {
		incoming.Reactions = existing.Reactions
	}
}

// UnreadCountAfterReadLocked returns the number of newer messages after the room's
// saved last read position, along with the timeline index of the effective last read
// message (-1 if older than the loaded timeline window). Own messages and pending
// local echoes are never counted as unread.
func (s *Store) UnreadCountAfterReadLocked(roomID id.RoomID) (count int, lastReadIdx int) {
	tl := s.Timelines[roomID]
	if len(tl) == 0 {
		return 0, -1
	}

	selfID := s.Account.UserID
	countAfter := func(idx int) (int, int) {
		effectiveIdx := idx
		for i := idx + 1; i < len(tl); i++ {
			m := tl[i]
			if m == nil {
				continue
			}
			if selfID != "" && m.Sender == selfID {
				effectiveIdx = i
			}
		}
		unread := 0
		for i := effectiveIdx + 1; i < len(tl); i++ {
			m := tl[i]
			if m == nil || m.IsPending {
				continue
			}
			unread++
		}
		return unread, effectiveIdx
	}

	if pos := s.ReadPositions[roomID]; pos.EventID != "" {
		if idx := s.MessageIndexLocked(roomID, pos.EventID); idx >= 0 {
			return countAfter(idx)
		}
		// Saved event is outside the currently loaded timeline window; fall back to timestamp.
		if !pos.Timestamp.IsZero() {
			lastIdx := -1
			for i, m := range tl {
				if m == nil || m.IsPending {
					continue
				}
				if !m.Timestamp.After(pos.Timestamp) {
					lastIdx = i
				}
			}
			unread, effectiveIdx := countAfter(lastIdx)
			if r, ok := s.Rooms[roomID]; ok && effectiveIdx == lastIdx && r.UnreadMainMessages > unread {
				unread = r.UnreadMainMessages
			}
			return unread, effectiveIdx
		}
	}

	// No position that can be placed in the window: trust the server count.
	if r, ok := s.Rooms[roomID]; ok && r.UnreadMainMessages > 0 {
		idx := len(tl) - 1 - r.UnreadMainMessages
		if idx < -1 {
			idx = -1
		}
		return r.UnreadMainMessages, idx
	}
	return 0, len(tl) - 1
}

// UnreadSummaryLocked returns the unread count after the room's effective last
// read message along with that message's EventID (empty if older than the
// currently loaded timeline window).
func (s *Store) UnreadSummaryLocked(roomID id.RoomID) (count int, lastReadEventID id.EventID) {
	count, idx := s.UnreadCountAfterReadLocked(roomID)
	tl := s.Timelines[roomID]
	if idx >= 0 && idx < len(tl) && tl[idx] != nil {
		return count, tl[idx].EventID
	}
	return count, ""
}

// AdvanceReadPositionLocked monotonically moves the room's last read position forward
// to msg. It ignores pending local echoes and never moves backward when scrolling up.
func (s *Store) AdvanceReadPositionLocked(roomID id.RoomID, msg *Message) bool {
	if roomID == "" || msg == nil || msg.EventID == "" || msg.IsPending || strings.HasPrefix(string(msg.EventID), "~") {
		return false
	}
	cur, ok := s.ReadPositions[roomID]
	if ok && cur.EventID != "" {
		if cur.EventID == msg.EventID {
			return false
		}
		curIdx := s.MessageIndexLocked(roomID, cur.EventID)
		msgIdx := s.MessageIndexLocked(roomID, msg.EventID)
		if curIdx >= 0 && msgIdx >= 0 {
			if msgIdx <= curIdx {
				return false
			}
		} else if !cur.Timestamp.IsZero() && !msg.Timestamp.IsZero() && !msg.Timestamp.After(cur.Timestamp) {
			return false
		}
	}
	cur.EventID = msg.EventID
	cur.Timestamp = msg.Timestamp
	s.ReadPositions[roomID] = cur
	return true
}

// AdoptReadMarkerLocked moves the room's read position forward to a read
// marker another client set (m.fully_read), with ts as the marker event's
// timestamp (zero when unknown). A marker that cannot be ordered against the
// local position is ignored. Advancing drops the scroll anchor, because the
// user has read past it elsewhere.
func (s *Store) AdoptReadMarkerLocked(roomID id.RoomID, eventID id.EventID, ts time.Time) bool {
	if roomID == "" || eventID == "" {
		return false
	}
	cur := s.ReadPositions[roomID]
	if cur.EventID != "" {
		if cur.EventID == eventID {
			return false
		}
		curIdx := s.MessageIndexLocked(roomID, cur.EventID)
		markIdx := s.MessageIndexLocked(roomID, eventID)
		switch {
		case curIdx >= 0 && markIdx >= 0:
			if markIdx <= curIdx {
				return false
			}
		case !cur.Timestamp.IsZero() && !ts.IsZero():
			if !ts.After(cur.Timestamp) {
				return false
			}
		default:
			return false
		}
	}
	s.ReadPositions[roomID] = ReadPosition{EventID: eventID, Timestamp: ts}
	return true
}

// SetScrollAnchorLocked updates the room's saved top-visible viewport anchor
// (empty anchorID means at bottom). Pending local echoes are ignored.
// Returns true if the stored anchor changed meaningfully.
func (s *Store) SetScrollAnchorLocked(roomID id.RoomID, anchorID id.EventID, offset float32) bool {
	if roomID == "" {
		return false
	}
	if anchorID != "" && strings.HasPrefix(string(anchorID), "~") {
		return false
	}
	if anchorID == "" {
		offset = 0
	}
	cur := s.ReadPositions[roomID]
	diff := cur.ScrollAnchorOffset - offset
	if diff < 0 {
		diff = -diff
	}
	if cur.ScrollAnchorID == anchorID && diff < 1.0 {
		return false
	}
	cur.ScrollAnchorID = anchorID
	cur.ScrollAnchorOffset = offset
	s.ReadPositions[roomID] = cur
	return true
}

// ApplyReceiptsLocked updates each user's single latest read receipt in roomID
// and projects the room's receipt map onto its timeline messages.
func (s *Store) ApplyReceiptsLocked(roomID id.RoomID, incoming []Receipt) {
	if roomID == "" || len(incoming) == 0 {
		return
	}
	if s.ReadReceipts == nil {
		s.ReadReceipts = make(map[id.RoomID]map[id.UserID]Receipt)
	}
	roomMap := s.ReadReceipts[roomID]
	if roomMap == nil {
		roomMap = make(map[id.UserID]Receipt)
		s.ReadReceipts[roomID] = roomMap
	}

	timeline := s.Timelines[roomID]
	eventIdx := make(map[id.EventID]int, len(timeline))
	for i, msg := range timeline {
		if msg != nil && msg.EventID != "" {
			eventIdx[msg.EventID] = i
		}
	}

	for _, rc := range incoming {
		if rc.UserID == "" || rc.EventID == "" {
			continue
		}
		if s.Account.UserID != "" && rc.UserID == s.Account.UserID {
			continue
		}
		if prev, exists := roomMap[rc.UserID]; exists {
			if rc.EventID == prev.EventID {
				if rc.Timestamp.IsZero() {
					rc.Timestamp = prev.Timestamp
				}
				roomMap[rc.UserID] = rc
				continue
			}
			newIdx, newInTL := eventIdx[rc.EventID]
			prevIdx, prevInTL := eventIdx[prev.EventID]
			switch {
			case newInTL && prevInTL:
				if newIdx <= prevIdx {
					continue
				}
			case newInTL && !prevInTL:
				if !rc.Timestamp.IsZero() && !prev.Timestamp.IsZero() && rc.Timestamp.Before(prev.Timestamp) {
					continue
				}
			default:
				if rc.Timestamp.IsZero() || prev.Timestamp.IsZero() || !rc.Timestamp.After(prev.Timestamp) {
					continue
				}
			}
		}
		roomMap[rc.UserID] = rc
	}

	s.SyncTimelineReceiptsLocked(roomID)
}

// SyncTimelineReceiptsLocked projects ReadReceipts[roomID] onto Timelines[roomID]
// so each user appears on at most one message (their latest read event).
func (s *Store) SyncTimelineReceiptsLocked(roomID id.RoomID) {
	timeline := s.Timelines[roomID]
	if len(timeline) == 0 {
		return
	}
	roomMap := s.ReadReceipts[roomID]
	byEvent := make(map[id.EventID][]Receipt, len(roomMap))
	for _, rc := range roomMap {
		if rc.EventID == "" || rc.UserID == "" {
			continue
		}
		if s.Account.UserID != "" && rc.UserID == s.Account.UserID {
			continue
		}
		byEvent[rc.EventID] = append(byEvent[rc.EventID], rc)
	}
	for evtID, list := range byEvent {
		if len(list) > 1 {
			slices.SortFunc(list, func(a, b Receipt) int {
				return cmp.Compare(string(a.UserID), string(b.UserID))
			})
			byEvent[evtID] = list
		}
	}

	changed := false
	for _, msg := range timeline {
		if msg == nil {
			continue
		}
		next := byEvent[msg.EventID]
		if !slices.Equal(msg.Receipts, next) {
			msg.Receipts = next
			changed = true
		}
	}
	if changed {
		s.TimelineRev[roomID]++
	}
}
