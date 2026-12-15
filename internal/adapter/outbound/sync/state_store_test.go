package sync_test

import (
	"errors"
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
