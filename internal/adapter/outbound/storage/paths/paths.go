package paths

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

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

// DataDir returns ${XDG_DATA_HOME:-~/.local/share}/agent-hud on POSIX
// and %LOCALAPPDATA%\agent-hud\data on Windows.
func DataDir(env map[string]string) string {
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

// StableBinaryPath returns the canonical path to the installed native agent-hud binary.
func StableBinaryPath(env map[string]string) string {
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	dd := DataDir(env)
	if dd == "" {
		return binName
	}
	return filepath.Join(dd, "bin", binName)
}

// AcquireFileLock acquires an exclusive lock file with bounded deadline, single-attempt stale
// lock cleanup (never looping infinitely on permission errors), and token-checked release.
func AcquireFileLock(lockPath string, staleAge, waitBudget time.Duration) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o700); err != nil {
		return nil, err
	}
	if waitBudget <= 0 {
		waitBudget = 150 * time.Millisecond
	}
	token := fmt.Sprintf("%d-%d\n", os.Getpid(), time.Now().UnixNano())
	deadline := time.Now().Add(waitBudget)
	attemptedStaleBreak := false

	for {
		f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.WriteString(token)
			_ = f.Close()
			return func() {
				// Only remove lock file if it still belongs to this acquisition token.
				if cur, rErr := os.ReadFile(lockPath); rErr == nil && string(cur) == token {
					_ = os.Remove(lockPath)
				}
			}, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}

		// Try breaking a stale lock at most once, and only continue immediately if removal succeeded.
		if !attemptedStaleBreak && staleAge > 0 {
			if fi, sErr := os.Stat(lockPath); sErr == nil && time.Since(fi.ModTime()) > staleAge {
				attemptedStaleBreak = true
				if rmErr := os.Remove(lockPath); rmErr == nil {
					if time.Now().Before(deadline) {
						continue
					}
				} else {
					// Stale lock cannot be removed (e.g. read-only directory); fail fast.
					return nil, fmt.Errorf("cannot clear stale lock %s: %w", lockPath, rmErr)
				}
			}
		}

		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(5 * time.Millisecond)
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
