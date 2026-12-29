package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/FlameMida/agent-hud/internal/port"
)

// LockLiveness classifies the liveness of a lock file's owning process.
type LockLiveness int

const (
	// LockUnknown indicates the lock owner PID could not be verified (e.g. EPERM,
	// access denied, corrupt/empty content, or symlink); callers must wait for staleAge.
	LockUnknown LockLiveness = iota
	// LockAlive indicates the owning PID is currently alive; callers must never break the lock.
	LockAlive
	// LockDead indicates the owning PID has exited and the lock is safely reclaimable.
	LockDead
)

var pidProbeFn = probePIDLiveness

// CheckLockLiveness inspects lockPath without following symlinks and returns the three-state
// liveness of its recorded PID, raw lock token content, and file age.
func CheckLockLiveness(lockPath string) (liveness LockLiveness, token string, age time.Duration) {
	liveness, token, age, _ = checkLockLivenessAt(lockPath, time.Now())
	return liveness, token, age
}

func checkLockLivenessAt(lockPath string, now time.Time) (LockLiveness, string, time.Duration, os.FileInfo) {
	fi, err := os.Lstat(lockPath)
	if err != nil {
		return LockUnknown, "", 0, nil
	}
	age := now.Sub(fi.ModTime())
	if age < 0 {
		age = 0
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return LockUnknown, "", age, fi
	}
	raw, err := os.ReadFile(lockPath)
	if err != nil {
		return LockUnknown, "", age, fi
	}
	token := string(raw)
	pid, ok := parseLockPID(token)
	if !ok {
		return LockUnknown, token, age, fi
	}
	return pidProbeFn(pid), token, age, fi
}

func parseLockPID(token string) (int, bool) {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return 0, false
	}
	trimmed = strings.TrimPrefix(trimmed, "pid=")
	pidPart := trimmed
	if idx := strings.IndexByte(trimmed, '-'); idx >= 0 {
		pidPart = trimmed[:idx]
	}
	pid, err := strconv.Atoi(pidPart)
	if err != nil || pid <= 0 {
		return 0, false
	}
	return pid, true
}

func removeLockIfUnchanged(lockPath, expectedToken string, expectedInfo os.FileInfo) (bool, error) {
	const retryBudget = 50 * time.Millisecond
	deadline := time.Now().Add(retryBudget)
	retrySleep := time.Millisecond

	for {
		curInfo, err := os.Lstat(lockPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			if isTransientLockCreateErr(err) && time.Now().Before(deadline) {
				time.Sleep(retrySleep)
				if retrySleep < 5*time.Millisecond {
					retrySleep *= 2
				}
				continue
			}
			return false, err
		}
		if curInfo.Mode()&os.ModeSymlink != 0 {
			return false, nil
		}
		if expectedInfo != nil && !os.SameFile(expectedInfo, curInfo) {
			return false, nil
		}
		curRaw, err := os.ReadFile(lockPath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			if isTransientLockCreateErr(err) && time.Now().Before(deadline) {
				time.Sleep(retrySleep)
				if retrySleep < 5*time.Millisecond {
					retrySleep *= 2
				}
				continue
			}
			return false, err
		}
		if string(curRaw) != expectedToken {
			return false, nil
		}
		if err := os.Remove(lockPath); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return false, nil
			}
			if isTransientLockCreateErr(err) && time.Now().Before(deadline) {
				time.Sleep(retrySleep)
				if retrySleep < 5*time.Millisecond {
					retrySleep *= 2
				}
				continue
			}
			return false, err
		}
		return true, nil
	}
}

func envVal(env map[string]string, key string) string {
	if env != nil {
		return env[key]
	}
	return os.Getenv(key)
}

// HomeDir resolves the user home directory across POSIX (HOME) and Windows (USERPROFILE).
func HomeDir(env map[string]string) string {
	if h := envVal(env, "HOME"); h != "" {
		return h
	}
	if h := envVal(env, "USERPROFILE"); h != "" {
		return h
	}
	if env == nil {
		if h, err := os.UserHomeDir(); err == nil && h != "" {
			return h
		}
	}
	return ""
}

// ConfigDir returns ${XDG_CONFIG_HOME:-~/.config}/agent-hud on POSIX
// and %LOCALAPPDATA%\agent-hud\config on Windows.
func ConfigDir(env map[string]string) string {
	if xdg := envVal(env, "XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "agent-hud")
	}
	if runtime.GOOS == "windows" {
		if local := envVal(env, "LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "agent-hud", "config")
		}
	}
	if h := HomeDir(env); h != "" {
		return filepath.Join(h, ".config", "agent-hud")
	}
	return ""
}

// CacheDir returns ${XDG_CACHE_HOME:-~/.cache}/agent-hud on POSIX
// and %LOCALAPPDATA%\agent-hud\cache on Windows.
func CacheDir(env map[string]string) string {
	if xdg := envVal(env, "XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "agent-hud")
	}
	if runtime.GOOS == "windows" {
		if local := envVal(env, "LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "agent-hud", "cache")
		}
	}
	if h := HomeDir(env); h != "" {
		return filepath.Join(h, ".cache", "agent-hud")
	}
	return ""
}

// AgyCLIConfigDir resolves the Antigravity CLI configuration root following the frozen 4-level
// precedence order:
//  1. ANTIGRAVITY_CLI_CONFIG_DIR
//  2. AGY_CONFIG_DIR
//  3. GEMINI_CLI_HOME/.gemini/antigravity-cli
//  4. HomeDir(env)/.gemini/antigravity-cli
//
// Any non-empty relative path, control character, or missing home directory fails closed to ""
// without falling back to lower-priority variables or the process CWD.
func AgyCLIConfigDir(env map[string]string) string {
	validateAbs := func(raw string) (string, bool) {
		if hasControlChars(raw) {
			return "", false
		}
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return "", false
		}
		if !filepath.IsAbs(trimmed) {
			return "", false
		}
		return filepath.Clean(trimmed), true
	}

	if raw := envVal(env, "ANTIGRAVITY_CLI_CONFIG_DIR"); strings.TrimSpace(raw) != "" {
		clean, ok := validateAbs(raw)
		if !ok {
			return ""
		}
		return clean
	}
	if raw := envVal(env, "AGY_CONFIG_DIR"); strings.TrimSpace(raw) != "" {
		clean, ok := validateAbs(raw)
		if !ok {
			return ""
		}
		return clean
	}
	if raw := envVal(env, "GEMINI_CLI_HOME"); strings.TrimSpace(raw) != "" {
		clean, ok := validateAbs(raw)
		if !ok {
			return ""
		}
		return filepath.Join(clean, ".gemini", "antigravity-cli")
	}
	if raw := HomeDir(env); strings.TrimSpace(raw) != "" {
		clean, ok := validateAbs(raw)
		if !ok {
			return ""
		}
		return filepath.Join(clean, ".gemini", "antigravity-cli")
	}
	return ""
}

// ErrInvalidDataDir indicates AGENT_HUD_DATA_DIR or the resolved data directory is empty or not an absolute path.
var ErrInvalidDataDir = errors.New("invalid data directory")

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isValidUNCSegment(seg string) bool {
	if seg == "" || seg == "." || seg == ".." {
		return false
	}
	return !strings.ContainsAny(seg, `:*?"<>|`)
}

func isWindowsAbsPath(raw string) bool {
	if len(raw) >= 3 &&
		((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) &&
		raw[1] == ':' && (raw[2] == '\\' || raw[2] == '/') {
		return true
	}
	if strings.HasPrefix(raw, `\\`) || strings.HasPrefix(raw, `//`) {
		rest := raw[2:]
		if rest == "" || rest[0] == '\\' || rest[0] == '/' {
			return false
		}
		norm := strings.ReplaceAll(rest, "/", `\`)
		parts := strings.Split(norm, `\`)
		if len(parts) < 2 {
			return false
		}
		return isValidUNCSegment(parts[0]) && isValidUNCSegment(parts[1])
	}
	return false
}

func isValidAbsDataDir(raw, goos string) bool {
	if raw == "" || hasControlChars(raw) {
		return false
	}
	if goos == "windows" {
		return isWindowsAbsPath(raw)
	}
	return strings.HasPrefix(raw, "/")
}

// ValidateDataDirEnv validates AGENT_HUD_DATA_DIR (never trimming trailing spaces and never falling back
// to XDG_DATA_HOME/LOCALAPPDATA/HOME when non-empty and invalid) or resolves the platform DataDir.
func ValidateDataDirEnv(env map[string]string) (string, error) {
	if raw := envVal(env, "AGENT_HUD_DATA_DIR"); raw != "" {
		if !isValidAbsDataDir(raw, runtime.GOOS) {
			return "", fmt.Errorf("%w: AGENT_HUD_DATA_DIR must be an absolute path", ErrInvalidDataDir)
		}
		return raw, nil
	}
	dd := DataDir(env)
	if dd == "" {
		return "", fmt.Errorf("%w: data directory is empty", ErrInvalidDataDir)
	}
	if !isValidAbsDataDir(dd, runtime.GOOS) {
		return "", fmt.Errorf("%w: data directory must be an absolute path", ErrInvalidDataDir)
	}
	return dd, nil
}

// DataDir returns AGENT_HUD_DATA_DIR (when set and a valid platform absolute path; invalid non-empty values
// fail closed to "" without falling back), else ${XDG_DATA_HOME:-~/.local/share}/agent-hud on POSIX
// and %LOCALAPPDATA%\agent-hud\data on Windows.
func DataDir(env map[string]string) string {
	if raw := envVal(env, "AGENT_HUD_DATA_DIR"); raw != "" {
		if !isValidAbsDataDir(raw, runtime.GOOS) {
			return ""
		}
		return raw
	}
	if xdg := envVal(env, "XDG_DATA_HOME"); xdg != "" {
		return filepath.Join(xdg, "agent-hud")
	}
	if runtime.GOOS == "windows" {
		if local := envVal(env, "LOCALAPPDATA"); local != "" {
			return filepath.Join(local, "agent-hud", "data")
		}
	}
	if h := HomeDir(env); h != "" {
		return filepath.Join(h, ".local", "share", "agent-hud")
	}
	return ""
}

// StableBinaryPath returns the canonical path to the installed native agent-hud binary,
// or "" when DataDir cannot be resolved (never falling back to a bare binary name).
func StableBinaryPath(env map[string]string) string {
	dd := DataDir(env)
	if dd == "" {
		return ""
	}
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	return filepath.Join(dd, "bin", binName)
}

var lockTokenSeq atomic.Uint64

// AcquireFileLock acquires an exclusive lock file with bounded deadline, three-state PID+token
// liveness protection (never breaking live locks even past staleAge), single-attempt stale/dead
// cleanup with SameFile+token re-verification, and token-checked release.
func AcquireFileLock(lockPath string, staleAge, waitBudget time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	if waitBudget <= 0 {
		waitBudget = 150 * time.Millisecond
	}
	token := fmt.Sprintf("%d-%d-%d\n", os.Getpid(), time.Now().UnixNano(), lockTokenSeq.Add(1))
	deadline := time.Now().Add(waitBudget)
	attemptedBreak := false
	var lastLivenessCheck time.Time
	retrySleep := time.Millisecond

	sleepBounded := func() {
		rem := time.Until(deadline)
		if rem <= 0 {
			return
		}
		d := retrySleep
		if d > rem {
			d = rem
		}
		time.Sleep(d)
		if retrySleep < 5*time.Millisecond {
			retrySleep *= 2
			if retrySleep > 5*time.Millisecond {
				retrySleep = 5 * time.Millisecond
			}
		}
	}

	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if _, wErr := f.WriteString(token); wErr != nil {
				_ = f.Close()
				_ = os.Remove(lockPath)
				return nil, wErr
			}
			fi, _ := f.Stat()
			if cErr := f.Close(); cErr != nil {
				_ = os.Remove(lockPath)
				return nil, cErr
			}
			return func() {
				_, _ = removeLockIfUnchanged(lockPath, token, fi)
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			if isTransientLockCreateErr(err) && time.Now().Before(deadline) {
				sleepBounded()
				continue
			}
			return nil, err
		}

		// Inspect lock ownership using three-state liveness before breaking.
		// Check immediately on first contention, then throttle re-checks to avoid repeated
		// handle open/read/OpenProcess churn (which amplifies Windows DELETE_PENDING races).
		if !attemptedBreak && (lastLivenessCheck.IsZero() || time.Since(lastLivenessCheck) >= 25*time.Millisecond) {
			lastLivenessCheck = time.Now()
			liveness, existingToken, age, fi := checkLockLivenessAt(lockPath, lastLivenessCheck)
			shouldBreak := false
			switch liveness {
			case LockDead:
				shouldBreak = true
			case LockUnknown:
				if staleAge > 0 && age > staleAge && fi != nil && fi.Mode()&os.ModeSymlink == 0 {
					shouldBreak = true
				}
			case LockAlive:
				// Never break a lock held by a live process, regardless of age.
				shouldBreak = false
			}
			if shouldBreak {
				attemptedBreak = true
				removed, rmErr := removeLockIfUnchanged(lockPath, existingToken, fi)
				if rmErr != nil {
					// Lock cannot be removed (e.g. read-only directory); fail fast.
					return nil, fmt.Errorf("cannot clear stale lock %s: %w", lockPath, rmErr)
				}
				if removed && time.Now().Before(deadline) {
					continue
				}
			}
		}

		if time.Now().After(deadline) {
			return nil, err
		}
		sleepBounded()
	}
}

// SanitizeKeyToken strips non-alphanumeric characters for safe single-segment filenames.
func SanitizeKeyToken(s string) string {
	s = strings.TrimSpace(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "default"
	}
	return b.String()
}

// ProbePIDLiveness returns the three-state liveness of the given process ID.
func ProbePIDLiveness(pid int) LockLiveness {
	return pidProbeFn(pid)
}

// IsRepoOverlapDir reports whether dir looks like a repository checkout root containing
// .git, go.mod, or Makefile so source repo bin/agent-hud is unconditionally protected.
func IsRepoOverlapDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	for _, marker := range []string{".git", "go.mod", "Makefile"} {
		if _, err := os.Lstat(filepath.Join(dir, marker)); err == nil {
			return true
		}
	}
	return false
}

// LifecycleDataLockPath returns <DataDir>/lifecycle-data.flock, or "" if DataDir is empty.
func LifecycleDataLockPath(env map[string]string) string {
	dd := DataDir(env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "lifecycle-data.flock")
}

// LifecycleBinaryLockPath returns <DataDir>/bin/lifecycle-binary.flock, or "" if DataDir is empty.
func LifecycleBinaryLockPath(env map[string]string) string {
	dd := DataDir(env)
	if strings.TrimSpace(dd) == "" {
		return ""
	}
	return filepath.Join(dd, "bin", "lifecycle-binary.flock")
}

// LifecycleCacheLockPath returns <CacheDir>/lifecycle-cache.flock, or "" if cacheDir is empty.
func LifecycleCacheLockPath(cacheDir string) string {
	if strings.TrimSpace(cacheDir) == "" {
		return ""
	}
	return filepath.Join(cacheDir, "lifecycle-cache.flock")
}

// LifecycleConfigLockPath returns <ConfigDir>/lifecycle-config.flock, or "" if configDir is empty.
func LifecycleConfigLockPath(configDir string) string {
	if strings.TrimSpace(configDir) == "" {
		return ""
	}
	return filepath.Join(configDir, "lifecycle-config.flock")
}

type dataExclusiveLease struct {
	dataDir string
	unlock  func()
	once    sync.Once
}

func (l *dataExclusiveLease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() {
		if l.unlock != nil {
			l.unlock()
		}
	})
}

func (l *dataExclusiveLease) DataDir() string {
	if l == nil {
		return ""
	}
	return l.dataDir
}

// AcquireDataExclusiveLease acquires a non-blocking exclusive OS-kernel lock on <DataDir>/lifecycle-data.flock.
func AcquireDataExclusiveLease(env map[string]string) (port.DataExclusiveLease, error) {
	dd := DataDir(env)
	if strings.TrimSpace(dd) == "" {
		return nil, errors.New("data directory is empty")
	}
	lockPath := filepath.Join(dd, "lifecycle-data.flock")
	unlock, acquired, err := TryAcquireFileLock(lockPath)
	if err != nil {
		return nil, err
	}
	if !acquired {
		return nil, port.ErrUninstallInProgress
	}
	return &dataExclusiveLease{
		dataDir: dd,
		unlock:  unlock,
	}, nil
}
