package update

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	syncStateSubdir = "sync-state"
	updateFlockName = "update.flock"
	updateStateName = "update.json"
	updateStageName = "update-stage"

	pendingAliveMaxAgeSec   = 150
	pendingUnknownMaxAgeSec = 60
)

// StateStoreOption configures StateStore.
type StateStoreOption func(*StateStore)

// WithPIDProbeFn overrides PID liveness probing for deterministic tests.
func WithPIDProbeFn(fn func(pid int) paths.LockLiveness) StateStoreOption {
	return func(s *StateStore) { s.pidProbeFn = fn }
}

// StateStore implements port.UpdateStateStore under <cacheDir>/sync-state/ and <cacheDir>/update-stage/.
type StateStore struct {
	cacheDir   string
	pidProbeFn func(pid int) paths.LockLiveness
}

var _ port.UpdateStateStore = (*StateStore)(nil)

// NewStateStore constructs an UpdateStateStore rooted at cacheDir.
func NewStateStore(cacheDir string, opts ...StateStoreOption) *StateStore {
	s := &StateStore{
		cacheDir:   cacheDir,
		pidProbeFn: paths.ProbePIDLiveness,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	if s.pidProbeFn == nil {
		s.pidProbeFn = paths.ProbePIDLiveness
	}
	return s
}

func (s *StateStore) syncDir() string {
	return filepath.Join(s.cacheDir, syncStateSubdir)
}

func (s *StateStore) statePath() string {
	return filepath.Join(s.syncDir(), updateStateName)
}

// StatePath returns the absolute path of <cacheDir>/sync-state/update.json for lock-free stat caching.
func (s *StateStore) StatePath() string {
	if s == nil || s.cacheDir == "" {
		return ""
	}
	return s.statePath()
}

func (s *StateStore) flockPath() string {
	return filepath.Join(s.syncDir(), updateFlockName)
}

// StageDir returns <cacheDir>/update-stage.
func (s *StateStore) StageDir() string {
	if s == nil || s.cacheDir == "" {
		return ""
	}
	return filepath.Join(s.cacheDir, updateStageName)
}

// TryLock acquires 0ms non-blocking L2 (lifecycle-cache.flock LOCK_SH) followed by 0ms update.flock (LOCK_EX).
func (s *StateStore) TryLock() (func(), bool, error) {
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

	unlockInner, acq, err := paths.TryAcquireFileLock(s.flockPath())
	if err != nil || !acq {
		unlockL2()
		return nil, acq, err
	}
	return func() {
		unlockInner()
		unlockL2()
	}, true, nil
}

// AcquireLockWithWait acquires 0ms non-blocking L2 (LOCK_SH), failing immediately with ErrUninstallInProgress if L2 is held EX,
// then polls update.flock (LOCK_EX) in 5ms steps up to maxWait.
func (s *StateStore) AcquireLockWithWait(ctx context.Context, maxWait time.Duration) (func(), bool, error) {
	if s == nil || s.cacheDir == "" {
		return func() {}, true, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if maxWait < 0 {
		maxWait = 0
	}

	unlockL2, l2Acq, l2Err := paths.TryAcquireSharedLock(paths.LifecycleCacheLockPath(s.cacheDir))
	if l2Err != nil {
		return nil, false, l2Err
	}
	if !l2Acq {
		return nil, false, port.ErrUninstallInProgress
	}

	deadline := time.Now().Add(maxWait)
	for {
		unlockInner, acq, err := paths.TryAcquireFileLock(s.flockPath())
		if err != nil {
			unlockL2()
			return nil, false, err
		}
		if acq {
			return func() {
				unlockInner()
				unlockL2()
			}, true, nil
		}
		if !time.Now().Before(deadline) {
			unlockL2()
			return nil, false, nil
		}
		select {
		case <-ctx.Done():
			unlockL2()
			return nil, false, ctx.Err()
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// LoadState reads <cacheDir>/sync-state/update.json without creating files or acquiring locks.
func (s *StateStore) LoadState() (port.UpdateState, bool) {
	if s == nil || s.cacheDir == "" {
		return port.UpdateState{}, false
	}
	fi, err := os.Lstat(s.statePath())
	if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return port.UpdateState{}, false
	}
	raw, err := os.ReadFile(s.statePath())
	if err != nil {
		return port.UpdateState{}, false
	}
	var st port.UpdateState
	if err := json.Unmarshal(raw, &st); err != nil {
		return port.UpdateState{}, false
	}
	return st, true
}

// SaveState atomically writes <cacheDir>/sync-state/update.json with 0600 permissions.
func (s *StateStore) SaveState(state port.UpdateState) error {
	if s == nil || s.cacheDir == "" {
		return nil
	}
	if state.SchemaVersion == 0 {
		state.SchemaVersion = 1
	}
	encoded, err := json.Marshal(state)
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	dir := s.syncDir()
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
	if _, err := tmp.Write(encoded); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, s.statePath()); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// IsPendingAttemptActive evaluates whether an in-flight Stage 1->2 pendingAttempt is still active.
// LockAlive: active when age < 150s; LockUnknown: active when age < 60s; LockDead: always false.
func (s *StateStore) IsPendingAttemptActive(att *port.PendingUpdateAttempt, nowUnix int64) bool {
	if att == nil || att.PID <= 0 {
		return false
	}
	probe := paths.ProbePIDLiveness
	if s != nil && s.pidProbeFn != nil {
		probe = s.pidProbeFn
	}
	age := nowUnix - att.CreatedAtUnix
	switch probe(att.PID) {
	case paths.LockAlive:
		return age < pendingAliveMaxAgeSec
	case paths.LockUnknown:
		return age < pendingUnknownMaxAgeSec
	default:
		return false
	}
}
