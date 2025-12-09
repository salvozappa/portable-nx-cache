package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewCacheServer(t *testing.T) {
	token := "test-token"
	server := NewCacheServer(token)

	if server.token != token {
		t.Errorf("Expected token %s, got %s", token, server.token)
	}

	if server.store == nil {
		t.Error("Expected store to be initialized")
	}
}

func TestAuthMiddleware_MissingToken(t *testing.T) {
	server := NewCacheServer("test-token")
	handler := server.authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/1234567890123456789", nil)
	w := httptest.NewRecorder()

	handler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("Expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Missing authentication token")) {
		t.Errorf("Expected error message about missing token, got %s", w.Body.String())
	}
}

func TestAuthMiddleware_InvalidTokenFormat(t *testing.T) {
	server := NewCacheServer("test-token")
	handler := server.authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/1234567890123456789", nil)
	req.Header.Set("Authorization", "InvalidFormat")
	w := httptest.NewRecorder()

	handler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("Expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestAuthMiddleware_WrongToken(t *testing.T) {
	server := NewCacheServer("test-token")
	handler := server.authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/1234567890123456789", nil)
	req.Header.Set("Authorization", "Bearer wrong-token")
	w := httptest.NewRecorder()

	handler(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("Expected status %d, got %d", http.StatusUnauthorized, w.Code)
	}
}

func TestAuthMiddleware_ValidToken(t *testing.T) {
	server := NewCacheServer("test-token")
	handlerCalled := false
	handler := server.authMiddleware(func(w http.ResponseWriter, r *http.Request) {
		handlerCalled = true
		w.WriteHeader(http.StatusOK)
	})

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/1234567890123456789", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	handler(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status %d, got %d", http.StatusOK, w.Code)
	}

	if !handlerCalled {
		t.Error("Expected handler to be called with valid token")
	}
}

func TestHandlePut_Success(t *testing.T) {
	server := NewCacheServer("test-token")
	data := []byte("test cache data")

	req := httptest.NewRequest(http.MethodPut, "/v1/cache/1234567890123456789", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status %d, got %d", http.StatusOK, w.Code)
	}

	if !bytes.Equal(server.store["1234567890123456789"], data) {
		t.Errorf("Expected data to be stored")
	}
}

func TestHandlePut_Conflict(t *testing.T) {
	server := NewCacheServer("test-token")
	data := []byte("test cache data")
	hash := "1234567890123456789"

	server.store[hash] = data

	req := httptest.NewRequest(http.MethodPut, "/v1/cache/"+hash, bytes.NewReader([]byte("new data")))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("Expected status %d, got %d", http.StatusConflict, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Cannot override an existing record")) {
		t.Errorf("Expected error message about conflict, got %s", w.Body.String())
	}
}

func TestHandlePut_InvalidHash(t *testing.T) {
	server := NewCacheServer("test-token")
	data := []byte("test cache data")

	req := httptest.NewRequest(http.MethodPut, "/v1/invalid/path", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
	}
}

func TestHandleGet_Success(t *testing.T) {
	server := NewCacheServer("test-token")
	data := []byte("test cache data")
	hash := "1234567890123456789"

	server.store[hash] = data

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/"+hash, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("Expected status %d, got %d", http.StatusOK, w.Code)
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
	server := NewCacheServer("test-token")

	req := httptest.NewRequest(http.MethodGet, "/v1/cache/9999999999999999999", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("Expected status %d, got %d", http.StatusNotFound, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("The record was not found")) {
		t.Errorf("Expected error message about not found, got %s", w.Body.String())
	}
}

func TestHandleGet_InvalidHash(t *testing.T) {
	server := NewCacheServer("test-token")

	req := httptest.NewRequest(http.MethodGet, "/v1/invalid/path", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("Expected status %d, got %d", http.StatusBadRequest, w.Code)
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
	server := NewCacheServer("test-token")
	numGoroutines := 100

	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			hash := "1234567890123456789"
			data := []byte("concurrent test data")

			if id%2 == 0 {
				req := httptest.NewRequest(http.MethodPut, "/v1/cache/"+hash, bytes.NewReader(data))
				w := httptest.NewRecorder()
				server.handlePut(w, req)
			} else {
				req := httptest.NewRequest(http.MethodGet, "/v1/cache/"+hash, nil)
				w := httptest.NewRecorder()
				server.handleGet(w, req)
			}

			done <- true
		}(i)
	}

	for i := 0; i < numGoroutines; i++ {
		<-done
	}
}
