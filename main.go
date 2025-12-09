package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
)

type CacheServer struct {
	store map[string][]byte
	mu    sync.RWMutex
	token string
}

func NewCacheServer(token string) *CacheServer {
	return &CacheServer{
		store: make(map[string][]byte),
		token: token,
	}
}

func (cs *CacheServer) authMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			http.Error(w, "Missing authentication token", http.StatusUnauthorized)
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			http.Error(w, "Invalid authentication token format", http.StatusUnauthorized)
			return
		}

		if parts[1] != cs.token {
			http.Error(w, "Invalid authentication token", http.StatusUnauthorized)
			return
		}

		next(w, r)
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

	data, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Failed to read request body", http.StatusBadRequest)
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

func main() {
	token := os.Getenv("PORTABLE_NX_CACHE_TOKEN")
	if token == "" {
		log.Fatal("PORTABLE_NX_CACHE_TOKEN environment variable is required")
	}

	port := os.Getenv("PORTABLE_NX_CACHE_PORT")
	if port == "" {
		port = "8080"
	}

	server := NewCacheServer(token)

	http.HandleFunc("PUT /v1/cache/", server.authMiddleware(server.handlePut))
	http.HandleFunc("GET /v1/cache/", server.authMiddleware(server.handleGet))

	addr := fmt.Sprintf(":%s", port)
	log.Printf("Starting Portable Nx Cache server on %s", addr)
	log.Printf("Cache storage: in-memory (no persistence)")

	if err := http.ListenAndServe(addr, nil); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}
