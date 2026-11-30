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
	"time"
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
func mustSave(t *testing.T, s *DiskStore, hash string, data []byte) EvictionResult {
	t.Helper()
	release, err := s.Reserve(hash)
	if err != nil {
		t.Fatalf("Reserve(%s): %v", hash, err)
	}
	defer release()
	res, err := s.Save(hash, data)
	if err != nil {
		t.Fatalf("Save(%s): %v", hash, err)
	}
	return res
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

const mib = 1024 * 1024

// writeAged creates an artifact file of size bytes with modification time
// mtime.
func writeAged(t *testing.T, dir, hash string, size int, mtime time.Time) {
	t.Helper()
	writeFile(t, dir, hash, bytes.Repeat([]byte{'x'}, size))
	if err := os.Chtimes(filepath.Join(dir, hash), mtime, mtime); err != nil {
		t.Fatal(err)
	}
}

// fileExists reports whether dir/name exists.
func fileExists(t *testing.T, dir, name string) bool {
	t.Helper()
	_, err := os.Stat(filepath.Join(dir, name))
	return err == nil
}

func TestEvictOnStartup_Age(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	old := []string{"0dd00001", "0dd00002", "0dd00003"}
	young := []string{"1e000001", "1e000002"}
	for _, h := range old {
		writeAged(t, dir, h, 1024, now.Add(-8*24*time.Hour))
	}
	for _, h := range young {
		writeAged(t, dir, h, 1024, now.Add(-24*time.Hour))
	}

	s, _ := openTestStore(t, dir, StoreOptions{MaxAge: 7 * 24 * time.Hour, MaxSize: 100 * mib})
	s.now = func() time.Time { return now }
	res := s.EvictOnStartup()

	if res.AgeDeleted != 3 || res.SizeDeleted != 0 {
		t.Errorf("AgeDeleted, SizeDeleted = %d, %d; want 3, 0", res.AgeDeleted, res.SizeDeleted)
	}
	if res.EntriesBefore != 5 || res.EntriesAfter != 2 || res.BytesBefore != 5*1024 || res.BytesAfter != 2*1024 {
		t.Errorf("before/after = %d/%d entries, %d/%d bytes", res.EntriesBefore, res.EntriesAfter, res.BytesBefore, res.BytesAfter)
	}
	if !slices.Equal(res.Evicted, old) {
		t.Errorf("Evicted = %v, want %v", res.Evicted, old)
	}
	for _, h := range old {
		if fileExists(t, dir, h) || s.Exists(h) {
			t.Errorf("%s was not evicted", h)
		}
	}
	for _, h := range young {
		if !fileExists(t, dir, h) || !s.Exists(h) {
			t.Errorf("%s was evicted", h)
		}
	}
}

func TestEvictOnStartup_Size(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	hashes := []string{"aaaa0005", "aaaa0004", "aaaa0003", "aaaa0002", "aaaa0001"}
	for i, h := range hashes {
		// aaaa0005 is the oldest, aaaa0001 the newest.
		writeAged(t, dir, h, mib, now.Add(-time.Duration(5-i)*time.Minute))
	}

	s, _ := openTestStore(t, dir, StoreOptions{MaxAge: 7 * 24 * time.Hour, MaxSize: 3 * mib})
	res := s.EvictOnStartup()

	if res.SizeDeleted != 2 || res.AgeDeleted != 0 {
		t.Errorf("SizeDeleted, AgeDeleted = %d, %d; want 2, 0", res.SizeDeleted, res.AgeDeleted)
	}
	if res.BytesAfter != 3*mib {
		t.Errorf("BytesAfter = %d, want %d", res.BytesAfter, 3*mib)
	}
	if want := []string{"aaaa0005", "aaaa0004"}; !slices.Equal(res.Evicted, want) {
		t.Errorf("Evicted = %v, want %v", res.Evicted, want)
	}
	if n, b := s.Stats(); n != 3 || b != 3*mib {
		t.Errorf("Stats = %d, %d", n, b)
	}
}

func TestEvictOnStartup_EqualTimesByHash(t *testing.T) {
	dir := t.TempDir()
	mtime := time.Now().Add(-time.Hour)
	for _, h := range []string{"cccc0000", "aaaa0000", "dddd0000", "bbbb0000"} {
		writeAged(t, dir, h, mib, mtime)
	}

	s, _ := openTestStore(t, dir, StoreOptions{MaxSize: 2 * mib})
	res := s.EvictOnStartup()

	if want := []string{"aaaa0000", "bbbb0000"}; !slices.Equal(res.Evicted, want) {
		t.Errorf("Evicted = %v, want %v", res.Evicted, want)
	}
}

func TestSave_EvictsOverCap(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i, h := range []string{"aaaa0001", "aaaa0002", "aaaa0003"} {
		writeAged(t, dir, h, mib, now.Add(-time.Duration(3-i)*time.Minute))
	}
	s, _ := openTestStore(t, dir, StoreOptions{MaxSize: 3 * mib})

	res := mustSave(t, s, "aaaa0004", bytes.Repeat([]byte{'y'}, mib))

	if want := []string{"aaaa0001"}; !slices.Equal(res.Evicted, want) {
		t.Errorf("Evicted = %v, want %v", res.Evicted, want)
	}
	if res.SizeDeleted != 1 || res.BytesAfter != 3*mib {
		t.Errorf("SizeDeleted, BytesAfter = %d, %d", res.SizeDeleted, res.BytesAfter)
	}
	if fileExists(t, dir, "aaaa0001") {
		t.Error("evicted file still on disk")
	}
	if !fileExists(t, dir, "aaaa0004") || !s.Exists("aaaa0004") {
		t.Error("new artifact missing")
	}

}

func TestSave_BelowCapEvictsNothing(t *testing.T) {
	s, _ := openTestStore(t, t.TempDir(), StoreOptions{MaxSize: 3 * mib})
	mustSave(t, s, "aaaa0001", bytes.Repeat([]byte{'x'}, mib))
	if res := mustSave(t, s, "aaaa0002", bytes.Repeat([]byte{'x'}, mib)); len(res.Evicted) != 0 || res.SizeDeleted != 0 {
		t.Errorf("Evicted below cap = %v", res.Evicted)
	}
}

func TestSave_ArtifactEqualToCapKeepsItself(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i, h := range []string{"aaaa0001", "aaaa0002", "aaaa0003"} {
		writeAged(t, dir, h, mib/2, now.Add(-time.Duration(3-i)*time.Minute))
	}
	s, _ := openTestStore(t, dir, StoreOptions{MaxSize: 2 * mib})

	res := mustSave(t, s, "bbbb0001", bytes.Repeat([]byte{'z'}, 2*mib))

	if len(res.Evicted) != 3 {
		t.Errorf("Evicted = %v, want all three older artifacts", res.Evicted)
	}
	if n, b := s.Stats(); n != 1 || b != 2*mib || !s.Exists("bbbb0001") {
		t.Errorf("Stats = %d, %d; want only the new artifact", n, b)
	}
}

func TestEviction_DeleteFailure(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	for i, h := range []string{"aaaa0001", "aaaa0002", "aaaa0003", "aaaa0004"} {
		writeAged(t, dir, h, mib, now.Add(-time.Duration(4-i)*time.Minute))
	}
	s, _ := openTestStore(t, dir, StoreOptions{MaxSize: 2 * mib})
	s.remove = func(name string) error {
		if filepath.Base(name) == "aaaa0001" {
			return &os.PathError{Op: "remove", Path: name, Err: syscall.EACCES}
		}
		return os.Remove(name)
	}

	res := s.EvictOnStartup()

	if len(res.DeleteFailures) != 1 || res.DeleteFailures[0].Hash != "aaaa0001" {
		t.Errorf("DeleteFailures = %v, want one for aaaa0001", res.DeleteFailures)
	}
	if want := []string{"aaaa0002"}; !slices.Equal(res.Evicted, want) {
		t.Errorf("Evicted = %v, want %v", res.Evicted, want)
	}
	if fileExists(t, dir, "aaaa0002") {
		t.Error("aaaa0002 not deleted")
	}
	// The failed file left the index; the store keeps working.
	if s.Exists("aaaa0001") {
		t.Error("aaaa0001 still indexed")
	}
	mustSave(t, s, "aaaa0005", []byte("ok"))
	if _, err := s.Load("aaaa0005"); err != nil {
		t.Errorf("Load after failure: %v", err)
	}
}
