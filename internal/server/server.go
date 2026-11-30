package server

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/salvozappa/portable-nx-cache/internal/cache"
)

// Options configures a CacheServer.
type Options struct {
	Token           string
	MaxArtifactSize int64
	CacheDir        string
	MaxMemory       int64
	MaxAge          time.Duration // artifacts older than this are deleted at startup; 0 disables
	MaxDiskSize     int64         // cap on the total size of artifacts on disk; 0 disables
}

// CacheServer implements the Nx self-hosted remote cache API.
type CacheServer struct {
	lruCache        *cache.LRUCache
	store           *cache.DiskStore
	storeOptions    cache.StoreOptions
	cacheDir        string
	token           string
	maxArtifactSize int64
	ready           atomic.Bool
}

// NewCacheServer returns a server configured by opts. It is not ready until
// InitCache succeeds.
func NewCacheServer(opts Options) *CacheServer {
	return &CacheServer{
		lruCache:        cache.NewLRUCache(opts.MaxMemory),
		storeOptions:    cache.StoreOptions{MaxAge: opts.MaxAge, MaxSize: opts.MaxDiskSize},
		cacheDir:        opts.CacheDir,
		token:           opts.Token,
		maxArtifactSize: opts.MaxArtifactSize,
	}
}

// InitCache opens the cache directory, runs the startup eviction and marks
// the server ready.
func (cs *CacheServer) InitCache() error {
	store, stats, err := cache.OpenDiskStore(cs.cacheDir, cs.storeOptions)
	if err != nil {
		cs.ready.Store(false)
		return fmt.Errorf("open cache directory: %w", err)
	}
	log.Printf("Found %d artifacts on disk (%d bytes); removed %d temporary files",
		stats.Entries, stats.Bytes, stats.TempFilesRemoved)
	// The LRU is empty at startup, so there is nothing to remove from it.
	res := store.EvictOnStartup()
	log.Printf("Startup eviction: age_deleted=%d size_deleted=%d bytes_before=%d bytes_after=%d",
		res.AgeDeleted, res.SizeDeleted, res.BytesBefore, res.BytesAfter)
	cs.store = store
	cs.ready.Store(true)
	return nil
}

// HandlePut stores an artifact. Exactly one of several parallel uploads of
// the same hash succeeds; the others get 409.
func (cs *CacheServer) HandlePut(w http.ResponseWriter, r *http.Request) {
	if !cs.ready.Load() {
		http.Error(w, "Service not ready", http.StatusServiceUnavailable)
		return
	}
	hash := extractHash(r.URL.Path)
	if !cache.ValidHash(hash) {
		http.Error(w, "Invalid hash format", http.StatusBadRequest)
		return
	}
	if r.ContentLength > cs.maxArtifactSize {
		http.Error(w, "Artifact size exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		return
	}

	release, err := cs.store.Reserve(hash)
	if err != nil {
		if errors.Is(err, cache.ErrExists) {
			http.Error(w, "Cannot override an existing record", http.StatusConflict)
		} else {
			http.Error(w, "Invalid hash format", http.StatusBadRequest)
		}
		return
	}
	// Runs after Save has indexed the artifact, so the hash is never
	// neither reserved nor stored.
	defer release()

	r.Body = http.MaxBytesReader(w, r.Body, cs.maxArtifactSize)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, "Artifact size exceeds maximum allowed size", http.StatusRequestEntityTooLarge)
		} else {
			http.Error(w, "Failed to read request body", http.StatusBadRequest)
		}
		return
	}
	if len(data) == 0 {
		http.Error(w, "Request body cannot be empty", http.StatusBadRequest)
		return
	}

	res, err := cs.store.Save(hash, data)
	if err != nil {
		log.Printf("Error saving artifact %s: %v", hash, err)
		http.Error(w, "Failed to save artifact", http.StatusInternalServerError)
		return
	}
	for _, h := range res.Evicted {
		cs.lruCache.Remove(h)
	}
	cs.lruCache.Put(hash, data)
	w.WriteHeader(http.StatusOK)
}

// HandleGet returns an artifact, from memory if possible.
func (cs *CacheServer) HandleGet(w http.ResponseWriter, r *http.Request) {
	if !cs.ready.Load() {
		http.Error(w, "Service not ready", http.StatusServiceUnavailable)
		return
	}
	hash := extractHash(r.URL.Path)
	if !cache.ValidHash(hash) {
		http.Error(w, "Invalid hash format", http.StatusBadRequest)
		return
	}

	if data, ok := cs.lruCache.Get(hash); ok {
		_ = writeArtifact(w, data)
		return
	}

	data, err := cs.store.Load(hash)
	if err != nil {
		if errors.Is(err, cache.ErrNotFound) {
			http.Error(w, "The record was not found", http.StatusNotFound)
		} else {
			log.Printf("Error loading artifact %s: %v", hash, err)
			http.Error(w, "Error reading cache", http.StatusInternalServerError)
		}
		return
	}
	cs.lruCache.Put(hash, data)
	_ = writeArtifact(w, data)
}

// writeArtifact sends data as a successful download.
func writeArtifact(w http.ResponseWriter, data []byte) error {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, err := w.Write(data)
	return err
}

// HandleReady answers 200 once the cache directory has been opened.
func (cs *CacheServer) HandleReady(w http.ResponseWriter, r *http.Request) {
	if !cs.ready.Load() {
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
