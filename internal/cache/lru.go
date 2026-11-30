package cache

import (
	"container/list"
	"sync"
)

type lruItem struct {
	hash    string
	data    []byte
	size    int64
	element *list.Element
}

type LRUCache struct {
	capacity   int64
	size       int64
	items      map[string]*lruItem
	accessList *list.List
	mu         sync.RWMutex
}

func NewLRUCache(capacity int64) *LRUCache {
	return &LRUCache{
		capacity:   capacity,
		size:       0,
		items:      make(map[string]*lruItem),
		accessList: list.New(),
	}
}

func (lru *LRUCache) Get(hash string) ([]byte, bool) {
	lru.mu.Lock()
	defer lru.mu.Unlock()

	item, exists := lru.items[hash]
	if !exists {
		return nil, false
	}

	// Move to front (most recently used)
	lru.accessList.MoveToFront(item.element)

	return item.data, true
}

func (lru *LRUCache) Put(hash string, data []byte) {
	lru.mu.Lock()
	defer lru.mu.Unlock()

	// If item already exists, remove it first
	if item, exists := lru.items[hash]; exists {
		lru.size -= item.size
		lru.accessList.Remove(item.element)
		delete(lru.items, hash)
	}

	// Create new item
	itemSize := int64(len(data))
	item := &lruItem{
		hash: hash,
		data: data,
		size: itemSize,
	}

	// Add to front of access list
	item.element = lru.accessList.PushFront(hash)
	lru.items[hash] = item
	lru.size += itemSize

	// Evict if over capacity
	lru.evict()
}

func (lru *LRUCache) evict() {
	// Remove items from back (least recently used) until under capacity
	for lru.size > lru.capacity && lru.accessList.Len() > 0 {
		// Get least recently used item
		oldest := lru.accessList.Back()
		if oldest == nil {
			break
		}

		// Remove from list and map
		hash := oldest.Value.(string)
		item := lru.items[hash]
		lru.size -= item.size
		lru.accessList.Remove(oldest)
		delete(lru.items, hash)
	}
}

func (lru *LRUCache) Stats() (items int, bytes int64) {
	lru.mu.RLock()
	defer lru.mu.RUnlock()

	return len(lru.items), lru.size
}

// Remove deletes hash from the cache. It reports whether hash was present.
func (lru *LRUCache) Remove(hash string) bool {
	lru.mu.Lock()
	defer lru.mu.Unlock()
	item, ok := lru.items[hash]
	if !ok {
		return false
	}
	lru.size -= item.size
	lru.accessList.Remove(item.element)
	delete(lru.items, hash)
	return true
}
