package main

import (
	"bytes"
	"net/http/httptest"
	"testing"
)

func TestNewCacheServer(t *testing.T) {
	token := "test-token"
	maxSize := int64(50 * 1024 * 1024)
	server := NewCacheServer(token, maxSize)

	if server.token != token {
		t.Errorf("Expected token %s, got %s", token, server.token)
	}

	if server.store == nil {
		t.Error("Expected store to be initialized")
	}

	if server.maxArtifactSize != maxSize {
		t.Errorf("Expected maxArtifactSize %d, got %d", maxSize, server.maxArtifactSize)
	}
}

func TestHandlePut_Success(t *testing.T) {
	server := NewCacheServer("test-token", 50*1024*1024)
	data := []byte("test cache data")

	req := httptest.NewRequest("PUT", "/v1/cache/1234567890123456789", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != 200 {
		t.Errorf("Expected status %d, got %d", 200, w.Code)
	}

	if !bytes.Equal(server.store["1234567890123456789"], data) {
		t.Errorf("Expected data to be stored")
	}
}

func TestHandlePut_Conflict(t *testing.T) {
	server := NewCacheServer("test-token", 50*1024*1024)
	data := []byte("test cache data")
	hash := "1234567890123456789"

	server.store[hash] = data

	req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader([]byte("new data")))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != 409 {
		t.Errorf("Expected status %d, got %d", 409, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Cannot override an existing record")) {
		t.Errorf("Expected error message about conflict, got %s", w.Body.String())
	}
}

func TestHandlePut_InvalidHash(t *testing.T) {
	server := NewCacheServer("test-token", 50*1024*1024)
	data := []byte("test cache data")

	req := httptest.NewRequest("PUT", "/v1/invalid/path", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != 400 {
		t.Errorf("Expected status %d, got %d", 400, w.Code)
	}
}

func TestHandlePut_ExceedsMaxSize(t *testing.T) {
	maxSize := int64(1024) // 1KB limit
	server := NewCacheServer("test-token", maxSize)

	// Create data larger than max size (2KB)
	data := make([]byte, 2048)
	for i := range data {
		data[i] = byte(i % 256)
	}

	req := httptest.NewRequest("PUT", "/v1/cache/1234567890123456789", bytes.NewReader(data))
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handlePut(w, req)

	if w.Code != 413 {
		t.Errorf("Expected status %d (Request Entity Too Large), got %d", 413, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("Artifact size exceeds maximum allowed size")) {
		t.Errorf("Expected error message about size limit, got %s", w.Body.String())
	}

	// Verify data was not stored
	if _, exists := server.store["1234567890123456789"]; exists {
		t.Error("Expected data not to be stored when size limit is exceeded")
	}
}

func TestHandleGet_Success(t *testing.T) {
	server := NewCacheServer("test-token", 50*1024*1024)
	data := []byte("test cache data")
	hash := "1234567890123456789"

	server.store[hash] = data

	req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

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
	server := NewCacheServer("test-token", 50*1024*1024)

	req := httptest.NewRequest("GET", "/v1/cache/9999999999999999999", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

	if w.Code != 404 {
		t.Errorf("Expected status %d, got %d", 404, w.Code)
	}

	if !bytes.Contains(w.Body.Bytes(), []byte("The record was not found")) {
		t.Errorf("Expected error message about not found, got %s", w.Body.String())
	}
}

func TestHandleGet_InvalidHash(t *testing.T) {
	server := NewCacheServer("test-token", 50*1024*1024)

	req := httptest.NewRequest("GET", "/v1/invalid/path", nil)
	req.Header.Set("Authorization", "Bearer test-token")
	w := httptest.NewRecorder()

	server.handleGet(w, req)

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
	server := NewCacheServer("test-token", 50*1024*1024)
	numGoroutines := 100

	done := make(chan bool, numGoroutines)

	for i := 0; i < numGoroutines; i++ {
		go func(id int) {
			hash := "1234567890123456789"
			data := []byte("concurrent test data")

			if id%2 == 0 {
				req := httptest.NewRequest("PUT", "/v1/cache/"+hash, bytes.NewReader(data))
				w := httptest.NewRecorder()
				server.handlePut(w, req)
			} else {
				req := httptest.NewRequest("GET", "/v1/cache/"+hash, nil)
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
