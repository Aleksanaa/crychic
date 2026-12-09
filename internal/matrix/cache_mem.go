// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"container/list"

	"maunium.net/go/mautrix/id"

	"go.mau.fi/gomuks/pkg/hicli/database"

	"crychic/internal/state"
)

const (
	maxCachedEvents         = 2048
	maxLoadedRoomsInMemory  = 16
	maxInactiveTimelineMsgs = 30
	maxActiveTimelineMsgs   = 600
)

// trimTimelineHeadLocked drops roomID's oldest messages beyond limit. The
// dropped ones become older history the room can load again.
func trimTimelineHeadLocked(st *state.Store, roomID id.RoomID, limit int) {
	tl := st.Timelines[roomID]
	if len(tl) <= limit {
		return
	}
	trimmed := make([]*state.Message, limit)
	copy(trimmed, tl[len(tl)-limit:])
	st.Timelines[roomID] = trimmed
	st.TimelineRev[roomID]++
	if r := st.Rooms[roomID]; r != nil {
		r.HistoryStart = state.HistoryMore
	}
}

type eventLRUEntry struct {
	rowID   database.EventRowID
	eventID id.EventID
	ev      *database.Event
}

// eventLRU is a bounded O(1) LRU cache for recent database.Event lookups
// indexed by both RowID and EventID. Callers must hold Service.mu.
type eventLRU struct {
	cap       int
	order     *list.List
	items     map[database.EventRowID]*list.Element
	byEventID map[id.EventID]*list.Element
}

func newEventLRU(capacity int) *eventLRU {
	return &eventLRU{
		cap:       capacity,
		order:     list.New(),
		items:     make(map[database.EventRowID]*list.Element),
		byEventID: make(map[id.EventID]*list.Element),
	}
}

func (c *eventLRU) Put(rowID database.EventRowID, ev *database.Event) {
	if ev == nil || rowID == 0 {
		return
	}
	if el, ok := c.items[rowID]; ok {
		entry := el.Value.(*eventLRUEntry)
		if entry.eventID != "" && entry.eventID != ev.ID {
			delete(c.byEventID, entry.eventID)
		}
		entry.ev = ev
		entry.eventID = ev.ID
		if ev.ID != "" {
			c.byEventID[ev.ID] = el
		}
		c.order.MoveToFront(el)
		return
	}
	entry := &eventLRUEntry{rowID: rowID, eventID: ev.ID, ev: ev}
	el := c.order.PushFront(entry)
	c.items[rowID] = el
	if ev.ID != "" {
		c.byEventID[ev.ID] = el
	}
	for c.order.Len() > c.cap {
		tail := c.order.Back()
		if tail == nil {
			break
		}
		evicted := tail.Value.(*eventLRUEntry)
		c.order.Remove(tail)
		delete(c.items, evicted.rowID)
		if evicted.eventID != "" && c.byEventID[evicted.eventID] == tail {
			delete(c.byEventID, evicted.eventID)
		}
	}
}

func (c *eventLRU) Get(rowID database.EventRowID) *database.Event {
	if el, ok := c.items[rowID]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*eventLRUEntry).ev
	}
	return nil
}

func (c *eventLRU) GetByID(eventID id.EventID) *database.Event {
	if eventID == "" {
		return nil
	}
	if el, ok := c.byEventID[eventID]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*eventLRUEntry).ev
	}
	return nil
}

func (c *eventLRU) Clear() {
	c.order.Init()
	clear(c.items)
	clear(c.byEventID)
}

// roomLRU tracks recently hydrated rooms so inactive rooms can be evicted
// from RAM while keeping the active room pinned. Callers must hold Service.mu.
type roomLRU struct {
	cap   int
	order *list.List
	items map[id.RoomID]*list.Element
}

func newRoomLRU(capacity int) *roomLRU {
	return &roomLRU{
		cap:   capacity,
		order: list.New(),
		items: make(map[id.RoomID]*list.Element),
	}
}

// Touch marks roomID as most recently used and returns any rooms that should be
// evicted to stay within capacity (never evicting pinned).
func (r *roomLRU) Touch(roomID, pinned id.RoomID) []id.RoomID {
	if roomID == "" {
		return nil
	}
	if el, ok := r.items[roomID]; ok {
		r.order.MoveToFront(el)
	} else {
		el := r.order.PushFront(roomID)
		r.items[roomID] = el
	}
	var evicted []id.RoomID
	for r.order.Len() > r.cap {
		var victim *list.Element
		for el := r.order.Back(); el != nil; el = el.Prev() {
			rid := el.Value.(id.RoomID)
			if rid != pinned && rid != roomID {
				victim = el
				break
			}
		}
		if victim == nil {
			break
		}
		rid := victim.Value.(id.RoomID)
		r.order.Remove(victim)
		delete(r.items, rid)
		evicted = append(evicted, rid)
	}
	return evicted
}

func (r *roomLRU) Remove(roomID id.RoomID) {
	if el, ok := r.items[roomID]; ok {
		r.order.Remove(el)
		delete(r.items, roomID)
	}
}

func (r *roomLRU) Clear() {
	r.order.Init()
	clear(r.items)
}
