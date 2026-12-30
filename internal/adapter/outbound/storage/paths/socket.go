package paths

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path"
	"runtime"
	"strings"
)

const maxPOSIXSocketPathBytes = 96

// ErrInvalidSocketPath indicates a socket path override or candidate is empty or contains ASCII control characters.
var ErrInvalidSocketPath = errors.New("invalid socket path")

// ResolvedSocketTarget describes a validated local IPC endpoint together with whether it was
// explicitly configured and whether endpoint isolation to the current CacheDir is proven.
type ResolvedSocketTarget struct {
	Path     string
	Explicit bool
	Isolated bool
}

// ValidateSocketPath rejects ASCII control characters before trimming and rejects empty paths.
func ValidateSocketPath(raw string) (string, error) {
	if hasControlChars(raw) {
		return "", fmt.Errorf("%w: socket path contains ASCII control characters", ErrInvalidSocketPath)
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("%w: socket path is empty", ErrInvalidSocketPath)
	}
	return trimmed, nil
}

// RuntimeSocketPath returns the deterministic local IPC endpoint path for the current OS and UID,
// or "" if the configured override is invalid.
// The exact formula is mirrored byte-for-byte in adapters/pi/client.ts.
func RuntimeSocketPath(env map[string]string) string {
	target, err := ResolveRuntimeSocketTarget(env)
	if err != nil {
		return ""
	}
	return target.Path
}

// RuntimeSocketPathForOS computes the deterministic local IPC endpoint for a specific GOOS and UID,
// returning "" if the configured override is invalid.
func RuntimeSocketPathForOS(goos string, uid int, env map[string]string) string {
	cwd, _ := os.Getwd()
	target, err := ResolveRuntimeSocketTargetForOS(goos, uid, env, cwd)
	if err != nil {
		return ""
	}
	return target.Path
}

// ResolveRuntimeSocketPath resolves and validates the runtime IPC socket path for the current OS and UID.
func ResolveRuntimeSocketPath(env map[string]string) (string, error) {
	target, err := ResolveRuntimeSocketTarget(env)
	if err != nil {
		return "", err
	}
	return target.Path, nil
}

// ResolveRuntimeSocketTarget resolves and validates the runtime IPC endpoint and its isolation metadata.
func ResolveRuntimeSocketTarget(env map[string]string) (ResolvedSocketTarget, error) {
	uid := 0
	if runtime.GOOS != "windows" {
		uid = os.Getuid()
	}
	cwd, _ := os.Getwd()
	return ResolveRuntimeSocketTargetForOS(runtime.GOOS, uid, env, cwd)
}

// ResolveRuntimeSocketTargetForOS resolves and validates the runtime IPC endpoint for a specific GOOS, UID, and CWD.
func ResolveRuntimeSocketTargetForOS(goos string, uid int, env map[string]string, cwd string) (ResolvedSocketTarget, error) {
	if raw := envVal(env, "AGENT_HUD_SOCKET"); raw != "" {
		if hasControlChars(raw) {
			return ResolvedSocketTarget{}, fmt.Errorf("%w: AGENT_HUD_SOCKET contains ASCII control characters", ErrInvalidSocketPath)
		}
		if override := strings.TrimSpace(raw); override != "" {
			return ResolvedSocketTarget{
				Path:     override,
				Explicit: true,
				Isolated: isSocketPathInsideCacheDir(goos, override, CacheDirForOS(goos, env), cwd),
			}, nil
		}
	}

	return resolveDefaultSocketTargetForOS(goos, uid, env, cwd)
}

func resolveDefaultSocketTargetForOS(goos string, uid int, env map[string]string, cwd string) (ResolvedSocketTarget, error) {
	endpointCacheDir := endpointCacheDirForOS(goos, env)
	hash := sha256Hex(endpointCacheDir)
	isolated := isDefaultEndpointIsolated(goos, env, endpointCacheDir, cwd)

	if goos == "windows" {
		return ResolvedSocketTarget{
			Path:     `\\.\pipe\agent-hud-` + hash[:12],
			Explicit: false,
			Isolated: isolated,
		}, nil
	}

	rawRT := envVal(env, "XDG_RUNTIME_DIR")
	if rawRT != "" && hasControlChars(rawRT) {
		return ResolvedSocketTarget{}, fmt.Errorf("%w: XDG_RUNTIME_DIR contains ASCII control characters", ErrInvalidSocketPath)
	}

	var candidate string
	if rt := strings.TrimSpace(rawRT); rt != "" {
		// Scheme B: isolate per-CacheDir socket under short XDG_RUNTIME_DIR.
		candidate = trimTrailingPOSIXSlash(rt) + "/agent-hud/d-" + hash[:12] + ".sock"
	} else {
		candidate = trimTrailingPOSIXSlash(endpointCacheDir) + "/daemon.sock"
	}

	if len(candidate) < maxPOSIXSocketPathBytes {
		if hasControlChars(candidate) {
			return ResolvedSocketTarget{}, fmt.Errorf("%w: resolved socket path contains ASCII control characters", ErrInvalidSocketPath)
		}
		return ResolvedSocketTarget{
			Path:     candidate,
			Explicit: false,
			Isolated: isolated,
		}, nil
	}
	return ResolvedSocketTarget{
		Path:     fmt.Sprintf("/tmp/ahud-%d/d-%s.sock", uid, hash[:8]),
		Explicit: false,
		Isolated: isolated,
	}, nil
}

// CacheDirForOS returns the actual runtime cache directory for goos without trimming trailing spaces
// on XDG_CACHE_HOME/LOCALAPPDATA/HOME, falling back to OS home only when env == nil.
func CacheDirForOS(goos string, env map[string]string) string {
	if xdg := envVal(env, "XDG_CACHE_HOME"); xdg != "" {
		if goos == "windows" {
			return joinWinRaw(xdg, "agent-hud")
		}
		return path.Join(xdg, "agent-hud")
	}
	if goos == "windows" {
		if local := envVal(env, "LOCALAPPDATA"); local != "" {
			return joinWinRaw(local, "agent-hud", "cache")
		}
		if h := HomeDir(env); h != "" {
			return joinWinRaw(h, ".cache", "agent-hud")
		}
		return ""
	}
	if h := HomeDir(env); h != "" {
		return path.Join(h, ".cache", "agent-hud")
	}
	return ""
}

// NormalizeCacheDirForHash normalizes cacheDir for cross-language CacheDirHash calculation.
// Returns "" if cacheDir is empty, contains ASCII control characters, is a Windows drive-relative
// path (e.g. "C:foo" or "\foo"), or is relative with an empty/invalid cwd.
func NormalizeCacheDirForHash(goos, cacheDir, cwd string) string {
	if cacheDir == "" || hasControlChars(cacheDir) {
		return ""
	}
	if goos == "windows" {
		return normalizeWinPathForHash(cacheDir, cwd)
	}
	full := cacheDir
	if !strings.HasPrefix(full, "/") {
		if cwd == "" || hasControlChars(cwd) || !strings.HasPrefix(cwd, "/") {
			return ""
		}
		full = cwd + "/" + full
	}
	return path.Clean(full)
}

// CacheDirHashFromDir returns the 64-char lowercase hex SHA-256 of NormalizeCacheDirForHash,
// or "" if cacheDir cannot be safely normalized.
func CacheDirHashFromDir(goos, cacheDir, cwd string) string {
	norm := NormalizeCacheDirForHash(goos, cacheDir, cwd)
	if norm == "" {
		return ""
	}
	return sha256Hex(norm)
}

// CacheDirHashForOS computes the handshake CacheDirHash from env for the given goos and cwd.
func CacheDirHashForOS(goos string, env map[string]string, cwd string) string {
	return CacheDirHashFromDir(goos, CacheDirForOS(goos, env), cwd)
}

// IsCacheIsolatedSocketPath reports whether sockPath is proven isolated to the actual CacheDir
// resolved from env (either matching an isolated default endpoint or residing inside CacheDir).
func IsCacheIsolatedSocketPath(goos, sockPath string, env map[string]string, cwd string) bool {
	validSock, err := ValidateSocketPath(sockPath)
	if err != nil {
		return false
	}
	uid := 0
	if goos != "windows" {
		uid = os.Getuid()
	}
	if defTarget, dErr := resolveDefaultSocketTargetForOS(goos, uid, env, cwd); dErr == nil {
		if sameSocketPathForOS(goos, validSock, defTarget.Path, cwd) {
			return defTarget.Isolated
		}
	}
	return isSocketPathInsideCacheDir(goos, validSock, CacheDirForOS(goos, env), cwd)
}

// IsSocketPathInsideCacheDir reports whether sockPath's parent directory resides inside cacheDir
// (used when callers only hold an explicit socketPath and cacheDir without full env).
func IsSocketPathInsideCacheDir(goos, sockPath, cacheDir, cwd string) bool {
	return isSocketPathInsideCacheDir(goos, sockPath, cacheDir, cwd)
}

func isDefaultEndpointIsolated(goos string, env map[string]string, endpointCacheDir, cwd string) bool {
	actualCache := CacheDirForOS(goos, env)
	if !isAbsForOS(goos, actualCache) || !isAbsForOS(goos, endpointCacheDir) {
		return false
	}
	normActual := NormalizeCacheDirForHash(goos, actualCache, cwd)
	normEndpoint := NormalizeCacheDirForHash(goos, endpointCacheDir, cwd)
	return normActual != "" && normActual == normEndpoint
}

func isSocketPathInsideCacheDir(goos, sockPath, cacheDir, cwd string) bool {
	if sockPath == "" || cacheDir == "" || hasControlChars(sockPath) || hasControlChars(cacheDir) {
		return false
	}
	if goos == "windows" {
		slashWin := strings.ReplaceAll(sockPath, "/", `\`)
		if strings.HasPrefix(asciiLower(slashWin), `\\.\pipe\`) {
			return false
		}
	}
	if !isAbsForOS(goos, sockPath) || !isAbsForOS(goos, cacheDir) {
		return false
	}
	normCache := NormalizeCacheDirForHash(goos, cacheDir, cwd)
	normSock := NormalizeCacheDirForHash(goos, sockPath, cwd)
	if normCache == "" || normSock == "" {
		return false
	}
	if goos == "windows" {
		lastSlash := strings.LastIndexByte(normSock, '\\')
		if lastSlash < 2 {
			return false
		}
		if strings.HasPrefix(normSock, `\\`) {
			// Must have at least \\server\share\file (3rd backslash after \\).
			if strings.Count(normSock[2:], `\`) < 2 {
				return false
			}
			parent := normSock[:lastSlash]
			return parent == normCache || strings.HasPrefix(parent, normCache+`\`)
		}
		parent := normSock[:lastSlash]
		if len(parent) == 2 && parent[1] == ':' {
			parent += `\`
		}
		if strings.HasSuffix(normCache, `\`) {
			return parent == normCache || strings.HasPrefix(parent, normCache)
		}
		return parent == normCache || strings.HasPrefix(parent, normCache+`\`)
	}
	if normCache == "/" {
		return false
	}
	parent := path.Dir(normSock)
	return parent == normCache || strings.HasPrefix(parent, normCache+"/")
}

func sameSocketPathForOS(goos, a, b, cwd string) bool {
	if goos == "windows" {
		sa := asciiLower(strings.ReplaceAll(strings.TrimSpace(a), "/", `\`))
		sb := asciiLower(strings.ReplaceAll(strings.TrimSpace(b), "/", `\`))
		if strings.HasPrefix(sa, `\\.\pipe\`) || strings.HasPrefix(sb, `\\.\pipe\`) {
			return sa == sb
		}
		na := NormalizeCacheDirForHash(goos, a, cwd)
		nb := NormalizeCacheDirForHash(goos, b, cwd)
		if na != "" && nb != "" {
			return na == nb
		}
		return sa == sb
	}
	if strings.HasPrefix(a, "/") && strings.HasPrefix(b, "/") {
		return path.Clean(a) == path.Clean(b)
	}
	return a == b
}

func isAbsForOS(goos, p string) bool {
	if p == "" || hasControlChars(p) {
		return false
	}
	if goos == "windows" {
		return isWindowsAbsPath(p)
	}
	return strings.HasPrefix(p, "/")
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z')
}

func asciiLower(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

func normalizeWinPathForHash(raw, cwd string) string {
	p := strings.ReplaceAll(raw, "/", `\`)
	// Reject drive-relative ("C:" or "C:foo") and rooted-without-drive ("\foo").
	if len(p) >= 2 && isASCIIAlpha(p[0]) && p[1] == ':' && (len(p) == 2 || p[2] != '\\') {
		return ""
	}
	if strings.HasPrefix(p, `\`) && !strings.HasPrefix(p, `\\`) {
		return ""
	}
	if isWindowsAbsPath(p) {
		return normalizeWinAbs(p)
	}
	// Relative Windows path: requires valid absolute Windows cwd.
	if cwd == "" || hasControlChars(cwd) {
		return ""
	}
	cwdWin := strings.ReplaceAll(cwd, "/", `\`)
	if !isWindowsAbsPath(cwdWin) {
		return ""
	}
	normCwd := normalizeWinAbs(cwdWin)
	if normCwd == "" {
		return ""
	}
	if strings.HasSuffix(normCwd, `\`) {
		return normalizeWinAbs(normCwd + p)
	}
	return normalizeWinAbs(normCwd + `\` + p)
}

func normalizeWinAbs(p string) string {
	// Drive-absolute: X:\...
	if len(p) >= 3 && isASCIIAlpha(p[0]) && p[1] == ':' && p[2] == '\\' {
		prefix := asciiLower(p[:2]) + `\`
		segs := cleanWinSegments(strings.Split(p[3:], `\`))
		if len(segs) == 0 {
			return prefix
		}
		return prefix + asciiLower(strings.Join(segs, `\`))
	}
	// UNC: \\server\share[\...]
	if strings.HasPrefix(p, `\\`) {
		rest := p[2:]
		if rest == "" || rest[0] == '\\' {
			return ""
		}
		parts := strings.Split(rest, `\`)
		if len(parts) < 2 || !isValidUNCSegment(parts[0]) || !isValidUNCSegment(parts[1]) {
			return ""
		}
		prefix := `\\` + asciiLower(parts[0]) + `\` + asciiLower(parts[1])
		segs := cleanWinSegments(parts[2:])
		if len(segs) == 0 {
			return prefix
		}
		return prefix + `\` + asciiLower(strings.Join(segs, `\`))
	}
	return ""
}

func cleanWinSegments(raw []string) []string {
	out := make([]string, 0, len(raw))
	for _, seg := range raw {
		if seg == "" || seg == "." {
			continue
		}
		if seg == ".." {
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
			continue
		}
		out = append(out, seg)
	}
	return out
}

func joinWinRaw(base string, subs ...string) string {
	b := strings.ReplaceAll(base, "/", `\`)
	for _, sub := range subs {
		if sub == "" {
			continue
		}
		if strings.HasSuffix(b, `\`) {
			b += sub
		} else {
			b += `\` + sub
		}
	}
	return b
}

func endpointCacheDirForOS(goos string, env map[string]string) string {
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
