package server

import (
	"net/http"
	"strings"
)

// AuthMiddleware requires "Authorization: Bearer <token>". Failures are
// logged with their reason, never with the token or the header.
func (cs *CacheServer) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			cs.authFailed(w, r, "missing", "Missing authentication token")
			return
		}

		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			cs.authFailed(w, r, "format", "Invalid authentication token format")
			return
		}

		if parts[1] != cs.token {
			cs.authFailed(w, r, "invalid", "Invalid authentication token")
			return
		}

		next(w, r)
	}
}

func (cs *CacheServer) authFailed(w http.ResponseWriter, r *http.Request, reason, message string) {
	cs.logger.Warn("authentication failed",
		"reason", reason,
		"method", r.Method,
		"path", r.URL.Path,
		"remote_addr", r.RemoteAddr,
	)
	http.Error(w, message, http.StatusUnauthorized)
}
