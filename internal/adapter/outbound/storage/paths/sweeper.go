package paths

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	orphanTempMaxAge  = 60 * time.Second
	unknownLockMaxAge = 60 * time.Second
)

// SweepDirs lists the managed absolute directories scanned by SweepOrphans.
type SweepDirs struct {
	CacheDir  string
	DataDir   string
	ConfigDir string
}

// SweepReport summarizes the items cleaned or skipped by SweepOrphans.
type SweepReport struct {
	RemovedTemp  int `json:"removedTemp"`
	RemovedLocks int `json:"removedLocks"`
	Skipped      int `json:"skipped"`
}

// SweepOrphans safely cleans stale orphan temporary files (>60s) and confirmed dead or expired-unknown
// lock files across cacheDir (including buckets/*/, sessions/, hooks/), dataDir (including wire-state/),
// and configDir. Empty/relative root paths are rejected and symlinks are never followed or unlinked.
func SweepOrphans(dirs SweepDirs, now time.Time) SweepReport {
	var rep SweepReport
	if now.IsZero() {
		now = time.Now()
	}

	if isSafeManagedRoot(dirs.CacheDir) {
		cacheRoot := filepath.Clean(dirs.CacheDir)
		sweepSingleDir(cacheRoot, now, &rep)
		sweepSingleDir(filepath.Join(cacheRoot, "sessions"), now, &rep)
		sweepSingleDir(filepath.Join(cacheRoot, "hooks"), now, &rep)
		sweepSingleDir(filepath.Join(cacheRoot, "sync-state"), now, &rep)
		sweepSingleDir(filepath.Join(cacheRoot, "cost-state"), now, &rep)
		bucketsDir := filepath.Join(cacheRoot, "buckets")
		if isRealDir(bucketsDir) {
			sweepSingleDir(bucketsDir, now, &rep)
			if entries, err := os.ReadDir(bucketsDir); err == nil {
				for _, ent := range entries {
					sub := filepath.Join(bucketsDir, ent.Name())
					if isRealDir(sub) {
						sweepSingleDir(sub, now, &rep)
					} else if isSymlink(sub) {
						rep.Skipped++
					}
				}
			}
		}
	} else if strings.TrimSpace(dirs.CacheDir) != "" {
		rep.Skipped++
	}

	if isSafeManagedRoot(dirs.DataDir) {
		dataRoot := filepath.Clean(dirs.DataDir)
		sweepSingleDir(dataRoot, now, &rep)
		sweepSingleDir(filepath.Join(dataRoot, "wire-state"), now, &rep)
	} else if strings.TrimSpace(dirs.DataDir) != "" {
		rep.Skipped++
	}

	if isSafeManagedRoot(dirs.ConfigDir) {
		sweepSingleDir(filepath.Clean(dirs.ConfigDir), now, &rep)
	} else if strings.TrimSpace(dirs.ConfigDir) != "" {
		rep.Skipped++
	}

	return rep
}

func isSafeManagedRoot(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return false
	}
	return isRealDir(filepath.Clean(trimmed))
}

func isRealDir(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	return fi.IsDir()
}

func isSymlink(path string) bool {
	fi, err := os.Lstat(path)
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeSymlink != 0
}

func isOrphanTempName(name string) bool {
	return strings.HasPrefix(name, ".tmp-") ||
		strings.HasPrefix(name, ".agent-hud-cfg-") ||
		strings.HasPrefix(name, ".agent-hud-settings-")
}

func sweepSingleDir(dir string, now time.Time, rep *SweepReport) {
	if !isRealDir(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		fullPath := filepath.Join(dir, name)
		fi, err := os.Lstat(fullPath)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			rep.Skipped++
			continue
		}
		// Never touch kernel flock files (*.flock).
		if strings.HasSuffix(name, ".flock") {
			continue
		}
		// Clean aged non-symlink .stub-* temporary directories created for Agy CLI safety stubs.
		if fi.IsDir() {
			if strings.HasPrefix(name, ".stub-") && now.Sub(fi.ModTime()) > orphanTempMaxAge {
				if os.RemoveAll(fullPath) == nil {
					rep.RemovedTemp++
				}
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}

		if isOrphanTempName(name) {
			if now.Sub(fi.ModTime()) > orphanTempMaxAge {
				if os.Remove(fullPath) == nil {
					rep.RemovedTemp++
				}
			}
			continue
		}

		if strings.HasSuffix(name, ".lock") {
			liveness, token, age, lockFI := checkLockLivenessAt(fullPath, now)
			switch liveness {
			case LockDead:
				if removed, rmErr := removeLockIfUnchanged(fullPath, token, lockFI); rmErr == nil && removed {
					rep.RemovedLocks++
				}
			case LockUnknown:
				if age > unknownLockMaxAge {
					if removed, rmErr := removeLockIfUnchanged(fullPath, token, lockFI); rmErr == nil && removed {
						rep.RemovedLocks++
					}
				}
			case LockAlive:
				// Live lock: never touch.
			}
		}
	}
}
