package server

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/salvozappa/portable-nx-cache/internal/cache"
)

// statusRecorder records the status code and the number of body bytes of a
// response.
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int64
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += int64(n)
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *statusRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

// LogRequests logs one line per request after it has been handled: at info
// level, except for /ready, which is polled during startup and is logged at
// debug level. Request headers are never logged, so the token isn't either.
func (cs *CacheServer) LogRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		hash := extractHash(r.URL.Path)
		if !cache.ValidHash(hash) {
			hash = ""
		}
		level := slog.LevelInfo
		if r.URL.Path == "/ready" {
			level = slog.LevelDebug
		}
		cs.logger.LogAttrs(r.Context(), level, "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.String("hash", hash),
			slog.Int("status", status),
			slog.Int64("bytes_in", r.ContentLength),
			slog.Int64("bytes_out", rec.bytes),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
			slog.String("remote_addr", r.RemoteAddr),
		)
	})
}

// Handler returns the server's routes, wrapped in request logging.
func (cs *CacheServer) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("PUT /v1/cache/", cs.AuthMiddleware(cs.HandlePut))
	mux.HandleFunc("GET /v1/cache/", cs.AuthMiddleware(cs.HandleGet))
	mux.HandleFunc("GET /ready", cs.HandleReady)
	return cs.LogRequests(mux)
}
