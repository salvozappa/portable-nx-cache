package main

import (
	"os"
	"testing"
)

func TestLoadConfig_Success(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_PORT", "9090")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_PORT")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if config.Token != "test-token" {
		t.Errorf("Expected token 'test-token', got '%s'", config.Token)
	}

	if config.Port != "9090" {
		t.Errorf("Expected port '9090', got '%s'", config.Port)
	}
}

func TestLoadConfig_MissingToken(t *testing.T) {
	os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")

	config, err := LoadConfig()
	if err == nil {
		t.Error("Expected error for missing token, got nil")
	}

	if config != nil {
		t.Error("Expected nil config when token is missing")
	}

	expectedError := "PORTABLE_NX_CACHE_TOKEN environment variable is required"
	if err.Error() != expectedError {
		t.Errorf("Expected error '%s', got '%s'", expectedError, err.Error())
	}
}

func TestLoadConfig_DefaultPort(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Unsetenv("PORTABLE_NX_CACHE_PORT")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if config.Port != "8080" {
		t.Errorf("Expected default port '8080', got '%s'", config.Port)
	}
}

func TestLoadConfig_DefaultMaxArtifactSize(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Unsetenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedSize := int64(50 * 1024 * 1024) // 50MB
	if config.MaxArtifactSize != expectedSize {
		t.Errorf("Expected default max artifact size %d, got %d", expectedSize, config.MaxArtifactSize)
	}
}

func TestLoadConfig_CustomMaxArtifactSize(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE", "100MB")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedSize := int64(100 * 1024 * 1024) // 100MB
	if config.MaxArtifactSize != expectedSize {
		t.Errorf("Expected max artifact size %d, got %d", expectedSize, config.MaxArtifactSize)
	}
}

func TestLoadConfig_InvalidMaxArtifactSize(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE", "invalid")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE")

	config, err := LoadConfig()
	if err == nil {
		t.Error("Expected error for invalid max artifact size, got nil")
	}

	if config != nil {
		t.Error("Expected nil config when max artifact size is invalid")
	}
}

func TestParseSize(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
		hasError bool
	}{
		{"50MB", 50 * 1024 * 1024, false},
		{"100MB", 100 * 1024 * 1024, false},
		{"1GB", 1024 * 1024 * 1024, false},
		{"512KB", 512 * 1024, false},
		{"1024B", 1024, false},
		{"1024", 1024, false},
		{"50 MB", 50 * 1024 * 1024, false},
		{"invalid", 0, true},
		{"-10MB", 0, true},
		{"0MB", 0, true},
	}

	for _, tt := range tests {
		result, err := parseSize(tt.input)
		if tt.hasError {
			if err == nil {
				t.Errorf("parseSize(%s) expected error, got nil", tt.input)
			}
		} else {
			if err != nil {
				t.Errorf("parseSize(%s) unexpected error: %v", tt.input, err)
			}
			if result != tt.expected {
				t.Errorf("parseSize(%s) = %d; expected %d", tt.input, result, tt.expected)
			}
		}
	}
}
