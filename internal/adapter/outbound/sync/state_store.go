package sync

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const syncStateSubdir = "sync-state"

// StateStore manages kernel-flock singleflight locks (*.flock) and cooldown/backoff state files
// under <cacheDir>/sync-state/.
type StateStore struct {
	cacheDir string
}

// NewStateStore constructs a SyncStateStore rooted under <cacheDir>/sync-state/.
func NewStateStore(cacheDir string) *StateStore {
	return &StateStore{cacheDir: cacheDir}
}

func (s *StateStore) dir() string {
	return filepath.Join(s.cacheDir, syncStateSubdir)
}

// TryLock acquires lifecycle-cache.flock (LOCK_SH) followed by a non-blocking OS-kernel exclusive
// flock on <cacheDir>/sync-state/<lockName>. Returns port.ErrUninstallInProgress when L2 is held exclusively.
func (s *StateStore) TryLock(lockName string) (func(), bool, error) {
	if s == nil || s.cacheDir == "" {
		return func() {}, true, nil
	}
	unlockL2, l2Acq, l2Err := paths.TryAcquireSharedLock(paths.LifecycleCacheLockPath(s.cacheDir))
	if l2Err != nil {
		return nil, false, l2Err
	}
	if !l2Acq {
		return nil, false, port.ErrUninstallInProgress
	}

	name := strings.TrimSpace(lockName)
	if !strings.HasSuffix(name, ".flock") {
		name += ".flock"
	}
	base := filepath.Base(name)
	unlockInner, acq, err := paths.TryAcquireFileLock(filepath.Join(s.dir(), base))
	if err != nil || !acq {
		unlockL2()
		return nil, acq, err
	}
	return func() {
		unlockInner()
		unlockL2()
	}, true, nil
}

func (s *StateStore) statePath(stateKey string) string {
	return filepath.Join(s.dir(), paths.SanitizeKeyToken(stateKey)+".json")
}

// LoadState reads a persisted SyncState file without modifying disk.
func (s *StateStore) LoadState(stateKey string) (port.SyncState, bool) {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(stateKey) == "" {
		return port.SyncState{}, false
	}
	raw, err := os.ReadFile(s.statePath(stateKey))
	if err != nil {
		return port.SyncState{}, false
	}
	var st port.SyncState
	if err := json.Unmarshal(raw, &st); err != nil {
		return port.SyncState{}, false
	}
	return st, true
}

// SaveState atomically writes a SyncState file with 0600 permissions.
func (s *StateStore) SaveState(stateKey string, state port.SyncState) error {
	if s == nil || s.cacheDir == "" || strings.TrimSpace(stateKey) == "" {
		return nil
	}
	if state.SchemaVersion == 0 {
		state.SchemaVersion = 1
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return writeSyncAtomic0600(s.statePath(stateKey), encoded)
}

func writeSyncAtomic0600(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

var _ port.SyncStateStore = (*StateStore)(nil)
