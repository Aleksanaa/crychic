// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "container/list"

// smallMemEntryBytes is the largest bitmap the small L1 pool holds: a
// 160px sticker thumbnail. Avatars, emoji and stickers live there, so a few
// 720px timeline pictures (2 MB each) cannot evict hundreds of them.
const smallMemEntryBytes = 160 * 160 * 4

type memEntry struct {
	key   string
	media *MediaImage
	bytes int64
}

// memPool is one strictly bounded LRU of decoded media. Callers hold
// MediaManager.mu.
type memPool struct {
	lru      *list.List
	items    map[string]*list.Element
	bytes    int64
	maxItems int
	maxBytes int64
}

func newMemPool(maxItems int, maxBytes int64) memPool {
	return memPool{lru: list.New(), items: make(map[string]*list.Element), maxItems: maxItems, maxBytes: maxBytes}
}

// get returns the entry under key and promotes it.
func (p *memPool) get(key string) *MediaImage {
	el, ok := p.items[key]
	if !ok {
		return nil
	}
	p.lru.MoveToFront(el)
	return el.Value.(*memEntry).media
}

func (p *memPool) put(key string, mi *MediaImage, size int64) {
	if el, ok := p.items[key]; ok {
		entry := el.Value.(*memEntry)
		p.bytes += size - entry.bytes
		entry.media, entry.bytes = mi, size
		p.lru.MoveToFront(el)
	} else {
		p.items[key] = p.lru.PushFront(&memEntry{key: key, media: mi, bytes: size})
		p.bytes += size
	}
	for (p.lru.Len() > p.maxItems || p.bytes > p.maxBytes) && p.lru.Len() > 1 {
		p.remove(p.lru.Back().Value.(*memEntry).key)
	}
}

func (p *memPool) remove(key string) {
	if el, ok := p.items[key]; ok {
		p.bytes -= el.Value.(*memEntry).bytes
		p.lru.Remove(el)
		delete(p.items, key)
	}
}

func (p *memPool) reset() {
	p.lru.Init()
	clear(p.items)
	p.bytes = 0
}

// memGetLocked looks key up in both pools.
func (m *MediaManager) memGetLocked(key string) *MediaImage {
	if mi := m.smallMem.get(key); mi != nil {
		return mi
	}
	return m.largeMem.get(key)
}

func (m *MediaManager) storeMem(key string, mi *MediaImage) {
	size := mi.memBytes()
	if size <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failed, key)
	// A key moves pools when a re-decode changes its size.
	if size <= smallMemEntryBytes {
		m.largeMem.remove(key)
		m.smallMem.put(key, mi, size)
	} else {
		m.smallMem.remove(key)
		m.largeMem.put(key, mi, size)
	}
}
