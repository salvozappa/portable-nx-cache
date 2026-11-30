package cache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
type StoreOptions struct {
	// MaxAge is the age, by upload time, after which EvictOnStartup
	// deletes an artifact. Zero disables the age limit.
	MaxAge time.Duration
	// MaxSize caps the total size of the stored artifacts. It is enforced
	// by EvictOnStartup and after every Save. Zero disables the cap.
	MaxSize int64
}

// OpenStats describes what OpenDiskStore found in the cache directory.
type OpenStats struct {
	Entries          int
	Bytes            int64
	TempFilesRemoved int
	IgnoredFiles     int
	OldestModTime    time.Time // zero if there are no artifacts
}

// DeleteError describes an artifact file that eviction failed to delete.
// The file stays on disk, unindexed, until the next startup scan finds it.
type DeleteError struct {
	Hash string
	Err  error
}

// EvictionResult describes one eviction run.
type EvictionResult struct {
	EntriesBefore, EntriesAfter int
	BytesBefore, BytesAfter     int64
	AgeDeleted                  int // older than MaxAge (startup only)
	SizeDeleted                 int // removed to get within MaxSize
	DeleteFailures              []DeleteError
	Evicted                     []string // hashes whose files were deleted
	Duration                    time.Duration
}

// DiskStore stores one file per artifact in a directory, and keeps an
// in-memory index of the stored artifacts so that misses need no disk
// access. It assumes that it is the only writer of that directory: the
// reservations that make parallel uploads of one hash safe live in memory.
//
// Eviction orders artifacts by upload time (the file's modification time),
// oldest first, and by hash for equal times. Reads don't change the order.
type DiskStore struct {
	dir     string
	maxAge  time.Duration
	maxSize int64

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
// It doesn't evict anything; see EvictOnStartup.
func OpenDiskStore(dir string, opts StoreOptions) (*DiskStore, OpenStats, error) {
	s := &DiskStore{
		dir:       dir,
		maxAge:    opts.MaxAge,
		maxSize:   opts.MaxSize,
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
			// Left by an upload that was interrupted. No other process
			// writes to the directory, so it is safe to delete.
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
// If the total size then exceeds MaxSize, Save deletes the oldest other
// artifacts until it doesn't, and reports them in the result. The artifact
// just saved is never deleted by its own Save.
func (s *DiskStore) Save(hash string, data []byte) (EvictionResult, error) {
	if !ValidHash(hash) {
		return EvictionResult{}, ErrInvalidHash
	}
	tmp, err := os.CreateTemp(s.dir, tempPrefix+hash+"-*")
	if err != nil {
		return EvictionResult{}, fmt.Errorf("create temporary file: %w", err)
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
		return EvictionResult{}, fmt.Errorf("write temporary file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return EvictionResult{}, fmt.Errorf("close temporary file: %w", err)
	}
	// os.CreateTemp creates the file with mode 0600; keep the mode that
	// artifacts have always had.
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return EvictionResult{}, fmt.Errorf("set file mode: %w", err)
	}
	final := filepath.Join(s.dir, hash)
	if err := os.Rename(tmpName, final); err != nil {
		return EvictionResult{}, fmt.Errorf("rename temporary file: %w", err)
	}
	renamed = true

	// Read the modification time back from the file, so that this process
	// and a restarted one (which reads it in the scan) agree on it.
	modTime := s.now()
	if info, err := os.Stat(final); err == nil {
		modTime = info.ModTime()
	}

	started := s.now()
	s.mu.Lock()
	s.entries[hash] = entry{size: int64(len(data)), modTime: modTime}
	s.total += int64(len(data))
	res := EvictionResult{EntriesBefore: len(s.entries), BytesBefore: s.total}
	victims := s.selectOverCapLocked(hash)
	res.SizeDeleted = len(victims)
	res.EntriesAfter, res.BytesAfter = len(s.entries), s.total
	s.mu.Unlock()

	// Delete outside the lock so that slow deletions don't block requests.
	res.Evicted, res.DeleteFailures = s.deleteFiles(victims)
	res.Duration = s.now().Sub(started)
	return res, nil
}

// EvictOnStartup deletes the artifacts uploaded more than MaxAge ago, then
// the oldest artifacts until the total size is within MaxSize. Call it once,
// after OpenDiskStore and before serving requests.
func (s *DiskStore) EvictOnStartup() EvictionResult {
	started := s.now()
	s.mu.Lock()
	res := EvictionResult{EntriesBefore: len(s.entries), BytesBefore: s.total}
	var victims []victim
	if s.maxAge > 0 {
		cutoff := started.Add(-s.maxAge)
		for h, e := range s.entries {
			if e.modTime.Before(cutoff) {
				victims = append(victims, victim{h, e})
				delete(s.entries, h)
				s.total -= e.size
			}
		}
		// Deterministic deletion order, for logs and tests.
		slices.SortFunc(victims, compareVictims)
	}
	res.AgeDeleted = len(victims)
	bySize := s.selectOverCapLocked("")
	res.SizeDeleted = len(bySize)
	victims = append(victims, bySize...)
	res.EntriesAfter, res.BytesAfter = len(s.entries), s.total
	s.mu.Unlock()

	res.Evicted, res.DeleteFailures = s.deleteFiles(victims)
	res.Duration = s.now().Sub(started)
	return res
}

type victim struct {
	hash string
	entry
}

// compareVictims orders by upload time, then by hash.
func compareVictims(a, b victim) int {
	if c := a.modTime.Compare(b.modTime); c != 0 {
		return c
	}
	return strings.Compare(a.hash, b.hash)
}

// selectOverCapLocked removes the oldest entries from the index until the
// total size is within maxSize, never selecting protect, and returns them.
// The caller holds s.mu and deletes the files afterwards.
func (s *DiskStore) selectOverCapLocked(protect string) []victim {
	if s.maxSize <= 0 || s.total <= s.maxSize {
		return nil
	}
	// Sorting every entry is O(N log N), and runs only when the total is
	// over the cap. That is a few milliseconds for tens of thousands of
	// artifacts, which is fine at this scale.
	all := make([]victim, 0, len(s.entries))
	for h, e := range s.entries {
		all = append(all, victim{h, e})
	}
	slices.SortFunc(all, compareVictims)
	var out []victim
	for _, v := range all {
		if s.total <= s.maxSize {
			break
		}
		if v.hash == protect {
			continue
		}
		delete(s.entries, v.hash)
		s.total -= v.size
		out = append(out, v)
	}
	return out
}

// deleteFiles deletes the victims' files. It returns the hashes that were
// deleted (or were already gone) and the failures.
//
// A GET that read a victim just before its deletion may still put it into
// the in-memory LRU after the caller removed it there. The LRU then holds a
// correct copy of an artifact that is no longer on disk, which is harmless:
// it is served correctly until the LRU evicts it, and Reserve doesn't
// consult the LRU, so the artifact can be uploaded again.
//
// Likewise, if a victim is uploaded again between its removal from the index
// and the deletion of its file, the new file can be deleted. Load then finds
// the file missing, drops the stale entry and reports a cache miss.
func (s *DiskStore) deleteFiles(victims []victim) (deleted []string, failures []DeleteError) {
	for _, v := range victims {
		err := s.remove(filepath.Join(s.dir, v.hash))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failures = append(failures, DeleteError{Hash: v.hash, Err: err})
			continue
		}
		deleted = append(deleted, v.hash)
	}
	return deleted, failures
}

// Load returns the artifact stored for hash, or ErrNotFound. A miss needs
// no disk access.
func (s *DiskStore) Load(hash string) ([]byte, error) {
	if !ValidHash(hash) {
		return nil, ErrInvalidHash
	}
	s.mu.Lock()
	seen, ok := s.entries[hash]
	s.mu.Unlock()
	if !ok {
		return nil, ErrNotFound
	}
	data, err := os.ReadFile(filepath.Join(s.dir, hash))
	if errors.Is(err, fs.ErrNotExist) {
		// Deleted behind our back: forget it, unless the entry was
		// replaced by a new upload while the file was being read.
		s.mu.Lock()
		if e, ok := s.entries[hash]; ok && e == seen {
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
