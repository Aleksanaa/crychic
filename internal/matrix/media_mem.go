// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

// memPool is one strictly bounded LRU of media in memory. Callers hold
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

func (p *memPool) reset() {
	p.cache.clear()
}

// memGetLocked looks key up in L1.
func (m *MediaManager) memGetLocked(key string) *MediaImage {
	return m.mem.get(key)
}

func (m *MediaManager) storeMem(key string, mi *MediaImage) {
	size := mi.memBytes()
	if size <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.failed, key)
	m.mem.put(key, mi, size)
}

// SetMemoryLimits bounds L1 to maxItems entries and maxBytes bytes,
// dropping the least recently used entries over them.
func (m *MediaManager) SetMemoryLimits(maxItems int, maxBytes int64) {
	if m == nil || maxItems <= 0 || maxBytes <= 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mem.cache.setLimits(maxItems, maxBytes)
}
