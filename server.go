package main

import (
	"io"
	"net/http"
	"strings"
	"sync"
)

type CacheServer struct {
	store           map[string][]byte
	mu              sync.RWMutex
	token           string
	maxArtifactSize int64
}

func NewCacheServer(token string, maxArtifactSize int64) *CacheServer {
	return &CacheServer{
		store:           make(map[string][]byte),
		token:           token,
		maxArtifactSize: maxArtifactSize,
	}
}

func (cs *CacheServer) handlePut(w http.ResponseWriter, r *http.Request) {
	hash := extractHash(r.URL.Path)
	if hash == "" {
		http.Error(w, "Invalid hash in URL", http.StatusBadRequest)
		return
	}

	cs.mu.Lock()
	defer cs.mu.Unlock()

	if _, exists := cs.store[hash]; exists {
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

	cs.store[hash] = data
	w.WriteHeader(http.StatusOK)
}

func (cs *CacheServer) handleGet(w http.ResponseWriter, r *http.Request) {
	hash := extractHash(r.URL.Path)
	if hash == "" {
		http.Error(w, "Invalid hash in URL", http.StatusBadRequest)
		return
	}

	cs.mu.RLock()
	data, exists := cs.store[hash]
	cs.mu.RUnlock()

	if !exists {
		http.Error(w, "The record was not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(http.StatusOK)
	w.Write(data)
}

func extractHash(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 3 && parts[0] == "v1" && parts[1] == "cache" {
		return parts[2]
	}
	return ""
}
