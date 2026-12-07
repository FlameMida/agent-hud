package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	pruneInterval = 24 * time.Hour
	defaultMaxAge = 7 * 24 * time.Hour
	pruneMarker   = ".last-prune"
)

// FileCache implements port.CacheStore with 0700 directories, 0600 atomic files,
// and 24h-throttled stale cache cleanup.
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
func (c *FileCache) WriteAtomic(bucket, key string, data []byte) error {
	if c == nil || c.rootDir == "" {
		return nil
	}
	path := c.entryPath(bucket, key)
	if err := writeAtomic0600(path, data); err != nil {
		return err
	}
	c.maybePrune()
	return nil
}

// PruneOlderThan removes cache files whose modification time exceeds maxAge.
func (c *FileCache) PruneOlderThan(maxAge time.Duration) error {
	if c == nil || c.rootDir == "" {
		return nil
	}
	cutoff := time.Now().Add(-maxAge)
	return filepath.WalkDir(c.rootDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() || d.Name() == pruneMarker || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		info, sErr := d.Info()
		if sErr != nil {
			return nil
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(path)
		}
		return nil
	})
}

func (c *FileCache) maybePrune() {
	marker := filepath.Join(c.rootDir, pruneMarker)
	if info, err := os.Stat(marker); err == nil && time.Since(info.ModTime()) < pruneInterval {
		return
	}
	_ = writeAtomic0600(marker, []byte(time.Now().UTC().Format(time.RFC3339)+"\n"))
	_ = c.PruneOlderThan(defaultMaxAge)
}

func (c *FileCache) entryPath(bucket, key string) string {
	cleanBucket := sanitizeBucket(bucket)
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:]) + ".json"
	return filepath.Join(c.rootDir, cleanBucket, name)
}

func sanitizeBucket(b string) string {
	b = strings.TrimSpace(b)
	if b == "" {
		return "default"
	}
	var sb strings.Builder
	for _, r := range b {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			sb.WriteRune(r)
		}
	}
	if sb.Len() == 0 {
		return "default"
	}
	return sb.String()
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
