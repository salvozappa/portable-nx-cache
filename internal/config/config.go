package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	Token           string
	Port            string
	MaxArtifactSize int64
	CacheDir        string
	MaxMemory       int64
}

func LoadConfig() (*Config, error) {
	token := os.Getenv("PORTABLE_NX_CACHE_TOKEN")
	if token == "" {
		return nil, fmt.Errorf("PORTABLE_NX_CACHE_TOKEN environment variable is required")
	}

	port := os.Getenv("PORTABLE_NX_CACHE_PORT")
	if port == "" {
		port = "8080"
	}

	maxSize := int64(50 * 1024 * 1024) // Default: 50MB
	if maxSizeStr := os.Getenv("PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE"); maxSizeStr != "" {
		parsed, err := parseSize(maxSizeStr)
		if err != nil {
			return nil, fmt.Errorf("invalid PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE: %v", err)
		}
		maxSize = parsed
	}

	cacheDir := os.Getenv("PORTABLE_NX_CACHE_DIR")
	if cacheDir == "" {
		cacheDir = "./.portable-nx-cache"
	}

	maxMemory := int64(500 * 1024 * 1024) // Default: 500MB
	if maxMemoryStr := os.Getenv("PORTABLE_NX_CACHE_MAX_MEMORY"); maxMemoryStr != "" {
		parsed, err := parseSize(maxMemoryStr)
		if err != nil {
			return nil, fmt.Errorf("invalid PORTABLE_NX_CACHE_MAX_MEMORY: %v", err)
		}
		maxMemory = parsed
	}

	return &Config{
		Token:           token,
		Port:            port,
		MaxArtifactSize: maxSize,
		CacheDir:        cacheDir,
		MaxMemory:       maxMemory,
	}, nil
}

func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(strings.ToUpper(s))

	// Handle common size suffixes
	multiplier := int64(1)
	if strings.HasSuffix(s, "KB") {
		multiplier = 1024
		s = strings.TrimSuffix(s, "KB")
	} else if strings.HasSuffix(s, "MB") {
		multiplier = 1024 * 1024
		s = strings.TrimSuffix(s, "MB")
	} else if strings.HasSuffix(s, "GB") {
		multiplier = 1024 * 1024 * 1024
		s = strings.TrimSuffix(s, "GB")
	} else if strings.HasSuffix(s, "B") {
		s = strings.TrimSuffix(s, "B")
	}

	s = strings.TrimSpace(s)
	value, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid size format: %s", s)
	}

	if value <= 0 {
		return 0, fmt.Errorf("size must be positive")
	}

	return value * multiplier, nil
}
