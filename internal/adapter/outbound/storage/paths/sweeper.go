package paths

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	orphanTempMaxAge  = 60 * time.Second
	unknownLockMaxAge = 60 * time.Second
)

var managedCacheBuckets = []string{"git", "transcript", "workspace", "sysmem", "custom"}

var reSweepWireStateLock = regexp.MustCompile(`^(claude|agy|pi|codex)(\.json)?\.lock$`)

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

type sweepDomainMask uint8

const (
	sweepDomainData sweepDomainMask = 1 << iota
	sweepDomainCache
	sweepDomainConfig
)

type sweepRule struct {
	allowTmp         bool
	allowCfgTmp      bool
	allowSettingsTmp bool
	allowCacheLocks  bool
	allowDataLocks   bool
	allowConfigLocks bool
	allowStubDirs    bool
}

func (r sweepRule) merge(other sweepRule) sweepRule {
	return sweepRule{
		allowTmp:         r.allowTmp || other.allowTmp,
		allowCfgTmp:      r.allowCfgTmp || other.allowCfgTmp,
		allowSettingsTmp: r.allowSettingsTmp || other.allowSettingsTmp,
		allowCacheLocks:  r.allowCacheLocks || other.allowCacheLocks,
		allowDataLocks:   r.allowDataLocks || other.allowDataLocks,
		allowConfigLocks: r.allowConfigLocks || other.allowConfigLocks,
		allowStubDirs:    r.allowStubDirs || other.allowStubDirs,
	}
}

type sweepRootEntry struct {
	key      string
	canonDir string
	mask     sweepDomainMask
}

// SweepOrphans safely cleans stale orphan temporary files (>60s) and confirmed dead or expired-unknown
// lock files across cacheDir, dataDir, and configDir.
//
// Overlapping roots are deduplicated by canonical path and all owning domain shared locks are acquired
// strictly in L1a (data) -> L2 (cache) -> L3 (config) order; if any owning domain lock is held
// exclusively, the entire overlapping root is skipped. Only domain-specific patterns are cleaned,
// *.flock files and receipts referenced by an active uninstall journal are always preserved, and
// sync-state/.stub-* directories use owned leaf cleanup (open, xdg-open) instead of os.RemoveAll.
func SweepOrphans(dirs SweepDirs, now time.Time) SweepReport {
	var rep SweepReport
	if now.IsZero() {
		now = time.Now()
	}

	var (
		dataCanon   string
		cacheCanon  string
		configCanon string
		byKey       = make(map[string]*sweepRootEntry, 3)
		ordered     []*sweepRootEntry
	)

	addDomain := func(raw string, dom sweepDomainMask, dst *string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		if !isSafeManagedRoot(raw) {
			rep.Skipped++
			return
		}
		canon, err := filepath.EvalSymlinks(filepath.Clean(raw))
		if err != nil {
			rep.Skipped++
			return
		}
		*dst = canon
		key := canonicalPathKey(canon)
		if existing, ok := byKey[key]; ok {
			existing.mask |= dom
			return
		}
		entry := &sweepRootEntry{key: key, canonDir: canon, mask: dom}
		byKey[key] = entry
		ordered = append(ordered, entry)
	}

	addDomain(dirs.DataDir, sweepDomainData, &dataCanon)
	addDomain(dirs.CacheDir, sweepDomainCache, &cacheCanon)
	addDomain(dirs.ConfigDir, sweepDomainConfig, &configCanon)

	// Expand each root's required lock mask to also include any domain whose root is an ancestor
	// or descendant, so nested XDG layouts cannot bypass an active exclusive lock.
	for _, entry := range ordered {
		if dataCanon != "" && pathsOverlapOrNest(entry.canonDir, dataCanon) {
			entry.mask |= sweepDomainData
		}
		if cacheCanon != "" && pathsOverlapOrNest(entry.canonDir, cacheCanon) {
			entry.mask |= sweepDomainCache
		}
		if configCanon != "" && pathsOverlapOrNest(entry.canonDir, configCanon) {
			entry.mask |= sweepDomainConfig
		}
	}

	var protectedReceipts map[string]struct{}

	for _, entry := range ordered {
		unlock, ok := tryAcquireSweepDomainLocks(entry.mask, dataCanon, cacheCanon, configCanon)
		if !ok {
			rep.Skipped++
			continue
		}

		isDataRoot := dataCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(dataCanon)
		isCacheRoot := cacheCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(cacheCanon)
		isConfigRoot := configCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(configCanon)

		if isDataRoot {
			protectedReceipts = loadActiveJournalReceipts(dataCanon)
		}

		var rootRule sweepRule
		if isCacheRoot {
			rootRule = rootRule.merge(sweepRule{allowTmp: true, allowCacheLocks: true})
		}
		if isDataRoot {
			rootRule = rootRule.merge(sweepRule{allowSettingsTmp: true, allowDataLocks: true})
		}
		if isConfigRoot {
			rootRule = rootRule.merge(sweepRule{allowCfgTmp: true, allowConfigLocks: true})
		}
		sweepSingleDir(entry.canonDir, rootRule, now, protectedReceipts, &rep)

		if isCacheRoot {
			cacheSubRule := sweepRule{allowTmp: true, allowCacheLocks: true}
			sweepSingleDir(filepath.Join(entry.canonDir, "sessions"), cacheSubRule, now, protectedReceipts, &rep)
			sweepSingleDir(filepath.Join(entry.canonDir, "hooks"), cacheSubRule, now, protectedReceipts, &rep)
			sweepSingleDir(filepath.Join(entry.canonDir, "cost-state"), cacheSubRule, now, protectedReceipts, &rep)
			sweepSingleDir(filepath.Join(entry.canonDir, "sync-state"), sweepRule{
				allowTmp:        true,
				allowCacheLocks: true,
				allowStubDirs:   true,
			}, now, protectedReceipts, &rep)

			bucketsDir := filepath.Join(entry.canonDir, "buckets")
			if isRealDir(bucketsDir) {
				sweepSingleDir(bucketsDir, cacheSubRule, now, protectedReceipts, &rep)
				if entries, err := os.ReadDir(bucketsDir); err == nil {
					managedSet := make(map[string]struct{}, len(managedCacheBuckets))
					for _, b := range managedCacheBuckets {
						managedSet[b] = struct{}{}
					}
					for _, ent := range entries {
						if _, ok := managedSet[ent.Name()]; !ok {
							continue
						}
						sub := filepath.Join(bucketsDir, ent.Name())
						if isRealDir(sub) {
							sweepSingleDir(sub, cacheSubRule, now, protectedReceipts, &rep)
						} else if isSymlink(sub) {
							rep.Skipped++
						}
					}
				}
			}
		}

		if isDataRoot {
			sweepSingleDir(filepath.Join(entry.canonDir, "wire-state"), sweepRule{
				allowSettingsTmp: true,
				allowDataLocks:   true,
			}, now, protectedReceipts, &rep)
			sweepSingleDir(filepath.Join(entry.canonDir, "backups"), sweepRule{
				allowSettingsTmp: true,
			}, now, protectedReceipts, &rep)
		}

		unlock()
	}

	return rep
}

// tryAcquireSweepDomainLocks acquires shared locks strictly in L1a -> L2 -> L3 order.
func tryAcquireSweepDomainLocks(mask sweepDomainMask, dataDir, cacheDir, configDir string) (func(), bool) {
	var unlocks []func()
	releaseAll := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	acquire := func(lockPath string) bool {
		if lockPath == "" {
			return false
		}
		u, acq, err := TryAcquireSharedLock(lockPath)
		if err != nil || !acq {
			return false
		}
		unlocks = append(unlocks, u)
		return true
	}

	if mask&sweepDomainData != 0 && !acquire(filepath.Join(dataDir, "lifecycle-data.flock")) {
		releaseAll()
		return nil, false
	}
	if mask&sweepDomainCache != 0 && !acquire(LifecycleCacheLockPath(cacheDir)) {
		releaseAll()
		return nil, false
	}
	if mask&sweepDomainConfig != 0 && !acquire(LifecycleConfigLockPath(configDir)) {
		releaseAll()
		return nil, false
	}
	return releaseAll, true
}

func loadActiveJournalReceipts(dataCanon string) map[string]struct{} {
	if dataCanon == "" {
		return nil
	}
	root, err := OpenPinnedRoot(dataCanon)
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()

	fi, err := root.Lstat(uninstallJournalFile)
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil
	}
	raw, err := root.ReadFile(uninstallJournalFile)
	if err != nil {
		return nil
	}
	var parsed struct {
		Steps []struct {
			ShutdownRequestID string `json:"shutdownRequestId"`
		} `json:"steps"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	var out map[string]struct{}
	for _, st := range parsed.Steps {
		id := strings.TrimSpace(st.ShutdownRequestID)
		if id == "" {
			continue
		}
		if out == nil {
			out = make(map[string]struct{})
		}
		out["daemon-shutdown-receipt-"+id+".json"] = struct{}{}
	}
	return out
}

func isSafeManagedRoot(dir string) bool {
	if strings.TrimSpace(dir) == "" || !filepath.IsAbs(dir) {
		return false
	}
	return isRealDir(filepath.Clean(dir))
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

func (r sweepRule) matchesTemp(name string) bool {
	if r.allowTmp && strings.HasPrefix(name, ".tmp-") {
		return true
	}
	if r.allowCfgTmp && strings.HasPrefix(name, ".agent-hud-cfg-") {
		return true
	}
	if r.allowSettingsTmp && strings.HasPrefix(name, ".agent-hud-settings-") {
		return true
	}
	return false
}

func (r sweepRule) matchesLock(name string) bool {
	if !strings.HasSuffix(name, ".lock") {
		return false
	}
	isConfigLock := name == "config.jsonc.lock"
	isDataLock := name == "pi-package.lock" || name == "agent-hud.lock" || reSweepWireStateLock.MatchString(name)
	if isConfigLock {
		return r.allowConfigLocks
	}
	if isDataLock {
		return r.allowDataLocks
	}
	return r.allowCacheLocks
}

// cleanStubDirLeaves removes only regular non-symlink "open" and "xdg-open" entries inside stubDir,
// preserving any unknown user files, and removes stubDir only when completely empty.
func cleanStubDirLeaves(stubDir string) (removed []string, preserved []string, dirRemoved bool, err error) {
	root, openErr := OpenPinnedRoot(stubDir)
	if openErr != nil {
		if errors.Is(openErr, os.ErrNotExist) {
			return nil, nil, false, nil
		}
		return nil, nil, false, openErr
	}

	entries, rdErr := ReadPinnedDirEntries(root)
	if rdErr != nil {
		_ = root.Close()
		return nil, nil, false, rdErr
	}
	for _, ent := range entries {
		name := ent.Name()
		full := filepath.Join(stubDir, name)
		fi, lErr := root.Lstat(name)
		if lErr != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() || (name != "open" && name != "xdg-open") {
			preserved = append(preserved, full)
			continue
		}
		if rmErr := root.Remove(name); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			if err == nil {
				err = rmErr
			}
			preserved = append(preserved, full)
			continue
		}
		removed = append(removed, full)
	}
	_ = root.Close()

	if remEntries, eErr := os.ReadDir(stubDir); eErr == nil && len(remEntries) == 0 {
		if rmErr := os.Remove(stubDir); rmErr == nil {
			dirRemoved = true
		}
	}
	return removed, preserved, dirRemoved, err
}

func sweepSingleDir(dir string, rule sweepRule, now time.Time, protectedReceipts map[string]struct{}, rep *SweepReport) {
	if !isRealDir(dir) {
		return
	}
	root, err := OpenPinnedRoot(dir)
	if err != nil {
		rep.Skipped++
		return
	}
	defer func() { _ = root.Close() }()

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasSuffix(name, ".flock") {
			continue
		}
		if protectedReceipts != nil {
			if _, ok := protectedReceipts[name]; ok {
				continue
			}
		}
		fi, err := root.Lstat(name)
		if err != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			rep.Skipped++
			continue
		}
		fullPath := filepath.Join(dir, name)
		if fi.IsDir() {
			if rule.allowStubDirs && strings.HasPrefix(name, ".stub-") && now.Sub(fi.ModTime()) > orphanTempMaxAge {
				removed, _, dirRemoved, _ := cleanStubDirLeaves(fullPath)
				rep.RemovedTemp += len(removed)
				if dirRemoved && len(removed) == 0 {
					rep.RemovedTemp++
				}
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}

		if rule.matchesTemp(name) {
			if now.Sub(fi.ModTime()) > orphanTempMaxAge {
				if root.Remove(name) == nil {
					rep.RemovedTemp++
				}
			}
			continue
		}

		if rule.matchesLock(name) {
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
