package sync_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	syncadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/sync"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestSyncStateStoreSharedLifecycleFlockBlocksConcurrentExclusivePurge(t *testing.T) {
	cacheDir := t.TempDir()
	store := syncadapter.NewStateStore(cacheDir)

	// Holding sync lock holds L2 shared lock, blocking exclusive L2 purge lock (even from another DataDir).
	unlock, acq, err := store.TryLock("pricing.flock")
	if err != nil || !acq {
		t.Fatalf("TryLock failed: acq=%v err=%v", acq, err)
	}
	if u2, gotEx, _ := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir)); gotEx {
		u2()
		t.Fatalf("exclusive L2 succeeded while sync StateStore held shared L2")
	}
	unlock()

	// Holding exclusive L2 causes TryLock to fail with port.ErrUninstallInProgress.
	unlockEx, gotEx, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
	if err != nil || !gotEx {
		t.Fatalf("acquire exclusive L2: gotEx=%v err=%v", gotEx, err)
	}
	defer unlockEx()
	if u3, acq3, err3 := store.TryLock("quota-agy.flock"); acq3 || !errors.Is(err3, port.ErrUninstallInProgress) {
		if u3 != nil {
			u3()
		}
		t.Fatalf("TryLock under L2 EX = (acq=%v, err=%v), want ErrUninstallInProgress", acq3, err3)
	}
}

func TestSyncQuotaChecksAllWriteKeysStateStoreBoundsAndErrors(t *testing.T) {
	// Empty cacheDir must return explicit errors on SaveState and LoadStateChecked.
	emptyStore := syncadapter.NewStateStore("")
	if err := emptyStore.SaveState("pricing", port.SyncState{Target: "pricing"}); err == nil {
		t.Fatalf("SaveState on empty cacheDir returned nil")
	}
	if _, _, err := emptyStore.LoadStateChecked("pricing"); err == nil {
		t.Fatalf("LoadStateChecked on empty cacheDir returned nil")
	}

	cacheDir := t.TempDir()
	store := syncadapter.NewStateStore(cacheDir)

	// Missing file -> (zero, false, nil)
	if _, found, err := store.LoadStateChecked("pricing"); err != nil || found {
		t.Fatalf("LoadStateChecked missing = (found=%v, err=%v), want (false, nil)", found, err)
	}

	// Oversized > 1 MiB write rejected with ErrFileTooLarge.
	huge := port.SyncState{
		Target:    "pricing",
		LastError: strings.Repeat("x", int(paths.MaxStateFileBytes)),
	}
	if err := store.SaveState("pricing", huge); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("SaveState >1MiB err=%v, want paths.ErrFileTooLarge", err)
	}

	// Valid round-trip succeeds.
	valid := port.SyncState{Target: "pricing", LastStatus: "updated", LastModels: 42}
	if err := store.SaveState("pricing", valid); err != nil {
		t.Fatalf("SaveState valid: %v", err)
	}
	got, found, err := store.LoadStateChecked("pricing")
	if err != nil || !found || got.LastModels != 42 {
		t.Fatalf("LoadStateChecked valid = (%+v, %v, %v)", got, found, err)
	}

	// Oversized file on disk -> LoadStateChecked returns ErrFileTooLarge, read-only LoadState degrades to false.
	statePath := filepath.Join(cacheDir, "sync-state", "pricing.json")
	over := `{"schemaVersion":1,"target":"pricing"}` + strings.Repeat(" ", int(paths.MaxStateFileBytes))
	if err := os.WriteFile(statePath, []byte(over), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LoadStateChecked("pricing"); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("LoadStateChecked oversized err=%v, want ErrFileTooLarge", err)
	}
	if _, ok := store.LoadState("pricing"); ok {
		t.Fatalf("LoadState oversized should return false")
	}

	// Corrupt JSON -> LoadStateChecked returns non-nil error.
	if err := os.WriteFile(statePath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.LoadStateChecked("pricing"); err == nil {
		t.Fatalf("LoadStateChecked corrupt returned nil error")
	}
}
