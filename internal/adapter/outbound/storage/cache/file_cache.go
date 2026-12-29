package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

var (
	managedCacheBuckets = []string{"git", "transcript", "workspace", "sysmem", "custom", "agydb"}
	reCacheEntryHexJSON = regexp.MustCompile(`^[0-9a-f]{64}\.json$`)
)

func tryAcquireCacheSharedLock(cacheDir string) (func(), bool, error) {
	lp := paths.LifecycleCacheLockPath(cacheDir)
	if lp == "" {
		return func() {}, true, nil
	}
	return paths.TryAcquireSharedLock(lp)
}

const (
	pruneInterval         = 24 * time.Hour
	defaultMaxAge         = 7 * 24 * time.Hour
	transcriptMaxAge      = 14 * 24 * time.Hour
	pruneMarker           = ".last-prune"
	bucketsSubdir         = "buckets"
	fileCacheLockStaleAge = 2 * time.Second
	fileCacheLockWait     = 250 * time.Millisecond
)

func effectiveFileCacheLockWait() time.Duration {
	if runtime.GOOS == "windows" {
		return 500 * time.Millisecond
	}
	return fileCacheLockWait
}

// FileCache implements port.CacheStore and port.LockedCacheStore with 0700 directories, 0600 atomic files,
// isolated bucket storage (never touching top-level ledger/snapshot files), entry-level locking, and 24h-throttled pruning.
type FileCache struct {
	rootDir                       string
	locks                         [32]sync.Mutex
	hookMu                        sync.RWMutex
	testBeforePruneEntryLockHook  func(bucket, entryName string)
	testAfterReadBoundedStatHook  func(path string)
	testAfterReadBoundedFullHook  func(path string)
}

// SetTestAfterReadBoundedStatHook installs a test hook invoked in ReadBounded right after Stat()
// and before io.ReadFull() to deterministically test mid-read file shrink.
func (c *FileCache) SetTestAfterReadBoundedStatHook(fn func(path string)) {
	if c == nil {
		return
	}
	c.hookMu.Lock()
	c.testAfterReadBoundedStatHook = fn
	c.hookMu.Unlock()
}

// SetTestAfterReadBoundedFullHook installs a test hook invoked in ReadBounded right after io.ReadFull()
// and before the 1-byte overflow sentinel read to deterministically test mid-read file growth.
func (c *FileCache) SetTestAfterReadBoundedFullHook(fn func(path string)) {
	if c == nil {
		return
	}
	c.hookMu.Lock()
	c.testAfterReadBoundedFullHook = fn
	c.hookMu.Unlock()
}

// SetTestBeforePruneEntryLockHook installs an optional test hook invoked in pruneOlderThanLocked
// after an entry is initially found expired and before acquiring the entry lock to delete it.
func (c *FileCache) SetTestBeforePruneEntryLockHook(fn func(bucket, entryName string)) {
	if c == nil {
		return
	}
	c.hookMu.Lock()
	c.testBeforePruneEntryLockHook = fn
	c.hookMu.Unlock()
}

func (c *FileCache) getBeforePruneEntryLockHook() func(bucket, entryName string) {
	if c == nil {
		return nil
	}
	c.hookMu.RLock()
	fn := c.testBeforePruneEntryLockHook
	c.hookMu.RUnlock()
	return fn
}

// NewFileCache creates a FileCache rooted at rootDir.
func NewFileCache(rootDir string) *FileCache {
	return &FileCache{rootDir: rootDir}
}

// Read returns cached bytes, file modification time, and whether the entry existed.
func (c *FileCache) Read(bucket, key string) ([]byte, time.Time, bool) {
	if c == nil || c.rootDir == "" {
		return nil, time.Time{}, false
	}
	path := c.entryPath(bucket, key)
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, time.Time{}, false
	}
	return data, info.ModTime(), true
}

// ReadBounded reads a cached entry with pre-allocation size enforcement (zero io.ReadAll growth),
// single exact allocation, and a 1-byte stack overflow sentinel reporting exact BytesRead and AllocBytes.
func (c *FileCache) ReadBounded(bucket, key string, maxBytes int64) port.BoundedReadResult {
	if c == nil || c.rootDir == "" || maxBytes <= 0 {
		return port.BoundedReadResult{}
	}
	path := c.entryPath(bucket, key)
	f, err := os.Open(path)
	if err != nil {
		return port.BoundedReadResult{}
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil || info.IsDir() || !info.Mode().IsRegular() {
		return port.BoundedReadResult{}
	}
	sz := info.Size()
	if sz < 0 {
		return port.BoundedReadResult{}
	}
	if sz > maxBytes {
		return port.BoundedReadResult{Oversized: true}
	}

	c.hookMu.RLock()
	afterStat := c.testAfterReadBoundedStatHook
	afterFull := c.testAfterReadBoundedFullHook
	c.hookMu.RUnlock()
	if afterStat != nil {
		afterStat(path)
	}

	buf := make([]byte, sz)
	allocBytes := int64(cap(buf))
	n, rErr := io.ReadFull(f, buf)
	bytesRead := int64(n)
	if rErr != nil {
		return port.BoundedReadResult{
			BytesRead:  bytesRead,
			AllocBytes: allocBytes,
			Found:      false,
		}
	}

	if afterFull != nil {
		afterFull(path)
	}

	var sentinel [1]byte
	sn, _ := f.Read(sentinel[:])
	bytesRead += int64(sn)
	if sn > 0 {
		return port.BoundedReadResult{
			BytesRead:  bytesRead,
			AllocBytes: allocBytes,
			Found:      false,
			Oversized:  true,
		}
	}

	return port.BoundedReadResult{
		Data:       buf,
		ModTime:    info.ModTime(),
		BytesRead:  bytesRead,
		AllocBytes: allocBytes,
		Found:      true,
	}
}

// WriteAtomic writes data atomically with 0600 permissions inside a 0700 bucket directory.
// Follows global lock order: L2 shared lease -> stripe mutex -> entry .lock file lock.
// Automatic pruning runs strictly AFTER releasing entry locks to prevent self-deadlock or lock inversion.
func (c *FileCache) WriteAtomic(bucket, key string, data []byte) error {
	if c == nil || c.rootDir == "" {
		return nil
	}
	unlockL2, acquired, err := tryAcquireCacheSharedLock(c.rootDir)
	if err != nil {
		return err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	path := c.entryPath(bucket, key)
	mu := stripeMutex(&c.locks, path)
	mu.Lock()
	unlockFile, lockErr := paths.AcquireFileLock(path+".lock", fileCacheLockStaleAge, effectiveFileCacheLockWait())
	if lockErr != nil {
		mu.Unlock()
		return lockErr
	}
	wErr := writeAtomic0600(path, data)
	unlockFile()
	mu.Unlock()
	if wErr != nil {
		return wErr
	}
	c.maybePruneLocked()
	return nil
}

type lockedEntryCacheStore struct {
	parent *FileCache
	bucket string
	key    string
	path   string
	wrote  bool
}

func (h *lockedEntryCacheStore) Read(bucket, key string) ([]byte, time.Time, bool) {
	if h == nil || h.parent == nil {
		return nil, time.Time{}, false
	}
	return h.parent.Read(bucket, key)
}

func (h *lockedEntryCacheStore) ReadBounded(bucket, key string, maxBytes int64) port.BoundedReadResult {
	if h == nil || h.parent == nil {
		return port.BoundedReadResult{}
	}
	return h.parent.ReadBounded(bucket, key, maxBytes)
}

func (h *lockedEntryCacheStore) WriteAtomic(bucket, key string, data []byte) error {
	if h == nil || h.parent == nil {
		return nil
	}
	if bucket != h.bucket || key != h.key {
		return errors.New("cache: locked entry handle restricted to its bound bucket/key")
	}
	if err := writeAtomic0600(h.path, data); err != nil {
		return err
	}
	h.wrote = true
	return nil
}

func (h *lockedEntryCacheStore) PruneOlderThan(time.Duration) error {
	return nil
}

// WithEntryLock executes fn under the global lock order L2 shared lease -> stripe mutex -> entry .lock,
// passing a scoped CacheStore handle that writes the locked entry directly without re-entering locks or
// running maybePruneLocked inside the critical section.
func (c *FileCache) WithEntryLock(bucket, key string, fn func(locked port.CacheStore) error) error {
	if c == nil || c.rootDir == "" || fn == nil {
		return nil
	}
	unlockL2, acquired, err := tryAcquireCacheSharedLock(c.rootDir)
	if err != nil {
		return err
	}
	if !acquired {
		return port.ErrStagedCommitConflict
	}
	defer unlockL2()

	path := c.entryPath(bucket, key)
	mu := stripeMutex(&c.locks, path)
	mu.Lock()
	unlockFile, lockErr := paths.AcquireFileLock(path+".lock", fileCacheLockStaleAge, effectiveFileCacheLockWait())
	if lockErr != nil {
		mu.Unlock()
		return lockErr
	}
	handle := &lockedEntryCacheStore{
		parent: c,
		bucket: bucket,
		key:    key,
		path:   path,
	}
	fnErr := fn(handle)
	unlockFile()
	mu.Unlock()

	if handle.wrote && fnErr == nil {
		c.maybePruneLocked()
	}
	return fnErr
}

// PruneOlderThan removes expired 64-hex JSON cache entries strictly under the 6 managed
// bucket top-level directories (git, transcript, workspace, sysmem, custom, agydb), never recursing
// or touching *.flock files, symlinks, or unknown user files.
func (c *FileCache) PruneOlderThan(maxAge time.Duration) error {
	if c == nil || c.rootDir == "" {
		return nil
	}
	unlock, acquired, err := tryAcquireCacheSharedLock(c.rootDir)
	if err != nil {
		return err
	}
	if !acquired {
		return nil
	}
	defer unlock()
	return c.pruneOlderThanLocked(maxAge)
}

func (c *FileCache) pruneOlderThanLocked(maxAge time.Duration) error {
	bucketsRoot := filepath.Join(c.rootDir, bucketsSubdir)
	fi, err := os.Lstat(bucketsRoot)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil
	}
	now := time.Now()
	for _, bucket := range managedCacheBuckets {
		bucketDir := filepath.Join(bucketsRoot, bucket)
		bfi, bErr := os.Lstat(bucketDir)
		if bErr != nil || bfi.Mode()&os.ModeSymlink != 0 || !bfi.IsDir() {
			continue
		}
		bRoot, openErr := paths.OpenPinnedRoot(bucketDir)
		if openErr != nil {
			continue
		}
		effMaxAge := maxAge
		if bucket == "transcript" && effMaxAge < transcriptMaxAge {
			effMaxAge = transcriptMaxAge
		}
		cutoff := now.Add(-effMaxAge)
		if entries, rdErr := paths.ReadPinnedDirEntries(bRoot); rdErr == nil {
			for _, ent := range entries {
				name := ent.Name()
				if ent.IsDir() || strings.HasSuffix(name, ".flock") || !reCacheEntryHexJSON.MatchString(name) {
					continue
				}
				efi, eErr := bRoot.Lstat(name)
				if eErr != nil || efi.Mode()&os.ModeSymlink != 0 || !efi.Mode().IsRegular() {
					continue
				}
				if efi.ModTime().Before(cutoff) {
					if hook := c.getBeforePruneEntryLockHook(); hook != nil {
						hook(bucket, name)
					}
					if bucket == "transcript" || bucket == "agydb" {
						fullPath := filepath.Join(bucketDir, name)
						mu := stripeMutex(&c.locks, fullPath)
						mu.Lock()
						unlockFile, lockErr := paths.AcquireFileLock(fullPath+".lock", fileCacheLockStaleAge, effectiveFileCacheLockWait())
						if lockErr != nil {
							mu.Unlock()
							continue
						}
						efi2, eErr2 := bRoot.Lstat(name)
						if eErr2 == nil && efi2.Mode()&os.ModeSymlink == 0 && efi2.Mode().IsRegular() &&
							os.SameFile(efi, efi2) && efi2.ModTime().Before(cutoff) {
							_ = bRoot.Remove(name)
						}
						unlockFile()
						mu.Unlock()
						continue
					}
					_ = bRoot.Remove(name)
				}
			}
		}
		_ = bRoot.Close()
	}
	return nil
}

func (c *FileCache) maybePruneLocked() {
	marker := filepath.Join(c.rootDir, bucketsSubdir, pruneMarker)
	if info, err := os.Stat(marker); err == nil && time.Since(info.ModTime()) < pruneInterval {
		return
	}
	_ = writeAtomic0600(marker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"))
	_ = c.pruneOlderThanLocked(defaultMaxAge)
}

func (c *FileCache) entryPath(bucket, key string) string {
	cleanBucket := paths.SanitizeKeyToken(bucket)
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:]) + ".json"
	return filepath.Join(c.rootDir, bucketsSubdir, cleanBucket, name)
}

func writeAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

var (
	_ port.CacheStore        = (*FileCache)(nil)
	_ port.LockedCacheStore  = (*FileCache)(nil)
	_ port.BoundedCacheStore = (*FileCache)(nil)
	_ port.BoundedCacheStore = (*lockedEntryCacheStore)(nil)
)
