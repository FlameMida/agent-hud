package sync

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	pathpkg "path"
	"path/filepath"
	"strings"
)

var (
	// ErrUntrustedExecutable indicates an empty, relative, bare, non-regular, or symlink executable path.
	ErrUntrustedExecutable = errors.New("untrusted background executable path")
	// ErrExecutableDrifted indicates the captured executable identity or SHA-256 changed before exec.
	ErrExecutableDrifted = errors.New("trusted executable identity or digest drifted before exec")
)

// TrustedExecutableIdentity pins an absolute regular executable captured at startup by
// path, OS file identity (os.SameFile), and SHA-256 digest, and re-verifies before every exec.
type TrustedExecutableIdentity struct {
	absPath   string
	fileInfo  os.FileInfo
	sha256Hex string
}

// AbsPath returns the verified absolute path of the captured executable.
func (t *TrustedExecutableIdentity) AbsPath() string {
	if t == nil {
		return ""
	}
	return t.absPath
}

// SHA256 returns the captured lowercase hex SHA-256 digest.
func (t *TrustedExecutableIdentity) SHA256() string {
	if t == nil {
		return ""
	}
	return t.sha256Hex
}

// IsTestBinaryPath reports whether path points to a Go test binary (*.test or *.test.exe).
func IsTestBinaryPath(p string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if norm == "" {
		return false
	}
	base := strings.ToLower(pathpkg.Base(norm))
	return strings.HasSuffix(base, ".test") || strings.HasSuffix(base, ".test.exe")
}

// ResolveCurrentTrustedExecutable resolves the trusted executable path for background triggers.
// An explicit non-empty override is returned as-is. Otherwise exeFn (defaults to os.Executable)
// is queried, Go test binaries (*.test / *.test.exe) return "" to silently disable spawning under
// `go test`, and startup symlinks (e.g. ~/.local/bin/agent-hud on macOS) are resolved once to their
// underlying regular executable path.
func ResolveCurrentTrustedExecutable(override string, exeFn func() (string, error)) string {
	if strings.TrimSpace(override) != "" {
		return override
	}
	if exeFn == nil {
		exeFn = os.Executable
	}
	exePath, err := exeFn()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return ""
	}
	if IsTestBinaryPath(exePath) {
		return ""
	}
	clean := filepath.Clean(exePath)
	fi, err := os.Lstat(clean)
	if err != nil {
		return ""
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(clean)
		if err != nil || strings.TrimSpace(resolved) == "" {
			return ""
		}
		if IsTestBinaryPath(resolved) {
			return ""
		}
		clean = filepath.Clean(resolved)
	}
	return clean
}

// CaptureTrustedExecutable captures an absolute non-symlink regular file's identity and SHA-256 digest.
func CaptureTrustedExecutable(rawPath string) (*TrustedExecutableIdentity, error) {
	if strings.TrimSpace(rawPath) == "" || !filepath.IsAbs(rawPath) {
		return nil, fmt.Errorf("%w: must be an absolute path", ErrUntrustedExecutable)
	}
	clean := filepath.Clean(rawPath)
	fi, err := os.Lstat(clean)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUntrustedExecutable, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: must be a regular non-symlink file", ErrUntrustedExecutable)
	}
	sum, err := hashRegularFileVerified(clean, fi)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUntrustedExecutable, err)
	}
	return &TrustedExecutableIdentity{
		absPath:   clean,
		fileInfo:  fi,
		sha256Hex: sum,
	}, nil
}

// VerifyBeforeExec re-checks Lstat (non-symlink regular file), os.SameFile, and live SHA-256 before spawning.
func (t *TrustedExecutableIdentity) VerifyBeforeExec() error {
	if t == nil || t.absPath == "" || t.fileInfo == nil || t.sha256Hex == "" {
		return ErrUntrustedExecutable
	}
	fi, err := os.Lstat(t.absPath)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrExecutableDrifted, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return fmt.Errorf("%w: path is no longer a regular non-symlink file", ErrExecutableDrifted)
	}
	if !os.SameFile(t.fileInfo, fi) {
		return fmt.Errorf("%w: file identity changed", ErrExecutableDrifted)
	}
	sum, err := hashRegularFileVerified(t.absPath, fi)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrExecutableDrifted, err)
	}
	if sum != t.sha256Hex {
		return fmt.Errorf("%w: sha256 mismatch", ErrExecutableDrifted)
	}
	return nil
}

func hashRegularFileVerified(cleanPath string, expectedFI os.FileInfo) (string, error) {
	f, err := os.Open(cleanPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	statFI, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !statFI.Mode().IsRegular() || !os.SameFile(expectedFI, statFI) {
		return "", errors.New("file changed while opening")
	}
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func buildChildEnv(env map[string]string) []string {
	if len(env) > 0 {
		envList := make([]string, 0, len(env))
		for k, v := range env {
			envList = append(envList, k+"="+v)
		}
		return envList
	}
	return os.Environ()
}
