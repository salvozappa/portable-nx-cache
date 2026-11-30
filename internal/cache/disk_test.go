package cache

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveAndLoadArtifact(t *testing.T) {
	cacheDir := t.TempDir()

	hash := "abc12300"
	data := []byte("test artifact data")

	// Save artifact
	err := SaveArtifact(cacheDir, hash, data)
	if err != nil {
		t.Fatalf("Failed to save artifact: %v", err)
	}

	// Load artifact
	loaded, err := LoadArtifact(cacheDir, hash)
	if err != nil {
		t.Fatalf("Failed to load artifact: %v", err)
	}

	if string(loaded) != string(data) {
		t.Errorf("Expected %q, got %q", string(data), string(loaded))
	}
}

func TestListCacheKeys(t *testing.T) {
	cacheDir := t.TempDir()

	// Create some test files
	files := []string{"aaaa0001", "aaaa0002", "aaaa0003"}
	for _, file := range files {
		err := SaveArtifact(cacheDir, file, []byte("data"))
		if err != nil {
			t.Fatalf("Failed to create test file %s: %v", file, err)
		}
	}

	// List cache keys
	keys, err := ListCacheKeys(cacheDir)
	if err != nil {
		t.Fatalf("Failed to list cache keys: %v", err)
	}

	if len(keys) != len(files) {
		t.Errorf("Expected %d keys, got %d", len(files), len(keys))
	}

	// Verify all files are listed
	keyMap := make(map[string]bool)
	for _, key := range keys {
		keyMap[key] = true
	}

	for _, file := range files {
		if !keyMap[file] {
			t.Errorf("Expected to find %s in keys", file)
		}
	}
}

func TestLoadArtifact_NotFound(t *testing.T) {
	cacheDir := t.TempDir()

	_, err := LoadArtifact(cacheDir, "99999999")
	if err == nil {
		t.Error("Expected error when loading nonexistent artifact")
	}

	if !os.IsNotExist(err) {
		t.Errorf("Expected os.IsNotExist error, got %v", err)
	}
}

func TestEnsureCacheDir(t *testing.T) {
	tempDir := t.TempDir()
	cacheDir := filepath.Join(tempDir, "nested", "cache", "dir")

	// Directory should not exist yet
	_, err := os.Stat(cacheDir)
	if err == nil {
		t.Error("Directory should not exist yet")
	}

	// Ensure cache directory
	err = ensureCacheDir(cacheDir)
	if err != nil {
		t.Fatalf("Failed to create cache directory: %v", err)
	}

	// Directory should now exist
	stat, err := os.Stat(cacheDir)
	if err != nil {
		t.Fatalf("Directory should exist: %v", err)
	}

	if !stat.IsDir() {
		t.Error("Expected path to be a directory")
	}
}

func TestListCacheKeys_EmptyDirectory(t *testing.T) {
	cacheDir := t.TempDir()

	keys, err := ListCacheKeys(cacheDir)
	if err != nil {
		t.Fatalf("Failed to list cache keys: %v", err)
	}

	if len(keys) != 0 {
		t.Errorf("Expected 0 keys in empty directory, got %d", len(keys))
	}
}

func TestListCacheKeys_SkipsHiddenFiles(t *testing.T) {
	cacheDir := t.TempDir()

	// Create regular file
	err := SaveArtifact(cacheDir, "aaaa0001", []byte("data"))
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Create hidden file
	hiddenPath := filepath.Join(cacheDir, ".hidden")
	err = os.WriteFile(hiddenPath, []byte("hidden"), 0644)
	if err != nil {
		t.Fatalf("Failed to create hidden file: %v", err)
	}

	// List cache keys
	keys, err := ListCacheKeys(cacheDir)
	if err != nil {
		t.Fatalf("Failed to list cache keys: %v", err)
	}

	// Should only find the regular file
	if len(keys) != 1 {
		t.Errorf("Expected 1 key, got %d", len(keys))
	}

	if len(keys) > 0 && keys[0] != "aaaa0001" {
		t.Errorf("Expected aaaa0001, got %s", keys[0])
	}
}

func TestListCacheKeys_SkipsDirectories(t *testing.T) {
	cacheDir := t.TempDir()

	// Create regular file
	err := SaveArtifact(cacheDir, "aaaa0001", []byte("data"))
	if err != nil {
		t.Fatalf("Failed to create test file: %v", err)
	}

	// Create subdirectory
	subDir := filepath.Join(cacheDir, "subdir")
	err = os.Mkdir(subDir, 0755)
	if err != nil {
		t.Fatalf("Failed to create subdirectory: %v", err)
	}

	// List cache keys
	keys, err := ListCacheKeys(cacheDir)
	if err != nil {
		t.Fatalf("Failed to list cache keys: %v", err)
	}

	// Should only find the regular file
	if len(keys) != 1 {
		t.Errorf("Expected 1 key, got %d", len(keys))
	}

	if len(keys) > 0 && keys[0] != "aaaa0001" {
		t.Errorf("Expected aaaa0001, got %s", keys[0])
	}
}

func TestArtifact_InvalidHash(t *testing.T) {
	parent := t.TempDir()
	cacheDir := filepath.Join(parent, "cache")

	if err := SaveArtifact(cacheDir, "..", []byte("data")); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("SaveArtifact(..) error = %v, want ErrInvalidHash", err)
	}
	if _, err := LoadArtifact(cacheDir, ".."); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("LoadArtifact(..) error = %v, want ErrInvalidHash", err)
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 0 {
		t.Errorf("expected nothing created in %s, found %d entries", parent, len(entries))
	}
}

func TestListCacheKeys_SkipsInvalidNames(t *testing.T) {
	cacheDir := t.TempDir()
	if err := SaveArtifact(cacheDir, "aaaa0001", []byte("data")); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(cacheDir, "not-a-hash")
	if err := os.WriteFile(other, []byte("user file"), 0o644); err != nil {
		t.Fatal(err)
	}

	keys, err := ListCacheKeys(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0] != "aaaa0001" {
		t.Errorf("keys = %v, want [aaaa0001]", keys)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("not-a-hash was removed: %v", err)
	}
}
