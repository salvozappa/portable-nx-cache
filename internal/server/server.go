package server

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/salvozappa/portable-nx-cache/internal/cache"
)

type CacheServer struct {
	lruCache        *cache.LRUCache
	cacheDir        string
	token           string
	maxArtifactSize int64
	ready           bool
}

func NewCacheServer(token string, maxArtifactSize int64, cacheDir string, maxMemory int64) *CacheServer {
	return &CacheServer{
		lruCache:        cache.NewLRUCache(maxMemory),
		cacheDir:        cacheDir,
		token:           token,
		maxArtifactSize: maxArtifactSize,
	}
}

func (cs *CacheServer) InitCache() error {
	keys, err := cache.ListCacheKeys(cs.cacheDir)
	if err != nil {
		cs.ready = false
		return fmt.Errorf("failed to list cache keys: %w", err)
	}
	log.Printf("Found %d artifacts on disk", len(keys))
	cs.ready = true
	return nil
}

func (cs *CacheServer) HandlePut(w http.ResponseWriter, r *http.Request) {
	hash := extractHash(r.URL.Path)
	if !cache.ValidHash(hash) {
		http.Error(w, "Invalid hash format", http.StatusBadRequest)
		return
	}

	// Check if already exists (read from disk OR LRU cache)
	_, existsInCache := cs.lruCache.Get(hash)
	if !existsInCache {
		// Also check disk
		_, err := cache.LoadArtifact(cs.cacheDir, hash)
		existsInCache = (err == nil)
	}

	if existsInCache {
		http.Error(w, "Cannot override an existing record", http.StatusConflict)
		return
	}

	// Limit request body size to prevent DoS attacks
	r.Body = http.MaxBytesReader(w, r.Body, cs.maxArtifactSize)

	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Artifact size exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}
	defer r.Body.Close()

	// Write to disk (write-through)
	if err := cache.SaveArtifact(cs.cacheDir, hash, data); err != nil {
		log.Printf("Error saving artifact %s: %v", hash, err)
		http.Error(w, "Failed to save artifact", http.StatusInternalServerError)
		return
	}

	// Add to LRU cache
	cs.lruCache.Put(hash, data)

	w.WriteHeader(http.StatusOK)
}

func (cs *CacheServer) HandleGet(w http.ResponseWriter, r *http.Request) {
	hash := extractHash(r.URL.Path)
	if !cache.ValidHash(hash) {
		http.Error(w, "Invalid hash format", http.StatusBadRequest)
		return
	}

	// Try LRU cache first (fast path)
	if data, ok := cs.lruCache.Get(hash); ok {
		w.Header().Set("Content-Type", "application/octet-stream")
		w.WriteHeader(http.StatusOK)
		w.Write(data)
		return
	}

	// Cache miss - load from disk
	data, err := cache.LoadArtifact(cs.cacheDir, hash)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "The record was not found", http.StatusNotFound)
		} else {
			log.Printf("Error loading artifact %s: %v", hash, err)
			http.Error(w, "Error reading cache", http.StatusInternalServerError)
		}
		return
	}

	// Add to LRU cache for future requests
	cs.lruCache.Put(hash, data)

	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

func (cs *CacheServer) HandleReady(w http.ResponseWriter, r *http.Request) {
	if !cs.ready {
		http.Error(w, "Service not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// extractHash returns the hash from a path of the form /v1/cache/{hash}, or
// "" if the path has any other shape. One trailing slash is accepted. The
// hash itself is not validated; see cache.ValidHash.
func extractHash(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) == 3 && parts[0] == "v1" && parts[1] == "cache" {
		return parts[2]
	}
	return ""
}
