package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

const (
	piPackageDirName  = "pi-package"
	piManifestFile    = ".manifest.json"
	piExtractLockAge  = 10 * time.Second
	piExtractLockWait = 2 * time.Second
)

type piPackageManifest struct {
	BinaryVersion string            `json:"binaryVersion"`
	Files         map[string]string `json:"files"`
}

// EnsureEmbeddedPiPackage verifies or stages-and-swaps the embedded offline Pi extension package
// into <dataDir>/pi-package/ under an exclusive file lock. Returns updated=false with zero disk
// writes when the existing installation matches binaryVersion and every embedded file's SHA-256.
func EnsureEmbeddedPiPackage(dataDir string, fsys fs.FS, version string) (pkgDir string, updated bool, err error) {
	dataDir = strings.TrimSpace(dataDir)
	if dataDir == "" {
		return "", false, fmt.Errorf("cannot extract embedded Pi package: empty data directory")
	}
	if fsys == nil {
		return "", false, fmt.Errorf("cannot extract embedded Pi package: no embedded package FS configured")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", false, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}

	pkgDir = filepath.Join(dataDir, piPackageDirName)
	prevDir := filepath.Join(dataDir, piPackageDirName+".prev")
	lockPath := filepath.Join(dataDir, piPackageDirName+".lock")

	unlock, err := paths.AcquireFileLock(lockPath, piExtractLockAge, piExtractLockWait)
	if err != nil {
		return "", false, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	defer unlock()

	// Recover from an interrupted swap where pi-package was moved to pi-package.prev.
	if _, statErr := os.Stat(pkgDir); errors.Is(statErr, os.ErrNotExist) {
		if _, prevErr := os.Stat(prevDir); prevErr == nil {
			if rErr := os.Rename(prevDir, pkgDir); rErr != nil {
				return "", false, fmt.Errorf("recover pi-package from %s: %w", prevDir, rErr)
			}
		}
	}

	expectedFiles, expectedDigests, err := collectEmbeddedPiFiles(fsys)
	if err != nil {
		return "", false, err
	}
	if len(expectedDigests) == 0 {
		return "", false, fmt.Errorf("embedded Pi package FS is empty")
	}

	// Fast path: intact directory with matching version and per-file SHA-256 digests -> zero writes.
	if verifyPiPackageDir(pkgDir, version, expectedDigests) {
		_ = os.RemoveAll(prevDir)
		return pkgDir, false, nil
	}

	// Stage into sibling temporary directory.
	stageDir, err := os.MkdirTemp(dataDir, piPackageDirName+".stage-*")
	if err != nil {
		return "", false, fmt.Errorf("create stage dir: %w", err)
	}
	stageCleanup := true
	defer func() {
		if stageCleanup {
			_ = os.RemoveAll(stageDir)
		}
	}()

	relPaths := make([]string, 0, len(expectedFiles))
	for rel := range expectedFiles {
		relPaths = append(relPaths, rel)
	}
	sort.Strings(relPaths)

	for _, rel := range relPaths {
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return "", false, fmt.Errorf("mkdir for %s: %w", rel, err)
		}
		if err := os.WriteFile(dst, expectedFiles[rel], 0o644); err != nil {
			return "", false, fmt.Errorf("write staged %s: %w", rel, err)
		}
	}

	manifestBytes, err := json.MarshalIndent(piPackageManifest{
		BinaryVersion: version,
		Files:         expectedDigests,
	}, "", "  ")
	if err != nil {
		return "", false, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := os.WriteFile(filepath.Join(stageDir, piManifestFile), manifestBytes, 0o600); err != nil {
		return "", false, fmt.Errorf("write staged manifest: %w", err)
	}

	if !verifyPiPackageDir(stageDir, version, expectedDigests) {
		return "", false, fmt.Errorf("staged Pi package failed SHA-256 verification")
	}

	// Swap safely via pi-package.prev so an in-use directory failure leaves the previous install intact.
	_ = os.RemoveAll(prevDir)
	hadExisting := false
	if _, statErr := os.Stat(pkgDir); statErr == nil {
		if err := os.Rename(pkgDir, prevDir); err != nil {
			return "", false, fmt.Errorf("backup existing pi-package before swap: %w", err)
		}
		hadExisting = true
	}

	if err := os.Rename(stageDir, pkgDir); err != nil {
		if hadExisting {
			_ = os.Rename(prevDir, pkgDir)
		}
		return "", false, fmt.Errorf("activate staged pi-package: %w", err)
	}
	stageCleanup = false
	_ = os.RemoveAll(prevDir)
	return pkgDir, true, nil
}

// VerifyEmbeddedPiPackage performs a read-only check verifying pkgDir matches the embedded FS
// manifest version and every embedded file's SHA-256 digest.
func VerifyEmbeddedPiPackage(pkgDir string, fsys fs.FS, version string) bool {
	if strings.TrimSpace(pkgDir) == "" || fsys == nil {
		return false
	}
	_, expectedDigests, err := collectEmbeddedPiFiles(fsys)
	if err != nil || len(expectedDigests) == 0 {
		return false
	}
	return verifyPiPackageDir(pkgDir, version, expectedDigests)
}

func collectEmbeddedPiFiles(fsys fs.FS) (map[string][]byte, map[string]string, error) {
	files := make(map[string][]byte)
	digests := make(map[string]string)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		clean := filepath.ToSlash(filepath.Clean(p))
		if clean == "." || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
			return fmt.Errorf("unsafe embedded path %q", p)
		}
		data, rErr := fs.ReadFile(fsys, p)
		if rErr != nil {
			return fmt.Errorf("read embedded %s: %w", p, rErr)
		}
		sum := sha256.Sum256(data)
		files[clean] = data
		digests[clean] = hex.EncodeToString(sum[:])
		return nil
	})
	return files, digests, err
}

func verifyPiPackageDir(pkgDir, version string, expectedDigests map[string]string) bool {
	rawManifest, err := os.ReadFile(filepath.Join(pkgDir, piManifestFile))
	if err != nil {
		return false
	}
	var m piPackageManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return false
	}
	if m.BinaryVersion != version || len(m.Files) != len(expectedDigests) {
		return false
	}
	for rel, wantSum := range expectedDigests {
		if m.Files[rel] != wantSum {
			return false
		}
		diskData, rErr := os.ReadFile(filepath.Join(pkgDir, filepath.FromSlash(rel)))
		if rErr != nil {
			return false
		}
		gotSum := sha256.Sum256(diskData)
		if hex.EncodeToString(gotSum[:]) != wantSum {
			return false
		}
	}
	return true
}
