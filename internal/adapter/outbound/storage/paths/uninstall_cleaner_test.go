package paths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func cleanerEnv(t *testing.T) (map[string]string, string) {
	t.Helper()
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
		"PATH":            "/usr/bin:/bin",
	}
	return env, tmp
}

func writeTestFile(t *testing.T, p string, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func shaHexStr(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func TestUninstallCleanerProducerWhitelistManifestConservativeProvenanceAndOverlapSweep(t *testing.T) {
	env, tmp := cleanerEnv(t)
	cacheDir := paths.CacheDir(env)
	cfgDir := paths.ConfigDir(env)
	dataDir := paths.DataDir(env)

	// 1. Cross-CacheDir L1b lifecycle-binary.flock mutual exclusion.
	unlockBinSh, acq, err := paths.TryAcquireSharedLock(paths.LifecycleBinaryLockPath(env))
	if err != nil || !acq {
		t.Fatalf("acquire shared L1b: acq=%v err=%v", acq, err)
	}
	otherCacheEnv := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": env["XDG_CONFIG_HOME"],
		"XDG_CACHE_HOME":  filepath.Join(tmp, "other-cache"),
		"XDG_DATA_HOME":   env["XDG_DATA_HOME"],
	}
	cleanerOther := paths.NewUninstallCleaner(otherCacheEnv)
	if u, lErr := cleanerOther.AcquirePurgeDomainLocks(true, false, false); lErr == nil {
		u()
		t.Fatalf("expected L1b exclusive lock blocked across different XDG_CACHE_HOME")
	}
	unlockBinSh()

	// 2. SweepOrphans with ConfigDir == CacheDir when L2 is exclusively locked must NOT delete cache files,
	//    and once unlocked cleans .stub-1234abcd leaves (open, xdg-open) while preserving user-extra.
	overlapDir := filepath.Join(tmp, "overlap")
	cacheTmp := filepath.Join(overlapDir, ".tmp-999")
	stubDir := filepath.Join(overlapDir, "sync-state", ".stub-1234abcd")
	stubOpen := filepath.Join(stubDir, "open")
	stubXdg := filepath.Join(stubDir, "xdg-open")
	stubExtra := filepath.Join(stubDir, "user-extra")
	writeTestFile(t, cacheTmp, "tmp")
	writeTestFile(t, stubOpen, "sh")
	writeTestFile(t, stubXdg, "sh")
	writeTestFile(t, stubExtra, "keep")
	old := time.Now().Add(-5 * time.Minute)
	for _, p := range []string{cacheTmp, stubOpen, stubXdg, stubExtra, stubDir} {
		_ = os.Chtimes(p, old, old)
	}
	uL2, okL2, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(overlapDir))
	if err != nil || !okL2 {
		t.Fatalf("lock overlap L2: %v", err)
	}
	swLocked := paths.SweepOrphans(paths.SweepDirs{CacheDir: overlapDir, ConfigDir: overlapDir}, time.Now())
	if swLocked.Skipped == 0 {
		t.Fatalf("expected overlap dir skipped while L2 locked: %+v", swLocked)
	}
	if _, err := os.Stat(cacheTmp); err != nil {
		t.Fatalf("SweepOrphans deleted cache .tmp-999 via overlapping ConfigDir while L2 locked!")
	}
	uL2()
	_ = paths.SweepOrphans(paths.SweepDirs{CacheDir: overlapDir, ConfigDir: overlapDir}, time.Now())
	if _, err := os.Stat(stubOpen); !os.IsNotExist(err) {
		t.Fatalf("expected stub open removed")
	}
	if _, err := os.Stat(stubXdg); !os.IsNotExist(err) {
		t.Fatalf("expected stub xdg-open removed")
	}
	if _, err := os.Stat(stubExtra); err != nil {
		t.Fatalf("expected stub user-extra preserved: %v", err)
	}

	// 3. Populate 1:1 whitelist & user-owned lookalike files across cache/config/data/pi-package.
	hex64 := shaHexStr("entry")
	// Cache removable
	remCache := []string{
		filepath.Join(cacheDir, "daily-cost-v2.json"),
		filepath.Join(cacheDir, "daily-cost.json"),
		filepath.Join(cacheDir, "pricing-catalog.json"),
		filepath.Join(cacheDir, "daemon-last-shutdown.json"),
		filepath.Join(cacheDir, "daemon-shutdown-receipt-0123456789abcdef.json"),
		filepath.Join(cacheDir, "quota-snapshot-claude.json"),
		filepath.Join(cacheDir, "quota-snapshot-v2-provider-anthropic.json"),
		filepath.Join(cacheDir, "buckets", ".last-prune"),
		filepath.Join(cacheDir, "buckets", "git", hex64+".json"),
		filepath.Join(cacheDir, "hooks", "claude-0123456789ab.json"),
		filepath.Join(cacheDir, "cost-state", "codex-0123456789ab.json"),
		filepath.Join(cacheDir, "sessions", ".hmac.key"),
		filepath.Join(cacheDir, "sessions", "claude-sess_1-0123456789ab.json"),
		filepath.Join(cacheDir, "sync-state", "pricing.json"),
		filepath.Join(cacheDir, "sync-state", "quota-agy-last.json"),
		filepath.Join(cacheDir, "sync-state", ".stub-deadbeef", "open"),
		filepath.Join(cacheDir, "sync-state", ".stub-deadbeef", "xdg-open"),
	}
	// Cache preserved lookalikes
	keepCache := []string{
		filepath.Join(cacheDir, "daily-cost-notes.json.bak"),
		filepath.Join(cacheDir, "pricing-catalog.json.keep"),
		filepath.Join(cacheDir, "quota-notes.json"),
		filepath.Join(cacheDir, "quota-snapshot-notes.json"),
		filepath.Join(cacheDir, "buckets", "git", "user.txt"),
		filepath.Join(cacheDir, "sessions", "my.json"),
		filepath.Join(cacheDir, "sync-state", ".stub-deadbeef", "user-extra"),
		filepath.Join(cacheDir, "sync-state", "pricing.flock"),
	}
	for _, p := range append(remCache, keepCache...) {
		writeTestFile(t, p, "v")
	}

	// Config
	remCfg := []string{
		filepath.Join(cfgDir, "config.jsonc"),
		filepath.Join(cfgDir, "config.undo.jsonc"),
		filepath.Join(cfgDir, ".agent-hud-cfg-123"),
		filepath.Join(cfgDir, "config.corrupt-1700000000-ab12.jsonc"),
	}
	keepCfg := []string{
		filepath.Join(cfgDir, "config.mybackup.jsonc"),
		filepath.Join(cfgDir, "locales", "custom.json"),
	}
	for _, p := range append(remCfg, keepCfg...) {
		writeTestFile(t, p, "c")
	}

	// Data residuals (MUST preserve fictional backups/pi-statusline.json!)
	remData := []string{
		filepath.Join(dataDir, "wire-state", "claude.json"),
		filepath.Join(dataDir, "backups", "claude-statusline.json"),
		filepath.Join(dataDir, "backups", "agy-hooks.json"),
		filepath.Join(dataDir, "backups", "pi-wire.json"),
	}
	keepData := []string{
		filepath.Join(dataDir, "backups", "pi-statusline.json"),
	}
	for _, p := range append(remData, keepData...) {
		writeTestFile(t, p, "d")
	}

	// pi-package with .manifest.json + user-extra.txt
	piPkgDir := filepath.Join(dataDir, "pi-package")
	writeTestFile(t, filepath.Join(piPkgDir, "package.json"), `{"name":"agent-hud"}`)
	writeTestFile(t, filepath.Join(piPkgDir, "adapters", "pi", "index.ts"), "export {};")
	writeTestFile(t, filepath.Join(piPkgDir, "user-extra.txt"), "keep-me")
	manifest, _ := json.Marshal(map[string]any{
		"binaryVersion": "1.0.0",
		"files": map[string]string{
			"package.json":         shaHexStr(`{"name":"agent-hud"}`),
			"adapters/pi/index.ts": shaHexStr("export {};"),
		},
	})
	writeTestFile(t, filepath.Join(piPkgDir, ".manifest.json"), string(manifest))

	cleaner := paths.NewUninstallCleaner(env)
	lease, err := cleaner.AcquireDataExclusiveLock()
	if err != nil {
		t.Fatalf("AcquireDataExclusiveLock: %v", err)
	}
	defer lease.Release()
	targets := cleaner.ResolveBaseTargets()

	// Live .lock blocks purge.cache.
	liveLock := filepath.Join(cacheDir, "daily-cost-v2.json.lock")
	writeTestFile(t, liveLock, fmt.Sprintf("%d-1\n", os.Getpid()))
	unlockDomains, err := cleaner.AcquirePurgeDomainLocks(true, true, true)
	if err != nil {
		t.Fatalf("AcquirePurgeDomainLocks: %v", err)
	}
	defer unlockDomains()
	resLive := cleaner.PurgeTarget("cache", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets})
	if resLive.Status != "failed" {
		t.Fatalf("expected purge.cache failed on live lock, got %+v", resLive)
	}
	_ = os.Remove(liveLock)

	// Busy pricing.flock blocks purge.cache.
	uSyncFlock, okSF, _ := paths.TryAcquireFileLock(filepath.Join(cacheDir, "sync-state", "pricing.flock"))
	if !okSF {
		t.Fatal("failed to lock pricing.flock")
	}
	resFlock := cleaner.PurgeTarget("cache", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets})
	uSyncFlock()
	if resFlock.Status != "failed" {
		t.Fatalf("expected purge.cache failed on busy pricing.flock, got %+v", resFlock)
	}

	// Execute clean purges.
	for _, tgt := range []string{"cache", "pi_package", "config", "data_residuals"} {
		r := cleaner.PurgeTarget(tgt, port.PurgeOptions{DataLease: lease, FrozenTargets: &targets})
		if r.Status != "done" {
			t.Fatalf("PurgeTarget(%s) = %+v, want done", tgt, r)
		}
	}
	for _, p := range append(append(remCache, remCfg...), remData...) {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, err=%v", p, err)
		}
	}
	for _, p := range append(append(keepCache, keepCfg...), keepData...) {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected %s preserved, err=%v", p, err)
		}
	}
	// Lifecycle flocks preserved!
	for _, fl := range []string{
		paths.LifecycleDataLockPath(env),
		paths.LifecycleBinaryLockPath(env),
		paths.LifecycleCacheLockPath(cacheDir),
		paths.LifecycleConfigLockPath(cfgDir),
	} {
		if _, err := os.Stat(fl); err != nil {
			t.Fatalf("lifecycle flock %s was deleted: %v", fl, err)
		}
	}
	// pi-package manifest files & empty subdir removed, user-extra.txt kept.
	if _, err := os.Stat(filepath.Join(piPkgDir, "package.json")); !os.IsNotExist(err) {
		t.Fatalf("pi-package/package.json not removed")
	}
	if _, err := os.Stat(filepath.Join(piPkgDir, "adapters")); !os.IsNotExist(err) {
		t.Fatalf("empty pi-package/adapters not removed")
	}
	if _, err := os.Stat(filepath.Join(piPkgDir, "user-extra.txt")); err != nil {
		t.Fatalf("pi-package/user-extra.txt deleted: %v", err)
	}

	// Frozen target drift rejected.
	badTargets := targets
	badTargets.ConfigDir = filepath.Join(tmp, "other-cfg")
	if r := cleaner.PurgeTarget("config", port.PurgeOptions{DataLease: lease, FrozenTargets: &badTargets}); r.Status != "failed" {
		t.Fatalf("expected frozen target mismatch to fail, got %+v", r)
	}

	// 4. purge.binary conservative 4-state provenance + bootstrap staging/lock blocking.
	binPath := paths.StableBinaryPath(env)
	metaPath := filepath.Join(filepath.Dir(binPath), ".agent-hud-managed.json")
	writeMeta := func(sha string) {
		m, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion:   1,
			BinaryName:      filepath.Base(binPath),
			SHA256:          sha,
			InstalledAtUnix: time.Now().Unix(),
		})
		writeTestFile(t, metaPath, string(m))
	}

	// (3) Missing metadata -> manual_required.
	writeTestFile(t, binPath, "bin-data")
	if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "manual_required" {
		t.Fatalf("missing metadata: got %+v, want manual_required", r)
	}
	// (4) Mismatched SHA -> manual_required.
	writeMeta(strings.Repeat("0", 64))
	if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "manual_required" {
		t.Fatalf("mismatched sha: got %+v, want manual_required", r)
	}
	// Corrupt metadata -> manual_required.
	writeTestFile(t, metaPath, "{bad")
	if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "manual_required" {
		t.Fatalf("corrupt metadata: got %+v, want manual_required", r)
	}
	// (2) Repo overlap even with valid matching metadata -> manual_required.
	writeMeta(shaHexStr("bin-data"))
	goMod := filepath.Join(dataDir, "go.mod")
	writeTestFile(t, goMod, "module example.com/repo\n")
	if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "manual_required" {
		t.Fatalf("repo overlap: got %+v, want manual_required", r)
	}
	_ = os.Remove(goMod)
	// (5) Active bin/agent-hud.lock or bootstrap staging file (incl. .exe) -> failed.
	for _, blocker := range []string{
		filepath.Join(filepath.Dir(binPath), "agent-hud.lock"),
		filepath.Join(filepath.Dir(binPath), ".agent-hud.dl.123"),
		filepath.Join(filepath.Dir(binPath), ".agent-hud.tmp.123.exe"),
	} {
		content := "tmp"
		if strings.HasSuffix(blocker, ".lock") {
			content = fmt.Sprintf("pid=%d\n", os.Getpid())
		}
		writeTestFile(t, blocker, content)
		if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "failed" {
			t.Fatalf("blocker %s: got %+v, want failed", blocker, r)
		}
		_ = os.Remove(blocker)
	}
	// (1) Valid matching metadata, non-repo, no blockers -> done & deleted.
	if r := cleaner.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "done" {
		t.Fatalf("valid binary purge: got %+v, want done", r)
	}
	if _, err := os.Stat(binPath); !os.IsNotExist(err) {
		t.Fatalf("binary was not deleted")
	}
	if _, err := os.Stat(metaPath); !os.IsNotExist(err) {
		t.Fatalf(".agent-hud-managed.json was not deleted")
	}

	// Empty DataDir fails closed.
	emptyCleaner := paths.NewUninstallCleaner(map[string]string{})
	if _, err := emptyCleaner.AcquireDataExclusiveLock(); err == nil {
		t.Fatalf("expected error for empty DataDir")
	}
	_ = runtime.GOOS
}

func TestUninstallCleanerDistinguishesWindowsRunningLockFromGenericPermissionError(t *testing.T) {
	env, _ := cleanerEnv(t)
	binPath := paths.StableBinaryPath(env)
	metaPath := filepath.Join(filepath.Dir(binPath), ".agent-hud-managed.json")
	writeTestFile(t, binPath, "exe-body")
	m, _ := json.Marshal(paths.ManagedBinaryMetadata{
		SchemaVersion:   1,
		BinaryName:      filepath.Base(binPath),
		SHA256:          shaHexStr("exe-body"),
		InstalledAtUnix: time.Now().Unix(),
	})
	writeTestFile(t, metaPath, string(m))

	errSharing := errors.New("ERROR_SHARING_VIOLATION")
	errPerm := errors.New("EACCES")

	cLock := paths.NewUninstallCleaner(env,
		paths.WithRemoveFileFn(func(string) error { return errSharing }),
		paths.WithRunningExeLockedPredicate(func(err error) bool { return errors.Is(err, errSharing) }),
	)
	lease, err := cLock.AcquireDataExclusiveLock()
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	targets := cLock.ResolveBaseTargets()
	if r := cLock.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "manual_required" {
		t.Fatalf("running exe lock: got %+v, want manual_required", r)
	}

	cPerm := paths.NewUninstallCleaner(env,
		paths.WithRemoveFileFn(func(string) error { return errPerm }),
		paths.WithRunningExeLockedPredicate(func(err error) bool { return errors.Is(err, errSharing) }),
	)
	if r := cPerm.PurgeTarget("binary", port.PurgeOptions{DataLease: lease, FrozenTargets: &targets}); r.Status != "failed" {
		t.Fatalf("generic perm error: got %+v, want failed", r)
	}
}

func TestPlan4ReviewSweeperTrailingSpaceRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("trailing-space directory test is POSIX-only")
	}
	root := t.TempDir()
	cacheSpace := filepath.Join(root, "cache ")
	stale := filepath.Join(cacheSpace, ".tmp-42")
	writeTestFile(t, stale, "x")
	old := time.Now().Add(-5 * time.Minute)
	_ = os.Chtimes(stale, old, old)
	rep := paths.SweepOrphans(paths.SweepDirs{CacheDir: cacheSpace}, time.Now())
	if rep.RemovedTemp != 1 {
		t.Fatalf("expected stale tmp removed in trailing-space cache dir, got %+v", rep)
	}
}
