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
