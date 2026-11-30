package config

import (
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"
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
		{"8589934592GB", 0, true},
		{"8589934591GB", 8589934591 * 1024 * 1024 * 1024, false},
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

func TestLoadConfig_DefaultCacheDir(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Unsetenv("PORTABLE_NX_CACHE_DIR")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedDir := "./.portable-nx-cache"
	if config.CacheDir != expectedDir {
		t.Errorf("Expected default cache dir '%s', got '%s'", expectedDir, config.CacheDir)
	}
}

func TestLoadConfig_CustomCacheDir(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_DIR", "/tmp/custom-cache")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_DIR")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	if config.CacheDir != "/tmp/custom-cache" {
		t.Errorf("Expected cache dir '/tmp/custom-cache', got '%s'", config.CacheDir)
	}
}

func TestLoadConfig_DefaultMaxMemory(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Unsetenv("PORTABLE_NX_CACHE_MAX_MEMORY")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedMemory := int64(500 * 1024 * 1024) // 500MB
	if config.MaxMemory != expectedMemory {
		t.Errorf("Expected default max memory %d, got %d", expectedMemory, config.MaxMemory)
	}
}

func TestLoadConfig_CustomMaxMemory(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_MAX_MEMORY", "1GB")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_MAX_MEMORY")

	config, err := LoadConfig()
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}

	expectedMemory := int64(1024 * 1024 * 1024) // 1GB
	if config.MaxMemory != expectedMemory {
		t.Errorf("Expected max memory %d, got %d", expectedMemory, config.MaxMemory)
	}
}

func TestLoadConfig_InvalidMaxMemory(t *testing.T) {
	os.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
	os.Setenv("PORTABLE_NX_CACHE_MAX_MEMORY", "invalid")
	defer os.Unsetenv("PORTABLE_NX_CACHE_TOKEN")
	defer os.Unsetenv("PORTABLE_NX_CACHE_MAX_MEMORY")

	config, err := LoadConfig()
	if err == nil {
		t.Error("Expected error for invalid max memory, got nil")
	}

	if config != nil {
		t.Error("Expected nil config when max memory is invalid")
	}
}

func TestLoadConfig_Eviction(t *testing.T) {
	tests := []struct {
		name        string
		maxAge      string
		maxDisk     string
		maxArtifact string
		wantAge     time.Duration
		wantDisk    int64
		wantErr     string // substring; empty means no error
	}{
		{name: "defaults", wantAge: 7 * 24 * time.Hour, wantDisk: 500 * 1024 * 1024},
		{name: "custom", maxAge: "3", maxDisk: "2GB", wantAge: 3 * 24 * time.Hour, wantDisk: 2 * 1024 * 1024 * 1024},
		{name: "age zero", maxAge: "0", wantErr: "PORTABLE_NX_CACHE_MAX_AGE_DAYS"},
		{name: "age negative", maxAge: "-1", wantErr: "PORTABLE_NX_CACHE_MAX_AGE_DAYS"},
		{name: "age not a number", maxAge: "abc", wantErr: "PORTABLE_NX_CACHE_MAX_AGE_DAYS"},
		{name: "age fractional", maxAge: "1.5", wantErr: "PORTABLE_NX_CACHE_MAX_AGE_DAYS"},
		{name: "age overflow", maxAge: "213504", wantErr: "PORTABLE_NX_CACHE_MAX_AGE_DAYS"},
		{name: "age maximum", maxAge: "36500", wantAge: 36500 * 24 * time.Hour, wantDisk: 500 * 1024 * 1024},
		{name: "disk overflow", maxDisk: "17179869185GB", wantErr: "PORTABLE_NX_CACHE_MAX_DISK_SIZE"},
		{name: "disk zero", maxDisk: "0", wantErr: "PORTABLE_NX_CACHE_MAX_DISK_SIZE"},
		{name: "disk negative", maxDisk: "-1", wantErr: "PORTABLE_NX_CACHE_MAX_DISK_SIZE"},
		{name: "disk not a number", maxDisk: "abc", wantErr: "PORTABLE_NX_CACHE_MAX_DISK_SIZE"},
		{name: "disk smaller than artifact", maxDisk: "10MB", maxArtifact: "20MB", wantErr: "PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE"},
		{name: "disk equal to artifact", maxDisk: "20MB", maxArtifact: "20MB", wantAge: 7 * 24 * time.Hour, wantDisk: 20 * 1024 * 1024},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
			t.Setenv("PORTABLE_NX_CACHE_MAX_AGE_DAYS", tt.maxAge)
			t.Setenv("PORTABLE_NX_CACHE_MAX_DISK_SIZE", tt.maxDisk)
			t.Setenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE", tt.maxArtifact)

			cfg, err := LoadConfig()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("error = %v, want one mentioning %s", err, tt.wantErr)
				}
				if tt.name == "disk smaller than artifact" && !strings.Contains(err.Error(), "PORTABLE_NX_CACHE_MAX_DISK_SIZE") {
					t.Errorf("error %q doesn't name PORTABLE_NX_CACHE_MAX_DISK_SIZE", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.MaxAge != tt.wantAge {
				t.Errorf("MaxAge = %v, want %v", cfg.MaxAge, tt.wantAge)
			}
			if cfg.MaxDiskSize != tt.wantDisk {
				t.Errorf("MaxDiskSize = %d, want %d", cfg.MaxDiskSize, tt.wantDisk)
			}
		})
	}
}

func TestLoadConfig_LogLevel(t *testing.T) {
	tests := []struct {
		value   string
		want    slog.Level
		wantErr bool
	}{
		{"", slog.LevelInfo, false},
		{"debug", slog.LevelDebug, false},
		{"DEBUG", slog.LevelDebug, false},
		{"info", slog.LevelInfo, false},
		{"INFO", slog.LevelInfo, false},
		{"warn", slog.LevelWarn, false},
		{"WARN", slog.LevelWarn, false},
		{"error", slog.LevelError, false},
		{"Error", slog.LevelError, false},
		{"verbose", 0, true},
		{"info+2", 0, true},
		{"3", 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("PORTABLE_NX_CACHE_TOKEN", "test-token")
			t.Setenv("PORTABLE_NX_CACHE_LOG_LEVEL", tt.value)
			cfg, err := LoadConfig()
			if tt.wantErr {
				if err == nil || !strings.Contains(err.Error(), "PORTABLE_NX_CACHE_LOG_LEVEL") {
					t.Errorf("error = %v, want one naming PORTABLE_NX_CACHE_LOG_LEVEL", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.LogLevel != tt.want {
				t.Errorf("LogLevel = %v, want %v", cfg.LogLevel, tt.want)
			}
		})
	}
}
