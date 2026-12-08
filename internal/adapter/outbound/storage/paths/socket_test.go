package paths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func TestRuntimeSocketPathCrossPlatformAndLongFallback(t *testing.T) {
	// 1. AGENT_HUD_SOCKET takes top precedence verbatim.
	gotOverride := paths.RuntimeSocketPathForOS("darwin", 501, map[string]string{
		"AGENT_HUD_SOCKET": "/tmp/custom-agent-hud.sock",
		"XDG_RUNTIME_DIR":  "/run/user/501",
	})
	if gotOverride != "/tmp/custom-agent-hud.sock" {
		t.Fatalf("override = %q, want /tmp/custom-agent-hud.sock", gotOverride)
	}

	// 2. POSIX prefers XDG_RUNTIME_DIR/agent-hud/daemon.sock when < 96 bytes.
	gotRuntime := paths.RuntimeSocketPathForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
		"HOME":            "/home/alice",
	})
	if gotRuntime != "/run/user/1000/agent-hud/daemon.sock" {
		t.Fatalf("runtime dir path = %q, want /run/user/1000/agent-hud/daemon.sock", gotRuntime)
	}

	// 3. POSIX falls back to CacheDir/daemon.sock when XDG_RUNTIME_DIR unset and < 96 bytes.
	gotCache := paths.RuntimeSocketPathForOS("darwin", 501, map[string]string{
		"HOME": "/Users/alice",
	})
	if gotCache != "/Users/alice/.cache/agent-hud/daemon.sock" {
		t.Fatalf("cache dir path = %q, want /Users/alice/.cache/agent-hud/daemon.sock", gotCache)
	}

	// 4. POSIX path >= 96 bytes falls back deterministically to /tmp/ahud-<uid>/d-<sha256(cacheDir)[:8]>.sock,
	//    normalizing trailing slash before hashing.
	deepDir := "/" + strings.Repeat("deep-nested-dir/", 7) + "cache"
	sum := sha256.Sum256([]byte(deepDir + "/agent-hud"))
	wantShort := "/tmp/ahud-501/d-" + hex.EncodeToString(sum[:])[:8] + ".sock"

	gotLong1 := paths.RuntimeSocketPathForOS("darwin", 501, map[string]string{
		"XDG_CACHE_HOME": deepDir,
	})
	gotLong2 := paths.RuntimeSocketPathForOS("darwin", 501, map[string]string{
		"XDG_CACHE_HOME": deepDir + "/",
	})
	if gotLong1 != wantShort {
		t.Fatalf("long fallback = %q (len %d), want %q", gotLong1, len(gotLong1), wantShort)
	}
	if len(gotLong1) >= 96 {
		t.Fatalf("short fallback len %d >= 96: %q", len(gotLong1), gotLong1)
	}
	if gotLong2 != gotLong1 {
		t.Fatalf("trailing slash changed hash: %q vs %q", gotLong2, gotLong1)
	}

	// 5. Windows Named Pipe uses \\.\pipe\agent-hud-<sha256(cleanCacheDir)[:12]>.
	winCache := `C:\Users\Alice\AppData\Local\agent-hud\cache`
	winSum := sha256.Sum256([]byte(winCache))
	wantWin := `\\.\pipe\agent-hud-` + hex.EncodeToString(winSum[:])[:12]
	gotWin := paths.RuntimeSocketPathForOS("windows", 0, map[string]string{
		"LOCALAPPDATA": `C:\Users\Alice\AppData\Local`,
	})
	if gotWin != wantWin {
		t.Fatalf("windows pipe = %q, want %q", gotWin, wantWin)
	}
}
