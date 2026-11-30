package server

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/salvozappa/portable-nx-cache/internal/cache"
)

const (
	testToken     = "test-token"
	testMaxSize   = 50 * 1024 * 1024  // 50 MB
	testMaxMemory = 100 * 1024 * 1024 // 100 MB
)

func TestNewCacheServer(t *testing.T) {
	token := "test-token"
	maxSize := int64(50 * 1024 * 1024)
	cacheDir := t.TempDir()
	maxMemory := int64(100 * 1024 * 1024)
	server := NewCacheServer(token, maxSize, cacheDir, maxMemory)

	if server.token != token {
		t.Errorf("Expected token %s, got %s", token, server.token)
	}

	if server.lruCache == nil {
		t.Error("Expected lruCache to be initialized")
	}

	if server.cacheDir != cacheDir {
		t.Errorf("Expected cacheDir %s, got %s", cacheDir, server.cacheDir)
	}

	if server.maxArtifactSize != maxSize {
		t.Errorf("Expected maxArtifactSize %d, got %d", maxSize, server.maxArtifactSize)
	}
}

func TestHandlePut_Success(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")

	req := httptest.NewRequest("PUT", "/v1/cache/1234567890123456789", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}

	// Verify data is stored (check LRU cache)
	stored, ok := server.lruCache.Get("1234567890123456789")
	if !ok || !bytes.Equal(stored, data) {
		t.Errorf("Expected data to be stored in LRU cache")
	}

	// Verify data is on disk
	diskData, err := cache.LoadArtifact(cacheDir, "1234567890123456789")
	if err != nil || !bytes.Equal(diskData, data) {
		t.Errorf("Expected data to be stored on disk")
	}
}

func TestHandlePut_Conflict(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")
	hash := "1234567890123456789"

	// Pre-populate cache with existing data
	server.lruCache.Put(hash, data)
	cache.SaveArtifact(cacheDir, hash, data)

	req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader([]byte("new data")))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 409 {
		t.Errorf("Expected status %d, got %d", 409, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Cannot override an existing record")) {
		t.Errorf("Expected error message about conflict, got %s", w.Body.String())
	}
}

func TestHandlePut_InvalidHash(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")

	req := httptest.NewRequest("PUT", "/v1/invalid/path", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 400 {
		t.Errorf("Expected status %d, got %d", 400, w.Code)
	}
}

func TestHandlePut_ExceedsMaxSize(t *testing.T) {
	maxSize := int64(1024) // 1KB limit
	cacheDir := t.TempDir()
	server := NewCacheServer("test-token", maxSize, cacheDir, 100*1024*1024)

	// Create data larger than max size (2KB)
	data := make([]byte, 2048)
	for i := range data {
		data[i] = byte(i % 256)
	}

	req := httptest.NewRequest("PUT", "/v1/cache/1234567890123456789", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 413 {
		t.Errorf("Expected status %d (Request Entity Too Large), got %d", 413, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Artifact size exceeds maximum allowed size")) {
		t.Errorf("Expected error message about size limit, got %s", w.Body.String())
	}

	// Verify data was not stored (check both LRU and disk)
	if _, exists := server.lruCache.Get("1234567890123456789"); exists {
		t.Error("Expected data not to be stored in LRU cache when size limit is exceeded")
	}
	if _, err := cache.LoadArtifact(cacheDir, "1234567890123456789"); err == nil {
		t.Error("Expected data not to be stored on disk when size limit is exceeded")
	}
}

// invalidHashPaths are request paths whose hash fails validation. The
// handlers are called directly, so "." and ".." reach them (over HTTP the
// mux redirects those first).
var invalidHashPaths = []string{
	"/v1/cache/..",
	"/v1/cache/.",
	"/v1/cache/xyz12345",
	"/v1/cache/1234567",
	"/v1/cache/..%5C..%5Cevil0000",
	"/v1/cache/12345678/extra",
}

// dirEntries returns the names in dir, failing the test on error.
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestHandlePut_InvalidHashValue(t *testing.T) {
	for _, path := range invalidHashPaths {
		t.Run(path, func(t *testing.T) {
			parent := t.TempDir()
			cacheDir := filepath.Join(parent, "cache")
			if err := os.Mkdir(cacheDir, 0o755); err != nil {
				t.Fatal(err)
			}
			server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

			req := httptest.NewRequest("PUT", path, bytes.NewReader([]byte("data")))
			w := httptest.NewRecorder()
			server.HandlePut(w, req)

			if w.Code != 400 {
				t.Errorf("status = %d, want 400", w.Code)
			}
			if got := strings.TrimSpace(w.Body.String()); got != "Invalid hash format" {
				t.Errorf("body = %q, want %q", got, "Invalid hash format")
			}
			if names := dirEntries(t, parent); len(names) != 1 || names[0] != "cache" {
				t.Errorf("parent of cache dir contains %v, want only [cache]", names)
			}
			if names := dirEntries(t, cacheDir); len(names) != 0 {
				t.Errorf("cache dir contains %v, want nothing", names)
			}
		})
	}
}

func TestHandleGet_InvalidHashValue(t *testing.T) {
	for _, path := range invalidHashPaths {
		t.Run(path, func(t *testing.T) {
			server := NewCacheServer(testToken, testMaxSize, t.TempDir(), testMaxMemory)

			req := httptest.NewRequest("GET", path, nil)
			w := httptest.NewRecorder()
			server.HandleGet(w, req)

			if w.Code != 400 {
				t.Errorf("status = %d, want 400", w.Code)
			}
			if got := strings.TrimSpace(w.Body.String()); got != "Invalid hash format" {
				t.Errorf("body = %q, want %q", got, "Invalid hash format")
			}
		})
	}
}

func TestHandleGet_Success(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")
	hash := "1234567890123456789"

	// Pre-populate cache with data
	server.lruCache.Put(hash, data)

	req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandleGet(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}

	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Expected data %s, got %s", data, w.Body.Bytes())
	}

	contentType := w.Header().Get("Content-Type")
	if contentType != "application/octet-stream" {
		t.Errorf("Expected Content-Type application/octet-stream, got %s", contentType)
	}
}

func TestHandleGet_NotFound(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	req := httptest.NewRequest("GET", "/v1/cache/9999999999999999999", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandleGet(w, req)

	if w.Code != 404 {
		t.Errorf("Expected status %d, got %d", 404, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("The record was not found")) {
		t.Errorf("Expected error message about not found, got %s", w.Body.String())
	}
}

func TestHandleGet_InvalidHash(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	req := httptest.NewRequest("GET", "/v1/invalid/path", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.HandleGet(w, req)

	if w.Code != 400 {
		t.Errorf("Expected status %d, got %d", 400, w.Code)
	}
}

func TestExtractHash(t *testing.T) {
	tests := []struct {
		path     string
		expected string
	}{
		{"/v1/cache/1234567890123456789", "1234567890123456789"},
		{"/v1/cache/abc123", "abc123"},
		{"v1/cache/test", "test"},
		{"/v1/cache/test/", "test"},
		{"/v1/cache/12345678/", "12345678"},
		{"/v1/cache/12345678/extra", ""},
		{"/invalid/path", ""},
		{"/v1/wrong/hash", ""},
		{"", ""},
	}

	for _, tt := range tests {
		result := extractHash(tt.path)
		if result != tt.expected {
			t.Errorf("extractHash(%s) = %s; expected %s", tt.path, result, tt.expected)
		}
	}
}

func TestConcurrentAccess(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	numGoroutines := 100

	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			hash := "1234567890123456789"
			data := []byte("concurrent test data")

			if id%2 == 0 {
				req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader(data))
				w := httptest.NewRecorder()
				server.HandlePut(w, req)
			} else {
				req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
				w := httptest.NewRecorder()
				server.HandleGet(w, req)
			}

			done <- true
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}
}

func TestServer_LRUCacheHit(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")
	hash := "abc12300"

	// PUT artifact
	req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader(data))
	w := httptest.NewRecorder()
	server.HandlePut(w, req)

	if w.Code != 200 {
		t.Fatalf("PUT failed: %d", w.Code)
	}

	// First GET (should be LRU cache hit)
	req = httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	w = httptest.NewRecorder()
	server.HandleGet(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Data mismatch on first GET")
	}

	// Second GET (should also be LRU cache hit)
	req = httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	w = httptest.NewRecorder()
	server.HandleGet(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Data mismatch on second GET")
	}
}

func TestServer_DiskPersistence(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")
	hash := "0789abcd"

	// PUT artifact
	req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader(data))
	w := httptest.NewRecorder()
	server.HandlePut(w, req)

	if w.Code != 200 {
		t.Fatalf("PUT failed: %d", w.Code)
	}

	// Verify artifact is on disk
	diskData, err := cache.LoadArtifact(cacheDir, hash)
	if err != nil {
		t.Fatalf("Failed to load artifact from disk: %v", err)
	}

	if !bytes.Equal(diskData, data) {
		t.Errorf("Disk data doesn't match original data")
	}
}

func TestServer_LazyLoading(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)
	data := []byte("test cache data")
	hash := "def45600"

	// Manually create artifact on disk (simulating existing cache)
	err := cache.SaveArtifact(cacheDir, hash, data)
	if err != nil {
		t.Fatalf("Failed to save artifact to disk: %v", err)
	}

	// Verify it's NOT in LRU cache yet
	if _, ok := server.lruCache.Get(hash); ok {
		t.Error("Artifact should not be in LRU cache yet")
	}

	// GET artifact (should trigger lazy load from disk)
	req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	w := httptest.NewRecorder()
	server.HandleGet(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}

	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Data mismatch after lazy loading")
	}

	// Verify it's NOW in LRU cache
	if _, ok := server.lruCache.Get(hash); !ok {
		t.Error("Artifact should be in LRU cache after lazy load")
	}
}

func TestHandleReady_Success(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	// Initialize cache to set ready state
	err := server.InitCache()
	if err != nil {
		t.Fatalf("InitCache failed: %v", err)
	}

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	server.HandleReady(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}

	if w.Body.Len() != 0 {
		t.Errorf("Expected empty body, got %s", w.Body.String())
	}
}

func TestHandleReady_NoAuthRequired(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	// Initialize cache to set ready state
	err := server.InitCache()
	if err != nil {
		t.Fatalf("InitCache failed: %v", err)
	}

	// Test without Authorization header to ensure it's not required
	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	server.HandleReady(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d even without auth, got %d", 200, w.Code)
	}
}

func TestHandleReady_NotReady(t *testing.T) {
	cacheDir := "/nonexistent/invalid/path"
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	// Attempt to initialize cache with invalid directory (should fail)
	err := server.InitCache()
	if err == nil {
		t.Fatal("Expected InitCache to fail with invalid directory")
	}

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	server.HandleReady(w, req)

	if w.Code != 503 {
		t.Errorf("Expected status %d (Service Unavailable), got %d", 503, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Service not ready")) {
		t.Errorf("Expected error message 'Service not ready', got %s", w.Body.String())
	}
}

func TestHandleReady_BeforeInit(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(testToken, testMaxSize, cacheDir, testMaxMemory)

	// Don't call InitCache - server should not be ready
	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()

	server.HandleReady(w, req)

	if w.Code != 503 {
		t.Errorf("Expected status %d (Service Unavailable) before init, got %d", 503, w.Code)
	}
}
