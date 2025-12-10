package server

import (
	"net/http"
	"strings"
)

func (cs *CacheServer) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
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
