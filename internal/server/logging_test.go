package server

import (
	"bytes"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer safe for concurrent writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// lines returns the non-empty log lines.
func (b *syncBuffer) lines() []string {
	var out []string
	for _, l := range strings.Split(b.String(), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// withLogger makes the test server log to a buffer at level.
func withLogger(buf *syncBuffer, level slog.Level) func(*Options) {
	return func(o *Options) {
		o.Logger = slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: level}))
	}
}

// serve sends a request through the full handler (mux, auth, logging).
func serve(cs *CacheServer, method, path, auth string, body []byte) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	cs.Handler().ServeHTTP(w, req)
	return w
}

// linesWith returns the lines that contain every one of parts.
func linesWith(lines []string, parts ...string) []string {
	var out []string
outer:
	for _, l := range lines {
		for _, p := range parts {
			if !strings.Contains(l, p) {
				continue outer
			}
		}
		out = append(out, l)
	}
	return out
}

func TestLogRequests(t *testing.T) {
	var buf syncBuffer
	cs := newTestServer(t, withLogger(&buf, slog.LevelInfo))
	data := []byte("some artifact")

	if w := serve(cs, "PUT", "/v1/cache/abc12300", "Bearer "+testToken, data); w.Code != 200 {
		t.Fatalf("PUT = %d", w.Code)
	}
	if w := serve(cs, "GET", "/v1/cache/abc12300", "Bearer "+testToken, nil); w.Code != 200 {
		t.Fatalf("GET = %d", w.Code)
	}
	if w := serve(cs, "GET", "/ready", "", nil); w.Code != 200 {
		t.Fatalf("ready = %d", w.Code)
	}

	lines := buf.lines()
	put := linesWith(lines, "msg=request", "method=PUT")
	if len(put) != 1 {
		t.Fatalf("PUT request lines = %v", put)
	}
	for _, want := range []string{"level=INFO", "status=200", "hash=abc12300", "bytes_in=13", "bytes_out=0", "path=/v1/cache/abc12300", "duration_ms=", "remote_addr="} {
		if !strings.Contains(put[0], want) {
			t.Errorf("PUT line %q lacks %q", put[0], want)
		}
	}
	get := linesWith(lines, "msg=request", "method=GET", "hash=abc12300")
	if len(get) != 1 {
		t.Fatalf("GET request lines = %v", get)
	}
	for _, want := range []string{"level=INFO", "status=200", "bytes_out=13"} {
		if !strings.Contains(get[0], want) {
			t.Errorf("GET line %q lacks %q", get[0], want)
		}
	}
	if ready := linesWith(lines, "path=/ready"); len(ready) != 0 {
		t.Errorf("/ready logged at info: %v", ready)
	}

	// At debug level, /ready is logged.
	var debugBuf syncBuffer
	cs = newTestServer(t, withLogger(&debugBuf, slog.LevelDebug))
	serve(cs, "GET", "/ready", "", nil)
	if ready := linesWith(debugBuf.lines(), "msg=request", "path=/ready", "level=DEBUG"); len(ready) != 1 {
		t.Errorf("/ready at debug: %v", debugBuf.lines())
	}
}

func TestLogs_NeverContainToken(t *testing.T) {
	var buf syncBuffer
	cs := newTestServer(t, withLogger(&buf, slog.LevelDebug))

	serve(cs, "PUT", "/v1/cache/abc12300", "Bearer "+testToken, []byte("data"))
	serve(cs, "GET", "/v1/cache/abc12300", "Bearer "+testToken, nil)
	serve(cs, "GET", "/v1/cache/abc12300", "Bearer secret-wrong", nil)
	serve(cs, "GET", "/v1/cache/abc12300", "Basic "+testToken, nil)

	out := buf.String()
	for _, secret := range []string{testToken, "secret-wrong"} {
		if strings.Contains(out, secret) {
			t.Errorf("log contains %q:\n%s", secret, out)
		}
	}
}

func TestLogs_AuthReasons(t *testing.T) {
	tests := []struct {
		auth   string
		reason string
	}{
		{"", "reason=missing"},
		{"Basic x", "reason=format"},
		{"Bearer wrong", "reason=invalid"},
	}
	for _, tt := range tests {
		t.Run(tt.reason, func(t *testing.T) {
			var buf syncBuffer
			cs := newTestServer(t, withLogger(&buf, slog.LevelInfo))
			if w := serve(cs, "GET", "/v1/cache/abc12300", tt.auth, nil); w.Code != 401 {
				t.Fatalf("status = %d", w.Code)
			}
			got := linesWith(buf.lines(), "level=WARN", `msg="authentication failed"`, tt.reason, "method=GET", "path=/v1/cache/abc12300", "remote_addr=")
			if len(got) != 1 {
				t.Errorf("no auth warning with %s in:\n%s", tt.reason, buf.String())
			}
		})
	}
}

func TestLogs_RejectedUploads(t *testing.T) {
	var buf syncBuffer
	cs := newTestServer(t, withLogger(&buf, slog.LevelInfo), withMaxArtifactSize(4))
	auth := "Bearer " + testToken

	serve(cs, "PUT", "/v1/cache/xyz12345", auth, []byte("x"))
	serve(cs, "PUT", "/v1/cache/abc12300", auth, []byte("12345"))
	serve(cs, "PUT", "/v1/cache/abc12300", auth, nil)
	serve(cs, "PUT", "/v1/cache/abc12300", auth, []byte("1"))
	serve(cs, "PUT", "/v1/cache/abc12300", auth, []byte("2"))

	for _, reason := range []string{"invalid_hash", "too_large", "empty", "exists"} {
		if got := linesWith(buf.lines(), "level=WARN", `msg="upload rejected"`, "reason="+reason); len(got) != 1 {
			t.Errorf("reason=%s: %d lines in:\n%s", reason, len(got), buf.String())
		}
	}
}

func TestLogs_StartupEviction(t *testing.T) {
	cacheDir := t.TempDir()
	old := time.Now().Add(-8 * 24 * time.Hour)
	path := filepath.Join(cacheDir, "0dd00001")
	if err := os.WriteFile(path, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	var buf syncBuffer
	newTestServer(t, withCacheDir(cacheDir), withLogger(&buf, slog.LevelInfo), func(o *Options) {
		o.MaxAge = 7 * 24 * time.Hour
	})

	got := linesWith(buf.lines(), `msg="startup eviction finished"`)
	if len(got) != 1 {
		t.Fatalf("eviction lines: %v", buf.lines())
	}
	for _, want := range []string{"entries_before=1", "entries_after=0", "bytes_before=4", "bytes_after=0", "age_deleted=1", "size_deleted=0", "delete_failures=0", "duration_ms="} {
		if !strings.Contains(got[0], want) {
			t.Errorf("eviction line %q lacks %q", got[0], want)
		}
	}
	if opened := linesWith(buf.lines(), `msg="cache directory opened"`, "entries=1", "oldest_artifact_age="); len(opened) != 1 {
		t.Errorf("no cache directory line in:\n%s", buf.String())
	}
}
