package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	pricingCatalogFile      = "pricing-catalog.json"
	pricingCatalogMinModels = 10
	pricingLockStaleAge     = 2 * time.Second
	pricingLockWait         = 150 * time.Millisecond
)

// CatalogStore persists and loads the local compact merged pricing catalog.
type CatalogStore struct {
	cacheDir string
	mu       sync.RWMutex
	memMod   int64
	memSize  int64
	memCat   domainpricing.Catalog
	memOK    bool
}

// NewCatalogStore constructs a CatalogStore rooted at cacheDir.
func NewCatalogStore(cacheDir string) *CatalogStore {
	return &CatalogStore{cacheDir: cacheDir}
}

func (s *CatalogStore) catalogPath() string {
	return filepath.Join(s.cacheDir, pricingCatalogFile)
}

// Load reads the cached compact pricing catalog, using an in-memory modTime+size cache for hot paths.
func (s *CatalogStore) Load() (domainpricing.Catalog, bool) {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
		return domainpricing.Catalog{}, false
	}
	p := s.catalogPath()
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() || fi.Size() > paths.MaxConfigFileBytes {
		return domainpricing.Catalog{}, false
	}

	s.mu.RLock()
	if s.memOK && s.memMod == fi.ModTime().UnixNano() && s.memSize == fi.Size() {
		cat := cloneCatalog(s.memCat)
		s.mu.RUnlock()
		return cat, true
	}
	s.mu.RUnlock()

	raw, err := paths.ReadBoundedRegularFile(p, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxConfigFileBytes,
		StrictSnapshot: false,
		RejectSymlink:  true,
	})
	if err != nil {
		return domainpricing.Catalog{}, false
	}
	var cat domainpricing.Catalog
	if err := json.Unmarshal(raw, &cat); err != nil || len(cat.Models) < pricingCatalogMinModels {
		return domainpricing.Catalog{}, false
	}

	s.mu.Lock()
	s.memMod = fi.ModTime().UnixNano()
	s.memSize = fi.Size()
	s.memCat = cloneCatalog(cat)
	s.memOK = true
	s.mu.Unlock()

	return cat, true
}

// Save atomically persists a validated pricing catalog (>= 10 valid models) with 0600 permissions.
func (s *CatalogStore) Save(cat domainpricing.Catalog) error {
	if s == nil || strings.TrimSpace(s.cacheDir) == "" {
		return errors.New("pricing catalog store cacheDir is empty")
	}
	if len(cat.Models) < pricingCatalogMinModels {
		return fmt.Errorf("pricing catalog rejected: only %d models (min %d)", len(cat.Models), pricingCatalogMinModels)
	}
	for id, m := range cat.Models {
		if id == "" || !m.IsValid() {
			return fmt.Errorf("pricing catalog rejected: invalid model entry %q", id)
		}
	}
	if cat.SchemaVersion == 0 {
		cat.SchemaVersion = 1
	}

	p := s.catalogPath()
	encoded, err := json.Marshal(cat)
	if err != nil {
		return err
	}
	if int64(len(encoded)) > paths.MaxConfigFileBytes {
		return fmt.Errorf("%w: %s (%d > %d)", paths.ErrFileTooLarge, p, len(encoded), paths.MaxConfigFileBytes)
	}

	unlockL2, acquired, l2Err := paths.TryAcquireSharedLock(paths.LifecycleCacheLockPath(s.cacheDir))
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return port.ErrUninstallInProgress
	}
	defer unlockL2()

	unlock, err := paths.AcquireFileLock(p+".lock", pricingLockStaleAge, pricingLockWait)
	if err != nil {
		return err
	}
	defer unlock()

	if err := writeAtomicFile0600(p, encoded); err != nil {
		return err
	}

	s.mu.Lock()
	if fi, sErr := os.Lstat(p); sErr == nil && fi.Mode()&os.ModeSymlink == 0 && fi.Mode().IsRegular() {
		s.memMod = fi.ModTime().UnixNano()
		s.memSize = fi.Size()
		s.memCat = cloneCatalog(cat)
		s.memOK = true
	} else {
		s.memOK = false
	}
	s.mu.Unlock()
	return nil
}

// IsStale reports whether the local catalog is missing or older than refreshHours.
func (s *CatalogStore) IsStale(now time.Time, refreshHours int) bool {
	if s == nil || s.cacheDir == "" {
		return true
	}
	if now.IsZero() {
		now = time.Now()
	}
	if refreshHours <= 0 {
		refreshHours = 24
	}
	cat, ok := s.Load()
	if !ok || cat.UpdatedAtUnix <= 0 {
		return true
	}
	ageSec := now.UTC().Unix() - cat.UpdatedAtUnix
	return ageSec < 0 || ageSec >= int64(refreshHours)*3600
}

func cloneCatalog(src domainpricing.Catalog) domainpricing.Catalog {
	cp := src
	if src.Models != nil {
		cp.Models = make(map[string]domainpricing.ModelPrice, len(src.Models))
		for k, v := range src.Models {
			cp.Models[k] = v
		}
	}
	return cp
}

func writeAtomicFile0600(path string, data []byte) error {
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

var _ port.PricingCatalogStore = (*CatalogStore)(nil)
