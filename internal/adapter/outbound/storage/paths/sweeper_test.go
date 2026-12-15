package paths

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// spawnAndWaitDeadPID starts a trivial short-lived child process, waits for it to exit,
// and returns its definitely-dead PID.
func spawnAndWaitDeadPID(t *testing.T) int {
	t.Helper()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "exit", "0")
	} else {
		cmd = exec.Command("true")
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start short-lived child: %v", err)
	}
	pid := cmd.Process.Pid
	if err := cmd.Wait(); err != nil {
		t.Fatalf("wait short-lived child: %v", err)
	}
	return pid
}

func TestAcquireFileLockProtectsLiveLongLockAndClearsDeadPIDLock(t *testing.T) {
	dir := t.TempDir()

	// 1. Live lock held by current PID with mtime older than staleAge (5s > 2s):
	//    AcquireFileLock MUST refuse to break it and time out instead.
	liveLock := filepath.Join(dir, "live.lock")
	liveToken := fmt.Sprintf("%d-%d\n", os.Getpid(), time.Now().UnixNano())
	if err := os.WriteFile(liveLock, []byte(liveToken), 0o600); err != nil {
		t.Fatalf("write live lock: %v", err)
	}
	oldTime := time.Now().Add(-5 * time.Second)
	if err := os.Chtimes(liveLock, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes live lock: %v", err)
	}

	if release, err := AcquireFileLock(liveLock, 2*time.Second, 60*time.Millisecond); err == nil {
		release()
		t.Fatalf("AcquireFileLock broke live process lock held by current PID")
	}
	// Verify live lock token was untouched.
	gotRaw, err := os.ReadFile(liveLock)
	if err != nil || string(gotRaw) != liveToken {
		t.Fatalf("live lock was modified/removed: err=%v content=%q", err, string(gotRaw))
	}

	// 2. Dead PID lock (exited child process):
	//    AcquireFileLock MUST detect LockDead, verify token, clear it, and acquire cleanly.
	deadPID := spawnAndWaitDeadPID(t)
	deadLock := filepath.Join(dir, "dead.lock")
	deadToken := fmt.Sprintf("%d-12345\n", deadPID)
	if err := os.WriteFile(deadLock, []byte(deadToken), 0o600); err != nil {
		t.Fatalf("write dead lock: %v", err)
	}

	release, err := AcquireFileLock(deadLock, 2*time.Second, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("AcquireFileLock failed to clear dead PID lock: %v", err)
	}
	release()

	// 3. LockUnknown (e.g. EPERM / cross-user probe):
	//    - Younger than staleAge -> MUST NOT break.
	//    - Older than staleAge with matching token -> MUST break and acquire.
	origProbe := pidProbeFn
	t.Cleanup(func() { pidProbeFn = origProbe })
	pidProbeFn = func(int) LockLiveness { return LockUnknown }

	unknownLock := filepath.Join(dir, "unknown.lock")
	unknownToken := "99999-54321\n"
	if err := os.WriteFile(unknownLock, []byte(unknownToken), 0o600); err != nil {
		t.Fatalf("write unknown lock: %v", err)
	}
	// Fresh unknown lock (age < staleAge=2s): must NOT be broken.
	if rel, err := AcquireFileLock(unknownLock, 2*time.Second, 50*time.Millisecond); err == nil {
		rel()
		t.Fatalf("AcquireFileLock broke fresh LockUnknown lock before staleAge")
	}
	// Backdate beyond staleAge=2s: must be broken after token verification.
	if err := os.Chtimes(unknownLock, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes unknown lock: %v", err)
	}
	rel, err := AcquireFileLock(unknownLock, 2*time.Second, 200*time.Millisecond)
	if err != nil {
		t.Fatalf("AcquireFileLock failed to break expired LockUnknown lock: %v", err)
	}
	rel()
}

func TestSweepOrphansClearsStaleTempAndDeadLocksAcrossAllManagedDirs(t *testing.T) {
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	dataDir := filepath.Join(root, "data")
	configDir := filepath.Join(root, "config")
	outsideDir := filepath.Join(root, "outside")

	for _, d := range []string{
		filepath.Join(cacheDir, "buckets", "git"),
		filepath.Join(cacheDir, "sessions"),
		filepath.Join(cacheDir, "hooks"),
		dataDir,
		configDir,
		outsideDir,
	} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", d, err)
		}
	}

	now := time.Now()
	staleTime := now.Add(-120 * time.Second)
	freshTime := now.Add(-10 * time.Second)
	deadPID := spawnAndWaitDeadPID(t)

	writeWithTime := func(path, content string, ts time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatalf("chtimes %s: %v", path, err)
		}
	}

	// Stale orphan temp files (>60s) across cache/buckets/sessions/hooks, data, config.
	staleTmp1 := filepath.Join(cacheDir, "buckets", "git", ".tmp-1")
	staleTmp2 := filepath.Join(cacheDir, "sessions", ".tmp-2")
	staleCfg := filepath.Join(configDir, ".agent-hud-cfg-1")
	staleSettings := filepath.Join(dataDir, ".agent-hud-settings-1")
	writeWithTime(staleTmp1, "", staleTime)
	writeWithTime(staleTmp2, "", staleTime)
	writeWithTime(staleCfg, "", staleTime)
	writeWithTime(staleSettings, "", staleTime)

	// Fresh temp file (<60s): MUST be kept.
	freshTmp := filepath.Join(cacheDir, "hooks", ".tmp-fresh")
	writeWithTime(freshTmp, "", freshTime)

	// Dead PID lock: MUST be removed.
	deadLock := filepath.Join(cacheDir, "hooks", "claude-abc.lock")
	writeWithTime(deadLock, fmt.Sprintf("%d-100\n", deadPID), staleTime)

	// Active PID lock (current PID even with old mtime): MUST be kept.
	liveLock := filepath.Join(configDir, "config.jsonc.lock")
	writeWithTime(liveLock, fmt.Sprintf("%d-200\n", os.Getpid()), staleTime)

	// Normal data file: MUST be kept.
	normalJSON := filepath.Join(cacheDir, "sessions", "sess.json")
	writeWithTime(normalJSON, `{"ok":true}`, staleTime)

	// Symlink pointing outside managed directory: MUST NOT follow or delete target.
	outsideTarget := filepath.Join(outsideDir, ".tmp-precious")
	writeWithTime(outsideTarget, "keep-me", staleTime)
	symlinkPath := filepath.Join(cacheDir, ".tmp-escape-link")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideTarget, symlinkPath); err != nil {
			t.Fatalf("symlink: %v", err)
		}
	}

	report := SweepOrphans(SweepDirs{
		CacheDir:  cacheDir,
		DataDir:   dataDir,
		ConfigDir: configDir,
	}, now)

	if report.RemovedTemp != 4 {
		t.Errorf("RemovedTemp = %d, want 4", report.RemovedTemp)
	}
	if report.RemovedLocks != 1 {
		t.Errorf("RemovedLocks = %d, want 1", report.RemovedLocks)
	}

	mustNotExist := []string{staleTmp1, staleTmp2, staleCfg, staleSettings, deadLock}
	for _, p := range mustNotExist {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Errorf("expected %s to be removed, lstat err=%v", p, err)
		}
	}

	mustExist := []string{freshTmp, liveLock, normalJSON, outsideTarget}
	for _, p := range mustExist {
		if _, err := os.Lstat(p); err != nil {
			t.Errorf("expected %s to be preserved, lstat err=%v", p, err)
		}
	}

	// Empty or relative paths must be rejected cleanly with zero removals.
	relReport := SweepOrphans(SweepDirs{
		CacheDir:  "",
		DataDir:   "relative/data",
		ConfigDir: "./relative/config",
	}, now)
	if relReport.RemovedTemp != 0 || relReport.RemovedLocks != 0 {
		t.Errorf("SweepOrphans on empty/relative dirs removed files: %+v", relReport)
	}
}

func TestTryAcquireFileLockSingleFlightAndRelease(t *testing.T) {
	lockPath := filepath.Join(t.TempDir(), "sync-state", "quota-agy.flock")

	unlock1, acq1, err := TryAcquireFileLock(lockPath)
	if err != nil || !acq1 || unlock1 == nil {
		t.Fatalf("first TryAcquireFileLock failed: acquired=%v err=%v", acq1, err)
	}

	// Second non-blocking attempt while held must immediately return acquired=false, err=nil.
	unlock2, acq2, err := TryAcquireFileLock(lockPath)
	if err != nil || acq2 || unlock2 != nil {
		if unlock2 != nil {
			unlock2()
		}
		unlock1()
		t.Fatalf("second TryAcquireFileLock while held should fail non-blocking: acquired=%v err=%v", acq2, err)
	}

	unlock1()

	// After release, re-acquiring must succeed.
	unlock3, acq3, err := TryAcquireFileLock(lockPath)
	if err != nil || !acq3 || unlock3 == nil {
		t.Fatalf("TryAcquireFileLock after release failed: acquired=%v err=%v", acq3, err)
	}
	unlock3()
}

func TestSweepOrphansExcludesFlockAndCleansSyncStateCostStateAndStubs(t *testing.T) {
	root := t.TempDir()
	cacheDir := filepath.Join(root, "cache")
	syncDir := filepath.Join(cacheDir, "sync-state")
	costDir := filepath.Join(cacheDir, "cost-state")
	outsideDir := filepath.Join(root, "outside")
	for _, d := range []string{syncDir, costDir, outsideDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	now := time.Now()
	stale2h := now.Add(-2 * time.Hour)
	deadPID := spawnAndWaitDeadPID(t)

	writeFileAt := func(path, content string, ts time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	// Stale temp files in sync-state & cost-state
	staleSyncTmp := filepath.Join(syncDir, ".tmp-1")
	staleCostTmp := filepath.Join(costDir, ".tmp-2")
	writeFileAt(staleSyncTmp, "x", stale2h)
	writeFileAt(staleCostTmp, "y", stale2h)

	// Stale .stub-* directory in sync-state
	staleStubDir := filepath.Join(syncDir, ".stub-abc")
	if err := os.MkdirAll(staleStubDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileAt(filepath.Join(staleStubDir, "open"), "#!/bin/sh\nexit 0\n", stale2h)
	if err := os.Chtimes(staleStubDir, stale2h, stale2h); err != nil {
		t.Fatal(err)
	}

	// Dead .lock in cost-state
	deadLock := filepath.Join(costDir, "claude-abc.json.lock")
	writeFileAt(deadLock, fmt.Sprintf("%d-999\n", deadPID), stale2h)

	// Old *.flock files (2 hours old!) MUST NEVER be deleted!
	agyFlock := filepath.Join(syncDir, "quota-agy.flock")
	pricingFlock := filepath.Join(syncDir, "pricing.flock")
	writeFileAt(agyFlock, "", stale2h)
	writeFileAt(pricingFlock, "", stale2h)

	// Symlink named .stub-escape pointing outside MUST NOT be followed/deleted.
	outsideStub := filepath.Join(outsideDir, "precious-dir")
	if err := os.MkdirAll(outsideStub, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFileAt(filepath.Join(outsideStub, "keep.txt"), "keep", stale2h)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideStub, filepath.Join(syncDir, ".stub-escape")); err != nil {
			t.Fatal(err)
		}
	}

	rep := SweepOrphans(SweepDirs{CacheDir: cacheDir}, now)
	if rep.RemovedTemp < 3 {
		t.Fatalf("expected >= 3 removed temps (.tmp-1, .tmp-2, .stub-abc/), got %+v", rep)
	}
	if rep.RemovedLocks != 1 {
		t.Fatalf("expected 1 removed dead lock, got %+v", rep)
	}

	for _, gone := range []string{staleSyncTmp, staleCostTmp, staleStubDir, deadLock} {
		if _, err := os.Lstat(gone); !os.IsNotExist(err) {
			t.Errorf("expected %s to be cleaned, lstat err=%v", gone, err)
		}
	}
	for _, kept := range []string{agyFlock, pricingFlock, filepath.Join(outsideStub, "keep.txt")} {
		if _, err := os.Lstat(kept); err != nil {
			t.Errorf("expected %s to be preserved, lstat err=%v", kept, err)
		}
	}
}
