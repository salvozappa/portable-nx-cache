package cache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// ErrExists is returned by Reserve when the hash is already stored or is
// being uploaded by another request.
var ErrExists = errors.New("artifact already exists")

// ErrNotFound is returned by Load when no artifact is stored for the hash.
var ErrNotFound = errors.New("artifact not found")

// ErrInvalidHash is returned for a hash that fails ValidHash.
var ErrInvalidHash = errors.New("invalid hash")

// tempPrefix starts the name of every temporary upload file. It starts with
// a dot and so can never be a valid hash, and OpenDiskStore deletes files
// with this prefix.
const tempPrefix = ".upload-"

type entry struct {
	size    int64
	modTime time.Time
}

// StoreOptions configures a DiskStore.
type StoreOptions struct{}

// OpenStats describes what OpenDiskStore found in the cache directory.
type OpenStats struct {
	Entries          int
	Bytes            int64
	TempFilesRemoved int
	IgnoredFiles     int
	OldestModTime    time.Time // zero if there are no artifacts
}

// DiskStore stores one file per artifact in a directory, and keeps an
// in-memory index of the stored artifacts so that misses need no disk
// access. It assumes that it is the only writer of that directory: the
// reservations that make parallel uploads of one hash safe live in memory.
type DiskStore struct {
	dir string

	// Replaced by tests to simulate failures.
	writeData func(f *os.File, data []byte) error
	remove    func(name string) error
	now       func() time.Time

	mu       sync.Mutex
	entries  map[string]entry    // stored artifacts
	reserved map[string]struct{} // hashes with an upload in progress
	total    int64               // sum of the sizes in entries
}

// OpenDiskStore opens the cache directory dir, creating it if needed. It
// deletes temporary files left behind by interrupted uploads and indexes
// every regular file whose name is a valid hash. Other files are left alone.
func OpenDiskStore(dir string, opts StoreOptions) (*DiskStore, OpenStats, error) {
	s := &DiskStore{
		dir:       dir,
		writeData: writeAll,
		remove:    os.Remove,
		now:       time.Now,
		entries:   make(map[string]entry),
		reserved:  make(map[string]struct{}),
	}
	stats, err := s.scan()
	if err != nil {
		return nil, OpenStats{}, err
	}
	return s, stats, nil
}

func writeAll(f *os.File, data []byte) error {
	_, err := f.Write(data)
	return err
}

func (s *DiskStore) scan() (OpenStats, error) {
	var stats OpenStats
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return stats, fmt.Errorf("create cache directory: %w", err)
	}
	dirEntries, err := os.ReadDir(s.dir)
	if err != nil {
		return stats, fmt.Errorf("read cache directory: %w", err)
	}
	for _, de := range dirEntries {
		name := de.Name()
		if strings.HasPrefix(name, tempPrefix) && !de.IsDir() {
			if err := s.remove(filepath.Join(s.dir, name)); err == nil || errors.Is(err, fs.ErrNotExist) {
				stats.TempFilesRemoved++
			} else {
				stats.IgnoredFiles++
			}
			continue
		}
		if !de.Type().IsRegular() || !ValidHash(name) {
			stats.IgnoredFiles++
			continue
		}
		info, err := de.Info()
		if err != nil {
			// The file disappeared between ReadDir and Info.
			continue
		}
		s.entries[name] = entry{size: info.Size(), modTime: info.ModTime()}
		s.total += info.Size()
		if stats.OldestModTime.IsZero() || info.ModTime().Before(stats.OldestModTime) {
			stats.OldestModTime = info.ModTime()
		}
	}
	stats.Entries = len(s.entries)
	stats.Bytes = s.total
	return stats, nil
}

// Reserve claims hash for an upload. It returns ErrExists if the hash is
// already stored or another upload holds the reservation. The caller must
// call release when the upload has finished, whether it succeeded or not;
// release may be called more than once.
func (s *DiskStore) Reserve(hash string) (release func(), err error) {
	if !ValidHash(hash) {
		return nil, ErrInvalidHash
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.entries[hash]; ok {
		return nil, ErrExists
	}
	if _, ok := s.reserved[hash]; ok {
		return nil, ErrExists
	}
	s.reserved[hash] = struct{}{}
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.reserved, hash)
			s.mu.Unlock()
		})
	}, nil
}

// Save stores data as the artifact for hash. It writes a temporary file and
// renames it, so a file under the hash's name is always complete, and a
// failed write leaves nothing behind. The caller must hold the reservation
// for hash (see Reserve).
//
// It returns the hashes of artifacts that were deleted to make room.
func (s *DiskStore) Save(hash string, data []byte) (evicted []string, err error) {
	if !ValidHash(hash) {
		return nil, ErrInvalidHash
	}
	tmp, err := os.CreateTemp(s.dir, tempPrefix+hash+"-*")
	if err != nil {
		return nil, fmt.Errorf("create temporary file: %w", err)
	}
	tmpName := tmp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = os.Remove(tmpName)
		}
	}()

	if err := s.writeData(tmp, data); err != nil {
		_ = tmp.Close()
		return nil, fmt.Errorf("write temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("close temporary file: %w", err)
	}
	// os.CreateTemp creates the file with mode 0600; keep the mode that
	// artifacts have always had.
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return nil, fmt.Errorf("set file mode: %w", err)
	}
	final := filepath.Join(s.dir, hash)
	if err := os.Rename(tmpName, final); err != nil {
		return nil, fmt.Errorf("rename temporary file: %w", err)
	}
	renamed = true

	// Read the modification time back from the file, so that this process
	// and a restarted one (which reads it in the scan) agree on it.
	modTime := s.now()
	if info, err := os.Stat(final); err == nil {
		modTime = info.ModTime()
	}

	s.mu.Lock()
	s.entries[hash] = entry{size: int64(len(data)), modTime: modTime}
	s.total += int64(len(data))
	s.mu.Unlock()
	return nil, nil
}

// Load returns the artifact stored for hash, or ErrNotFound. A miss needs
// no disk access.
func (s *DiskStore) Load(hash string) ([]byte, error) {
	if !ValidHash(hash) {
		return nil, ErrInvalidHash
	}
	if !s.Exists(hash) {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(s.dir, hash))
	if errors.Is(err, fs.ErrNotExist) {
		// Deleted behind our back: forget it.
		s.mu.Lock()
		if e, ok := s.entries[hash]; ok {
			delete(s.entries, hash)
			s.total -= e.size
		}
		s.mu.Unlock()
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read artifact: %w", err)
	}
	return data, nil
}

// Exists reports whether an artifact is stored for hash.
func (s *DiskStore) Exists(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.entries[hash]
	return ok
}

// Stats returns the number of stored artifacts and their total size.
func (s *DiskStore) Stats() (entries int, bytes int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries), s.total
}
