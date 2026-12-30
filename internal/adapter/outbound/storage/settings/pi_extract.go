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
	"runtime"
	"sort"
	"strings"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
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
// into <dataDir>/pi-package/ under lifecycle-data.flock (LOCK_SH) and an exclusive file lock.
// Returns updated=false with zero disk writes when the existing installation matches binaryVersion
// and every embedded file's SHA-256. Any unlisted user files inside pi-package/ are preserved via
// manifest-owned leaf cleanup instead of recursive os.RemoveAll.
func EnsureEmbeddedPiPackage(dataDir string, fsys fs.FS, version string) (pkgDir string, updated bool, err error) {
	if strings.TrimSpace(dataDir) == "" {
		return "", false, fmt.Errorf("cannot extract embedded Pi package: empty data directory")
	}
	if fsys == nil {
		return "", false, fmt.Errorf("cannot extract embedded Pi package: no embedded package FS configured")
	}

	dataLockPath := filepath.Join(dataDir, "lifecycle-data.flock")
	unlockData, acquired, lockErr := paths.TryAcquireSharedLock(dataLockPath)
	if lockErr != nil {
		return "", false, fmt.Errorf("acquire data lifecycle lock %s: %w", dataLockPath, lockErr)
	}
	if !acquired {
		return "", false, port.ErrUninstallInProgress
	}
	defer unlockData()

	return ensureEmbeddedPiPackageLocked(dataDir, fsys, version)
}

// ensureEmbeddedPiPackageLocked assumes caller already holds L1a (lifecycle-data.flock LOCK_SH).
func ensureEmbeddedPiPackageLocked(dataDir string, fsys fs.FS, version string) (pkgDir string, updated bool, err error) {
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
		cleanupPrevPiPackageDir(prevDir, pkgDir, expectedDigests)
		return pkgDir, false, nil
	}

	// Stage into sibling temporary directory.
	stageDir, err := os.MkdirTemp(dataDir, piPackageDirName+".stage-*")
	if err != nil {
		return "", false, fmt.Errorf("create stage dir: %w", err)
	}
	stageCleanup := true
	manifestWritten := false
	var writtenStageFiles []string
	defer func() {
		if !stageCleanup {
			return
		}
		if manifestWritten {
			_, _, _ = paths.CleanManifestOwnedDir(stageDir)
			return
		}
		removeTrackedStageFiles(stageDir, writtenStageFiles)
	}()

	relPaths := make([]string, 0, len(expectedFiles))
	for rel := range expectedFiles {
		relPaths = append(relPaths, rel)
	}
	sort.Strings(relPaths)

	for _, rel := range relPaths {
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return "", false, fmt.Errorf("mkdir for %s: %w", rel, err)
		}
		if err := os.WriteFile(dst, expectedFiles[rel], 0o600); err != nil {
			return "", false, fmt.Errorf("write staged %s: %w", rel, err)
		}
		writtenStageFiles = append(writtenStageFiles, rel)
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
	manifestWritten = true

	if !verifyPiPackageDir(stageDir, version, expectedDigests) {
		return "", false, fmt.Errorf("staged Pi package failed SHA-256 verification")
	}

	// Clean any leftover pi-package.prev without deleting unlisted user files.
	cleanupPrevPiPackageDir(prevDir, "", expectedDigests)
	swapPrevDir := prevDir
	if _, prevErr := os.Lstat(prevDir); prevErr == nil {
		// Leftover preserved user files remain in prevDir; choose a fresh backup dir for this swap.
		swapPrevDir = filepath.Join(dataDir, fmt.Sprintf("%s.prev-%d", piPackageDirName, time.Now().UnixNano()))
	}

	hadExisting := false
	if _, statErr := os.Stat(pkgDir); statErr == nil {
		if err := os.Rename(pkgDir, swapPrevDir); err != nil {
			return "", false, fmt.Errorf("backup existing pi-package before swap: %w", err)
		}
		hadExisting = true
	}

	if err := os.Rename(stageDir, pkgDir); err != nil {
		if hadExisting {
			_ = os.Rename(swapPrevDir, pkgDir)
		}
		return "", false, fmt.Errorf("activate staged pi-package: %w", err)
	}
	stageCleanup = false
	if hadExisting {
		cleanupPrevPiPackageDir(swapPrevDir, pkgDir, expectedDigests)
	}
	return pkgDir, true, nil
}

// cleanupPrevPiPackageDir removes only manifest-verified leaves from prevDir via the shared
// CleanManifestOwnedDir helper. For superseded embedded package assets that were just replaced
// during repair (e.g. a corrupted embedded file listed in expectedDigests), it removes those
// non-symlink regular leaves while relocating any non-colliding unlisted user files into activePkgDir.
func cleanupPrevPiPackageDir(prevDir, activePkgDir string, expectedDigests map[string]string) {
	_, preserved, _ := paths.CleanManifestOwnedDir(prevDir)
	if len(preserved) == 0 {
		return
	}
	root, openErr := paths.OpenPinnedRoot(prevDir)
	if openErr != nil {
		return
	}
	for _, src := range preserved {
		rel, err := filepath.Rel(prevDir, src)
		if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
			continue
		}
		slashRel := filepath.ToSlash(rel)
		fi, err := root.Lstat(slashRel)
		if err != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		if slashRel == piManifestFile {
			continue
		}
		if activePkgDir != "" {
			if _, isEmbedded := expectedDigests[slashRel]; isEmbedded && paths.IsSafeManifestRelPath(slashRel) {
				_ = root.Remove(slashRel)
				continue
			}
			dst := filepath.Join(activePkgDir, rel)
			if _, err := os.Lstat(dst); err == nil {
				continue
			}
			if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
				continue
			}
			_ = os.Rename(src, dst)
		}
	}
	// Remove .manifest.json only if no other embedded file listed in it remains.
	if mfi, err := root.Lstat(piManifestFile); err == nil && mfi.Mode()&os.ModeSymlink == 0 && mfi.Mode().IsRegular() && activePkgDir != "" {
		hasRemainingEmbedded := false
		for rel := range expectedDigests {
			if _, sErr := root.Lstat(rel); sErr == nil {
				hasRemainingEmbedded = true
				break
			}
		}
		if !hasRemainingEmbedded {
			_ = root.Remove(piManifestFile)
		}
	}
	_ = root.Close()
	removeEmptyTree(prevDir)
}

func removeTrackedStageFiles(stageDir string, relFiles []string) {
	for _, rel := range relFiles {
		_ = os.Remove(filepath.Join(stageDir, filepath.FromSlash(rel)))
	}
	removeEmptyTree(stageDir)
}

func removeEmptyTree(dir string) {
	var dirs []string
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	sort.Slice(dirs, func(i, j int) bool {
		return len(dirs[i]) > len(dirs[j])
	})
	for _, d := range dirs {
		if entries, err := os.ReadDir(d); err == nil && len(entries) == 0 {
			_ = os.Remove(d)
		}
	}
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

// EnsureManagedPiPackageForUpdate refreshes an ALREADY-INSTALLED managed Pi package under
// L1a (SH) -> L1b (SH) -> bin/agent-hud-publish.flock -> pi-package.lock with stable binary
// identity verification and strict no-downgrade protection.
func (s *JSONSettingsStore) EnsureManagedPiPackageForUpdate(expected port.ExpectedBinaryIdentity) (port.PostApplyAction, error) {
	act := port.PostApplyAction{ID: "pi.package"}
	dd := paths.DataDir(s.env)
	if strings.TrimSpace(dd) == "" {
		act.Status = "skipped"
		act.Message = "data_dir_empty"
		return act, nil
	}
	binDir := filepath.Join(dd, "bin")

	// Strict lock order: L1a SH -> L1b SH -> publish.flock EX -> pi-package.lock.
	unlockData, acqData, err := paths.TryAcquireSharedLock(filepath.Join(dd, "lifecycle-data.flock"))
	if err != nil {
		act.Status = "failed"
		act.Message = err.Error()
		return act, err
	}
	if !acqData {
		act.Status = "failed"
		act.Message = port.ErrUninstallInProgress.Error()
		return act, port.ErrUninstallInProgress
	}
	defer unlockData()

	unlockBin, acqBin, err := paths.TryAcquireSharedLock(filepath.Join(binDir, "lifecycle-binary.flock"))
	if err != nil {
		act.Status = "failed"
		act.Message = err.Error()
		return act, err
	}
	if !acqBin {
		act.Status = "failed"
		act.Message = port.ErrUninstallInProgress.Error()
		return act, port.ErrUninstallInProgress
	}
	defer unlockBin()

	unlockPub, pubErr := paths.AcquirePublishLock(binDir, 2*time.Second)
	if pubErr != nil {
		act.Status = "failed"
		act.Message = pubErr.Error()
		return act, pubErr
	}
	defer unlockPub()

	match, vErr := paths.VerifyStableBinaryIdentityLocked(binDir, runtime.GOOS, expected.SHA256)
	if vErr != nil {
		act.Status = "failed"
		act.Message = vErr.Error()
		return act, vErr
	}
	if !match {
		act.Status = "skipped"
		act.Message = "superseded"
		return act, nil
	}

	if _, _, wsErr := s.readWireStateReadOnly("pi"); wsErr != nil {
		msg := "corrupt_wire_state: " + wsErr.Error()
		act.Status = "failed"
		act.Message = msg
		return act, errors.New(msg)
	}

	pkgDir := filepath.Join(dd, piPackageDirName)
	prevDir := filepath.Join(dd, piPackageDirName+".prev")
	_, pkgStatErr := os.Lstat(pkgDir)
	_, prevStatErr := os.Lstat(prevDir)
	if errors.Is(pkgStatErr, os.ErrNotExist) && errors.Is(prevStatErr, os.ErrNotExist) {
		act.Status = "skipped"
		act.Message = "not_installed"
		return act, nil
	}
	act.Target = pkgDir

	// Never downgrade an already-newer managed pi-package manifest!
	if rawM, rErr := os.ReadFile(filepath.Join(pkgDir, piManifestFile)); rErr == nil {
		var m piPackageManifest
		if json.Unmarshal(rawM, &m) == nil && strings.TrimSpace(m.BinaryVersion) != "" && strings.TrimSpace(expected.Version) != "" {
			if cmp, ok := semver.Compare(m.BinaryVersion, expected.Version); ok && cmp > 0 {
				act.Status = "skipped"
				act.Message = "newer_version_preserved"
				return act, nil
			}
		}
	}

	fsys := s.piPackageFS
	if fsys == nil {
		fsys = agenthud.PiPackageFS
	}
	ver := expected.Version
	if strings.TrimSpace(ver) == "" {
		ver = s.binaryVersion
	}
	_, updated, err := ensureEmbeddedPiPackageLocked(dd, fsys, ver)
	if err != nil {
		act.Status = "failed"
		act.Message = err.Error()
		return act, err
	}
	if updated {
		act.Status = "fixed"
		act.Message = "updated"
	} else {
		act.Status = "skipped"
		act.Message = "up_to_date"
	}
	return act, nil
}
