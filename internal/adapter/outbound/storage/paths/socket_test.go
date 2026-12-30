package paths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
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

	// 2. POSIX prefers XDG_RUNTIME_DIR/agent-hud/d-<hash[:12]>.sock (Scheme B) when < 96 bytes.
	gotRuntime := paths.RuntimeSocketPathForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
		"HOME":            "/home/alice",
	})
	rtSum := sha256.Sum256([]byte("/home/alice/.cache/agent-hud"))
	wantRuntime := "/run/user/1000/agent-hud/d-" + hex.EncodeToString(rtSum[:])[:12] + ".sock"
	if gotRuntime != wantRuntime {
		t.Fatalf("runtime dir path = %q, want %q", gotRuntime, wantRuntime)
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

func TestShortXDGRuntimeDirPerCacheDirAnd95_96_97UTF8BoundaryMatchesTS(t *testing.T) {
	// 1. Same XDG_RUNTIME_DIR with distinct XDG_CACHE_HOME produces distinct Scheme B paths and Isolated=true.
	tA, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
		"XDG_CACHE_HOME":  "/tmp/cache-a",
	}, "/work")
	if err != nil {
		t.Fatalf("resolve A: %v", err)
	}
	tB, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": "/run/user/1000",
		"XDG_CACHE_HOME":  "/tmp/cache-b",
	}, "/work")
	if err != nil {
		t.Fatalf("resolve B: %v", err)
	}
	if tA.Path == tB.Path {
		t.Fatalf("distinct XDG_CACHE_HOME collided on same socket %q", tA.Path)
	}
	if tA.Explicit || !tA.Isolated || tB.Explicit || !tB.Isolated {
		t.Fatalf("expected Explicit=false Isolated=true for clean default Scheme B: A=%+v B=%+v", tA, tB)
	}
	if !strings.HasPrefix(tA.Path, "/run/user/1000/agent-hud/d-") || !strings.HasSuffix(tA.Path, ".sock") {
		t.Fatalf("unexpected Scheme B path: %q", tA.Path)
	}

	// 2. Exact 95 / 96 / 97 UTF-8 byte boundary (ASCII and multibyte UTF-8).
	// Suffix "/agent-hud/d-" (13B) + 12 hex + ".sock" (5B) = 30 bytes.
	// So rt of length 65 => candidate len 95 (< 96, kept);
	// rt of length 66 => candidate len 96 (>= 96, fallback);
	// rt of length 67 => candidate len 97 (>= 96, fallback).
	cacheEnv := "/tmp/boundary-cache"
	epSum := sha256.Sum256([]byte(cacheEnv + "/agent-hud"))
	epHex := hex.EncodeToString(epSum[:])
	wantFallback := "/tmp/ahud-1000/d-" + epHex[:8] + ".sock"

	rt95 := "/" + strings.Repeat("a", 64) // 65B -> total 95B
	rt96 := "/" + strings.Repeat("a", 65) // 66B -> total 96B
	rt97 := "/" + strings.Repeat("a", 66) // 67B -> total 97B

	res95, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": rt95,
		"XDG_CACHE_HOME":  cacheEnv,
	}, "/work")
	if err != nil {
		t.Fatalf("95B err: %v", err)
	}
	if len(res95.Path) != 95 || res95.Path != rt95+"/agent-hud/d-"+epHex[:12]+".sock" || !res95.Isolated {
		t.Fatalf("95B = %+v (len=%d)", res95, len(res95.Path))
	}

	for _, tc := range []struct {
		name string
		rt   string
	}{
		{"ascii_96", rt96},
		{"ascii_97", rt97},
		// Multibyte UTF-8: "中" is 3 UTF-8 bytes. "/" (1B) + 21*"中" (63B) + "xx" (2B) = 66B -> candidate 96B!
		{"utf8_96", "/" + strings.Repeat("中", 21) + "xx"},
		// "/" (1B) + 21*"中" (63B) + "xxx" (3B) = 67B -> candidate 97B!
		{"utf8_97", "/" + strings.Repeat("中", 21) + "xxx"},
	} {
		got, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, map[string]string{
			"XDG_RUNTIME_DIR": tc.rt,
			"XDG_CACHE_HOME":  cacheEnv,
		}, "/work")
		if err != nil {
			t.Fatalf("%s err: %v", tc.name, err)
		}
		if got.Path != wantFallback || !got.Isolated {
			t.Fatalf("%s = %+v, want fallback %q Isolated=true", tc.name, got, wantFallback)
		}
	}

	// Multibyte 95B: "/" (1B) + 21*"中" (63B) + "x" (1B) = 65B -> candidate 95 UTF-8 bytes -> KEPT!
	rtUTF895 := "/" + strings.Repeat("中", 21) + "x"
	resUTF895, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, map[string]string{
		"XDG_RUNTIME_DIR": rtUTF895,
		"XDG_CACHE_HOME":  cacheEnv,
	}, "/work")
	if err != nil {
		t.Fatalf("utf8_95 err: %v", err)
	}
	if len(resUTF895.Path) != 95 || resUTF895.Path != rtUTF895+"/agent-hud/d-"+epHex[:12]+".sock" {
		t.Fatalf("utf8_95 = %+v (bytes=%d), want kept 95B path", resUTF895, len(resUTF895.Path))
	}

	// 3. Trailing-space XDG_CACHE_HOME and relative XDG_CACHE_HOME MUST yield Isolated=false
	//    (both with XDG_RUNTIME_DIR set and unset), and IsCacheIsolatedSocketPath must agree.
	for _, tc := range []struct {
		name string
		env  map[string]string
	}{
		{"trailing_space_with_rt", map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000", "XDG_CACHE_HOME": "/tmp/cache "}},
		{"trailing_space_no_rt", map[string]string{"XDG_CACHE_HOME": "/tmp/cache "}},
		{"relative_cache_with_rt", map[string]string{"XDG_RUNTIME_DIR": "/run/user/1000", "XDG_CACHE_HOME": "rel/cache"}},
		{"relative_cache_no_rt", map[string]string{"XDG_CACHE_HOME": "rel/cache"}},
		{"empty_env", map[string]string{}},
	} {
		got, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, tc.env, "/work")
		if err != nil {
			t.Fatalf("%s err: %v", tc.name, err)
		}
		if got.Isolated {
			t.Fatalf("%s: expected Isolated=false, got %+v", tc.name, got)
		}
		if paths.IsCacheIsolatedSocketPath("linux", got.Path, tc.env, "/work") {
			t.Fatalf("%s: IsCacheIsolatedSocketPath must be false for %q", tc.name, got.Path)
		}
	}

	// 4. Explicit socket inside CacheDir -> Explicit=true, Isolated=true; outside -> Explicit=true, Isolated=false.
	envIn := map[string]string{
		"XDG_CACHE_HOME":   "/tmp/c1",
		"AGENT_HUD_SOCKET": "/tmp/c1/agent-hud/stale.sock",
	}
	gotIn, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, envIn, "/work")
	if err != nil || !gotIn.Explicit || !gotIn.Isolated {
		t.Fatalf("explicit inside cacheDir = (%+v, %v), want Explicit=true Isolated=true", gotIn, err)
	}
	envOut := map[string]string{
		"XDG_CACHE_HOME":   "/tmp/c1",
		"AGENT_HUD_SOCKET": "/tmp/shared/daemon.sock",
	}
	gotOut, err := paths.ResolveRuntimeSocketTargetForOS("linux", 1000, envOut, "/work")
	if err != nil || !gotOut.Explicit || gotOut.Isolated {
		t.Fatalf("explicit outside cacheDir = (%+v, %v), want Explicit=true Isolated=false", gotOut, err)
	}
}

func TestCacheDirHashCrossLanguageVectors(t *testing.T) {
	hashOf := func(s string) string {
		if s == "" {
			return ""
		}
		sum := sha256.Sum256([]byte(s))
		return hex.EncodeToString(sum[:])
	}

	// Exact same vector table is asserted byte-for-byte in adapters/pi/__tests__/daemon_ipc_e2e.test.ts.
	vectors := []struct {
		name     string
		goos     string
		cacheDir string
		cwd      string
		wantNorm string
	}{
		{"posix_clean", "linux", "/tmp/a/./b//c/", "/work", "/tmp/a/b/c"},
		{"posix_trailing_space", "linux", "/tmp/cache /agent-hud", "/work", "/tmp/cache /agent-hud"},
		{"posix_case_preserved", "darwin", "/Users/Alice/Cache/Agent-HUD", "/work", "/Users/Alice/Cache/Agent-HUD"},
		{"posix_relative_with_cwd", "linux", "rel/cache/agent-hud", "/work/dir", "/work/dir/rel/cache/agent-hud"},
		{"posix_relative_no_cwd", "linux", "rel/cache/agent-hud", "", ""},
		{"posix_utf8", "linux", "/tmp/缓存/agent-hud/", "/work", "/tmp/缓存/agent-hud"},
		{"posix_control_char", "linux", "/tmp/bad\ncache", "/work", ""},
		{"win_drive_slash_case", "windows", "C:/Users/Alice/AppData/Local/agent-hud/cache/", `C:\Work`, `c:\users\alice\appdata\local\agent-hud\cache`},
		{"win_drive_root", "windows", "D:/", `C:\Work`, `d:\`},
		{"win_drive_root_dotdot", "windows", `D:\a\..`, `C:\Work`, `d:\`},
		{"win_unc_clean", "windows", "//Server/Share/Sub/../Cache/", `C:\Work`, `\\server\share\cache`},
		{"win_unc_root", "windows", `\\Server\Share\`, `C:\Work`, `\\server\share`},
		{"win_drive_relative_foo", "windows", "C:foo", `C:\Work`, ""},
		{"win_drive_relative_bare", "windows", "C:", `C:\Work`, ""},
		{"win_rooted_no_drive", "windows", `\foo\bar`, `C:\Work`, ""},
		{"win_relative_with_cwd", "windows", "rel/cache", `C:\Work\Proj`, `c:\work\proj\rel\cache`},
		{"win_relative_no_cwd", "windows", "rel/cache", "", ""},
		{"win_control_char", "windows", "C:\\bad\x00cache", `C:\Work`, ""},
		{"empty_dir", "linux", "", "/work", ""},
	}

	for _, tc := range vectors {
		t.Run(tc.name, func(t *testing.T) {
			gotNorm := paths.NormalizeCacheDirForHash(tc.goos, tc.cacheDir, tc.cwd)
			if gotNorm != tc.wantNorm {
				t.Fatalf("NormalizeCacheDirForHash(%q, %q, %q) = %q, want %q", tc.goos, tc.cacheDir, tc.cwd, gotNorm, tc.wantNorm)
			}
			gotHash := paths.CacheDirHashFromDir(tc.goos, tc.cacheDir, tc.cwd)
			wantHash := hashOf(tc.wantNorm)
			if gotHash != wantHash {
				t.Fatalf("CacheDirHashFromDir = %q, want %q", gotHash, wantHash)
			}
		})
	}

	// Env resolution parity: empty non-nil env returns "", HOME fallback works, Windows LOCALAPPDATA works,
	// and raw trailing-space XDG_CACHE_HOME stays distinct from trimmed XDG_CACHE_HOME.
	if h := paths.CacheDirHashForOS("linux", map[string]string{}, "/work"); h != "" {
		t.Fatalf("empty env hash = %q, want empty", h)
	}
	if h := paths.CacheDirHashForOS("linux", map[string]string{"HOME": "/home/alice"}, "/work"); h != hashOf("/home/alice/.cache/agent-hud") {
		t.Fatalf("HOME fallback hash = %q", h)
	}
	if h := paths.CacheDirHashForOS("windows", map[string]string{"LOCALAPPDATA": `C:\Users\Alice\AppData\Local`}, `C:\Work`); h != hashOf(`c:\users\alice\appdata\local\agent-hud\cache`) {
		t.Fatalf("Windows LOCALAPPDATA hash = %q", h)
	}
	hPlain := paths.CacheDirHashForOS("linux", map[string]string{"XDG_CACHE_HOME": "/tmp/cache"}, "/work")
	hSpace := paths.CacheDirHashForOS("linux", map[string]string{"XDG_CACHE_HOME": "/tmp/cache "}, "/work")
	if hPlain == "" || hSpace == "" || hPlain == hSpace {
		t.Fatalf("trailing space XDG_CACHE_HOME must produce distinct CacheDirHash: plain=%q space=%q", hPlain, hSpace)
	}
}

func TestSocketControlCharRejectedAcrossAll4Entries(t *testing.T) {
	badValues := []string{
		"/tmp/a\nb.sock",
		"/tmp/a\rb.sock",
		"/tmp/a\tb.sock",
		"/tmp/a\x00b.sock",
		"/tmp/a\x7fb.sock",
		"\n/tmp/leading.sock",
		"\t",
	}
	for _, raw := range badValues {
		if _, err := paths.ValidateSocketPath(raw); !errors.Is(err, paths.ErrInvalidSocketPath) {
			t.Fatalf("ValidateSocketPath(%q) err=%v, want ErrInvalidSocketPath", raw, err)
		}
		if _, err := paths.ResolveRuntimeSocketTarget(map[string]string{"AGENT_HUD_SOCKET": raw}); !errors.Is(err, paths.ErrInvalidSocketPath) {
			t.Fatalf("ResolveRuntimeSocketTarget(AGENT_HUD_SOCKET=%q) err=%v, want ErrInvalidSocketPath", raw, err)
		}
		if _, err := paths.ResolveRuntimeSocketPath(map[string]string{"AGENT_HUD_SOCKET": raw}); !errors.Is(err, paths.ErrInvalidSocketPath) {
			t.Fatalf("ResolveRuntimeSocketPath(AGENT_HUD_SOCKET=%q) err=%v, want ErrInvalidSocketPath", raw, err)
		}
	}
}
