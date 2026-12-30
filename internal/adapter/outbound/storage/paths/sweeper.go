package paths

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	orphanTempMaxAge       = 60 * time.Second
	unknownLockMaxAge      = 60 * time.Second
	updateStageUnknownMaxS = 600
	pendingAliveLeaseSec   = 150
	pendingUnknownLeaseSec = 60
)

var managedCacheBuckets = []string{"git", "transcript", "workspace", "sysmem", "custom", "agydb"}

var reSweepWireStateLock = regexp.MustCompile(`^(claude|agy|pi|codex)(\.json)?\.lock$`)

// UpdateStageFileRegex matches staged update downloads/binaries under <CacheDir>/update-stage/.
var UpdateStageFileRegex = regexp.MustCompile(`^\.stage-([0-9]+)-([0-9]+)-[0-9a-f]{8}\.(arc|bin|exe)$`)

// SweepDirs lists the managed absolute directories scanned by SweepOrphans.
type SweepDirs struct {
	CacheDir  string
	DataDir   string
	ConfigDir string
}

// SweepReport summarizes the items cleaned or skipped by SweepOrphans, including structured binary-domain blocks.
type SweepReport struct {
	RemovedTemp        int    `json:"removedTemp"`
	RemovedLocks       int    `json:"removedLocks"`
	Skipped            int    `json:"skipped"`
	IncompleteDomains  int    `json:"-"`
	BinaryBlockReason  string `json:"binaryBlockReason,omitempty"`  // ""|"publish_lock_unverifiable"|"unrecoverable_publish_tx"
	BinaryBlockMessage string `json:"binaryBlockMessage,omitempty"` // human-readable guidance for operator/doctor
}

type sweepDomainMask uint8

const (
	sweepDomainData sweepDomainMask = 1 << iota
	sweepDomainBinary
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

	addDomain := func(raw string, dom sweepDomainMask, dst *string) bool {
		if strings.TrimSpace(raw) == "" {
			return false
		}
		clean := filepath.Clean(raw)
		if !filepath.IsAbs(clean) {
			rep.Skipped++
			rep.IncompleteDomains++
			return true
		}
		fi, lErr := os.Lstat(clean)
		if lErr != nil {
			if errors.Is(lErr, os.ErrNotExist) {
				// Normally absent directory is not an incomplete sweep.
				rep.Skipped++
				return false
			}
			rep.Skipped++
			rep.IncompleteDomains++
			return true
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
			rep.Skipped++
			rep.IncompleteDomains++
			return true
		}
		canon, err := filepath.EvalSymlinks(clean)
		if err != nil {
			rep.Skipped++
			rep.IncompleteDomains++
			return true
		}
		*dst = canon
		key := canonicalPathKey(canon)
		if existing, ok := byKey[key]; ok {
			existing.mask |= dom
			return false
		}
		entry := &sweepRootEntry{key: key, canonDir: canon, mask: dom}
		byKey[key] = entry
		ordered = append(ordered, entry)
		return false
	}

	dataDomainIncomplete := addDomain(dirs.DataDir, sweepDomainData, &dataCanon)
	_ = addDomain(dirs.CacheDir, sweepDomainCache, &cacheCanon)
	_ = addDomain(dirs.ConfigDir, sweepDomainConfig, &configCanon)

	var dataBinExists, dataBinInvalid bool
	if dataCanon != "" {
		if fi, bErr := os.Lstat(filepath.Join(dataCanon, "bin")); bErr == nil {
			if fi.Mode()&os.ModeSymlink == 0 && fi.IsDir() {
				dataBinExists = true
			} else {
				dataBinInvalid = true
			}
		} else if !errors.Is(bErr, os.ErrNotExist) {
			dataBinInvalid = true
		}
	}

	// Expand each root's required lock mask to also include any domain whose root is an ancestor
	// or descendant, so nested XDG layouts cannot bypass an active exclusive lock.
	// L1b (sweepDomainBinary) is included ONLY when <DataDir>/bin is an existing real directory.
	for _, entry := range ordered {
		if dataCanon != "" && pathsOverlapOrNest(entry.canonDir, dataCanon) {
			entry.mask |= sweepDomainData
			if dataBinExists {
				entry.mask |= sweepDomainBinary
			}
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
		isDataRoot := dataCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(dataCanon)
		isCacheRoot := cacheCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(cacheCanon)
		isConfigRoot := configCanon != "" && canonicalPathKey(entry.canonDir) == canonicalPathKey(configCanon)

		unlock, ok := tryAcquireSweepDomainLocks(entry.mask, dataCanon, cacheCanon, configCanon)
		if !ok {
			rep.Skipped++
			rep.IncompleteDomains++
			if isDataRoot {
				dataDomainIncomplete = true
			}
			continue
		}

		if isDataRoot {
			var jErr error
			protectedReceipts, jErr = loadActiveJournalReceipts(dataCanon)
			if jErr != nil {
				dataDomainIncomplete = true
				rep.Skipped++
				rep.IncompleteDomains++
			}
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
			if dataDomainIncomplete {
				rep.Skipped++
			} else {
				sweepUpdateStageDir(entry.canonDir, now, &rep)
			}

			bucketsDir := filepath.Join(entry.canonDir, "buckets")
			if fiB, bErr := os.Lstat(bucketsDir); bErr == nil {
				if fiB.Mode()&os.ModeSymlink != 0 || !fiB.IsDir() {
					rep.Skipped++
					rep.IncompleteDomains++
				} else {
					sweepSingleDir(bucketsDir, cacheSubRule, now, protectedReceipts, &rep)
					entries, rdErr := os.ReadDir(bucketsDir)
					if rdErr != nil {
						rep.IncompleteDomains++
					} else {
						managedSet := make(map[string]struct{}, len(managedCacheBuckets))
						for _, b := range managedCacheBuckets {
							managedSet[b] = struct{}{}
						}
						for _, ent := range entries {
							if _, ok := managedSet[ent.Name()]; !ok {
								continue
							}
							sub := filepath.Join(bucketsDir, ent.Name())
							sweepSingleDir(sub, cacheSubRule, now, protectedReceipts, &rep)
						}
					}
				}
			} else if !errors.Is(bErr, os.ErrNotExist) {
				rep.IncompleteDomains++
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
			if dataBinExists {
				sweepBinaryDir(entry.canonDir, now, &rep)
			} else if dataBinInvalid {
				rep.Skipped++
				rep.IncompleteDomains++
			}
		}

		unlock()
	}

	return rep
}

// tryAcquireSweepDomainLocks acquires shared locks strictly in L1a -> L1b -> L2 -> L3 order.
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
	if mask&sweepDomainBinary != 0 && !acquire(filepath.Join(dataDir, "bin", "lifecycle-binary.flock")) {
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

func sweepUpdateStageDir(cacheCanon string, now time.Time, rep *SweepReport) {
	stageDir := filepath.Join(cacheCanon, "update-stage")
	fiStage, sErr := os.Lstat(stageDir)
	if sErr != nil {
		if !errors.Is(sErr, os.ErrNotExist) {
			rep.IncompleteDomains++
		}
		return
	}
	if fiStage.Mode()&os.ModeSymlink != 0 || !fiStage.IsDir() {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	updFlock := filepath.Join(cacheCanon, "sync-state", "update.flock")
	uUpd, acq, err := TryAcquireFileLock(updFlock)
	if err != nil || !acq {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	defer uUpd()

	protectedBases, protErr := loadActivePendingAttemptStageFiles(cacheCanon, now.Unix())
	if protErr != nil {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}

	root, err := OpenPinnedRoot(stageDir)
	if err != nil {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	defer func() { _ = root.Close() }()

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		rep.IncompleteDomains++
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if _, prot := protectedBases[name]; prot {
			continue
		}
		m := UpdateStageFileRegex.FindStringSubmatch(name)
		if len(m) < 3 {
			continue
		}
		fi, lErr := root.Lstat(name)
		if lErr != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			rep.Skipped++
			continue
		}
		pid, err1 := strconv.Atoi(m[1])
		ts, err2 := strconv.ParseInt(m[2], 10, 64)
		if err1 != nil || err2 != nil || pid <= 0 {
			continue
		}
		switch pidProbeFn(pid) {
		case LockAlive:
			continue
		case LockDead:
			if rmErr := root.Remove(name); rmErr == nil {
				rep.RemovedTemp++
			} else if !errors.Is(rmErr, os.ErrNotExist) {
				rep.IncompleteDomains++
			}
		case LockUnknown:
			if now.Unix()-ts > updateStageUnknownMaxS && now.Sub(fi.ModTime()) > time.Duration(updateStageUnknownMaxS)*time.Second {
				if rmErr := root.Remove(name); rmErr == nil {
					rep.RemovedTemp++
				} else if !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
				}
			}
		}
	}
}

func loadActivePendingAttemptStageFiles(cacheCanon string, nowUnix int64) (map[string]struct{}, error) {
	syncDir := filepath.Join(cacheCanon, "sync-state")
	fiSync, lErr := os.Lstat(syncDir)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return nil, nil
		}
		return nil, lErr
	}
	if fiSync.Mode()&os.ModeSymlink != 0 || !fiSync.IsDir() {
		return nil, fmt.Errorf("%w: %s", ErrNotRegularFile, syncDir)
	}
	root, err := OpenPinnedRoot(syncDir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	raw, err := ReadBoundedRegularFileInRoot(root, "update.json", BoundedReadOptions{
		MaxBytes:       MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var doc struct {
		PendingAttempt *struct {
			PID               int    `json:"pid"`
			StagedArchivePath string `json:"stagedArchivePath"`
			StagedBinPath     string `json:"stagedBinPath"`
			CreatedAtUnix     int64  `json:"createdAtUnix"`
		} `json:"pendingAttempt"`
	}
	if uErr := json.Unmarshal(raw, &doc); uErr != nil {
		return nil, fmt.Errorf("parse update.json: %w", uErr)
	}
	if doc.PendingAttempt == nil {
		return nil, nil
	}
	att := doc.PendingAttempt
	active := false
	age := nowUnix - att.CreatedAtUnix
	switch pidProbeFn(att.PID) {
	case LockAlive:
		active = age < pendingAliveLeaseSec
	case LockUnknown:
		active = age < pendingUnknownLeaseSec
	case LockDead:
		active = false
	}
	if !active {
		return nil, nil
	}
	out := make(map[string]struct{}, 2)
	if att.StagedArchivePath != "" {
		out[filepath.Base(att.StagedArchivePath)] = struct{}{}
	}
	if att.StagedBinPath != "" {
		out[filepath.Base(att.StagedBinPath)] = struct{}{}
	}
	return out, nil
}

func sweepBinaryDir(dataCanon string, now time.Time, rep *SweepReport) {
	binDir := filepath.Join(dataCanon, "bin")
	if !isRealDir(binDir) {
		return
	}
	unlockPub, err := AcquirePublishLock(binDir, 50*time.Millisecond)
	if err != nil {
		switch {
		case errors.Is(err, ErrPublishLockUnverifiable):
			rep.BinaryBlockReason = "publish_lock_unverifiable"
			rep.BinaryBlockMessage = fmt.Sprintf("unverifiable publish lock at %s; inspect and remove stale lock manually after verifying no installer/updater is running", filepath.Join(binDir, "agent-hud.lock"))
		case errors.Is(err, ErrUnrecoverablePublishTx):
			rep.BinaryBlockReason = "unrecoverable_publish_tx"
			rep.BinaryBlockMessage = fmt.Sprintf("unrecoverable publish state in %s: %v", binDir, err)
		}
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	defer unlockPub()

	_, txPreErr := os.Lstat(filepath.Join(binDir, publishTxFile))
	hadOpenTx := txPreErr == nil

	if recErr := RecoverInterruptedPublishTx(binDir, runtime.GOOS); recErr != nil {
		if errors.Is(recErr, ErrUnrecoverablePublishTx) {
			rep.BinaryBlockReason = "unrecoverable_publish_tx"
			rep.BinaryBlockMessage = fmt.Sprintf("unrecoverable publish transaction in %s: %v", binDir, recErr)
		}
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	if hadOpenTx {
		if _, txPostErr := os.Lstat(filepath.Join(binDir, publishTxFile)); errors.Is(txPostErr, os.ErrNotExist) {
			rep.RemovedTemp++
		}
	}

	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	defer func() { _ = root.Close() }()

	// Never sweep .old/.upd if an open tx remains or stable binary is missing/unverified!
	if _, txErr := root.Lstat(publishTxFile); txErr == nil || !errors.Is(txErr, os.ErrNotExist) {
		rep.Skipped++
		return
	}
	binName := binaryNameForOS(runtime.GOOS)
	tEx, tSHA, tErr := inspectPinnedTxRegularFile(root, binName)
	if tErr != nil || !tEx {
		rep.Skipped++
		return
	}
	meta, mEx, mErr := inspectPinnedManagedMeta(root)
	if mErr != nil || !mEx || meta.BinaryName != binName || meta.SHA256 != tSHA {
		rep.Skipped++
		return
	}

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		rep.IncompleteDomains++
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if strings.HasSuffix(name, ".flock") || name == "agent-hud.lock" || name == binName ||
			name == managedBinaryMetadataFile || name == managedPathMetadataFile ||
			name == genInvalidatedFile || name == publishTxFile {
			continue
		}
		fi, lErr := root.Lstat(name)
		if lErr != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			rep.Skipped++
			continue
		}
		if ts, pid, ok := parseOldOrUpdTimestampPID(OldBinaryNameRegex, name); ok {
			liv := pidProbeFn(pid)
			if liv == LockDead || (liv == LockUnknown && now.Unix()-ts >= 60) {
				if rmErr := root.Remove(name); rmErr == nil {
					rep.RemovedTemp++
				} else if !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
				}
			}
			continue
		}
		if ts, pid, ok := parseOldOrUpdTimestampPID(UpdateTempNameRegex, name); ok {
			liv := pidProbeFn(pid)
			if liv == LockDead || (liv == LockUnknown && now.Unix()-ts >= 60) {
				if rmErr := root.Remove(name); rmErr == nil {
					rep.RemovedTemp++
				} else if !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
				}
			}
			continue
		}
		if pid, ok := parseLockTempPID(name); ok {
			if pidProbeFn(pid) == LockDead {
				if rmErr := root.Remove(name); rmErr == nil {
					rep.RemovedTemp++
				} else if !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
				}
			}
		}
	}
}

func loadActiveJournalReceipts(dataCanon string) (map[string]struct{}, error) {
	if dataCanon == "" {
		return nil, nil
	}
	root, err := OpenPinnedRoot(dataCanon)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()

	raw, err := ReadBoundedRegularFileInRoot(root, uninstallJournalFile, BoundedReadOptions{
		MaxBytes:       MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var parsed struct {
		Steps []struct {
			ShutdownRequestID string `json:"shutdownRequestId"`
		} `json:"steps"`
	}
	if uErr := json.Unmarshal(raw, &parsed); uErr != nil {
		return nil, fmt.Errorf("parse %s: %w", uninstallJournalFile, uErr)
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
	return out, nil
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
	fiDir, dErr := os.Lstat(dir)
	if dErr != nil {
		if !errors.Is(dErr, os.ErrNotExist) {
			rep.IncompleteDomains++
		}
		return
	}
	if fiDir.Mode()&os.ModeSymlink != 0 || !fiDir.IsDir() {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	root, err := OpenPinnedRoot(dir)
	if err != nil {
		rep.Skipped++
		rep.IncompleteDomains++
		return
	}
	defer func() { _ = root.Close() }()

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		rep.IncompleteDomains++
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
				removed, _, dirRemoved, stErr := cleanStubDirLeaves(fullPath)
				rep.RemovedTemp += len(removed)
				if dirRemoved && len(removed) == 0 {
					rep.RemovedTemp++
				}
				if stErr != nil {
					rep.IncompleteDomains++
				}
			}
			continue
		}
		if !fi.Mode().IsRegular() {
			continue
		}

		if rule.matchesTemp(name) {
			if now.Sub(fi.ModTime()) > orphanTempMaxAge {
				if rmErr := root.Remove(name); rmErr == nil {
					rep.RemovedTemp++
				} else if !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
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
				} else if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					rep.IncompleteDomains++
				}
			case LockUnknown:
				if age > unknownLockMaxAge {
					if removed, rmErr := removeLockIfUnchanged(fullPath, token, lockFI); rmErr == nil && removed {
						rep.RemovedLocks++
					} else if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
						rep.IncompleteDomains++
					}
				}
			case LockAlive:
				// Live lock: never touch.
			}
		}
	}
}
