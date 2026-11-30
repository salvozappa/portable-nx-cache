package config

import (
	"fmt"
	"log/slog"
	"math"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Token           string
	Port            string
	MaxArtifactSize int64
	CacheDir        string
	MaxMemory       int64
	MaxAge          time.Duration // artifacts older than this are deleted at startup
	MaxDiskSize     int64         // cap on the total size of the artifacts on disk
	LogLevel        slog.Level
}

// maxAgeDays is the largest accepted PORTABLE_NX_CACHE_MAX_AGE_DAYS, about
// 100 years.
const maxAgeDays = 36500

// LoadConfig reads the configuration from the environment.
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

	maxAge := 7 * 24 * time.Hour // Default: 7 days
	if maxAgeStr := os.Getenv("PORTABLE_NX_CACHE_MAX_AGE_DAYS"); maxAgeStr != "" {
		days, err := strconv.Atoi(strings.TrimSpace(maxAgeStr))
		// The upper bound keeps the duration from overflowing.
		if err != nil || days <= 0 || days > maxAgeDays {
			return nil, fmt.Errorf("invalid PORTABLE_NX_CACHE_MAX_AGE_DAYS: %q is not a positive whole number of days", maxAgeStr)
		}
		maxAge = time.Duration(days) * 24 * time.Hour
	}

	maxDiskSize := int64(500 * 1024 * 1024) // Default: 500MB
	if maxDiskSizeStr := os.Getenv("PORTABLE_NX_CACHE_MAX_DISK_SIZE"); maxDiskSizeStr != "" {
		parsed, err := parseSize(maxDiskSizeStr)
		if err != nil {
			return nil, fmt.Errorf("invalid PORTABLE_NX_CACHE_MAX_DISK_SIZE: %v", err)
		}
		maxDiskSize = parsed
	}
	if maxDiskSize < maxSize {
		return nil, fmt.Errorf("PORTABLE_NX_CACHE_MAX_DISK_SIZE (%d bytes) must be at least PORTABLE_NX_CACHE_MAX_ARTIFACT_SIZE (%d bytes)", maxDiskSize, maxSize)
	}

	logLevel := slog.LevelInfo
	if logLevelStr := os.Getenv("PORTABLE_NX_CACHE_LOG_LEVEL"); logLevelStr != "" {
		parsed, err := parseLogLevel(logLevelStr)
		if err != nil {
			return nil, fmt.Errorf("invalid PORTABLE_NX_CACHE_LOG_LEVEL: %v", err)
		}
		logLevel = parsed
	}

	return &Config{
		Token:           token,
		Port:            port,
		MaxArtifactSize: maxSize,
		CacheDir:        cacheDir,
		MaxMemory:       maxMemory,
		MaxAge:          maxAge,
		MaxDiskSize:     maxDiskSize,
		LogLevel:        logLevel,
	}, nil
}

// parseLogLevel accepts debug, info, warn and error, in any case. Unlike
// slog.Level's UnmarshalText, it rejects offsets such as "info+2".
func parseLogLevel(s string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, fmt.Errorf("%q is not one of debug, info, warn, error", s)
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
	if value > math.MaxInt64/multiplier {
		return 0, fmt.Errorf("size is too large")
	}

	return value * multiplier, nil
}
