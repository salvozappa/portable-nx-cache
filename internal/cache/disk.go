package cache

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ErrInvalidHash is returned for a hash that fails ValidHash.
var ErrInvalidHash = errors.New("invalid hash")

// ensureCacheDir creates the cache directory if it doesn't exist
func ensureCacheDir(cacheDir string) error {
	return os.MkdirAll(cacheDir, 0755)
}

// ListCacheKeys returns all cache keys (hashes) found in the cache directory
func ListCacheKeys(cacheDir string) ([]string, error) {
	if err := ensureCacheDir(cacheDir); err != nil {
		return nil, fmt.Errorf("failed to create cache directory: %w", err)
	}

	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		return nil, fmt.Errorf("failed to read cache directory: %w", err)
	}

	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		// Skip directories, hidden files and anything that isn't named like
		// an artifact.
		if entry.IsDir() || !ValidHash(entry.Name()) {
			continue
		}
		keys = append(keys, entry.Name())
	}

	return keys, nil
}

// LoadArtifact reads a single artifact from disk
func LoadArtifact(cacheDir, hash string) ([]byte, error) {
	if !ValidHash(hash) {
		return nil, ErrInvalidHash
	}
	path := filepath.Join(cacheDir, hash)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// SaveArtifact writes a single artifact to disk
func SaveArtifact(cacheDir, hash string, data []byte) error {
	if !ValidHash(hash) {
		return ErrInvalidHash
	}
	if err := ensureCacheDir(cacheDir); err != nil {
		return fmt.Errorf("failed to create cache directory: %w", err)
	}

	path := filepath.Join(cacheDir, hash)
	if err := os.WriteFile(path, data, 0644); err != nil {
		return fmt.Errorf("failed to write artifact: %w", err)
	}
	return nil
}
