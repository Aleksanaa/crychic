// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

// smallMemEntryBytes is the largest bitmap the small L1 pool holds: a
// 160px sticker thumbnail. Avatars, emoji and stickers live there, so a few
// 720px timeline pictures (2 MB each) cannot evict hundreds of them.
const smallMemEntryBytes = 160 * 160 * 4

// memPool is one strictly bounded LRU of decoded media. Callers hold
// MediaManager.mu.
type memPool struct {
	cache *lruCache[string, *MediaImage]
}

func newMemPool(maxItems int, maxBytes int64) memPool {
	return memPool{cache: newBytesLRUCache[string, *MediaImage](maxItems, maxBytes)}
}

// get returns the entry under key and promotes it.
func (p *memPool) get(key string) *MediaImage {
	mi, _ := p.cache.get(key)
	return mi
}

func (p *memPool) put(key string, mi *MediaImage, size int64) {
	p.cache.put(key, mi, size)
}

func (p *memPool) remove(key string) {
	p.cache.remove(key)
}

func (p *memPool) reset() {
	p.cache.clear()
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
