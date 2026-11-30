package server

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testToken     = "test-token"
	testMaxSize   = 50 * 1024 * 1024  // 50 MB
	testMaxMemory = 100 * 1024 * 1024 // 100 MB
)

// newTestServer returns an initialized server with a fresh cache directory
// and the test defaults, modified by opts.
func newTestServer(t *testing.T, opts ...func(*Options)) *CacheServer {
	t.Helper()
	o := Options{
		Token:           testToken,
		MaxArtifactSize: testMaxSize,
		CacheDir:        t.TempDir(),
		MaxMemory:       testMaxMemory,
	}
	for _, f := range opts {
		f(&o)
	}
	cs := NewCacheServer(o)
	if err := cs.InitCache(); err != nil {
		t.Fatalf("InitCache: %v", err)
	}
	return cs
}

func withCacheDir(dir string) func(*Options) {
	return func(o *Options) { o.CacheDir = dir }
}

func withMaxArtifactSize(n int64) func(*Options) {
	return func(o *Options) { o.MaxArtifactSize = n }
}

// doPut sends a PUT for hash with body to the handler.
func doPut(cs *CacheServer, hash string, body io.Reader) *httptest.ResponseRecorder {
	req := httptest.NewRequest("PUT", "/v1/cache/"+hash, body)
	w := httptest.NewRecorder()
	cs.HandlePut(w, req)
	return w
}

// doGet sends a GET for hash to the handler.
func doGet(cs *CacheServer, hash string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	w := httptest.NewRecorder()
	cs.HandleGet(w, req)
	return w
}

// blockingReader blocks every Read until start is closed. If reading is
// set, it is closed when the first Read begins.
type blockingReader struct {
	start   <-chan struct{}
	r       io.Reader
	reading chan struct{}
	once    sync.Once
}

func (b *blockingReader) Read(p []byte) (int, error) {
	if b.reading != nil {
		b.once.Do(func() { close(b.reading) })
	}
	<-b.start
	return b.r.Read(p)
}

// failingReader fails the test if it is read.
type failingReader struct{ t *testing.T }

func (f failingReader) Read([]byte) (int, error) {
	f.t.Error("request body was read")
	return 0, io.EOF
}

// errorAfterReader returns data, then err.
type errorAfterReader struct {
	data []byte
	err  error
}

func (e *errorAfterReader) Read(p []byte) (int, error) {
	if len(e.data) == 0 {
		return 0, e.err
	}
	n := copy(p, e.data)
	e.data = e.data[n:]
	return n, nil
}

func TestNewCacheServer(t *testing.T) {
	cacheDir := t.TempDir()
	server := NewCacheServer(Options{
		Token:           testToken,
		MaxArtifactSize: testMaxSize,
		CacheDir:        cacheDir,
		MaxMemory:       testMaxMemory,
	})

	if server.token != testToken {
		t.Errorf("Expected token %s, got %s", testToken, server.token)
	}
	if server.lruCache == nil {
		t.Error("Expected lruCache to be initialized")
	}
	if server.cacheDir != cacheDir {
		t.Errorf("Expected cacheDir %s, got %s", cacheDir, server.cacheDir)
	}
	if server.maxArtifactSize != testMaxSize {
		t.Errorf("Expected maxArtifactSize %d, got %d", testMaxSize, server.maxArtifactSize)
	}
}

func TestHandlePut_Success(t *testing.T) {
	server := newTestServer(t)
	data := []byte("test cache data")

	w := doPut(server, "1234567890123456789", bytes.NewReader(data))

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}
	stored, ok := server.lruCache.Get("1234567890123456789")
	if !ok || !bytes.Equal(stored, data) {
		t.Errorf("Expected data to be stored in LRU cache")
	}
	diskData, err := os.ReadFile(filepath.Join(server.cacheDir, "1234567890123456789"))
	if err != nil || !bytes.Equal(diskData, data) {
		t.Errorf("Expected data to be stored on disk")
	}
}

func TestHandlePut_Conflict(t *testing.T) {
	server := newTestServer(t)
	hash := "1234567890123456789"
	if w := doPut(server, hash, strings.NewReader("test cache data")); w.Code != 200 {
		t.Fatalf("first PUT: %d", w.Code)
	}

	w := doPut(server, hash, strings.NewReader("new data"))

	if w.Code != 409 {
		t.Errorf("Expected status %d, got %d", 409, w.Code)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("Cannot override an existing record")) {
		t.Errorf("Expected error message about conflict, got %s", w.Body.String())
	}
}

func TestHandlePut_InvalidHash(t *testing.T) {
	server := newTestServer(t)

	req := httptest.NewRequest("PUT", "/v1/invalid/path", strings.NewReader("data"))
	w := httptest.NewRecorder()
	server.HandlePut(w, req)

	if w.Code != 400 {
		t.Errorf("Expected status %d, got %d", 400, w.Code)
	}
}

func TestHandlePut_ExceedsMaxSize(t *testing.T) {
	server := newTestServer(t, withMaxArtifactSize(1024))
	data := make([]byte, 2048)
	for i := range data {
		data[i] = byte(i % 256)
	}

	w := doPut(server, "1234567890123456789", bytes.NewReader(data))

	if w.Code != 413 {
		t.Errorf("Expected status %d (Request Entity Too Large), got %d", 413, w.Code)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("Artifact size exceeds maximum allowed size")) {
		t.Errorf("Expected error message about size limit, got %s", w.Body.String())
	}
	if _, exists := server.lruCache.Get("1234567890123456789"); exists {
		t.Error("Expected data not to be stored in LRU cache when size limit is exceeded")
	}
	if server.store.Exists("1234567890123456789") {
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
			server := newTestServer(t, withCacheDir(cacheDir))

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
			server := newTestServer(t)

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

func TestHandlePut_ConcurrentSameHash(t *testing.T) {
	server := newTestServer(t)
	const n = 8
	hash := "c0ffee00"
	data := bytes.Repeat([]byte("a"), 1024)
	start := make(chan struct{})

	codes := make(chan int, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := doPut(server, hash, &blockingReader{start: start, r: bytes.NewReader(data)})
			codes <- w.Code
		}()
	}

	// The winner blocks reading its body; the other seven answer without
	// reading theirs.
	got := map[int]int{}
	for i := 0; i < n-1; i++ {
		got[<-codes]++
	}
	close(start)
	wg.Wait()
	got[<-codes]++

	if got[200] != 1 || got[409] != n-1 {
		t.Errorf("status counts = %v, want one 200 and %d 409s", got, n-1)
	}
	if w := doGet(server, hash); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("GET = %d with %d bytes, want 200 with the data", w.Code, w.Body.Len())
	}
}

func TestHandleGet_DuringUpload(t *testing.T) {
	server := newTestServer(t)
	hash := "abcdef01"
	data := []byte("artifact being uploaded")
	start := make(chan struct{})

	reading := make(chan struct{})
	done := make(chan int)
	go func() {
		body := &blockingReader{start: start, r: bytes.NewReader(data), reading: reading}
		done <- doPut(server, hash, body).Code
	}()

	// The handler reads the body only after reserving the hash.
	<-reading

	if w := doGet(server, hash); w.Code != 404 {
		t.Errorf("GET during upload = %d, want 404", w.Code)
	}
	close(start)
	if code := <-done; code != 200 {
		t.Fatalf("PUT = %d, want 200", code)
	}
	if w := doGet(server, hash); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("GET after upload = %d %q, want 200 with the data", w.Code, w.Body.Bytes())
	}
}

func TestHandlePut_FailedWriteReleasesReservation(t *testing.T) {
	// The cache directory is made read-only after opening, so the
	// temporary file can't be created.
	if runtime.GOOS == "windows" || os.Getuid() == 0 {
		t.Skip("needs directory permissions that the current user can't bypass")
	}
	server := newTestServer(t)
	if err := os.Chmod(server.cacheDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(server.cacheDir, 0o755) })

	if w := doPut(server, "abc12300", strings.NewReader("data")); w.Code != 500 {
		t.Fatalf("PUT on read-only dir = %d, want 500", w.Code)
	}
	if err := os.Chmod(server.cacheDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if w := doGet(server, "abc12300"); w.Code != 404 {
		t.Errorf("GET after failed PUT = %d, want 404", w.Code)
	}
	if w := doPut(server, "abc12300", strings.NewReader("data")); w.Code != 200 {
		t.Errorf("second PUT = %d, want 200", w.Code)
	}
}

func TestHandlePut_RejectedUploadReleasesReservation(t *testing.T) {
	server := newTestServer(t, withMaxArtifactSize(16))
	hash := "abc12300"

	if w := doPut(server, hash, strings.NewReader(strings.Repeat("x", 17))); w.Code != 413 {
		t.Fatalf("oversized PUT = %d, want 413", w.Code)
	}
	if w := doPut(server, hash, strings.NewReader("")); w.Code != 400 {
		t.Fatalf("empty PUT = %d, want 400", w.Code)
	}
	if w := doPut(server, hash, strings.NewReader("ok")); w.Code != 200 {
		t.Errorf("valid PUT = %d, want 200", w.Code)
	}
}

func TestHandlePut_EmptyBody(t *testing.T) {
	server := newTestServer(t)
	hash := "abc12300"

	w := doPut(server, hash, strings.NewReader(""))
	if w.Code != 400 {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if got := strings.TrimSpace(w.Body.String()); got != "Request body cannot be empty" {
		t.Errorf("body = %q", got)
	}
	if w := doGet(server, hash); w.Code != 404 {
		t.Errorf("GET = %d, want 404", w.Code)
	}
	if w := doPut(server, hash, strings.NewReader("data")); w.Code != 200 {
		t.Errorf("non-empty PUT = %d, want 200", w.Code)
	}
}

func TestHandlePut_EmptyBodyExistingHash(t *testing.T) {
	server := newTestServer(t)
	if w := doPut(server, "abc12300", strings.NewReader("data")); w.Code != 200 {
		t.Fatalf("PUT = %d", w.Code)
	}
	if w := doPut(server, "abc12300", strings.NewReader("")); w.Code != 409 {
		t.Errorf("empty PUT of existing hash = %d, want 409", w.Code)
	}
}

func TestHandlePut_ReadError(t *testing.T) {
	server := newTestServer(t)
	body := &errorAfterReader{data: []byte("partial"), err: io.ErrUnexpectedEOF}

	w := doPut(server, "abc12300", body)
	if w.Code != 400 {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if got := strings.TrimSpace(w.Body.String()); got != "Failed to read request body" {
		t.Errorf("body = %q", got)
	}
	if w := doPut(server, "abc12300", strings.NewReader("data")); w.Code != 200 {
		t.Errorf("PUT after read error = %d, want 200 (reservation released)", w.Code)
	}
}

func TestHandlePut_ContentLengthTooLarge(t *testing.T) {
	server := newTestServer(t, withMaxArtifactSize(1024))
	req := httptest.NewRequest("PUT", "/v1/cache/abc12300", failingReader{t})
	req.ContentLength = 1025
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 413 {
		t.Errorf("status = %d, want 413", w.Code)
	}
}

func TestHandlePut_ChunkedTooLarge(t *testing.T) {
	server := newTestServer(t, withMaxArtifactSize(1024))
	req := httptest.NewRequest("PUT", "/v1/cache/abc12300", bytes.NewReader(make([]byte, 1025)))
	req.ContentLength = -1
	w := httptest.NewRecorder()

	server.HandlePut(w, req)

	if w.Code != 413 {
		t.Errorf("status = %d, want 413", w.Code)
	}
	if server.store.Exists("abc12300") {
		t.Error("oversized artifact was stored")
	}
}

func TestHandlePut_ExactlyAtLimit(t *testing.T) {
	server := newTestServer(t, withMaxArtifactSize(1024))
	if w := doPut(server, "abc12300", bytes.NewReader(make([]byte, 1024))); w.Code != 200 {
		t.Errorf("status = %d, want 200", w.Code)
	}
}

func TestHandleGet_ContentLength(t *testing.T) {
	cacheDir := t.TempDir()
	data := bytes.Repeat([]byte("z"), 10_000) // larger than the 2 KiB response buffer
	if err := os.WriteFile(filepath.Join(cacheDir, "abc12300"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, withCacheDir(cacheDir))

	for _, source := range []string{"disk", "memory"} {
		w := doGet(server, "abc12300")
		if w.Code != 200 {
			t.Fatalf("%s: status = %d", source, w.Code)
		}
		if got := w.Header().Get("Content-Length"); got != strconv.Itoa(len(data)) {
			t.Errorf("%s: Content-Length = %q, want %d", source, got, len(data))
		}
		if got := w.Header().Get("Content-Type"); got != "application/octet-stream" {
			t.Errorf("%s: Content-Type = %q", source, got)
		}
	}
}

func TestHandlers_NotReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := NewCacheServer(Options{Token: testToken, MaxArtifactSize: testMaxSize, CacheDir: path, MaxMemory: testMaxMemory})
	if err := server.InitCache(); err == nil {
		t.Fatal("expected InitCache to fail when the cache path is a file")
	}

	if w := doPut(server, "abc12300", strings.NewReader("data")); w.Code != 503 {
		t.Errorf("PUT = %d, want 503", w.Code)
	}
	if w := doGet(server, "abc12300"); w.Code != 503 {
		t.Errorf("GET = %d, want 503", w.Code)
	}
}

func TestHandlePut_EvictionRemovesFromMemory(t *testing.T) {
	const mib = 1024 * 1024
	cacheDir := t.TempDir()
	now := time.Now()
	hashes := []string{"aaaa0001", "aaaa0002", "aaaa0003"}
	for i, h := range hashes {
		path := filepath.Join(cacheDir, h)
		if err := os.WriteFile(path, bytes.Repeat([]byte{'x'}, mib), 0o644); err != nil {
			t.Fatal(err)
		}
		mtime := now.Add(-time.Duration(3-i) * time.Minute)
		if err := os.Chtimes(path, mtime, mtime); err != nil {
			t.Fatal(err)
		}
	}
	server := newTestServer(t, withCacheDir(cacheDir), withMaxArtifactSize(mib), func(o *Options) {
		o.MaxDiskSize = 3 * mib
	})

	// Load the oldest artifact into memory.
	if w := doGet(server, "aaaa0001"); w.Code != 200 {
		t.Fatalf("GET oldest = %d", w.Code)
	}
	if w := doPut(server, "aaaa0004", bytes.NewReader(bytes.Repeat([]byte{'y'}, mib))); w.Code != 200 {
		t.Fatalf("PUT = %d", w.Code)
	}
	if w := doGet(server, "aaaa0001"); w.Code != 404 {
		t.Errorf("GET evicted artifact = %d, want 404 (removed from memory too)", w.Code)
	}
	if w := doGet(server, "aaaa0004"); w.Code != 200 {
		t.Errorf("GET new artifact = %d, want 200", w.Code)
	}
}

func TestInitCache_EvictsOldArtifacts(t *testing.T) {
	cacheDir := t.TempDir()
	old := time.Now().Add(-8 * 24 * time.Hour)
	for _, h := range []string{"0dd00001", "1e000001"} {
		if err := os.WriteFile(filepath.Join(cacheDir, h), []byte("data"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(cacheDir, "0dd00001"), old, old); err != nil {
		t.Fatal(err)
	}
	server := newTestServer(t, withCacheDir(cacheDir), func(o *Options) { o.MaxAge = 7 * 24 * time.Hour })

	if w := doGet(server, "0dd00001"); w.Code != 404 {
		t.Errorf("GET old artifact = %d, want 404", w.Code)
	}
	if w := doGet(server, "1e000001"); w.Code != 200 {
		t.Errorf("GET recent artifact = %d, want 200", w.Code)
	}
}

func TestHandleGet_Success(t *testing.T) {
	server := newTestServer(t)
	data := []byte("test cache data")
	hash := "1234567890123456789"
	server.lruCache.Put(hash, data)

	w := doGet(server, hash)

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Expected data %s, got %s", data, w.Body.Bytes())
	}
	if ct := w.Header().Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("Expected Content-Type application/octet-stream, got %s", ct)
	}
}

func TestHandleGet_NotFound(t *testing.T) {
	server := newTestServer(t)

	w := doGet(server, "9999999999999999999")

	if w.Code != 404 {
		t.Errorf("Expected status %d, got %d", 404, w.Code)
	}
	if !bytes.Contains(w.Body.Bytes(), []byte("The record was not found")) {
		t.Errorf("Expected error message about not found, got %s", w.Body.String())
	}
}

func TestHandleGet_InvalidHash(t *testing.T) {
	server := newTestServer(t)

	req := httptest.NewRequest("GET", "/v1/invalid/path", nil)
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
	server := newTestServer(t)
	const numGoroutines = 100
	hash := "1234567890123456789"
	data := []byte("concurrent test data")

	var mu sync.Mutex
	putCodes := map[int]int{}
	var bad []string

	var wg sync.WaitGroup
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			if id%2 == 0 {
				w := doPut(server, hash, bytes.NewReader(data))
				mu.Lock()
				putCodes[w.Code]++
				mu.Unlock()
				return
			}
			w := doGet(server, hash)
			ok := w.Code == 404 || (w.Code == 200 && bytes.Equal(w.Body.Bytes(), data))
			if !ok {
				mu.Lock()
				bad = append(bad, strconv.Itoa(w.Code)+" "+w.Body.String())
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()

	if putCodes[200] != 1 || putCodes[409] != numGoroutines/2-1 {
		t.Errorf("PUT status counts = %v, want one 200 and the rest 409", putCodes)
	}
	if len(bad) > 0 {
		t.Errorf("unexpected GET responses: %v", bad)
	}
}

func TestServer_LRUCacheHit(t *testing.T) {
	server := newTestServer(t)
	data := []byte("test cache data")
	hash := "abc12300"

	if w := doPut(server, hash, bytes.NewReader(data)); w.Code != 200 {
		t.Fatalf("PUT failed: %d", w.Code)
	}
	for i := 0; i < 2; i++ {
		w := doGet(server, hash)
		if w.Code != 200 {
			t.Errorf("GET %d: expected status 200, got %d", i, w.Code)
		}
		if !bytes.Equal(w.Body.Bytes(), data) {
			t.Errorf("GET %d: data mismatch", i)
		}
	}
}

func TestServer_DiskPersistence(t *testing.T) {
	cacheDir := t.TempDir()
	server := newTestServer(t, withCacheDir(cacheDir))
	data := []byte("test cache data")
	hash := "0789abcd"

	if w := doPut(server, hash, bytes.NewReader(data)); w.Code != 200 {
		t.Fatalf("PUT failed: %d", w.Code)
	}

	// A new server on the same directory serves the artifact.
	restarted := newTestServer(t, withCacheDir(cacheDir))
	w := doGet(restarted, hash)
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("GET after restart = %d %q, want 200 with the data", w.Code, w.Body.Bytes())
	}
}

func TestServer_LazyLoading(t *testing.T) {
	cacheDir := t.TempDir()
	data := []byte("test cache data")
	hash := "def45600"
	if err := os.WriteFile(filepath.Join(cacheDir, hash), data, 0o644); err != nil {
		t.Fatalf("Failed to save artifact to disk: %v", err)
	}
	server := newTestServer(t, withCacheDir(cacheDir))

	if _, ok := server.lruCache.Get(hash); ok {
		t.Error("Artifact should not be in LRU cache yet")
	}

	w := doGet(server, hash)
	if w.Code != 200 {
		t.Errorf("Expected status 200, got %d", w.Code)
	}
	if !bytes.Equal(w.Body.Bytes(), data) {
		t.Errorf("Data mismatch after lazy loading")
	}
	if _, ok := server.lruCache.Get(hash); !ok {
		t.Error("Artifact should be in LRU cache after lazy load")
	}
}

func TestHandleReady_Success(t *testing.T) {
	server := newTestServer(t)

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
	server := newTestServer(t)
	handler := http.HandlerFunc(server.HandleReady)

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d even without auth, got %d", 200, w.Code)
	}
}

func TestHandleReady_NotReady(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := NewCacheServer(Options{Token: testToken, MaxArtifactSize: testMaxSize, CacheDir: path, MaxMemory: testMaxMemory})

	err := server.InitCache()
	if err == nil {
		t.Fatal("Expected InitCache to fail with invalid directory")
	}
	if errors.Unwrap(err) == nil {
		t.Errorf("expected a wrapped error, got %v", err)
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
	server := NewCacheServer(Options{Token: testToken, MaxArtifactSize: testMaxSize, CacheDir: t.TempDir(), MaxMemory: testMaxMemory})

	req := httptest.NewRequest("GET", "/ready", nil)
	w := httptest.NewRecorder()
	server.HandleReady(w, req)

	if w.Code != 503 {
		t.Errorf("Expected status %d (Service Unavailable) before init, got %d", 503, w.Code)
	}
}
