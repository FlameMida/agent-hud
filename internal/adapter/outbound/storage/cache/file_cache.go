package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

var (
	managedCacheBuckets = []string{"git", "transcript", "workspace", "sysmem", "custom"}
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
	pruneInterval    = 24 * time.Hour
	defaultMaxAge    = 7 * 24 * time.Hour
	transcriptMaxAge = 14 * 24 * time.Hour
	pruneMarker      = ".last-prune"
	bucketsSubdir    = "buckets"
)

// FileCache implements port.CacheStore with 0700 directories, 0600 atomic files,
// isolated bucket storage (never touching top-level ledger/snapshot files), and 24h-throttled pruning.
type FileCache struct {
	rootDir string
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

// WriteAtomic writes data atomically with 0600 permissions inside a 0700 bucket directory.
// Degrades non-blockingly in 0ms without writing when lifecycle-cache.flock is exclusively held.
func (c *FileCache) WriteAtomic(bucket, key string, data []byte) error {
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

	path := c.entryPath(bucket, key)
	if err := writeAtomic0600(path, data); err != nil {
		return err
	}
	c.maybePruneLocked()
	return nil
}

// PruneOlderThan removes expired 64-hex JSON cache entries strictly under the 5 managed
// bucket top-level directories (git, transcript, workspace, sysmem, custom), never recursing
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
					_ = bRoot.Remove(name)
				}
			}
		}
		_ = bRoot.Close()
	}
	return nil
}

func (c *FileCache) maybePrune() {
	if c == nil || c.rootDir == "" {
		return
	}
	unlock, acquired, err := tryAcquireCacheSharedLock(c.rootDir)
	if err != nil || !acquired {
		return
	}
	defer unlock()
	c.maybePruneLocked()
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
