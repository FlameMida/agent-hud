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

func TestSweepOrphans_TwoTierLockOrderTxGuardAndLivePIDProtection(t *testing.T) {
	now := time.Now()
	stale1h := now.Add(-1 * time.Hour)
	deadPID := spawnAndWaitDeadPID(t)

	writeAged := func(p, body string, ts time.Time) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, ts, ts); err != nil {
			t.Fatal(err)
		}
	}

	// 1. No <DataDir>/bin -> MUST NOT create bin/ or lifecycle-binary.flock!
	t.Run("no_bin_dir_does_not_create_bin_or_l1b", func(t *testing.T) {
		root := t.TempDir()
		dd := filepath.Join(root, "data")
		_ = os.MkdirAll(dd, 0o700)
		_ = SweepOrphans(SweepDirs{DataDir: dd}, now)
		if _, err := os.Lstat(filepath.Join(dd, "bin")); !os.IsNotExist(err) {
			t.Fatalf("SweepOrphans created bin/ when absent: err=%v", err)
		}
	})

	// 2. Overlapping XDG directories respect L1a -> L1b -> L2 -> L3 order (L1b EX blocks overlapping root).
	t.Run("overlapping_xdg_respects_l1b_lock", func(t *testing.T) {
		shared := filepath.Join(t.TempDir(), "shared")
		binDir := filepath.Join(shared, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		staleTmp := filepath.Join(shared, ".tmp-777")
		writeAged(staleTmp, "x", stale1h)

		uL1b, acq, err := TryAcquireFileLock(filepath.Join(binDir, "lifecycle-binary.flock"))
		if err != nil || !acq {
			t.Fatalf("lock L1b: %v", err)
		}
		rep := SweepOrphans(SweepDirs{DataDir: shared, CacheDir: shared, ConfigDir: shared}, now)
		uL1b()
		if rep.Skipped == 0 {
			t.Fatalf("expected overlapping root skipped while L1b EX held: %+v", rep)
		}
		if _, err := os.Lstat(staleTmp); err != nil {
			t.Fatalf("overlapping root deleted .tmp-777 while L1b EX held!")
		}
	})

	// 3. Cache update-stage: update.flock busy / live PID / active pendingAttempt -> NEVER deleted even >600s old!
	t.Run("cache_update_stage_protection_and_dead_cleanup", func(t *testing.T) {
		cacheDir := filepath.Join(t.TempDir(), "cache")
		stageDir := filepath.Join(cacheDir, "update-stage")
		syncDir := filepath.Join(cacheDir, "sync-state")
		_ = os.MkdirAll(stageDir, 0o700)
		_ = os.MkdirAll(syncDir, 0o700)

		liveStage := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-%d-aabbccdd.arc", os.Getpid(), stale1h.Unix()))
		deadStage := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-%d-11223344.bin", deadPID, stale1h.Unix()))
		refStage := filepath.Join(stageDir, fmt.Sprintf(".stage-%d-%d-55667788.arc", deadPID, stale1h.Unix()))
		writeAged(liveStage, "live", stale1h)
		writeAged(deadStage, "dead", stale1h)
		writeAged(refStage, "referenced", stale1h)

		// Active pendingAttempt in sync-state/update.json referencing refStage with live PID.
		updJSON := fmt.Sprintf(`{"schemaVersion":1,"pendingAttempt":{"attemptId":"att1","pid":%d,"stagedArchivePath":%q,"stagedBinPath":"","expectedBinSha256":"","createdAtUnix":%d}}`,
			os.Getpid(), refStage, now.Unix()-10)
		writeAged(filepath.Join(syncDir, "update.json"), updJSON, now)

		// While update.flock EX is held -> even deadStage must NOT be deleted!
		uUpd, acq, err := TryAcquireFileLock(filepath.Join(syncDir, "update.flock"))
		if err != nil || !acq {
			t.Fatalf("lock update.flock: %v", err)
		}
		_ = SweepOrphans(SweepDirs{CacheDir: cacheDir}, now)
		if _, err := os.Lstat(deadStage); err != nil {
			uUpd()
			t.Fatalf("deadStage deleted while update.flock busy!")
		}
		uUpd()

		// After update.flock released: deadStage removed, liveStage & refStage preserved!
		rep := SweepOrphans(SweepDirs{CacheDir: cacheDir}, now)
		if rep.RemovedTemp < 1 {
			t.Fatalf("expected deadStage cleaned, rep=%+v", rep)
		}
		if _, err := os.Lstat(deadStage); !os.IsNotExist(err) {
			t.Fatalf("deadStage not removed: %v", err)
		}
		if _, err := os.Lstat(liveStage); err != nil {
			t.Fatalf("liveStage was deleted despite live PID!")
		}
		if _, err := os.Lstat(refStage); err != nil {
			t.Fatalf("refStage was deleted despite active pendingAttempt!")
		}
		if _, err := os.Lstat(filepath.Join(syncDir, "update.flock")); err != nil {
			t.Fatalf("update.flock must never be deleted")
		}
	})

	// 4. Binary domain guards: publish.flock busy, corrupt tx, corrupt/symlink invalidated-gen, LockUnknown, missing stable -> zero deletions + BinaryBlockReason!
	t.Run("binary_domain_guards_and_clean_sweep", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "data")
		binDir := filepath.Join(dd, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		binName := binaryNameForOS(runtime.GOOS)
		binBody := "stable-binary-content"
		binPath := filepath.Join(binDir, binName)
		oldFile := filepath.Join(binDir, fmt.Sprintf(".agent-hud.old.%d.%d.abcd.exe", stale1h.Unix(), deadPID))
		updDead := filepath.Join(binDir, fmt.Sprintf(".agent-hud.upd.%d.%d.ef01", stale1h.Unix(), deadPID))
		updLive := filepath.Join(binDir, fmt.Sprintf(".agent-hud.upd.%d.%d.ef02", stale1h.Unix(), os.Getpid()))
		lockTmpDead := filepath.Join(binDir, fmt.Sprintf(".agent-hud.lock.tmp.%d.aabbccdd", deadPID))
		writeAged(oldFile, "old", stale1h)
		writeAged(updDead, "upd-dead", stale1h)
		writeAged(updLive, "upd-live", stale1h)
		writeAged(lockTmpDead, "tok\n", stale1h)

		// (a) Missing stable binary -> MUST NOT delete .old or .upd!
		_ = SweepOrphans(SweepDirs{DataDir: dd}, now)
		if _, err := os.Lstat(oldFile); err != nil {
			t.Fatalf(".old deleted while stable binary missing!")
		}

		// Install valid stable binary + provenance.
		writeAged(binPath, binBody, stale1h)
		metaJSON := fmt.Sprintf(`{"schemaVersion":1,"binaryName":%q,"sha256":%q,"installedAtUnix":1700000000,"publishGenId":"1111111111111111"}`,
			binName, sha256HexBytes([]byte(binBody)))
		writeAged(filepath.Join(binDir, ".agent-hud-managed.json"), metaJSON, stale1h)

		// (b) Corrupt .agent-hud-gen-invalidated.json with NO tx & NO lock -> BinaryBlockReason == "unrecoverable_publish_tx", zero Binary deletions, file untouched!
		invPath := filepath.Join(binDir, ".agent-hud-gen-invalidated.json")
		writeAged(invPath, "{corrupt-inv", stale1h)
		repCorruptInv := SweepOrphans(SweepDirs{DataDir: dd}, now)
		if repCorruptInv.BinaryBlockReason != "unrecoverable_publish_tx" || repCorruptInv.BinaryBlockMessage == "" {
			t.Fatalf("corrupt invalidated-gen: got BlockReason=%q Msg=%q, want unrecoverable_publish_tx", repCorruptInv.BinaryBlockReason, repCorruptInv.BinaryBlockMessage)
		}
		if _, err := os.Lstat(oldFile); err != nil {
			t.Fatalf(".old deleted despite corrupt invalidated-gen!")
		}
		if rawInv, _ := os.ReadFile(invPath); string(rawInv) != "{corrupt-inv" {
			t.Fatalf("corrupt invalidated-gen file was modified!")
		}
		_ = os.Remove(invPath)

		// (c) Symlink .agent-hud-gen-invalidated.json -> BinaryBlockReason == "unrecoverable_publish_tx", zero deletions!
		if runtime.GOOS != "windows" {
			_ = os.Symlink("/nonexistent", invPath)
			repSymInv := SweepOrphans(SweepDirs{DataDir: dd}, now)
			if repSymInv.BinaryBlockReason != "unrecoverable_publish_tx" {
				t.Fatalf("symlink invalidated-gen: got BlockReason=%q, want unrecoverable_publish_tx", repSymInv.BinaryBlockReason)
			}
			_ = os.Remove(invPath)
		}

		// (d) LockUnknown (0-byte bin/agent-hud.lock) -> BinaryBlockReason == "publish_lock_unverifiable", lock preserved!
		lockPath := filepath.Join(binDir, "agent-hud.lock")
		writeAged(lockPath, "", stale1h)
		repUnk := SweepOrphans(SweepDirs{DataDir: dd}, now)
		if repUnk.BinaryBlockReason != "publish_lock_unverifiable" {
			t.Fatalf("LockUnknown: got BlockReason=%q, want publish_lock_unverifiable", repUnk.BinaryBlockReason)
		}
		if _, err := os.Lstat(lockPath); err != nil {
			t.Fatalf("LockUnknown bin/agent-hud.lock was forcibly removed!")
		}
		_ = os.Remove(lockPath)

		// (e) Corrupt .agent-hud-publish-tx.json -> BinaryBlockReason == "unrecoverable_publish_tx", zero deletions!
		txPath := filepath.Join(binDir, ".agent-hud-publish-tx.json")
		writeAged(txPath, "{corrupt-tx", stale1h)
		repTx := SweepOrphans(SweepDirs{DataDir: dd}, now)
		if repTx.BinaryBlockReason != "unrecoverable_publish_tx" {
			t.Fatalf("corrupt tx: got BlockReason=%q, want unrecoverable_publish_tx", repTx.BinaryBlockReason)
		}
		if _, err := os.Lstat(oldFile); err != nil {
			t.Fatalf(".old deleted despite corrupt tx!")
		}
		_ = os.Remove(txPath)

		// (f) Clean state -> removes oldFile, updDead, lockTmpDead; preserves updLive & permanent flocks!
		repClean := SweepOrphans(SweepDirs{DataDir: dd}, now)
		if repClean.BinaryBlockReason != "" {
			t.Fatalf("unexpected BinaryBlockReason on clean sweep: %+v", repClean)
		}
		for _, gone := range []string{oldFile, updDead, lockTmpDead} {
			if _, err := os.Lstat(gone); !os.IsNotExist(err) {
				t.Fatalf("expected %s cleaned, err=%v", gone, err)
			}
		}
		if _, err := os.Lstat(updLive); err != nil {
			t.Fatalf("live PID .upd file was deleted!")
		}
	})
}

func TestSweepOrphansReportsIncompleteDomainsOnLockContentionAndUnreadableDir(t *testing.T) {
	now := time.Now()

	// 1. Normally absent directories MUST yield IncompleteDomains == 0.
	base := t.TempDir()
	repAbsent := SweepOrphans(SweepDirs{
		CacheDir:  filepath.Join(base, "no-cache"),
		DataDir:   filepath.Join(base, "no-data"),
		ConfigDir: filepath.Join(base, "no-config"),
	}, now)
	if repAbsent.IncompleteDomains != 0 {
		t.Fatalf("absent dirs expected IncompleteDomains=0, got %+v", repAbsent)
	}

	// 2. Active exclusive lifecycle-cache.flock contention -> IncompleteDomains > 0.
	cacheDir := filepath.Join(base, "cache-locked")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	unlockL2, acq, err := TryAcquireFileLock(LifecycleCacheLockPath(cacheDir))
	if err != nil || !acq {
		t.Fatalf("hold L2 EX lock: acq=%v err=%v", acq, err)
	}
	repLocked := SweepOrphans(SweepDirs{CacheDir: cacheDir}, now)
	unlockL2()
	if repLocked.IncompleteDomains <= 0 {
		t.Fatalf("locked cache domain expected IncompleteDomains > 0, got %+v", repLocked)
	}

	// 3. Unreadable 0000 cache directory (POSIX non-root) -> IncompleteDomains > 0.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		unreadable := filepath.Join(base, "cache-unreadable")
		if err := os.MkdirAll(unreadable, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })

		repUnr := SweepOrphans(SweepDirs{CacheDir: unreadable}, now)
		if repUnr.IncompleteDomains <= 0 {
			t.Fatalf("unreadable 0000 cache dir expected IncompleteDomains > 0, got %+v", repUnr)
		}
	}
}

func TestReviewFixSweepOrphansIncompleteDomainsOnNonDirBinAndBucket(t *testing.T) {
	now := time.Now()

	// 1. Regular file occupying <DataDir>/bin must count as IncompleteDomains > 0.
	base1 := t.TempDir()
	dataDir := filepath.Join(base1, "data")
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, "bin"), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	repBinFile := SweepOrphans(SweepDirs{DataDir: dataDir}, now)
	if repBinFile.IncompleteDomains <= 0 {
		t.Fatalf("regular file at <DataDir>/bin expected IncompleteDomains > 0, got %+v", repBinFile)
	}

	// 2. Regular file occupying managed bucket <CacheDir>/buckets/transcript must count as IncompleteDomains > 0.
	base2 := t.TempDir()
	cacheDir := filepath.Join(base2, "cache")
	bucketsDir := filepath.Join(cacheDir, "buckets")
	if err := os.MkdirAll(bucketsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bucketsDir, "transcript"), []byte("not-a-dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	repBucketFile := SweepOrphans(SweepDirs{CacheDir: cacheDir}, now)
	if repBucketFile.IncompleteDomains <= 0 {
		t.Fatalf("regular file at buckets/transcript expected IncompleteDomains > 0, got %+v", repBucketFile)
	}
}

func TestSweeperSkipsProtectedUpdateStageAndIncrementsIncompleteDomainsOnCorruptOrOversizedState(t *testing.T) {
	now := time.Now()
	stale1h := now.Add(-1 * time.Hour)
	deadPID := spawnAndWaitDeadPID(t)

	setupStage := func(t *testing.T) (cacheDir, dataDir, deadStage string) {
		t.Helper()
		root := t.TempDir()
		cacheDir = filepath.Join(root, "cache")
		dataDir = filepath.Join(root, "data")
		stageDir := filepath.Join(cacheDir, "update-stage")
		syncDir := filepath.Join(cacheDir, "sync-state")
		for _, d := range []string{stageDir, syncDir, dataDir} {
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		deadStage = filepath.Join(stageDir, fmt.Sprintf(".stage-%d-%d-11223344.bin", deadPID, stale1h.Unix()))
		if err := os.WriteFile(deadStage, []byte("staged"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(deadStage, stale1h, stale1h); err != nil {
			t.Fatal(err)
		}
		return cacheDir, dataDir, deadStage
	}

	makeOversizedJSON := func(prefix string) []byte {
		b := make([]byte, int(MaxStateFileBytes)+1)
		copy(b, prefix)
		for i := len(prefix); i < len(b); i++ {
			b[i] = ' '
		}
		return b
	}

	for _, kind := range []string{"corrupt", "oversized"} {
		t.Run("update_json_"+kind, func(t *testing.T) {
			cacheDir, dataDir, deadStage := setupStage(t)
			updPath := filepath.Join(cacheDir, "sync-state", "update.json")
			if kind == "corrupt" {
				if err := os.WriteFile(updPath, []byte("{corrupt"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(updPath, makeOversizedJSON(`{"schemaVersion":1}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := loadActivePendingAttemptStageFiles(cacheDir, now.Unix()); err == nil {
				t.Fatalf("loadActivePendingAttemptStageFiles(%s) returned nil error", kind)
			}

			rep := SweepOrphans(SweepDirs{CacheDir: cacheDir, DataDir: dataDir}, now)
			if rep.IncompleteDomains <= 0 {
				t.Fatalf("update.json %s expected IncompleteDomains > 0, got %+v", kind, rep)
			}
			if _, err := os.Lstat(deadStage); err != nil {
				t.Fatalf("update.json %s deleted update-stage file %s: %v", kind, deadStage, err)
			}
		})

		t.Run("uninstall_journal_"+kind, func(t *testing.T) {
			cacheDir, dataDir, deadStage := setupStage(t)
			jPath := filepath.Join(dataDir, uninstallJournalFile)
			if kind == "corrupt" {
				if err := os.WriteFile(jPath, []byte("{corrupt"), 0o600); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(jPath, makeOversizedJSON(`{"schemaVersion":1,"steps":[]}`), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			if _, err := loadActiveJournalReceipts(dataDir); err == nil {
				t.Fatalf("loadActiveJournalReceipts(%s) returned nil error", kind)
			}

			rep := SweepOrphans(SweepDirs{CacheDir: cacheDir, DataDir: dataDir}, now)
			if rep.IncompleteDomains <= 0 {
				t.Fatalf("uninstall-journal.json %s expected IncompleteDomains > 0, got %+v", kind, rep)
			}
			if _, err := os.Lstat(deadStage); err != nil {
				t.Fatalf("uninstall-journal.json %s deleted update-stage file %s: %v", kind, deadStage, err)
			}
		})
	}

	t.Run("data_domain_lock_held_skips_update_stage_and_increments_incomplete", func(t *testing.T) {
		cacheDir, dataDir, deadStage := setupStage(t)
		uL1a, acq, err := TryAcquireFileLock(filepath.Join(dataDir, "lifecycle-data.flock"))
		if err != nil || !acq {
			t.Fatalf("hold L1a EX: %v", err)
		}
		rep := SweepOrphans(SweepDirs{CacheDir: cacheDir, DataDir: dataDir}, now)
		uL1a()
		if rep.IncompleteDomains <= 0 {
			t.Fatalf("L1a held expected IncompleteDomains > 0, got %+v", rep)
		}
		if _, err := os.Lstat(deadStage); err != nil {
			t.Fatalf("L1a held deleted update-stage file %s: %v", deadStage, err)
		}
	})
}
