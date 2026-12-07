package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
)

const maxPOSIXSocketPathBytes = 96

// RuntimeSocketPath returns the deterministic local IPC endpoint path for the current OS and UID.
// The exact formula is mirrored byte-for-byte in adapters/pi/client.ts.
func RuntimeSocketPath(env map[string]string) string {
	uid := 0
	if runtime.GOOS != "windows" {
		uid = os.Getuid()
	}
	return RuntimeSocketPathForOS(runtime.GOOS, uid, env)
}

// RuntimeSocketPathForOS computes the deterministic local IPC endpoint for a specific GOOS and UID.
func RuntimeSocketPathForOS(goos string, uid int, env map[string]string) string {
	if override := strings.TrimSpace(envVal(env, "AGENT_HUD_SOCKET")); override != "" {
		return override
	}

	cacheDir := cacheDirForOS(goos, env)
	hash := sha256Hex(cacheDir)

	if goos == "windows" {
		return `\\.\pipe\agent-hud-` + hash[:12]
	}

	var baseDir string
	if rt := strings.TrimSpace(envVal(env, "XDG_RUNTIME_DIR")); rt != "" {
		baseDir = trimTrailingPOSIXSlash(rt) + "/agent-hud"
	} else {
		baseDir = cacheDir
	}

	candidate := trimTrailingPOSIXSlash(baseDir) + "/daemon.sock"
	if len(candidate) < maxPOSIXSocketPathBytes {
		return candidate
	}
	return fmt.Sprintf("/tmp/ahud-%d/d-%s.sock", uid, hash[:8])
}

func cacheDirForOS(goos string, env map[string]string) string {
	if xdg := strings.TrimSpace(envVal(env, "XDG_CACHE_HOME")); xdg != "" {
		if goos == "windows" {
			return joinCleanWin(xdg, "agent-hud")
		}
		return trimTrailingPOSIXSlash(xdg) + "/agent-hud"
	}
	if goos == "windows" {
		if local := strings.TrimSpace(envVal(env, "LOCALAPPDATA")); local != "" {
			return joinCleanWin(local, "agent-hud", "cache")
		}
		home := HomeDir(env)
		if home != "" {
			return joinCleanWin(home, ".cache", "agent-hud")
		}
		return `agent-hud\cache`
	}
	if home := strings.TrimSpace(HomeDir(env)); home != "" {
		return trimTrailingPOSIXSlash(home) + "/.cache/agent-hud"
	}
	return "/tmp/agent-hud-cache"
}

func trimTrailingPOSIXSlash(p string) string {
	cleaned := path.Clean(p)
	if cleaned == "/" {
		return ""
	}
	return strings.TrimRight(cleaned, "/")
}

func joinCleanWin(parts ...string) string {
	var cleaned []string
	for i, part := range parts {
		p := strings.TrimSpace(strings.ReplaceAll(part, "/", `\`))
		if p == "" {
			continue
		}
		if i == 0 {
			p = strings.TrimRight(p, `\`)
		} else {
			p = strings.Trim(p, `\`)
		}
		if p != "" {
			cleaned = append(cleaned, p)
		}
	}
	return strings.Join(cleaned, `\`)
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
