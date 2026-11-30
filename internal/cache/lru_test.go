package cache

import (
	"sync"
	"testing"
)

func TestLRUCache_PutAndGet(t *testing.T) {
	cache := NewLRUCache(1024)

	// Test putting and getting a value
	data := []byte("test data")
	cache.Put("hash1", data)

	result, ok := cache.Get("hash1")
	if !ok {
		t.Fatal("Expected to find hash1 in cache")
	}

	if string(result) != string(data) {
		t.Errorf("Expected %q, got %q", string(data), string(result))
	}

	// Test getting non-existent key
	_, ok = cache.Get("nonexistent")
	if ok {
		t.Error("Expected to not find nonexistent key")
	}
}

func TestLRUCache_Eviction(t *testing.T) {
	// Create cache with 100 bytes capacity
	cache := NewLRUCache(100)

	// Add items totaling more than capacity
	cache.Put("hash1", make([]byte, 40)) // 40 bytes
	cache.Put("hash2", make([]byte, 40)) // 40 bytes
	cache.Put("hash3", make([]byte, 40)) // 40 bytes - should trigger eviction

	// hash1 should be evicted (least recently used)
	_, ok := cache.Get("hash1")
	if ok {
		t.Error("hash1 should have been evicted")
	}

	// hash2 and hash3 should still be in cache
	_, ok = cache.Get("hash2")
	if !ok {
		t.Error("hash2 should still be in cache")
	}

	_, ok = cache.Get("hash3")
	if !ok {
		t.Error("hash3 should still be in cache")
	}
}

func TestLRUCache_LRUOrdering(t *testing.T) {
	// Create cache with 100 bytes capacity
	cache := NewLRUCache(100)

	// Add three items
	cache.Put("hash1", make([]byte, 30))
	cache.Put("hash2", make([]byte, 30))
	cache.Put("hash3", make([]byte, 30))

	// Access hash1 to make it recently used
	cache.Get("hash1")

	// Add another item that triggers eviction
	cache.Put("hash4", make([]byte, 30))

	// hash2 should be evicted (least recently used)
	_, ok := cache.Get("hash2")
	if ok {
		t.Error("hash2 should have been evicted")
	}

	// hash1, hash3, and hash4 should still be in cache
	_, ok = cache.Get("hash1")
	if !ok {
		t.Error("hash1 should still be in cache")
	}

	_, ok = cache.Get("hash3")
	if !ok {
		t.Error("hash3 should still be in cache")
	}

	_, ok = cache.Get("hash4")
	if !ok {
		t.Error("hash4 should still be in cache")
	}
}

func TestLRUCache_Concurrency(t *testing.T) {
	cache := NewLRUCache(10000)
	var wg sync.WaitGroup

	// Spawn multiple goroutines to write concurrently
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				key := string(rune('a' + id))
				cache.Put(key, []byte("data"))
				cache.Get(key)
			}
		}(i)
	}

	wg.Wait()

	// Verify cache is still functional
	cache.Put("test", []byte("data"))
	_, ok := cache.Get("test")
	if !ok {
		t.Error("Cache should still be functional after concurrent access")
	}
}

func TestLRUCache_Stats(t *testing.T) {
	cache := NewLRUCache(1000)

	// Initially empty
	items, bytes := cache.Stats()
	if items != 0 || bytes != 0 {
		t.Errorf("Expected 0 items and 0 bytes, got %d items and %d bytes", items, bytes)
	}

	// Add some items
	cache.Put("hash1", make([]byte, 100))
	cache.Put("hash2", make([]byte, 200))

	items, bytes = cache.Stats()
	if items != 2 {
		t.Errorf("Expected 2 items, got %d", items)
	}
	if bytes != 300 {
		t.Errorf("Expected 300 bytes, got %d", bytes)
	}
}

func TestLRUCache_UpdateExisting(t *testing.T) {
	cache := NewLRUCache(1000)

	// Put initial value
	cache.Put("hash1", []byte("old data"))

	// Update with new value
	cache.Put("hash1", []byte("new data"))

	result, ok := cache.Get("hash1")
	if !ok {
		t.Fatal("Expected to find hash1 in cache")
	}

	if string(result) != "new data" {
		t.Errorf("Expected 'new data', got %q", string(result))
	}

	// Verify size is correct (not doubled)
	items, bytes := cache.Stats()
	if items != 1 {
		t.Errorf("Expected 1 item, got %d", items)
	}
	if bytes != 8 { // len("new data") = 8
		t.Errorf("Expected 8 bytes, got %d", bytes)
	}
}

func TestLRU_Remove(t *testing.T) {
	lru := NewLRUCache(1024)
	lru.Put("aaaa0001", []byte("12345"))
	lru.Put("aaaa0002", []byte("123"))

	if !lru.Remove("aaaa0001") {
		t.Error("Remove of a present hash returned false")
	}
	if _, ok := lru.Get("aaaa0001"); ok {
		t.Error("removed hash is still cached")
	}
	if items, size := lru.Stats(); items != 1 || size != 3 {
		t.Errorf("Stats = %d, %d; want 1, 3", items, size)
	}
	if lru.Remove("aaaa0001") {
		t.Error("Remove of a missing hash returned true")
	}

	// Safe in parallel with Get and Put (run with -race).
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(3)
		go func() { defer wg.Done(); lru.Put("aaaa0003", []byte("x")) }()
		go func() { defer wg.Done(); lru.Get("aaaa0003") }()
		go func() { defer wg.Done(); lru.Remove("aaaa0003") }()
	}
	wg.Wait()
}
