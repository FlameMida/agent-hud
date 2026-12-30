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

// WithUninstallPathConfigurator injects a PathConfigurator (defaults to NewPathManager()) for uninstall PATH cleanup.
func WithUninstallPathConfigurator(pm port.PathConfigurator) UninstallCleanerOption {
	return func(c *UninstallCleaner) { c.pathCfg = pm }
}

// UninstallCleaner manages four-lock lifecycle barriers, uninstall journals, and whitelisted Phase B purges.
type UninstallCleaner struct {
	env              map[string]string
	removeFileFn     func(path string) error
	runningExeLocked func(err error) bool
	pathCfg          port.PathConfigurator
}

var _ port.UninstallFileCleaner = (*UninstallCleaner)(nil)

// NewUninstallCleaner constructs an UninstallCleaner rooted at directories resolved from env.
func NewUninstallCleaner(env map[string]string, opts ...UninstallCleanerOption) *UninstallCleaner {
	c := &UninstallCleaner{env: env, pathCfg: NewPathManager()}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	if c.pathCfg == nil {
		c.pathCfg = NewPathManager()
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
	var piPkg, binPath, updStage string
	if strings.TrimSpace(rawData) != "" {
		piPkg = resolve(filepath.Join(rawData, piPackageDirLeaf))
		binPath = resolve(StableBinaryPath(c.env))
	}
	if strings.TrimSpace(rawCache) != "" {
		updStage = resolve(filepath.Join(rawCache, "update-stage"))
	}
	sockTarget, sockErr := ResolveRuntimeSocketTarget(c.env)
	sockPath := ""
	sockPathErr := ""
	if sockErr != nil {
		sockPathErr = sockErr.Error()
	} else {
		sockPath = sockTarget.Path
		if sockPath != "" && !strings.HasPrefix(sockPath, `\\.\pipe\`) {
			if canonSock, err := ResolveCanonicalTarget(sockPath); err == nil {
				sockPath = canonSock
			}
		}
	}

	return port.UninstallJournalTargets{
		ConfigDir:                   resolve(rawCfg),
		CacheDir:                    resolve(rawCache),
		DataDir:                     resolve(rawData),
		StableBinaryPath:            binPath,
		SocketPath:                  sockPath,
		SocketPathError:             sockPathErr,
		PiPackageDir:                piPkg,
		UpdateStageDir:              updStage,
		HostSettings:                map[string]string{},
		ResolvedHostSettingsTargets: map[string]string{},
		HostHooks:                   map[string]string{},
		ResolvedHostHooksTargets:    map[string]string{},
		HostSkills:                  map[string]string{},
	}
}

// SnapshotManagedBinaryAndPath performs a read-only freeze of the stable binary live SHA-256,
// publishGenId, cross-platform OS file identity, and managed PATH manifest for uninstall journals.
func (c *UninstallCleaner) SnapshotManagedBinaryAndPath() (binarySHA string, binaryPublishGenID string, fileID *port.FrozenFileIdentity, pathMeta *port.FrozenPathManifest, err error) {
	dd := DataDir(c.env)
	if strings.TrimSpace(dd) == "" {
		return "", "", nil, nil, nil
	}
	binPath := StableBinaryPath(c.env)
	if binPath != "" {
		bfi, lErr := os.Lstat(binPath)
		if lErr == nil {
			if bfi.Mode()&os.ModeSymlink == 0 && bfi.Mode().IsRegular() {
				sha, _, sErr := fileSHA256(binPath)
				if sErr != nil {
					return "", "", nil, nil, fmt.Errorf("hash stable binary: %w", sErr)
				}
				binarySHA = sha
				fid, fErr := captureFrozenFileIdentity(binPath)
				if fErr != nil {
					return "", "", nil, nil, fmt.Errorf("capture binary file identity: %w", fErr)
				}
				fileID = fid
				binDir := filepath.Dir(binPath)
				if bRoot, rErr := OpenPinnedRoot(binDir); rErr == nil {
					meta, mExists, mErr := inspectPinnedManagedMeta(bRoot)
					_ = bRoot.Close()
					if mErr != nil {
						return "", "", nil, nil, fmt.Errorf("read managed binary metadata: %w", mErr)
					}
					if mExists && meta.BinaryName == filepath.Base(binPath) && strings.EqualFold(meta.SHA256, sha) {
						binaryPublishGenID = meta.PublishGenID
					}
				} else {
					return "", "", nil, nil, fmt.Errorf("open binary directory: %w", rErr)
				}
			}
		} else if !errors.Is(lErr, os.ErrNotExist) {
			return "", "", nil, nil, fmt.Errorf("stat stable binary: %w", lErr)
		}
	}
	if c.pathCfg != nil {
		pm, ok, pErr := c.pathCfg.SnapshotManagedPath(c.env)
		if pErr != nil {
			return "", "", nil, nil, fmt.Errorf("snapshot managed path: %w", pErr)
		}
		if ok {
			pathMeta = pm
		}
	}
	return binarySHA, binaryPublishGenID, fileID, pathMeta, nil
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

	raw, err := ReadBoundedRegularFileInRoot(root, uninstallJournalFile, BoundedReadOptions{
		MaxBytes:       MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UninstallJournal{}, false, nil
		}
		return port.UninstallJournal{}, false, err
	}
	var j port.UninstallJournal
	if err := json.Unmarshal(raw, &j); err != nil {
		return port.UninstallJournal{}, false, fmt.Errorf("parse uninstall journal: %w", err)
	}
	normalizeJournalSlices(&j)
	if err := port.ValidateUninstallJournal(j, false); err != nil {
		return port.UninstallJournal{}, false, fmt.Errorf("invalid uninstall journal: %w", err)
	}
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
		if j.Steps[i].PreservedPaths == nil {
			j.Steps[i].PreservedPaths = []string{}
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
	if int64(len(data)) > MaxStateFileBytes {
		return fmt.Errorf("uninstall journal exceeds %d byte limit (%d bytes): %w", MaxStateFileBytes, len(data), ErrFileTooLarge)
	}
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

	// Collect external PATH binaries distinct from StableBinaryPath and managed symlink.
	goos := runtime.GOOS
	binName := binaryNameForOS(goos)
	managedSymlink := ""
	if c.pathCfg != nil {
		if pm, ok, _ := c.pathCfg.SnapshotManagedPath(c.env); ok && pm != nil {
			managedSymlink = pm.SymlinkPath
		}
	}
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
		if managedSymlink != "" && samePathOrFile(cand, managedSymlink) {
			continue
		}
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
		return c.purgeBinary(canonData, opts, protected, domainKeys, res)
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
	for _, subName := range []string{"buckets", "hooks", "cost-state", "sessions", "sync-state", "update-stage"} {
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
	stageDir := filepath.Join(canonCache, "update-stage")
	if err := ensureNotSymlinkIfExists(stageDir); err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	if frozen != nil && frozen.UpdateStageDir != "" {
		if canonStage, sErr := ResolveCanonicalTarget(stageDir); sErr == nil &&
			canonicalPathKey(canonStage) != canonicalPathKey(frozen.UpdateStageDir) {
			res.Status = "failed"
			res.Message = "frozen update-stage directory target mismatch"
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
	for _, flockName := range []string{"pricing.flock", "quota-agy.flock", "update.flock"} {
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
		"buckets": {}, "hooks": {}, "cost-state": {}, "sessions": {}, "sync-state": {}, "update-stage": {},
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
			if name == "pricing.flock" || name == "quota-agy.flock" || name == "update.flock" {
				return actionPreserve
			}
			if efi.IsDir() && reSyncStubDir.MatchString(name) {
				return actionCleanStubDir
			}
			if efi.Mode().IsRegular() && (name == "pricing.json" || name == "quota-agy-last.json" ||
				name == "update.json" || reSyncQuotaAgy.MatchString(name) || reTmpDigits.MatchString(name)) {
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

	// update-stage/
	if isRealDir(stageDir) {
		if err := cleanWhitelistedDir(stageDir, protected, now, func(name string, efi os.FileInfo) fileAction {
			if efi.Mode().IsRegular() && UpdateStageFileRegex.MatchString(name) {
				return actionRemoveFile
			}
			return actionPreserve
		}, &res); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
		removeDirIfEmpty(stageDir, domainKeys, protected)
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

func sameFrozenFileIdentity(a, b *port.FrozenFileIdentity) bool {
	if a == nil || b == nil || !a.Captured || !b.Captured {
		return false
	}
	return a.Dev == b.Dev &&
		a.Ino == b.Ino &&
		a.VolumeSerial == b.VolumeSerial &&
		a.FileIndexHigh == b.FileIndexHigh &&
		a.FileIndexLow == b.FileIndexLow &&
		a.Size == b.Size &&
		a.ModTimeUnixNano == b.ModTimeUnixNano
}

func (c *UninstallCleaner) purgeBinary(
	canonData string,
	opts port.PurgeOptions,
	protected map[string]struct{},
	domainKeys map[string]struct{},
	res port.PurgeStepResult,
) port.PurgeStepResult {
	frozen := opts.FrozenTargets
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

	binDirExists := true
	if _, err := os.Lstat(binDir); errors.Is(err, os.ErrNotExist) {
		binDirExists = false
		if frozen == nil || frozen.FrozenPath == nil {
			res.Status = "skipped"
			res.Message = "stable binary directory does not exist"
			return res
		}
	} else if err != nil {
		res.Status = "failed"
		res.Message = err.Error()
		return res
	}
	if binDirExists {
		if err := ensureNotSymlinkIfExists(binDir); err != nil {
			res.Status = "failed"
			res.Message = err.Error()
			return res
		}
	}

	var releasePubLock func()
	if binDirExists {
		unlockPub, lockErr := AcquirePublishLock(binDir, 0)
		if lockErr != nil {
			res.Status = "failed"
			res.Message = fmt.Sprintf("publish lock unavailable: %v", lockErr)
			return res
		}
		pubReleased := false
		releasePubLock = func() {
			if !pubReleased {
				pubReleased = true
				unlockPub()
			}
		}
		defer releasePubLock()

		// Step 1: Mandatory publish-tx recovery BEFORE any deletion or generation decision!
		if recErr := RecoverInterruptedPublishTx(binDir, runtime.GOOS); recErr != nil {
			res.Status = "failed"
			res.Message = fmt.Sprintf("unrecoverable publish transaction: %v", recErr)
			return res
		}
		if _, txErr := os.Lstat(filepath.Join(binDir, publishTxFile)); txErr == nil || !errors.Is(txErr, os.ErrNotExist) {
			res.Status = "failed"
			res.Message = "unclosed publish transaction prevents binary purge"
			return res
		}
	}

	var invSet map[string]bool
	var root *os.Root
	var deadOrphanUpds []string
	var oldBinFiles []string
	var deadLockTmps []string
	now := time.Now()

	if binDirExists {
		var invErr error
		invSet, invErr = LoadInvalidatedPublishGenIDs(binDir)
		if invErr != nil {
			res.Status = "failed"
			res.Message = invErr.Error()
			return res
		}
		var oErr error
		root, oErr = OpenPinnedRoot(binDir)
		if oErr != nil {
			res.Status = "failed"
			res.Message = oErr.Error()
			return res
		}
		defer func() {
			if root != nil {
				_ = root.Close()
			}
		}()

		entries, rdErr := ReadPinnedDirEntries(root)
		if rdErr != nil {
			res.Status = "failed"
			res.Message = fmt.Sprintf("read bin directory: %v", rdErr)
			return res
		}
		for _, ent := range entries {
			name := ent.Name()
			if reBootstrapStage.MatchString(name) {
				res.Status = "failed"
				res.Message = fmt.Sprintf("active bootstrap staging file: %s", name)
				return res
			}
			if ts, pid, ok := parseOldOrUpdTimestampPID(UpdateTempNameRegex, name); ok {
				liv := pidProbeFn(pid)
				if liv == LockAlive || (liv == LockUnknown && now.Unix()-ts < 60) {
					res.Status = "failed"
					res.Message = fmt.Sprintf("active publish staging file: %s", name)
					return res
				}
				deadOrphanUpds = append(deadOrphanUpds, name)
				continue
			}
			if OldBinaryNameRegex.MatchString(name) {
				oldBinFiles = append(oldBinFiles, name)
				continue
			}
			if pid, ok := parseLockTempPID(name); ok && pidProbeFn(pid) == LockDead {
				deadLockTmps = append(deadLockTmps, name)
			}
		}
	}

	// Step 2: Read-only live inspection of stable binary, provenance metadata, and managed PATH metadata.
	stableExists := false
	liveBinSHA := ""
	var liveFileID *port.FrozenFileIdentity
	var liveMeta ManagedBinaryMetadata
	liveMetaValid := false

	if root != nil {
		pbfi, pbErr := root.Lstat(binName)
		if pbErr != nil {
			if !errors.Is(pbErr, os.ErrNotExist) {
				res.Status = "failed"
				res.Message = pbErr.Error()
				return res
			}
		} else {
			if pbfi.Mode()&os.ModeSymlink != 0 || !pbfi.Mode().IsRegular() {
				res.Status = "failed"
				res.Message = "refusing to delete non-regular or symlink stable binary"
				return res
			}
			stableExists = true
			rawBinBytes, bErr := root.ReadFile(binName)
			if bErr != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("read stable binary: %v", bErr)
				res.PreservedPaths = append(res.PreservedPaths, binPath)
				return res
			}
			sum := sha256.Sum256(rawBinBytes)
			liveBinSHA = hex.EncodeToString(sum[:])
			liveFileID, _ = captureFrozenFileIdentity(binPath)

			mfi, mErr := root.Lstat(managedBinaryMetadataFile)
			if mErr != nil && !errors.Is(mErr, os.ErrNotExist) {
				res.Status = "failed"
				res.Message = fmt.Sprintf("stat %s: %v", managedBinaryMetadataFile, mErr)
				res.PreservedPaths = append(res.PreservedPaths, binPath)
				return res
			}
			if mErr == nil && mfi.Mode()&os.ModeSymlink == 0 && mfi.Mode().IsRegular() {
				rawMeta, rErr := root.ReadFile(managedBinaryMetadataFile)
				if rErr != nil {
					res.Status = "failed"
					res.Message = fmt.Sprintf("read %s: %v", managedBinaryMetadataFile, rErr)
					res.PreservedPaths = append(res.PreservedPaths, binPath)
					return res
				}
				var m ManagedBinaryMetadata
				if json.Unmarshal(rawMeta, &m) == nil &&
					m.SchemaVersion == 1 &&
					m.BinaryName == binName &&
					strings.EqualFold(strings.TrimSpace(m.SHA256), liveBinSHA) {
					liveMeta = m
					liveMetaValid = true
				}
			}
		}
	}

	var livePathMeta managedPathMetadata
	livePathMetaExists := false
	var livePathMetaErr error
	if binDirExists {
		livePathMeta, livePathMetaExists, livePathMetaErr = readManagedPathMetadata(binDir)
	}

	returnTargetReinstalled := func(detail string) port.PurgeStepResult {
		res.Status = "manual_required"
		res.Message = "target_reinstalled: " + detail
		if stableExists {
			res.PreservedPaths = append(res.PreservedPaths, binPath)
		}
		if livePathMetaExists {
			res.PreservedPaths = append(res.PreservedPaths, filepath.Join(binDir, managedPathMetadataFile))
		}
		res.ManualFollowups = append(res.ManualFollowups,
			fmt.Sprintf("Target appears reinstalled or modified during uninstall (%s); re-run a fresh uninstall if you want to remove the current installation", detail))
		return res
	}

	// Unified highest-priority resume deletion guard!
	if opts.IsResume && stableExists {
		if frozen == nil || !frozen.BinaryFrozen || frozen.FrozenBinaryPublishGenID == "" ||
			!liveMetaValid || liveMeta.PublishGenID == "" ||
			invSet[liveMeta.PublishGenID] || invSet[frozen.FrozenBinaryPublishGenID] {
			return returnTargetReinstalled("missing or invalidated publish generation authorization on resume")
		}
	}
	if opts.BinaryRemoved && stableExists {
		return returnTargetReinstalled("stable binary reappeared after BinaryRemoved checkpoint")
	}
	if opts.IsResume && stableExists {
		if !strings.EqualFold(liveBinSHA, frozen.FrozenBinarySHA256) ||
			liveMeta.PublishGenID != frozen.FrozenBinaryPublishGenID ||
			!sameFrozenFileIdentity(frozen.FrozenBinaryFileIdentity, liveFileID) {
			return returnTargetReinstalled("stable binary digest, publish generation, or OS file identity changed")
		}
	}
	if frozen != nil && frozen.BinaryFrozen {
		if frozen.FrozenPath == nil && livePathMetaExists {
			return returnTargetReinstalled("managed PATH metadata appeared after initial freeze")
		}
		if frozen.FrozenPath != nil {
			if livePathMetaErr != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("read %s: %v", managedPathMetadataFile, livePathMetaErr)
				return res
			}
			if livePathMetaExists && livePathMeta.InstallGenID != frozen.FrozenPath.InstallGenID {
				return returnTargetReinstalled("managed PATH installGenId changed since initial freeze")
			}
		}
	}

	// Step 3: Branch 1 (preserve binary & PATH) vs Branch 2 (delete binary + clean PATH) vs Branch 3 (binary absent + clean PATH/residuals).
	if stableExists {
		if isPathProtected(binPath, protected) {
			res.Status = "skipped"
			res.PreservedPaths = append(res.PreservedPaths, binPath)
			res.Message = "stable binary is protected"
			return res
		}
		if IsRepoOverlapDir(canonData) {
			res.Status = "manual_required"
			res.Message = "data directory overlaps a source repository checkout"
			res.PreservedPaths = append(res.PreservedPaths, binPath)
			res.ManualFollowups = append(res.ManualFollowups,
				fmt.Sprintf("Remove %s manually if desired (data directory overlaps a source repository checkout)", binPath))
			return res
		}
		if !liveMetaValid {
			res.Status = "manual_required"
			res.Message = "missing or mismatched managed binary provenance metadata"
			res.PreservedPaths = append(res.PreservedPaths, binPath)
			res.ManualFollowups = append(res.ManualFollowups,
				fmt.Sprintf("Remove %s manually (missing, corrupt, or mismatched %s)", binPath, managedBinaryMetadataFile))
			return res
		}

		// Dual checkpoint 1: persist delete intent BEFORE removing binary.
		if opts.CheckpointBinaryDeleteAttempted != nil {
			if cpErr := opts.CheckpointBinaryDeleteAttempted(); cpErr != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("checkpoint binary delete intent: %v", cpErr)
				res.PreservedPaths = append(res.PreservedPaths, binPath)
				return res
			}
		}

		var rmErr error
		if c.removeFileFn != nil {
			rmErr = c.removeFileFn(binPath)
		} else {
			rmErr = root.Remove(binName)
		}
		if rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			if c.isRunningExeLocked(rmErr, binPath) {
				// Fallback to Branch 1: preserve both binary and managed PATH!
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

		// Dual checkpoint 2: persist BinaryRemoved immediately after binary deletion!
		if opts.CheckpointBinaryRemoved != nil {
			if cpErr := opts.CheckpointBinaryRemoved(binPath); cpErr != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("checkpoint binary removed: %v", cpErr)
				return res
			}
		}
	}

	// Shared post-binary cleanup (Branch 2 & Branch 3): frozen PATH, metadata, .old, dead .upd, dead .lock.tmp.
	var frozenPath *port.FrozenPathManifest
	if frozen != nil {
		frozenPath = frozen.FrozenPath
	}
	var pathRep port.PathConfigReport
	var deferredBroadcast func() bool
	if frozenPath != nil && c.pathCfg != nil {
		// Verify existing parent directories of frozen symlink and rc files are not symlinks.
		if frozenPath.SymlinkPath != "" {
			if pErr := ensureNotSymlinkIfExists(filepath.Dir(frozenPath.SymlinkPath)); pErr != nil {
				res.Status = "failed"
				res.Message = fmt.Sprintf("frozen PATH symlink parent drift: %v", pErr)
				return res
			}
		}
		for _, rce := range frozenPath.RCFiles {
			if rce.Path != "" {
				if pErr := ensureNotSymlinkIfExists(filepath.Dir(rce.Path)); pErr != nil {
					res.Status = "failed"
					res.Message = fmt.Sprintf("frozen PATH rc parent drift: %v", pErr)
					return res
				}
			}
		}
		var pathErr error
		uOpts := port.PathUninstallOptions{
			DataLease:              opts.DataLease,
			FrozenPath:             frozenPath,
			FrozenStableBinaryPath: binPath,
		}
		if pm, ok := c.pathCfg.(*PathManager); ok {
			pathRep, deferredBroadcast, pathErr = pm.uninstallPathForUninstallDeferred(c.env, uOpts)
		} else {
			pathRep, pathErr = c.pathCfg.UninstallPathForUninstall(c.env, uOpts)
		}
		if pathErr != nil || pathRep.Action == "failed" {
			// Hard I/O failure: preserve .agent-hud-path-managed.json and defer metadata/.old cleanup to --resume!
			res.Status = "failed"
			if pathRep.Error != "" {
				res.Message = fmt.Sprintf("managed PATH cleanup failed: %s", pathRep.Error)
			} else if pathErr != nil {
				res.Message = fmt.Sprintf("managed PATH cleanup failed: %v", pathErr)
			} else {
				res.Message = "managed PATH cleanup failed"
			}
			res.PreservedPaths = append(res.PreservedPaths, pathRep.PreservedPaths...)
			res.ManualFollowups = append(res.ManualFollowups, pathRep.ManualFollowups...)
			return res
		}
		if pathRep.SymlinkAction == "removed" && pathRep.SymlinkPath != "" {
			res.RemovedPaths = append(res.RemovedPaths, pathRep.SymlinkPath)
		}
		if pathRep.RCAction == "removed" {
			res.RemovedPaths = append(res.RemovedPaths, pathRep.RCFiles...)
		}
		if pathRep.WindowsPathAction == "removed" && pathRep.WindowsUserPath != "" {
			res.RemovedPaths = append(res.RemovedPaths, pathRep.WindowsUserPath)
		}
		res.PreservedPaths = append(res.PreservedPaths, pathRep.PreservedPaths...)
		res.ManualFollowups = append(res.ManualFollowups, pathRep.ManualFollowups...)
	}

	lockedOld := false
	if root != nil {
		// Remove .agent-hud-path-managed.json, .agent-hud-managed.json, .agent-hud-gen-invalidated.json
		for _, metaName := range []string{managedPathMetadataFile, managedBinaryMetadataFile, genInvalidatedFile} {
			mp := filepath.Join(binDir, metaName)
			if isPathProtected(mp, protected) {
				continue
			}
			if _, sErr := root.Lstat(metaName); sErr == nil {
				if mRmErr := root.Remove(metaName); mRmErr == nil {
					res.RemovedPaths = append(res.RemovedPaths, mp)
				} else if !errors.Is(mRmErr, os.ErrNotExist) {
					res.PreservedPaths = append(res.PreservedPaths, mp)
				}
			}
		}

		// Clean dead orphan .upd and dead .agent-hud.lock.tmp.*
		for _, n := range append(deadOrphanUpds, deadLockTmps...) {
			fp := filepath.Join(binDir, n)
			if isPathProtected(fp, protected) {
				continue
			}
			if root.Remove(n) == nil {
				res.RemovedPaths = append(res.RemovedPaths, fp)
			}
		}

		// Clean .agent-hud.old.*.exe (Windows locked .old -> manual_required preserving it)
		for _, n := range oldBinFiles {
			fp := filepath.Join(binDir, n)
			if isPathProtected(fp, protected) {
				continue
			}
			if oErr := root.Remove(n); oErr == nil {
				res.RemovedPaths = append(res.RemovedPaths, fp)
			} else if !errors.Is(oErr, os.ErrNotExist) {
				lockedOld = true
				res.PreservedPaths = append(res.PreservedPaths, fp)
				res.ManualFollowups = append(res.ManualFollowups,
					fmt.Sprintf("Remove locked previous binary backup %s manually after closing running processes", fp))
			}
		}

		// Record permanent OS flocks as preserved (never unlink).
		for _, flName := range []string{"lifecycle-binary.flock", publishFlockFile} {
			if _, flErr := root.Lstat(flName); flErr == nil {
				res.PreservedPaths = append(res.PreservedPaths, filepath.Join(binDir, flName))
			}
		}
		_ = root.Close()
		root = nil
	}

	if releasePubLock != nil {
		releasePubLock()
	}
	if deferredBroadcast != nil {
		_ = deferredBroadcast()
	}
	if binDirExists {
		removeDirIfEmpty(binDir, domainKeys, protected)
	}

	switch {
	case pathRep.Action == "manual_required" || lockedOld:
		res.Status = "manual_required"
		if pathRep.Reason != "" {
			res.Message = pathRep.Reason
		} else {
			res.Message = "locked previous binary backup preserved"
		}
	case len(res.RemovedPaths) > 0 || pathRep.Action == "removed":
		res.Status = "done"
	case !stableExists && len(pathRep.PreservedPaths) == 0:
		res.Status = "skipped"
		res.Message = "stable binary does not exist"
	default:
		res.Status = "done"
	}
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
