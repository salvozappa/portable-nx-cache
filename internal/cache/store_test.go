package cache

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// openTestStore opens a store in dir, failing the test on error.
func openTestStore(t *testing.T, dir string, opts StoreOptions) (*DiskStore, OpenStats) {
	t.Helper()
	s, stats, err := OpenDiskStore(dir, opts)
	if err != nil {
		t.Fatalf("OpenDiskStore: %v", err)
	}
	return s, stats
}

// mustSave reserves hash and saves data, failing the test on error.
func mustSave(t *testing.T, s *DiskStore, hash string, data []byte) []string {
	t.Helper()
	release, err := s.Reserve(hash)
	if err != nil {
		t.Fatalf("Reserve(%s): %v", hash, err)
	}
	defer release()
	evicted, err := s.Save(hash, data)
	if err != nil {
		t.Fatalf("Save(%s): %v", hash, err)
	}
	return evicted
}

// writeFile creates a file in dir, failing the test on error.
func writeFile(t *testing.T, dir, name string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// listDir returns the sorted names in dir.
func listDir(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// tempFiles returns the names of temporary upload files in dir.
func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	for _, name := range listDir(t, dir) {
		if strings.HasPrefix(name, tempPrefix) {
			out = append(out, name)
		}
	}
	return out
}

func TestStore_SaveAndLoad(t *testing.T) {
	s, _ := openTestStore(t, t.TempDir(), StoreOptions{})
	data := []byte("test artifact data")

	mustSave(t, s, "abc12300", data)

	loaded, err := s.Load("abc12300")
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !bytes.Equal(loaded, data) {
		t.Errorf("Load = %q, want %q", loaded, data)
	}
	if !s.Exists("abc12300") {
		t.Error("Exists = false after Save")
	}
	if n, b := s.Stats(); n != 1 || b != int64(len(data)) {
		t.Errorf("Stats = %d, %d; want 1, %d", n, b, len(data))
	}
}

func TestStore_LoadNotFound(t *testing.T) {
	s, _ := openTestStore(t, t.TempDir(), StoreOptions{})
	if _, err := s.Load("99999999"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load error = %v, want ErrNotFound", err)
	}
}

func TestStore_LoadFileDeletedOutside(t *testing.T) {
	dir := t.TempDir()
	s, _ := openTestStore(t, dir, StoreOptions{})
	mustSave(t, s, "abc12300", []byte("data"))
	if err := os.Remove(filepath.Join(dir, "abc12300")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load("abc12300"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load error = %v, want ErrNotFound", err)
	}
	if s.Exists("abc12300") {
		t.Error("stale entry was not removed")
	}
	if n, b := s.Stats(); n != 0 || b != 0 {
		t.Errorf("Stats = %d, %d; want 0, 0", n, b)
	}
}

func TestStore_InvalidHash(t *testing.T) {
	parent := t.TempDir()
	s, _ := openTestStore(t, filepath.Join(parent, "cache"), StoreOptions{})

	if _, err := s.Save("..", []byte("data")); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("Save(..) error = %v, want ErrInvalidHash", err)
	}
	if _, err := s.Load(".."); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("Load(..) error = %v, want ErrInvalidHash", err)
	}
	if _, err := s.Reserve(".."); !errors.Is(err, ErrInvalidHash) {
		t.Errorf("Reserve(..) error = %v, want ErrInvalidHash", err)
	}
	if names := listDir(t, parent); !slices.Equal(names, []string{"cache"}) {
		t.Errorf("parent contains %v, want [cache]", names)
	}
}

func TestStore_SaveIsAtomic(t *testing.T) {
	dir := t.TempDir()
	s, _ := openTestStore(t, dir, StoreOptions{})
	data := bytes.Repeat([]byte("x"), 100_000)

	mustSave(t, s, "abc12300", data)

	got, err := os.ReadFile(filepath.Join(dir, "abc12300"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, data) {
		t.Error("file content differs from saved data")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(filepath.Join(dir, "abc12300"))
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o644 {
			t.Errorf("mode = %o, want 644", mode)
		}
	}
	if tmp := tempFiles(t, dir); len(tmp) != 0 {
		t.Errorf("temporary files left: %v", tmp)
	}
}

func TestStore_ReserveConflict(t *testing.T) {
	s, _ := openTestStore(t, t.TempDir(), StoreOptions{})

	release, err := s.Reserve("abc12300")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reserve("abc12300"); !errors.Is(err, ErrExists) {
		t.Errorf("second Reserve error = %v, want ErrExists", err)
	}
	release()
	release() // harmless

	release, err = s.Reserve("abc12300")
	if err != nil {
		t.Fatalf("Reserve after release: %v", err)
	}
	if _, err := s.Save("abc12300", []byte("data")); err != nil {
		t.Fatal(err)
	}
	release()
	if _, err := s.Reserve("abc12300"); !errors.Is(err, ErrExists) {
		t.Errorf("Reserve after Save error = %v, want ErrExists", err)
	}
}

func TestStore_FailedWriteLeavesNoFile(t *testing.T) {
	dir := t.TempDir()
	s, _ := openTestStore(t, dir, StoreOptions{})
	s.writeData = func(f *os.File, data []byte) error {
		if _, err := f.Write(data[:len(data)/2]); err != nil {
			return err
		}
		return syscall.ENOSPC
	}

	release, err := s.Reserve("abc12300")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Save("abc12300", []byte("some artifact data"))
	release()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("Save error = %v, want ENOSPC", err)
	}
	if names := listDir(t, dir); len(names) != 0 {
		t.Errorf("cache dir contains %v, want nothing", names)
	}
	if n, b := s.Stats(); n != 0 || b != 0 {
		t.Errorf("Stats = %d, %d; want 0, 0", n, b)
	}
	if _, err := s.Load("abc12300"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Load error = %v, want ErrNotFound", err)
	}
}

func TestOpenDiskStore_Scan(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, dir, "aaaa0001", []byte("1234"))
	writeFile(t, dir, "aaaa0002", []byte("123456"))
	writeFile(t, dir, ".upload-12345678-999", []byte("partial"))
	writeFile(t, dir, "not-a-hash", []byte("user file"))
	writeFile(t, dir, ".hidden", []byte("hidden"))
	if err := os.Mkdir(filepath.Join(dir, "bbbb0001"), 0o755); err != nil {
		t.Fatal(err)
	}

	s, stats := openTestStore(t, dir, StoreOptions{})

	if stats.Entries != 2 || stats.Bytes != 10 {
		t.Errorf("Entries, Bytes = %d, %d; want 2, 10", stats.Entries, stats.Bytes)
	}
	if stats.TempFilesRemoved != 1 {
		t.Errorf("TempFilesRemoved = %d, want 1", stats.TempFilesRemoved)
	}
	if stats.IgnoredFiles != 3 {
		t.Errorf("IgnoredFiles = %d, want 3", stats.IgnoredFiles)
	}
	if stats.OldestModTime.IsZero() {
		t.Error("OldestModTime is zero")
	}
	want := []string{".hidden", "aaaa0001", "aaaa0002", "bbbb0001", "not-a-hash"}
	if names := listDir(t, dir); !slices.Equal(names, want) {
		t.Errorf("cache dir = %v, want %v", names, want)
	}
	if !s.Exists("aaaa0001") || !s.Exists("aaaa0002") || s.Exists("bbbb0001") {
		t.Error("index doesn't match the artifact files")
	}
}

func TestOpenDiskStore_CreatesDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "cache", "dir")
	openTestStore(t, dir, StoreOptions{})
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("directory not created: %v", err)
	}
	if !info.IsDir() {
		t.Error("expected a directory")
	}
}

func TestOpenDiskStore_PathIsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	writeFile(t, filepath.Dir(path), "file", []byte("x"))
	if _, _, err := OpenDiskStore(path, StoreOptions{}); err == nil {
		t.Error("expected an error when the cache path is a regular file")
	}
}
