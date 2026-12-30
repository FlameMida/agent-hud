package update_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestUpdateStateStore_FlockSingleflightAndPendingAttemptLiveness(t *testing.T) {
	cacheDir := t.TempDir()
	store := update.NewStateStore(cacheDir)

	// 1. L2 LOCK_EX held -> BOTH TryLock and AcquireLockWithWait return port.ErrUninstallInProgress immediately (0ms)!
	uL2, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
	if err != nil || !acq {
		t.Fatalf("lock L2 EX: %v", err)
	}
	if u, ok, err := store.TryLock(); !errors.Is(err, port.ErrUninstallInProgress) || ok || u != nil {
		uL2()
		t.Fatalf("TryLock under L2 EX = (nonNil=%v, %v, %v), want ErrUninstallInProgress", u != nil, ok, err)
	}
	start := time.Now()
	if u, ok, err := store.AcquireLockWithWait(context.Background(), 2*time.Second); !errors.Is(err, port.ErrUninstallInProgress) || ok || u != nil {
		uL2()
		t.Fatalf("AcquireLockWithWait under L2 EX = (nonNil=%v, %v, %v), want ErrUninstallInProgress", u != nil, ok, err)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		uL2()
		t.Fatalf("AcquireLockWithWait under L2 EX should fail immediately (0ms), took %v", elapsed)
	}
	uL2()

	// 2. Singleflight update.flock mutual exclusion & bounded AcquireLockWithWait after brief holder releases.
	u1, ok1, err := store.TryLock()
	if err != nil || !ok1 || u1 == nil {
		t.Fatalf("first TryLock failed: ok=%v err=%v", ok1, err)
	}
	if u2, ok2, err := store.TryLock(); err != nil || ok2 || u2 != nil {
		u1()
		t.Fatalf("second TryLock while held = (nonNil=%v, %v, %v), want (false, false, nil)", u2 != nil, ok2, err)
	}
	go func() {
		time.Sleep(40 * time.Millisecond)
		u1()
	}()
	u3, ok3, err := store.AcquireLockWithWait(context.Background(), 1*time.Second)
	if err != nil || !ok3 || u3 == nil {
		t.Fatalf("AcquireLockWithWait after brief holder release failed: ok=%v err=%v", ok3, err)
	}
	u3()

	// 3. SaveState / LoadState round-trip with 0600 permissions.
	want := port.UpdateState{
		SchemaVersion:   1,
		LastCheckUnix:   1700000100,
		LastAttemptUnix: 1700000100,
		NextAllowedUnix: 1700086500,
		CurrentVersion:  "2.0.2",
		LatestVersion:   "2.0.3",
		LastAction:      "update_available",
	}
	if err := store.SaveState(want); err != nil {
		t.Fatalf("SaveState: %v", err)
	}
	got, ok := store.LoadState()
	if !ok || got.LatestVersion != "2.0.3" || got.NextAllowedUnix != want.NextAllowedUnix {
		t.Fatalf("LoadState = (%+v, %v), want %+v", got, ok, want)
	}

	// 4. IsPendingAttemptActive liveness matrix:
	//    LockAlive: <150s true, >=150s false
	//    LockUnknown: <60s true, >=60s false
	//    LockDead: always false
	now := int64(1700001000)
	sAlive := update.NewStateStore(cacheDir, update.WithPIDProbeFn(func(int) paths.LockLiveness { return paths.LockAlive }))
	if !sAlive.IsPendingAttemptActive(&port.PendingUpdateAttempt{PID: os.Getpid(), CreatedAtUnix: now - 149}, now) {
		t.Fatalf("LockAlive at 149s should be active")
	}
	if sAlive.IsPendingAttemptActive(&port.PendingUpdateAttempt{PID: os.Getpid(), CreatedAtUnix: now - 150}, now) {
		t.Fatalf("LockAlive at 150s should be inactive")
	}

	sUnk := update.NewStateStore(cacheDir, update.WithPIDProbeFn(func(int) paths.LockLiveness { return paths.LockUnknown }))
	if !sUnk.IsPendingAttemptActive(&port.PendingUpdateAttempt{PID: 12345, CreatedAtUnix: now - 59}, now) {
		t.Fatalf("LockUnknown at 59s should be active")
	}
	if sUnk.IsPendingAttemptActive(&port.PendingUpdateAttempt{PID: 12345, CreatedAtUnix: now - 60}, now) {
		t.Fatalf("LockUnknown at 60s should be inactive")
	}

	sDead := update.NewStateStore(cacheDir, update.WithPIDProbeFn(func(int) paths.LockLiveness { return paths.LockDead }))
	if sDead.IsPendingAttemptActive(&port.PendingUpdateAttempt{PID: 12345, CreatedAtUnix: now - 1}, now) {
		t.Fatalf("LockDead should always be inactive")
	}
}

func TestUpdateStateAllWritePathsStateStoreBoundsAndErrors(t *testing.T) {
	// Empty cacheDir must fail explicitly on SaveState and LoadStateChecked.
	empty := update.NewStateStore("")
	if err := empty.SaveState(port.UpdateState{SchemaVersion: 1}); err == nil {
		t.Fatalf("SaveState on empty cacheDir returned nil")
	}
	if _, _, err := empty.LoadStateChecked(); err == nil {
		t.Fatalf("LoadStateChecked on empty cacheDir returned nil")
	}

	cacheDir := t.TempDir()
	store := update.NewStateStore(cacheDir)

	if _, found, err := store.LoadStateChecked(); err != nil || found {
		t.Fatalf("LoadStateChecked missing = (found=%v, err=%v), want (false, nil)", found, err)
	}

	// Write > 1 MiB rejected with ErrFileTooLarge.
	huge := port.UpdateState{
		SchemaVersion: 1,
		LastError:     strings.Repeat("e", int(paths.MaxStateFileBytes)),
	}
	if err := store.SaveState(huge); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("SaveState >1MiB err=%v, want paths.ErrFileTooLarge", err)
	}

	// Corrupt and oversized on-disk update.json -> LoadStateChecked returns error, LoadState degrades to false.
	updPath := filepath.Join(cacheDir, "sync-state", "update.json")
	if err := os.MkdirAll(filepath.Dir(updPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(updPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LoadStateChecked(); err == nil {
		t.Fatalf("LoadStateChecked corrupt returned nil")
	}
	if _, ok := store.LoadState(); ok {
		t.Fatalf("LoadState corrupt should return false")
	}

	over := `{"schemaVersion":1}` + strings.Repeat(" ", int(paths.MaxStateFileBytes))
	if err := os.WriteFile(updPath, []byte(over), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LoadStateChecked(); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("LoadStateChecked oversized err=%v, want ErrFileTooLarge", err)
	}
	if _, ok := store.LoadState(); ok {
		t.Fatalf("LoadState oversized should return false")
	}
}
