package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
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
	Logger          *slog.Logger  // nil means slog.Default()
}

// CacheServer implements the Nx self-hosted remote cache API.
type CacheServer struct {
	lruCache        *cache.LRUCache
	store           *cache.DiskStore
	storeOptions    cache.StoreOptions
	cacheDir        string
	token           string
	maxArtifactSize int64
	logger          *slog.Logger
	ready           atomic.Bool
}

// NewCacheServer returns a server configured by opts. It is not ready until
// InitCache succeeds.
func NewCacheServer(opts Options) *CacheServer {
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &CacheServer{
		lruCache:        cache.NewLRUCache(opts.MaxMemory),
		storeOptions:    cache.StoreOptions{MaxAge: opts.MaxAge, MaxSize: opts.MaxDiskSize},
		cacheDir:        opts.CacheDir,
		token:           opts.Token,
		maxArtifactSize: opts.MaxArtifactSize,
		logger:          logger,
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
	var oldestAge time.Duration
	if !stats.OldestModTime.IsZero() {
		oldestAge = time.Since(stats.OldestModTime).Truncate(time.Second)
	}
	cs.logger.Info("cache directory opened",
		"entries", stats.Entries,
		"bytes", stats.Bytes,
		"temp_files_removed", stats.TempFilesRemoved,
		"ignored_files", stats.IgnoredFiles,
		"oldest_artifact_age", oldestAge,
	)

	// The LRU is empty at startup, so there is nothing to remove from it.
	res := store.EvictOnStartup()
	cs.logDeleteFailures(res)
	cs.logger.Info("startup eviction finished",
		"entries_before", res.EntriesBefore,
		"entries_after", res.EntriesAfter,
		"bytes_before", res.BytesBefore,
		"bytes_after", res.BytesAfter,
		"age_deleted", res.AgeDeleted,
		"size_deleted", res.SizeDeleted,
		"delete_failures", len(res.DeleteFailures),
		"duration_ms", res.Duration.Milliseconds(),
	)

	cs.store = store
	cs.ready.Store(true)
	return nil
}

func (cs *CacheServer) logDeleteFailures(res cache.EvictionResult) {
	for _, f := range res.DeleteFailures {
		cs.logger.Warn("eviction failed to delete artifact", "hash", f.Hash, "error", f.Err)
	}
}

// rejectUpload answers an upload that won't be stored, and logs why.
func (cs *CacheServer) rejectUpload(w http.ResponseWriter, hash string, status int, reason, message string, err error) {
	attrs := []any{"hash", hash, "status", status, "reason", reason}
	if err != nil {
		attrs = append(attrs, "error", err)
	}
	cs.logger.Warn("upload rejected", attrs...)
	http.Error(w, message, status)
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
		cs.rejectUpload(w, "", http.StatusBadRequest, "invalid_hash", "Invalid hash format", nil)
		return
	}
	if r.ContentLength > cs.maxArtifactSize {
		cs.rejectUpload(w, hash, http.StatusRequestEntityTooLarge, "too_large", "Artifact size exceeds maximum allowed size", nil)
		return
	}

	release, err := cs.store.Reserve(hash)
	if err != nil {
		if errors.Is(err, cache.ErrExists) {
			cs.rejectUpload(w, hash, http.StatusConflict, "exists", "Cannot override an existing record", nil)
		} else {
			cs.rejectUpload(w, hash, http.StatusBadRequest, "invalid_hash", "Invalid hash format", nil)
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
			cs.rejectUpload(w, hash, http.StatusRequestEntityTooLarge, "too_large", "Artifact size exceeds maximum allowed size", nil)
		} else {
			// Usually the client went away mid-upload.
			cs.rejectUpload(w, hash, http.StatusBadRequest, "read_error", "Failed to read request body", err)
		}
		return
	}
	if len(data) == 0 {
		cs.rejectUpload(w, hash, http.StatusBadRequest, "empty", "Request body cannot be empty", nil)
		return
	}

	res, err := cs.store.Save(hash, data)
	if err != nil {
		cs.logger.Error("saving artifact failed", "hash", hash, "error", err)
		http.Error(w, "Failed to save artifact", http.StatusInternalServerError)
		return
	}
	cs.logger.Debug("artifact written", "hash", hash, "bytes", len(data))
	// Also drop the artifacts whose file couldn't be deleted: they have
	// left the index, so they shouldn't be served either.
	//
	// If another upload's Save evicted this artifact between our Save and
	// the Put below, the Put puts it back into memory. Like the GET race
	// described at DiskStore.deleteFiles, that copy is correct and only
	// lives until the LRU evicts it.
	for _, h := range res.Evicted {
		cs.lruCache.Remove(h)
	}
	for _, f := range res.DeleteFailures {
		cs.lruCache.Remove(f.Hash)
	}
	cs.logDeleteFailures(res)
	if res.SizeDeleted > 0 {
		cs.logger.Info("eviction after upload",
			"hash", hash,
			"size_deleted", res.SizeDeleted,
			"bytes_after", res.BytesAfter,
			"delete_failures", len(res.DeleteFailures),
		)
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
		cs.logger.Warn("download rejected", "status", http.StatusBadRequest, "reason", "invalid_hash")
		http.Error(w, "Invalid hash format", http.StatusBadRequest)
		return
	}

	if data, ok := cs.lruCache.Get(hash); ok {
		cs.logger.Debug("artifact read", "hash", hash, "source", "memory", "bytes", len(data))
		cs.writeArtifact(w, hash, data)
		return
	}

	data, err := cs.store.Load(hash)
	if err != nil {
		if errors.Is(err, cache.ErrNotFound) {
			cs.logger.Debug("artifact not found", "hash", hash)
			http.Error(w, "The record was not found", http.StatusNotFound)
		} else {
			cs.logger.Error("loading artifact failed", "hash", hash, "error", err)
			http.Error(w, "Error reading cache", http.StatusInternalServerError)
		}
		return
	}
	cs.logger.Debug("artifact read", "hash", hash, "source", "disk", "bytes", len(data))
	cs.lruCache.Put(hash, data)
	cs.writeArtifact(w, hash, data)
}

// writeArtifact sends data as a successful download.
func (cs *CacheServer) writeArtifact(w http.ResponseWriter, hash string, data []byte) {
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(data); err != nil {
		// The client has gone; nothing else can be done.
		cs.logger.Debug("writing response failed", "hash", hash, "error", err)
	}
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
