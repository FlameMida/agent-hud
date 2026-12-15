package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

const uninstallJournalFile = "uninstall-journal.json"

var (
	reShutdownReceipt   = regexp.MustCompile(`^daemon-shutdown-receipt-[0-9a-f]{16,64}\.json$`)
	reQuotaSnapshot     = regexp.MustCompile(`^quota-snapshot(-v2)?-(claude|agy(-[0-9a-f]{12})?|provider-(anthropic|openai|google))\.json(\.lock)?$`)
	reTmpDigits         = regexp.MustCompile(`^\.tmp-[0-9]+$`)
	reBucketHexJSON     = regexp.MustCompile(`^[0-9a-f]{64}\.json$`)
	reHostHashJSON      = regexp.MustCompile(`^(claude|agy|pi|codex|unknown)-[0-9a-f]{12}\.json(\.lock)?$`)
	reHMACTmp           = regexp.MustCompile(`^\.hmac-[0-9]+\.tmp$`)
	reSessionJSON       = regexp.MustCompile(`^(claude|agy|pi|codex|unknown)-[A-Za-z0-9_-]+-[0-9a-f]{12}\.json$`)
	reSyncQuotaAgy      = regexp.MustCompile(`^quota-agy(-[0-9a-f]{12})?\.json$`)
	reSyncStubDir       = regexp.MustCompile(`^\.stub-[0-9a-f]{8}$`)
	rePiPackageStage    = regexp.MustCompile(`^pi-package\.stage-[0-9]+$`)
	reCfgTmp            = regexp.MustCompile(`^\.agent-hud-cfg-[0-9]+$`)
	reCfgCorrupt        = regexp.MustCompile(`^config\.corrupt-[0-9]+-[0-9a-f]{4}\.jsonc$`)
	reWireStateFile     = regexp.MustCompile(`^(claude|agy|pi|codex)\.(json|lock)$`)
	reWireStateJSONLock = regexp.MustCompile(`^(claude|agy|pi|codex)\.json\.lock$`)
	reSettingsTmp       = regexp.MustCompile(`^\.agent-hud-settings-[0-9a-fA-F]+$`)
	reBackupFile        = regexp.MustCompile(`^((claude|agy|codex)-statusline|agy-hooks|pi-wire)\.json$`)
	reBootstrapStage    = regexp.MustCompile(`^\.agent-hud\.(tmp|dl|extract|meta)\.[0-9]+(\.exe)?$`)
)

// UninstallCleanerOption configures UninstallCleaner for deterministic cross-platform testing.
type UninstallCleanerOption func(*UninstallCleaner)

// WithRemoveFileFn overrides file removal inside UninstallCleaner for tests.
func WithRemoveFileFn(fn func(path string) error) UninstallCleanerOption {
	return func(c *UninstallCleaner) { c.removeFileFn = fn }
}

// WithRunningExeLockedPredicate overrides the Windows running-binary-locked classifier for tests.
func WithRunningExeLockedPredicate(fn func(err error) bool) UninstallCleanerOption {
	return func(c *UninstallCleaner) { c.runningExeLocked = fn }
}

// UninstallCleaner manages four-lock lifecycle barriers, uninstall journals, and whitelisted Phase B purges.
type UninstallCleaner struct {
	env              map[string]string
	removeFileFn     func(path string) error
	runningExeLocked func(err error) bool
}

var _ port.UninstallFileCleaner = (*UninstallCleaner)(nil)

// NewUninstallCleaner constructs an UninstallCleaner rooted at directories resolved from env.
func NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner {
	c := &UninstallCleaner{env: env}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// AcquireDataExclusiveLock acquires the L1a exclusive OS-kernel lock on <DataDir>/lifecycle-data.flock.
func (c *UninstallCleaner) AcquireDataExclusiveLock() (port.DataExclusiveLease, error) {
	dd := DataDir(c.env)
	if strings.TrimSpace(dd) == "" {
		return nil, errors.New("data directory is empty")
	}
	if err := ensureNotSymlinkIfExists(dd); err != nil {
		return nil, err
	}
	return AcquireDataExclusiveLease(c.env)
}

// AcquirePurgeDomainLocks acquires exclusive domain locks strictly in L1b -> L2 -> L3 order.
// On any failure or contention, previously acquired locks are released in reverse order.
func (c *UninstallCleaner) AcquirePurgeDomainLocks(needBinaryExclusive, needCacheExclusive, needConfigExclusive bool) (func(), error) {
	var unlocks []func()
	releaseAll := func() {
		for i := len(unlocks) - 1; i >= 0; i-- {
			unlocks[i]()
		}
	}
	acquire := func(label, dir, lockPath string) error {
		if strings.TrimSpace(dir) == "" || strings.TrimSpace(lockPath) == "" {
			return fmt.Errorf("%s directory is empty", label)
		}
		if err := ensureNotSymlinkIfExists(dir); err != nil {
			return err
		}
		if err := ensureNotSymlinkIfExists(filepath.Dir(lockPath)); err != nil {
			return err
		}
		u, acq, err := TryAcquireFileLock(lockPath)
		if err != nil {
			return fmt.Errorf("acquire %s lock: %w", label, err)
		}
		if !acq {
			return port.ErrUninstallInProgress
		}
		unlocks = append(unlocks, u)
		return nil
	}

	if needBinaryExclusive {
		dd := DataDir(c.env)
		if err := acquire("binary", dd, LifecycleBinaryLockPath(c.env)); err != nil {
			releaseAll()
			return nil, err
		}
	}
	if needCacheExclusive {
		cd := CacheDir(c.env)
		if err := acquire("cache", cd, LifecycleCacheLockPath(cd)); err != nil {
			releaseAll()
			return nil, err
		}
	}
	if needConfigExclusive {
		cfg := ConfigDir(c.env)
		if err := acquire("config", cfg, LifecycleConfigLockPath(cfg)); err != nil {
			releaseAll()
			return nil, err
		}
	}

	var once sync.Once
	return func() { once.Do(releaseAll) }, nil
}

// ResolveBaseTargets resolves canonical directory and runtime targets for journal freezing.
func (c *UninstallCleaner) ResolveBaseTargets() port.UninstallJournalTargets {
	resolve := func(raw string) string {
		if strings.TrimSpace(raw) == "" {
			return ""
		}
		if err := ensureNotSymlinkIfExists(raw); err != nil {
			return ""
		}
		canon, err := ResolveCanonicalTarget(raw)
		if err != nil {
			return ""
		}
		return canon
	}

	rawData := DataDir(c.env)
	rawCache := CacheDir(c.env)
	rawCfg := ConfigDir(c.env)
	var piPkg, binPath string
	if strings.TrimSpace(rawData) != "" {
		piPkg = resolve(filepath.Join(rawData, piPackageDirLeaf))
		binPath = resolve(StableBinaryPath(c.env))
	}
	sockPath := RuntimeSocketPath(c.env)
	if sockPath != "" && !strings.HasPrefix(sockPath, `\\.\pipe\`) {
		if canonSock, err := ResolveCanonicalTarget(sockPath); err == nil {
			sockPath = canonSock
		}
	}

	return port.UninstallJournalTargets{
		ConfigDir:                   resolve(rawCfg),
		CacheDir:                    resolve(rawCache),
		DataDir:                     resolve(rawData),
		StableBinaryPath:            binPath,
		SocketPath:                  sockPath,
		PiPackageDir:                piPkg,
		HostSettings:                map[string]string{},
		ResolvedHostSettingsTargets: map[string]string{},
		HostHooks:                   map[string]string{},
		ResolvedHostHooksTargets:    map[string]string{},
		HostSkills:                  map[string]string{},
	}
}

const piPackageDirLeaf = "pi-package"

// LoadJournal reads <DataDir>/uninstall-journal.json without creating directories or acquiring locks.
func (c *UninstallCleaner) LoadJournal() (port.UninstallJournal, bool, error) {
	dd := DataDir(c.env)
	if strings.TrimSpace(dd) == "" {
		return port.UninstallJournal{}, false, errors.New("data directory is empty")
	}
	fi, err := os.Lstat(dd)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UninstallJournal{}, false, nil
		}
		return port.UninstallJournal{}, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return port.UninstallJournal{}, false, fmt.Errorf("data directory %q is not a real directory", dd)
	}
	canonData, err := ResolveCanonicalTarget(dd)
	if err != nil {
		return port.UninstallJournal{}, false, err
	}
	root, err := OpenPinnedRoot(canonData)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UninstallJournal{}, false, nil
		}
		return port.UninstallJournal{}, false, err
	}
	defer func() { _ = root.Close() }()

	jfi, err := root.Lstat(uninstallJournalFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UninstallJournal{}, false, nil
		}
		return port.UninstallJournal{}, false, err
	}
	if jfi.Mode()&os.ModeSymlink != 0 || !jfi.Mode().IsRegular() {
		return port.UninstallJournal{}, false, fmt.Errorf("uninstall journal is not a regular file")
	}
	raw, err := root.ReadFile(uninstallJournalFile)
	if err != nil {
		return port.UninstallJournal{}, false, err
	}
	var j port.UninstallJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return port.UninstallJournal{}, false, fmt.Errorf("parse uninstall journal: %w", err)
	}
	if j.SchemaVersion != 1 || strings.TrimSpace(j.RunID) == "" {
		return port.UninstallJournal{}, false, fmt.Errorf("invalid uninstall journal schema or runId")
	}
	normalizeJournalSlices(&j)
	return j, true, nil
}

func normalizeJournalSlices(j *port.UninstallJournal) {
	if j.Request.Hosts == nil {
		j.Request.Hosts = []string{}
	}
	if j.Request.ResolvedTargets.HostSettings == nil {
		j.Request.ResolvedTargets.HostSettings = map[string]string{}
	}
	if j.Request.ResolvedTargets.ResolvedHostSettingsTargets == nil {
		j.Request.ResolvedTargets.ResolvedHostSettingsTargets = map[string]string{}
	}
	if j.Request.ResolvedTargets.HostHooks == nil {
		j.Request.ResolvedTargets.HostHooks = map[string]string{}
	}
	if j.Request.ResolvedTargets.ResolvedHostHooksTargets == nil {
		j.Request.ResolvedTargets.ResolvedHostHooksTargets = map[string]string{}
	}
	if j.Request.ResolvedTargets.HostSkills == nil {
		j.Request.ResolvedTargets.HostSkills = map[string]string{}
	}
	if j.Steps == nil {
		j.Steps = []port.UninstallJournalStep{}
	}
	for i := range j.Steps {
		if j.Steps[i].AffectedPaths == nil {
			j.Steps[i].AffectedPaths = []string{}
		}
		if j.Steps[i].ExpectedRestoredSources == nil {
			j.Steps[i].ExpectedRestoredSources = []string{}
		}
	}
}

// SaveJournal atomically writes <DataDir>/uninstall-journal.json (0600) via an identity-pinned os.Root.
func (c *UninstallCleaner) SaveJournal(j port.UninstallJournal) error {
	dd := DataDir(c.env)
	if strings.TrimSpace(dd) == "" {
		return errors.New("data directory is empty")
	}
	if err := ensureNotSymlinkIfExists(dd); err != nil {
		return err
	}
	canonData, err := ResolveCanonicalTarget(dd)
	if err != nil {
		return err
	}
	normalizeJournalSlices(&j)
	data, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return WriteFilePinned(canonData, uninstallJournalFile, data, 0o600)
}

// RemoveJournal deletes <DataDir>/uninstall-journal.json via an identity-pinned os.Root.
func (c *UninstallCleaner) RemoveJournal() error {
	dd := DataDir(c.env)
	if strings.TrimSpace(dd) == "" {
		return errors.New("data directory is empty")
	}
	if err := ensureNotSymlinkIfExists(dd); err != nil {
		return err
	}
	canonData, err := ResolveCanonicalTarget(dd)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return RemoveRegularFilePinned(canonData, uninstallJournalFile)
}

// InspectPurgeTargets returns a read-only inventory of purge targets and preserved user files.
func (c *UninstallCleaner) InspectPurgeTargets(cwd string) port.PurgeTargetInventory {
	cacheDir := CacheDir(c.env)
	cfgDir := ConfigDir(c.env)
	dataDir := DataDir(c.env)
	var piPkgDir, stableBin string
	if strings.TrimSpace(dataDir) != "" {
		piPkgDir = filepath.Join(dataDir, piPackageDirLeaf)
		stableBin = StableBinaryPath(c.env)
	}

	inv := port.PurgeTargetInventory{
		CacheDir:             cacheDir,
		ConfigDir:            cfgDir,
		DataDir:              dataDir,
		PiPackageDir:         piPkgDir,
		StableBinaryPath:     stableBin,
		ExternalPathBinaries: []string{},
		CustomConfigFiles:    []string{},
	}

	if cacheDir != "" {
		if _, err := os.Lstat(cacheDir); err == nil {
			inv.CacheExists = true
		}
	}
	if cfgDir != "" {
		if _, err := os.Lstat(cfgDir); err == nil {
			inv.ConfigExists = true
		}
		if entries, err := os.ReadDir(cfgDir); err == nil {
			for _, ent := range entries {
				name := ent.Name()
				if name == "locales" {
					if locEntries, lErr := os.ReadDir(filepath.Join(cfgDir, "locales")); lErr == nil && len(locEntries) > 0 {
						inv.HasCustomLocales = true
					}
					continue
				}
				if name == "config.jsonc" || name == "config.undo.jsonc" || name == "config.jsonc.lock" ||
					name == "lifecycle-config.flock" || reCfgTmp.MatchString(name) || reCfgCorrupt.MatchString(name) {
					continue
				}
				inv.HasUnrelatedConfigCopies = true
				inv.CustomConfigFiles = append(inv.CustomConfigFiles, filepath.Join(cfgDir, name))
			}
			sort.Strings(inv.CustomConfigFiles)
		}
	}
	if piPkgDir != "" {
		if _, err := os.Lstat(piPkgDir); err == nil {
			inv.PiPackageExists = true
		}
	}
	if stableBin != "" {
		if _, err := os.Lstat(stableBin); err == nil {
			inv.StableBinaryExists = true
		}
	}
	if strings.TrimSpace(cwd) != "" {
		wsPath := filepath.Join(filepath.Clean(cwd), ".agent-hud.jsonc")
		inv.WorkspaceConfigPath = wsPath
		if _, err := os.Lstat(wsPath); err == nil {
			inv.WorkspaceConfigExists = true
		}
	}

	// Check XDG directory overlap/nesting across canonical paths.
	var canonRoots []string
	for _, d := range []string{cacheDir, cfgDir, dataDir} {
		if strings.TrimSpace(d) == "" {
			continue
		}
		if canon, err := ResolveCanonicalTarget(d); err == nil {
			canonRoots = append(canonRoots, canon)
		} else {
			canonRoots = append(canonRoots, filepath.Clean(d))
		}
	}
	for i := 0; i < len(canonRoots); i++ {
		for j := i + 1; j < len(canonRoots); j++ {
			if pathsOverlapOrNest(canonRoots[i], canonRoots[j]) {
				inv.DirsOverlap = true
			}
		}
	}

	// Collect external PATH binaries distinct from StableBinaryPath.
	goos := runtime.GOOS
	binName := binaryNameForOS(goos)
	pathEnv := envVal(c.env, "PATH")
	if pathEnv == "" && goos == "windows" {
		pathEnv = envVal(c.env, "Path")
	}
	seenBin := make(map[string]struct{})
	for _, entry := range splitPathEnv(pathEnv, goos) {
		if entry == "" {
			continue
		}
		cand := filepath.Join(entry, binName)
		if !isExecutableRegularFile(cand, goos) {
			continue
		}
		if stableBin != "" && samePathOrFile(cand, stableBin) {
			continue
		}
		key := canonicalPathKey(cand)
		if ev, err := filepath.EvalSymlinks(cand); err == nil {
			key = canonicalPathKey(ev)
		}
		if _, ok := seenBin[key]; ok {
			continue
		}
		seenBin[key] = struct{}{}
		inv.ExternalPathBinaries = append(inv.ExternalPathBinaries, cand)
	}
	sort.Strings(inv.ExternalPathBinaries)

	return inv
}

// PurgeTarget executes one whitelisted Phase B purge target after verifying the caller's data lease,
// frozen canonical targets, and symlink-free pinned directory handles.
func (c *UninstallCleaner) PurgeTarget(target string, opts port.PurgeOptions) port.PurgeStepResult {
	res := port.PurgeStepResult{
		Target:          target,
		Status:          "failed",
		RemovedPaths:    []string{},
		PreservedPaths:  []string{},
		ManualFollowups: []string{},
	}
	defer func() {
		sort.Strings(res.RemovedPaths)
		sort.Strings(res.PreservedPaths)
		sort.Strings(res.ManualFollowups)
	}()

	fail := func(msg string) port.PurgeStepResult {
		res.Status = "failed"
		res.Message = msg
		return res
	}

	if err := c.validateDataLease(opts.DataLease); err != nil {
		return fail(err.Error())
	}

	rawData := DataDir(c.env)
	rawCache := CacheDir(c.env)
	rawCfg := ConfigDir(c.env)
	if strings.TrimSpace(rawData) == "" {
		return fail("data directory is empty")
	}
	if err := ensureNotSymlinkIfExists(rawData); err != nil {
		return fail(err.Error())
	}
	canonData, err := ResolveCanonicalTarget(rawData)
	if err != nil {
		return fail(fmt.Sprintf("resolve data directory: %v", err))
	}
	if opts.FrozenTargets != nil && opts.FrozenTargets.DataDir != "" &&
		canonicalPathKey(canonData) != canonicalPathKey(opts.FrozenTargets.DataDir) {
		return fail("frozen data directory target mismatch")
	}

	protected := buildProtectedSet(opts.ProtectedPaths)
	domainKeys := make(map[string]struct{}, 3)
	domainKeys[canonicalPathKey(canonData)] = struct{}{}
	if rawCache != "" {
		if cc, cErr := ResolveCanonicalTarget(rawCache); cErr == nil {
			domainKeys[canonicalPathKey(cc)] = struct{}{}
		}
	}
	if rawCfg != "" {
		if cg, gErr := ResolveCanonicalTarget(rawCfg); gErr == nil {
			domainKeys[canonicalPathKey(cg)] = struct{}{}
		}
	}

	switch target {
	case "cache":
		return c.purgeCache(rawCache, opts.FrozenTargets, protected, domainKeys, res)
	case "pi_package":
		return c.purgePiPackage(canonData, opts.FrozenTargets, protected, res)
	case "config":
		return c.purgeConfig(rawCfg, opts.FrozenTargets, protected, res)
	case "data_residuals":
		return c.purgeDataResiduals(canonData, opts, protected, domainKeys, res)
	case "binary":
		return c.purgeBinary(canonData, opts.FrozenTargets, protected, domainKeys, res)
	default:
		return fail(fmt.Sprintf("unknown purge target %q", target))
	}
}

func (c *UninstallCleaner) validateDataLease(lease port.DataExclusiveLease) error {
	if lease == nil {
		return errors.New("exclusive data lease is required")
	}
	expected := DataDir(c.env)
	got := lease.DataDir()
	if strings.TrimSpace(expected) == "" || strings.TrimSpace(got) == "" {
		return errors.New("exclusive data lease has empty data directory")
	}
	expCanon, err1 := ResolveCanonicalTarget(expected)
	gotCanon, err2 := ResolveCanonicalTarget(got)
	if err1 != nil || err2 != nil {
		if canonicalPathKey(expected) != canonicalPathKey(got) {
			return errors.New("exclusive data lease directory mismatch")
		}
		return nil
	}
	if canonicalPathKey(expCanon) != canonicalPathKey(gotCanon) {
		return errors.New("exclusive data lease directory mismatch")
	}
	return nil
}

func (c *UninstallCleaner) purgeCache(
	rawCache string,
	frozen *port.UninstallJournalTargets,
	protected map[string]struct{},
	domainKeys map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	if strings.TrimSpace(rawCache) == "" {
		res.Status = "failed"
		res.Message = "cache directory is empty"
		return res
	}
	if err := ensureNotSymlinkIfExists(rawCache); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	canonCache, err := ResolveCanonicalTarget(rawCache)
	if err != nil {
		res.Status = "failed"
		res.Message = fmt.Sprintf("resolve cache directory: %v", err)
		return res
	}
	if frozen != nil && frozen.CacheDir != "" && canonicalPathKey(canonCache) != canonicalPathKey(frozen.CacheDir) {
		res.Status = "failed"
		res.Message = "frozen cache directory target mismatch"
		return res
	}
	fi, err := os.Lstat(canonCache)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			res.Status = "skipped"
			res.Message = "cache directory does not exist"
			return res
		}
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		res.Status = "failed"
		res.Message = "cache directory is not a real directory"
		return res
	}

	now := time.Now()
	isCacheTopLock := func(name string) bool {
		switch name {
		case "daily-cost-v2.json.lock", "daily-cost.json.lock", "pricing-catalog.json.lock",
			"daemon-start.lock", "daemon-upgrade.lock", "daemon-live.lock":
			return true
		}
		return strings.HasSuffix(name, ".lock") && reQuotaSnapshot.MatchString(name)
	}
	isCacheTopFile := func(name string) bool {
		switch name {
		case "daily-cost-v2.json", "daily-cost.json", "pricing-catalog.json",
			"daemon.sock", "daemon-last-shutdown.json":
			return true
		}
		return reShutdownReceipt.MatchString(name) ||
			(!strings.HasSuffix(name, ".lock") && reQuotaSnapshot.MatchString(name)) ||
			reTmpDigits.MatchString(name)
	}

	// Pass 1: fail-closed check of all managed subdirs, locks, and sync-state flocks before deleting.
	for _, subName := range []string{"buckets", "hooks", "cost-state", "sessions", "sync-state"} {
		subPath := filepath.Join(canonCache, subName)
		if sfi, sErr := os.Lstat(subPath); sErr == nil {
			if sfi.Mode()&os.ModeSymlink != 0 || !sfi.IsDir() {
				res.PreservedPaths = append(res.PreservedPaths, subPath)
				res.Status = "failed"
				res.Message = fmt.Sprintf("managed cache subdirectory %s is not a real directory", subName)
				return res
			}
		} else if !errors.Is(sErr, os.ErrNotExist) {
			res.Status = "failed"
			res.Message = sErr.Error()
			return res
		}
	}

	if err := checkDirLocksDead(canonCache, isCacheTopLock, now); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	for _, sub := range []string{"hooks", "cost-state"} {
		subPath := filepath.Join(canonCache, sub)
		if err := checkDirLocksDead(subPath, func(name string) bool {
			return strings.HasSuffix(name, ".lock") && reHostHashJSON.MatchString(name)
		}, now); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
	}
	syncDir := filepath.Join(canonCache, "sync-state")
	for _, flockName := range []string{"pricing.flock", "quota-agy.flock"} {
		flPath := filepath.Join(syncDir, flockName)
		if lfi, lErr := os.Lstat(flPath); lErr == nil {
			if lfi.Mode()&os.ModeSymlink != 0 || !lfi.Mode().IsRegular() {
				res.Status = "failed"
				res.Message = fmt.Sprintf("sync flock %s is not a regular file", flockName)
				return res
			}
			u, acq, fErr := TryAcquireFileLock(flPath)
			if fErr != nil || !acq {
				res.Status = "failed"
				res.Message = fmt.Sprintf("active sync flock: %s", flockName)
				return res
			}
			u()
		} else if !errors.Is(lErr, os.ErrNotExist) {
			res.Status = "failed"
			res.Message = lErr.Error()
			return res
		}
	}

	// Pass 2: whitelisted pinned removal.
	managedSubSet := map[string]struct{}{
		"buckets": {}, "hooks": {}, "cost-state": {}, "sessions": {}, "sync-state": {},
	}
	if err := cleanWhitelistedDir(canonCache, protected, now, func(name string, efi os.FileInfo) fileAction {
		if _, isSub := managedSubSet[name]; isSub && efi.IsDir() {
			return actionSkip
		}
		if name == "lifecycle-cache.flock" {
			return actionPreserve
		}
		if isCacheTopLock(name) {
			return actionRemoveDeadLock
		}
		if isCacheTopFile(name) {
			if name == "daemon.sock" && efi.Mode()&os.ModeSocket != 0 {
				return actionRemoveFile
			}
			if efi.Mode().IsRegular() {
				return actionRemoveFile
			}
		}
		return actionPreserve
	}, &res); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}

	// buckets/
	bucketsDir := filepath.Join(canonCache, "buckets")
	if isRealDir(bucketsDir) {
		bucketSet := make(map[string]struct{}, len(managedCacheBuckets))
		for _, b := range managedCacheBuckets {
			bucketSet[b] = struct{}{}
		}
		if err := cleanWhitelistedDir(bucketsDir, protected, now, func(name string, efi os.FileInfo) fileAction {
			if _, ok := bucketSet[name]; ok && efi.IsDir() {
				return actionSkip
			}
			if efi.Mode().IsRegular() && (name == ".last-prune" || reTmpDigits.MatchString(name)) {
				return actionRemoveFile
			}
			return actionPreserve
		}, &res); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		for _, b := range managedCacheBuckets {
			bDir := filepath.Join(bucketsDir, b)
			if sfi, sErr := os.Lstat(bDir); sErr == nil {
				if sfi.Mode()&os.ModeSymlink != 0 || !sfi.IsDir() {
					res.PreservedPaths = append(res.PreservedPaths, bDir)
					continue
				}
				if err := cleanWhitelistedDir(bDir, protected, now, func(name string, efi os.FileInfo) fileAction {
					if efi.Mode().IsRegular() && (reBucketHexJSON.MatchString(name) || reTmpDigits.MatchString(name)) {
						return actionRemoveFile
					}
					return actionPreserve
				}, &res); err != nil {
					res.Status = "failed"
					res.Message = err.Error()
					return res
				}
				removeDirIfEmpty(bDir, domainKeys, protected)
			}
		}
		removeDirIfEmpty(bucketsDir, domainKeys, protected)
	}

	// hooks/ and cost-state/
	for _, sub := range []string{"hooks", "cost-state"} {
		subDir := filepath.Join(canonCache, sub)
		if !isRealDir(subDir) {
			continue
		}
		if err := cleanWhitelistedDir(subDir, protected, now, func(name string, efi os.FileInfo) fileAction {
			if strings.HasSuffix(name, ".lock") && reHostHashJSON.MatchString(name) {
				return actionRemoveDeadLock
			}
			if efi.Mode().IsRegular() && (reHostHashJSON.MatchString(name) || reTmpDigits.MatchString(name)) {
				return actionRemoveFile
			}
			return actionPreserve
		}, &res); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		removeDirIfEmpty(subDir, domainKeys, protected)
	}

	// sessions/
	sessionsDir := filepath.Join(canonCache, "sessions")
	if isRealDir(sessionsDir) {
		if err := cleanWhitelistedDir(sessionsDir, protected, now, func(name string, efi os.FileInfo) fileAction {
			if efi.Mode().IsRegular() && (name == ".hmac.key" || reHMACTmp.MatchString(name) ||
				reTmpDigits.MatchString(name) || reSessionJSON.MatchString(name)) {
				return actionRemoveFile
			}
			return actionPreserve
		}, &res); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		removeDirIfEmpty(sessionsDir, domainKeys, protected)
	}

	// sync-state/
	if isRealDir(syncDir) {
		if err := cleanWhitelistedDir(syncDir, protected, now, func(name string, efi os.FileInfo) fileAction {
			if name == "pricing.flock" || name == "quota-agy.flock" {
				return actionPreserve
			}
			if efi.IsDir() && reSyncStubDir.MatchString(name) {
				return actionCleanStubDir
			}
			if efi.Mode().IsRegular() && (name == "pricing.json" || name == "quota-agy-last.json" ||
				reSyncQuotaAgy.MatchString(name) || reTmpDigits.MatchString(name)) {
				return actionRemoveFile
			}
			return actionPreserve
		}, &res); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		removeDirIfEmpty(syncDir, domainKeys, protected)
	}

	if len(res.RemovedPaths) > 0 {
		res.Status = "done"
	} else {
		res.Status = "skipped"
		res.Message = "no removable cache files found"
	}
	return res
}

func (c *UninstallCleaner) purgePiPackage(
	canonData string,
	frozen *port.UninstallJournalTargets,
	protected map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	expectedPiPkg := filepath.Join(canonData, piPackageDirLeaf)
	if frozen != nil && frozen.PiPackageDir != "" &&
		canonicalPathKey(expectedPiPkg) != canonicalPathKey(frozen.PiPackageDir) {
		res.Status = "failed"
		res.Message = "frozen pi-package directory target mismatch"
		return res
	}
	if _, err := os.Lstat(canonData); errors.Is(err, os.ErrNotExist) {
		res.Status = "skipped"
		res.Message = "data directory does not exist"
		return res
	}

	now := time.Now()
	lockPath := filepath.Join(canonData, "pi-package.lock")
	hasDeadLock := false
	var lockToken string
	var lockFI os.FileInfo
	if _, lErr := os.Lstat(lockPath); lErr == nil {
		liv, tok, _, lfi := checkLockLivenessAt(lockPath, now)
		if liv != LockDead {
			res.Status = "failed"
			res.Message = "active or unverifiable pi-package.lock"
			return res
		}
		hasDeadLock = true
		lockToken = tok
		lockFI = lfi
	} else if !errors.Is(lErr, os.ErrNotExist) {
		res.Status = "failed"
		res.Message = lErr.Error()
		return res
	}

	entries, err := os.ReadDir(canonData)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			res.Status = "skipped"
			return res
		}
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	var candidates []string
	for _, ent := range entries {
		name := ent.Name()
		if name == "pi-package" || name == "pi-package.prev" || rePiPackageStage.MatchString(name) {
			candidates = append(candidates, filepath.Join(canonData, name))
		}
	}
	sort.Strings(candidates)

	for _, dir := range candidates {
		if isPathProtected(dir, protected) {
			res.PreservedPaths = append(res.PreservedPaths, dir)
			continue
		}
		rem, pres, cErr := CleanManifestOwnedDir(dir)
		res.RemovedPaths = append(res.RemovedPaths, rem...)
		res.PreservedPaths = append(res.PreservedPaths, pres...)
		if cErr != nil {
			res.Status = "failed"
			res.Message = cErr.Error()
			return res
		}
	}

	if hasDeadLock && !isPathProtected(lockPath, protected) {
		if removed, rmErr := removeLockIfUnchanged(lockPath, lockToken, lockFI); rmErr == nil && removed {
			res.RemovedPaths = append(res.RemovedPaths, lockPath)
		}
	}

	if len(res.RemovedPaths) > 0 {
		res.Status = "done"
	} else {
		res.Status = "skipped"
		res.Message = "no removable pi-package files found"
	}
	return res
}

func (c *UninstallCleaner) purgeConfig(
	rawCfg string,
	frozen *port.UninstallJournalTargets,
	protected map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	if strings.TrimSpace(rawCfg) == "" {
		res.Status = "failed"
		res.Message = "config directory is empty"
		return res
	}
	if err := ensureNotSymlinkIfExists(rawCfg); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	canonCfg, err := ResolveCanonicalTarget(rawCfg)
	if err != nil {
		res.Status = "failed"
		res.Message = fmt.Sprintf("resolve config directory: %v", err)
		return res
	}
	if frozen != nil && frozen.ConfigDir != "" && canonicalPathKey(canonCfg) != canonicalPathKey(frozen.ConfigDir) {
		res.Status = "failed"
		res.Message = "frozen config directory target mismatch"
		return res
	}
	if _, err := os.Lstat(canonCfg); errors.Is(err, os.ErrNotExist) {
		res.Status = "skipped"
		res.Message = "config directory does not exist"
		return res
	}

	now := time.Now()
	if err := checkDirLocksDead(canonCfg, func(name string) bool {
		return name == "config.jsonc.lock"
	}, now); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}

	if err := cleanWhitelistedDir(canonCfg, protected, now, func(name string, efi os.FileInfo) fileAction {
		if name == "lifecycle-config.flock" || name == "locales" {
			return actionPreserve
		}
		if name == "config.jsonc.lock" {
			return actionRemoveDeadLock
		}
		if efi.Mode().IsRegular() && (name == "config.jsonc" || name == "config.undo.jsonc" ||
			reCfgTmp.MatchString(name) || reCfgCorrupt.MatchString(name)) {
			return actionRemoveFile
		}
		return actionPreserve
	}, &res); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}

	if len(res.RemovedPaths) > 0 {
		res.Status = "done"
	} else {
		res.Status = "skipped"
		res.Message = "no removable config files found"
	}
	return res
}

func (c *UninstallCleaner) purgeDataResiduals(
	canonData string,
	opts port.PurgeOptions,
	protected map[string]struct{},
	domainKeys map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	if _, err := os.Lstat(canonData); errors.Is(err, os.ErrNotExist) {
		res.Status = "skipped"
		res.Message = "data directory does not exist"
		return res
	}
	now := time.Now()

	if !opts.PreserveWireState {
		wsDir := filepath.Join(canonData, "wire-state")
		if err := ensureNotSymlinkIfExists(wsDir); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		if err := checkDirLocksDead(wsDir, func(name string) bool {
			return (strings.HasSuffix(name, ".lock") && reWireStateFile.MatchString(name)) || reWireStateJSONLock.MatchString(name)
		}, now); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		if isRealDir(wsDir) {
			if err := cleanWhitelistedDir(wsDir, protected, now, func(name string, efi os.FileInfo) fileAction {
				if (strings.HasSuffix(name, ".lock") && reWireStateFile.MatchString(name)) || reWireStateJSONLock.MatchString(name) {
					return actionRemoveDeadLock
				}
				if efi.Mode().IsRegular() && (reWireStateFile.MatchString(name) || reSettingsTmp.MatchString(name)) {
					return actionRemoveFile
				}
				return actionPreserve
			}, &res); err != nil {
				res.Status = "failed"
				res.Message = err.Error()
				return res
			}
			removeDirIfEmpty(wsDir, domainKeys, protected)
		}
	}

	if !opts.PreserveBackups {
		bkDir := filepath.Join(canonData, "backups")
		if err := ensureNotSymlinkIfExists(bkDir); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		if isRealDir(bkDir) {
			if err := cleanWhitelistedDir(bkDir, protected, now, func(name string, efi os.FileInfo) fileAction {
				if efi.Mode().IsRegular() && (reBackupFile.MatchString(name) || reSettingsTmp.MatchString(name)) {
					return actionRemoveFile
				}
				return actionPreserve
			}, &res); err != nil {
				res.Status = "failed"
				res.Message = err.Error()
				return res
			}
			removeDirIfEmpty(bkDir, domainKeys, protected)
		}
	}

	if len(res.RemovedPaths) > 0 {
		res.Status = "done"
	} else {
		res.Status = "skipped"
		res.Message = "no removable data residual files found"
	}
	return res
}

func (c *UninstallCleaner) purgeBinary(
	canonData string,
	frozen *port.UninstallJournalTargets,
	protected map[string]struct{},
	domainKeys map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	rawBin := StableBinaryPath(c.env)
	binName := filepath.Base(rawBin)
	rawBinDir := filepath.Join(DataDir(c.env), "bin")
	if err := ensureNotSymlinkIfExists(rawBinDir); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	binDir := filepath.Join(canonData, "bin")
	binPath := filepath.Join(binDir, binName)
	if frozen != nil && frozen.StableBinaryPath != "" &&
		canonicalPathKey(binPath) != canonicalPathKey(frozen.StableBinaryPath) {
		res.Status = "failed"
		res.Message = "frozen stable binary target mismatch"
		return res
	}

	if _, err := os.Lstat(binDir); errors.Is(err, os.ErrNotExist) {
		res.Status = "skipped"
		res.Message = "stable binary directory does not exist"
		return res
	}
	if err := ensureNotSymlinkIfExists(binDir); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}

	bfi, err := os.Lstat(binPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			res.Status = "skipped"
			res.Message = "stable binary does not exist"
			return res
		}
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	if bfi.Mode()&os.ModeSymlink != 0 || !bfi.Mode().IsRegular() {
		res.Status = "failed"
		res.Message = "refusing to delete non-regular or symlink stable binary"
		return res
	}
	if isPathProtected(binPath, protected) {
		res.Status = "skipped"
		res.PreservedPaths = append(res.PreservedPaths, binPath)
		res.Message = "stable binary is protected"
		return res
	}

	// Check and acquire bin/agent-hud.lock so POSIX ensure-binary.sh cannot race with purge.binary.
	now := time.Now()
	lockPath := filepath.Join(binDir, "agent-hud.lock")
	if _, lErr := os.Lstat(lockPath); lErr == nil {
		liv, _, _, _ := checkLockLivenessAt(lockPath, now)
		if liv != LockDead {
			res.Status = "failed"
			res.Message = "active or unverifiable bin/agent-hud.lock"
			return res
		}
	} else if !errors.Is(lErr, os.ErrNotExist) {
		res.Status = "failed"
		res.Message = lErr.Error()
		return res
	}
	unlockBinLock, lockErr := AcquireFileLock(lockPath, 30*time.Second, 200*time.Millisecond)
	if lockErr != nil {
		res.Status = "failed"
		res.Message = fmt.Sprintf("active or unverifiable bin/agent-hud.lock: %v", lockErr)
		return res
	}
	binLockReleased := false
	releaseBinLock := func() {
		if !binLockReleased {
			binLockReleased = true
			unlockBinLock()
		}
	}
	defer releaseBinLock()

	// Conservative 4-state provenance decision:
	// 1. Repository checkout overlap is unconditionally manual_required.
	if IsRepoOverlapDir(canonData) {
		res.Status = "manual_required"
		res.Message = "data directory overlaps a source repository checkout"
		res.PreservedPaths = append(res.PreservedPaths, binPath)
		res.ManualFollowups = append(res.ManualFollowups,
			fmt.Sprintf("Remove %s manually if desired (data directory overlaps a source repository checkout)", binPath))
		return res
	}

	root, err := OpenPinnedRoot(binDir)
	if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}

	// Re-verify binary entry and check active bootstrap staging files via the pinned root handle (fail closed).
	pbfi, pbErr := root.Lstat(binName)
	if pbErr != nil {
		_ = root.Close()
		if errors.Is(pbErr, os.ErrNotExist) {
			res.Status = "skipped"
			res.Message = "stable binary does not exist"
			return res
		}
		res.Status = "failed"
		res.Message = pbErr.Error()
		return res
	}
	if pbfi.Mode()&os.ModeSymlink != 0 || !pbfi.Mode().IsRegular() {
		_ = root.Close()
		res.Status = "failed"
		res.Message = "refusing to delete non-regular or symlink stable binary"
		return res
	}
	entries, rdErr := ReadPinnedDirEntries(root)
	if rdErr != nil {
		_ = root.Close()
		res.Status = "failed"
		res.Message = fmt.Sprintf("read bin directory: %v", rdErr)
		return res
	}
	for _, ent := range entries {
		if reBootstrapStage.MatchString(ent.Name()) {
			_ = root.Close()
			res.Status = "failed"
			res.Message = fmt.Sprintf("active bootstrap staging file: %s", ent.Name())
			return res
		}
	}

	// 2. Missing, symlinked, corrupt, or SHA-mismatched provenance metadata -> manual_required.
	//    Unexpected permission/I/O read errors -> failed.
	metaPath := filepath.Join(binDir, managedBinaryMetadataFile)
	provenanceOK := false
	mfi, mErr := root.Lstat(managedBinaryMetadataFile)
	if mErr != nil && !errors.Is(mErr, os.ErrNotExist) {
		_ = root.Close()
		res.Status = "failed"
		res.Message = fmt.Sprintf("stat %s: %v", managedBinaryMetadataFile, mErr)
		res.PreservedPaths = append(res.PreservedPaths, binPath)
		return res
	}
	if mErr == nil && mfi.Mode()&os.ModeSymlink == 0 && mfi.Mode().IsRegular() {
		rawMeta, rErr := root.ReadFile(managedBinaryMetadataFile)
		if rErr != nil {
			_ = root.Close()
			res.Status = "failed"
			res.Message = fmt.Sprintf("read %s: %v", managedBinaryMetadataFile, rErr)
			res.PreservedPaths = append(res.PreservedPaths, binPath)
			return res
		}
		var meta ManagedBinaryMetadata
		if json.Unmarshal(rawMeta, &meta) == nil &&
			meta.SchemaVersion == 1 &&
			meta.BinaryName == binName &&
			strings.TrimSpace(meta.SHA256) != "" {
			rawBinBytes, bErr := root.ReadFile(binName)
			if bErr != nil {
				_ = root.Close()
				res.Status = "failed"
				res.Message = fmt.Sprintf("read stable binary: %v", bErr)
				res.PreservedPaths = append(res.PreservedPaths, binPath)
				return res
			}
			sum := sha256.Sum256(rawBinBytes)
			if strings.EqualFold(strings.TrimSpace(meta.SHA256), hex.EncodeToString(sum[:])) {
				provenanceOK = true
			}
		}
	}
	if !provenanceOK {
		_ = root.Close()
		res.Status = "manual_required"
		res.Message = "missing or mismatched managed binary provenance metadata"
		res.PreservedPaths = append(res.PreservedPaths, binPath)
		res.ManualFollowups = append(res.ManualFollowups,
			fmt.Sprintf("Remove %s manually (missing, corrupt, or mismatched %s)", binPath, managedBinaryMetadataFile))
		return res
	}

	// 3. Valid matching provenance and non-repo: remove binary and provenance metadata.
	var rmErr error
	if c.removeFileFn != nil {
		rmErr = c.removeFileFn(binPath)
	} else {
		rmErr = root.Remove(binName)
	}
	if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
		_ = root.Close()
		if c.isRunningExeLocked(rmErr, binPath) {
			res.Status = "manual_required"
			res.Message = "stable binary is locked by a running process"
			res.PreservedPaths = append(res.PreservedPaths, binPath)
			res.ManualFollowups = append(res.ManualFollowups,
				fmt.Sprintf("Remove %s manually after stopping running agent-hud processes", binPath))
			return res
		}
		res.Status = "failed"
		res.Message = fmt.Sprintf("remove stable binary: %v", rmErr)
		res.PreservedPaths = append(res.PreservedPaths, binPath)
		return res
	}
	res.RemovedPaths = append(res.RemovedPaths, binPath)

	if !isPathProtected(metaPath, protected) {
		if mRmErr := root.Remove(managedBinaryMetadataFile); mRmErr == nil {
			res.RemovedPaths = append(res.RemovedPaths, metaPath)
		} else if !errors.Is(mRmErr, os.ErrNotExist) {
			res.PreservedPaths = append(res.PreservedPaths, metaPath)
		}
	}
	flockPath := filepath.Join(binDir, "lifecycle-binary.flock")
	if _, flErr := root.Lstat("lifecycle-binary.flock"); flErr == nil {
		res.PreservedPaths = append(res.PreservedPaths, flockPath)
	}
	_ = root.Close()
	releaseBinLock()
	removeDirIfEmpty(binDir, domainKeys, protected)

	res.Status = "done"
	return res
}

func (c *UninstallCleaner) isRunningExeLocked(err error, binPath string) bool {
	if c != nil && c.runningExeLocked != nil {
		return c.runningExeLocked(err)
	}
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		// ERROR_SHARING_VIOLATION (32), ERROR_LOCK_VIOLATION (33).
		if errno == 32 || errno == 33 {
			return true
		}
		// Go's (*os.Root).Remove uses NtSetInformationFile(FileDispositionInformationEx), which
		// maps STATUS_CANNOT_DELETE on a mapped running executable to ERROR_ACCESS_DENIED (5).
		// Classify errno 5 as running-exe-locked only when confirmed to be the current executable
		// so generic ACL permission errors still fail closed.
		if errno == 5 && binPath != "" {
			if exe, eErr := os.Executable(); eErr == nil && samePathOrFile(exe, binPath) {
				return true
			}
		}
	}
	return false
}

type fileAction uint8

const (
	actionPreserve fileAction = iota
	actionSkip
	actionRemoveFile
	actionRemoveDeadLock
	actionCleanStubDir
)

func checkDirLocksDead(dir string, isManagedLock func(string) bool, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	for _, ent := range entries {
		name := ent.Name()
		if !isManagedLock(name) {
			continue
		}
		liv, _, _, _ := checkLockLivenessAt(filepath.Join(dir, name), now)
		if liv != LockDead {
			return fmt.Errorf("active or unverifiable lock: %s", name)
		}
	}
	return nil
}

func cleanWhitelistedDir(
	dir string,
	protected map[string]struct{},
	now time.Time,
	classify func(name string, fi os.FileInfo) fileAction,
	res *port.PurgeStepResult,
) error {
	root, err := OpenPinnedRoot(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	entries, err := ReadPinnedDirEntries(root)
	if err != nil {
		return err
	}
	for _, ent := range entries {
		name := ent.Name()
		full := filepath.Join(dir, name)
		if isPathProtected(full, protected) {
			res.PreservedPaths = append(res.PreservedPaths, full)
			continue
		}
		fi, lErr := root.Lstat(name)
		if lErr != nil {
			continue
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			res.PreservedPaths = append(res.PreservedPaths, full)
			continue
		}
		switch classify(name, fi) {
		case actionSkip:
			continue
		case actionPreserve:
			res.PreservedPaths = append(res.PreservedPaths, full)
		case actionRemoveFile:
			if rmErr := root.Remove(name); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				return rmErr
			}
			res.RemovedPaths = append(res.RemovedPaths, full)
		case actionRemoveDeadLock:
			liv, tok, _, lfi := checkLockLivenessAt(full, now)
			if liv != LockDead {
				return fmt.Errorf("active or unverifiable lock: %s", name)
			}
			removed, rmErr := removeLockIfUnchanged(full, tok, lfi)
			if rmErr != nil {
				return rmErr
			}
			if removed {
				res.RemovedPaths = append(res.RemovedPaths, full)
			}
		case actionCleanStubDir:
			rem, pres, _, sErr := cleanStubDirLeaves(full)
			res.RemovedPaths = append(res.RemovedPaths, rem...)
			res.PreservedPaths = append(res.PreservedPaths, pres...)
			if sErr != nil {
				return sErr
			}
		}
	}
	return nil
}

func removeDirIfEmpty(dir string, domainKeys, protected map[string]struct{}) {
	key := canonicalPathKey(dir)
	if _, isDomain := domainKeys[key]; isDomain {
		return
	}
	if _, isProt := protected[key]; isProt {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		return
	}
	_ = os.Remove(dir)
}

func ensureNotSymlinkIfExists(p string) error {
	if strings.TrimSpace(p) == "" {
		return nil
	}
	fi, err := os.Lstat(p)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing symlink path %q", p)
	}
	return nil
}

func canonicalPathKey(p string) string {
	c := filepath.Clean(p)
	if runtime.GOOS == "windows" {
		return strings.ToLower(c)
	}
	return c
}

func pathsOverlapOrNest(a, b string) bool {
	ka := canonicalPathKey(a)
	kb := canonicalPathKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	sep := string(filepath.Separator)
	prefixA := ka
	if !strings.HasSuffix(prefixA, sep) {
		prefixA += sep
	}
	prefixB := kb
	if !strings.HasSuffix(prefixB, sep) {
		prefixB += sep
	}
	return strings.HasPrefix(ka, prefixB) || strings.HasPrefix(kb, prefixA)
}

func buildProtectedSet(paths []string) map[string]struct{} {
	if len(paths) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(paths)*2)
	for _, p := range paths {
		if strings.TrimSpace(p) == "" {
			continue
		}
		out[canonicalPathKey(p)] = struct{}{}
		if canon, err := ResolveCanonicalTarget(p); err == nil {
			out[canonicalPathKey(canon)] = struct{}{}
		}
	}
	return out
}

func isPathProtected(p string, protected map[string]struct{}) bool {
	if len(protected) == 0 {
		return false
	}
	_, ok := protected[canonicalPathKey(p)]
	return ok
}

// NewCacheLeaseAcquirer returns a port.CacheLeaseAcquirer bound to <cacheDir>/lifecycle-cache.flock.
func NewCacheLeaseAcquirer(cacheDir string) port.CacheLeaseAcquirer {
	return cacheLeaseAcquirer{cacheDir: cacheDir}
}

type cacheLeaseAcquirer struct {
	cacheDir string
}

func (a cacheLeaseAcquirer) TryAcquireCacheSharedLease() (func(), bool, error) {
	lp := LifecycleCacheLockPath(a.cacheDir)
	if lp == "" {
		return func() {}, true, nil
	}
	return TryAcquireSharedLock(lp)
}
