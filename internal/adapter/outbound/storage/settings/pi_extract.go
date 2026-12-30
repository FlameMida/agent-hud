package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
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

var (
	errPiPackageNotInstalled = errors.New("pi-package not installed")

	// piSwapRenameMu guards piSwapRenameHook for race-safe fault injection in tests.
	piSwapRenameMu   sync.RWMutex
	piSwapRenameHook = os.Rename
)

func getPiSwapRenameHook() func(oldpath, newpath string) error {
	piSwapRenameMu.RLock()
	fn := piSwapRenameHook
	piSwapRenameMu.RUnlock()
	if fn == nil {
		return os.Rename
	}
	return fn
}

func setPiSwapRenameHook(fn func(oldpath, newpath string) error) (restore func()) {
	piSwapRenameMu.Lock()
	prev := piSwapRenameHook
	piSwapRenameHook = fn
	piSwapRenameMu.Unlock()
	return func() {
		piSwapRenameMu.Lock()
		piSwapRenameHook = prev
		piSwapRenameMu.Unlock()
	}
}

type piPackageManifest struct {
	BinaryVersion string            `json:"binaryVersion"`
	Files         map[string]string `json:"files"`
}

func piAssetMaxBytes(rel string) int64 {
	if path.Base(rel) == "SKILL.md" {
		return paths.MaxStateFileBytes
	}
	return paths.MaxConfigFileBytes
}

// scanPiPackagePrevCandidates discovers all pi-package.prev and pi-package.prev-* siblings in dataDir.
func scanPiPackagePrevCandidates(dataDir string) ([]string, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	exactPrev := piPackageDirName + ".prev"
	prefixPrev := piPackageDirName + ".prev-"
	var cands []string
	for _, e := range entries {
		name := e.Name()
		if name == exactPrev || strings.HasPrefix(name, prefixPrev) {
			cands = append(cands, filepath.Join(dataDir, name))
		}
	}
	sort.Strings(cands)
	return cands, nil
}

// verifyManagedPiPackageSelfConsistent verifies via an identity-pinned os.Root that pkgDir
// contains a valid bounded .manifest.json (<= 1 MiB) and that every listed file exists as a
// non-symlink regular file within its capacity cap and matches its manifest SHA-256 digest.
func verifyManagedPiPackageSelfConsistent(pkgDir string) (piPackageManifest, error) {
	root, err := paths.OpenPinnedRoot(pkgDir)
	if err != nil {
		return piPackageManifest{}, fmt.Errorf("open candidate %s: %w", pkgDir, err)
	}
	defer func() { _ = root.Close() }()

	rawManifest, err := paths.ReadBoundedRegularFileInRoot(root, piManifestFile, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		return piPackageManifest{}, fmt.Errorf("read %s in %s: %w", piManifestFile, pkgDir, err)
	}
	var m piPackageManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return piPackageManifest{}, fmt.Errorf("parse %s in %s: %w", piManifestFile, pkgDir, err)
	}
	if strings.TrimSpace(m.BinaryVersion) == "" || len(m.Files) == 0 {
		return piPackageManifest{}, fmt.Errorf("invalid manifest in %s: missing binaryVersion or files", pkgDir)
	}
	if _, hasPkg := m.Files["package.json"]; !hasPkg {
		return piPackageManifest{}, fmt.Errorf("invalid manifest in %s: missing package.json entry", pkgDir)
	}

	rels := make([]string, 0, len(m.Files))
	for rel := range m.Files {
		rels = append(rels, rel)
	}
	sort.Strings(rels)
	for _, rel := range rels {
		wantSHA := strings.ToLower(strings.TrimSpace(m.Files[rel]))
		if !paths.IsSafeManifestRelPath(rel) || len(wantSHA) != 64 {
			return piPackageManifest{}, fmt.Errorf("invalid manifest entry %q in %s", rel, pkgDir)
		}
		data, rErr := paths.ReadBoundedRegularFileInRoot(root, rel, paths.BoundedReadOptions{
			MaxBytes:       piAssetMaxBytes(rel),
			StrictSnapshot: true,
			RejectSymlink:  true,
		})
		if rErr != nil {
			return piPackageManifest{}, fmt.Errorf("verify %s in %s: %w", rel, pkgDir, rErr)
		}
		sum := sha256.Sum256(data)
		if hex.EncodeToString(sum[:]) != wantSHA {
			return piPackageManifest{}, fmt.Errorf("digest mismatch for %s in %s", rel, pkgDir)
		}
	}
	return m, nil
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

	pkgDir, updated, _, err = ensureEmbeddedPiPackageLocked(dataDir, fsys, version, false)
	return pkgDir, updated, err
}

// ensureEmbeddedPiPackageLocked executes the 7-state recovery, optional in-lock anti-downgrade
// version arbitration, full verification, and stage-and-swap inside one pi-package.lock critical section.
// Precondition: caller already holds L1a (lifecycle-data.flock LOCK_SH).
func ensureEmbeddedPiPackageLocked(dataDir string, fsys fs.FS, version string, preserveNewer bool) (pkgDir string, updated bool, preservedNewer bool, err error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", false, false, fmt.Errorf("create data dir %s: %w", dataDir, err)
	}

	pkgDir = filepath.Join(dataDir, piPackageDirName)
	prevDir := filepath.Join(dataDir, piPackageDirName+".prev")
	lockPath := filepath.Join(dataDir, piPackageDirName+".lock")

	unlock, err := paths.AcquireFileLock(lockPath, piExtractLockAge, piExtractLockWait)
	if err != nil {
		return "", false, false, fmt.Errorf("lock %s: %w", lockPath, err)
	}
	defer unlock()

	expectedFiles, expectedDigests, err := collectEmbeddedPiFiles(fsys)
	if err != nil {
		return "", false, false, err
	}
	if len(expectedDigests) == 0 {
		return "", false, false, fmt.Errorf("embedded Pi package FS is empty")
	}

	// Inspect active directory; recover only when missing via shared .prev* candidate scan.
	pkgInfo, pkgStatErr := os.Lstat(pkgDir)
	if pkgStatErr != nil {
		if !errors.Is(pkgStatErr, os.ErrNotExist) {
			return "", false, false, fmt.Errorf("stat %s: %w", pkgDir, pkgStatErr)
		}
		cands, scanErr := scanPiPackagePrevCandidates(dataDir)
		if scanErr != nil {
			return "", false, false, fmt.Errorf("scan pi-package previous candidates: %w", scanErr)
		}
		if len(cands) == 0 && preserveNewer {
			// Update-only path (EnsureManagedPiPackageForUpdate): never fresh-install when absent inside pi-package.lock.
			return "", false, false, errPiPackageNotInstalled
		}
		if len(cands) >= 2 {
			// State 6: ambiguous multi-candidate recovery -> preserve all and require manual intervention.
			return "", false, false, fmt.Errorf("ambiguous pi-package recovery: %s is missing and multiple backup candidates exist (%s); inspect and restore or remove stale candidates manually", pkgDir, strings.Join(cands, ", "))
		}
		if len(cands) == 1 {
			// States 3, 4, 5: verify single candidate self-consistency before restoring.
			if _, vErr := verifyManagedPiPackageSelfConsistent(cands[0]); vErr != nil {
				return "", false, false, fmt.Errorf("cannot recover pi-package from %s (%w); preserving candidate untouched — inspect or remove it manually", cands[0], vErr)
			}
			if rErr := getPiSwapRenameHook()(cands[0], pkgDir); rErr != nil {
				return "", false, false, fmt.Errorf("recover pi-package from %s: %w", cands[0], rErr)
			}
		}
	} else if pkgInfo.Mode()&os.ModeSymlink != 0 || !pkgInfo.IsDir() {
		return "", false, false, fmt.Errorf("refusing to manage non-directory or symlink %s", pkgDir)
	}

	// Re-read actual active manifest version inside pi-package.lock for anti-downgrade arbitration (States 2 & 4).
	if preserveNewer {
		if activeRoot, openErr := paths.OpenPinnedRoot(pkgDir); openErr == nil {
			rawM, rErr := paths.ReadBoundedRegularFileInRoot(activeRoot, piManifestFile, paths.BoundedReadOptions{
				MaxBytes:       paths.MaxStateFileBytes,
				StrictSnapshot: true,
				RejectSymlink:  true,
			})
			_ = activeRoot.Close()
			if rErr != nil && !errors.Is(rErr, os.ErrNotExist) {
				return "", false, false, fmt.Errorf("read active pi-package manifest: %w", rErr)
			}
			if rErr == nil {
				var m piPackageManifest
				if json.Unmarshal(rawM, &m) == nil && strings.TrimSpace(m.BinaryVersion) != "" && strings.TrimSpace(version) != "" {
					if cmp, ok := semver.Compare(m.BinaryVersion, version); ok && cmp > 0 {
						return pkgDir, false, true, nil
					}
				}
			}
		} else if !errors.Is(openErr, os.ErrNotExist) {
			return "", false, false, fmt.Errorf("open active pi-package %s: %w", pkgDir, openErr)
		}
	}

	// State 1 & State 3 (exact match fast path): ignore unrelated leftover .prev* without false multi-candidate block.
	matched, vErr := verifyPiPackageDirStrict(pkgDir, version, expectedDigests)
	if vErr != nil {
		return "", false, false, vErr
	}
	if matched {
		return pkgDir, false, false, nil
	}

	// Stage into sibling temporary directory.
	stageDir, err := os.MkdirTemp(dataDir, piPackageDirName+".stage-*")
	if err != nil {
		return "", false, false, fmt.Errorf("create stage dir: %w", err)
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
		data := expectedFiles[rel]
		if err := checkMaxWriteBytes("staged pi-package/"+rel, data, piAssetMaxBytes(rel)); err != nil {
			return "", false, false, err
		}
		dst := filepath.Join(stageDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			return "", false, false, fmt.Errorf("mkdir for %s: %w", rel, err)
		}
		if err := os.WriteFile(dst, data, 0o600); err != nil {
			return "", false, false, fmt.Errorf("write staged %s: %w", rel, err)
		}
		writtenStageFiles = append(writtenStageFiles, rel)
	}

	manifestBytes, err := json.MarshalIndent(piPackageManifest{
		BinaryVersion: version,
		Files:         expectedDigests,
	}, "", "  ")
	if err != nil {
		return "", false, false, err
	}
	manifestBytes = append(manifestBytes, '\n')
	if err := checkMaxWriteBytes("staged pi-package/"+piManifestFile, manifestBytes, paths.MaxStateFileBytes); err != nil {
		return "", false, false, err
	}
	if err := os.WriteFile(filepath.Join(stageDir, piManifestFile), manifestBytes, 0o600); err != nil {
		return "", false, false, fmt.Errorf("write staged manifest: %w", err)
	}
	manifestWritten = true

	if ok, sErr := verifyPiPackageDirStrict(stageDir, version, expectedDigests); sErr != nil || !ok {
		if sErr != nil {
			return "", false, false, fmt.Errorf("staged Pi package verification failed: %w", sErr)
		}
		return "", false, false, fmt.Errorf("staged Pi package failed SHA-256 verification")
	}

	// Pick a non-colliding backup dir for this swap so any pre-existing preserved .prev* is untouched.
	swapPrevDir := prevDir
	if _, prevErr := os.Lstat(prevDir); prevErr == nil {
		swapPrevDir = filepath.Join(dataDir, fmt.Sprintf("%s.prev-%d", piPackageDirName, time.Now().UnixNano()))
	} else if !errors.Is(prevErr, os.ErrNotExist) {
		return "", false, false, fmt.Errorf("stat %s: %w", prevDir, prevErr)
	}

	renameFn := getPiSwapRenameHook()
	hadExisting := false
	if _, statErr := os.Lstat(pkgDir); statErr == nil {
		if err := renameFn(pkgDir, swapPrevDir); err != nil {
			return "", false, false, fmt.Errorf("backup existing pi-package before swap: %w", err)
		}
		hadExisting = true
	} else if !errors.Is(statErr, os.ErrNotExist) {
		return "", false, false, fmt.Errorf("stat %s: %w", pkgDir, statErr)
	}

	if actErr := renameFn(stageDir, pkgDir); actErr != nil {
		if hadExisting {
			if rbErr := renameFn(swapPrevDir, pkgDir); rbErr != nil {
				// State 7: preserve stageDir and swapPrevDir, join BOTH activate and rollback errors!
				stageCleanup = false
				return "", false, false, errors.Join(
					fmt.Errorf("activate staged pi-package: %w", actErr),
					fmt.Errorf("rollback pi-package from %s failed (remaining recovery dirs: stage=%s prev=%s): %w", swapPrevDir, stageDir, swapPrevDir, rbErr),
				)
			}
		}
		return "", false, false, fmt.Errorf("activate staged pi-package: %w", actErr)
	}
	stageCleanup = false
	if hadExisting {
		if cErr := cleanupPrevPiPackageDir(swapPrevDir, pkgDir, expectedDigests); cErr != nil {
			return pkgDir, true, false, fmt.Errorf("cleanup previous pi-package %s: %w", swapPrevDir, cErr)
		}
	}
	return pkgDir, true, false, nil
}

// cleanupPrevPiPackageDir cleans manifest-verified leaves from prevDir via CleanManifestOwnedDirDetailed.
// It removes ONLY confirmed PreservedModified leaves that belong to expectedDigests and relocates
// PreservedUnlisted user files into activePkgDir. It NEVER deletes FailedPaths and returns any error.
func cleanupPrevPiPackageDir(prevDir, activePkgDir string, expectedDigests map[string]string) error {
	res, cleanErr := paths.CleanManifestOwnedDirDetailed(prevDir)
	if len(res.PreservedModified) == 0 && len(res.PreservedUnlisted) == 0 {
		return cleanErr
	}

	var errs []error
	if cleanErr != nil {
		errs = append(errs, cleanErr)
	}

	failedSet := make(map[string]struct{}, len(res.FailedPaths))
	for _, fp := range res.FailedPaths {
		failedSet[fp] = struct{}{}
	}

	root, openErr := paths.OpenPinnedRoot(prevDir)
	if openErr != nil {
		if errors.Is(openErr, os.ErrNotExist) {
			return errors.Join(errs...)
		}
		errs = append(errs, openErr)
		return errors.Join(errs...)
	}

	if activePkgDir != "" {
		// Remove ONLY confirmed modified embedded assets (never FailedPaths!).
		for _, src := range res.PreservedModified {
			if _, failed := failedSet[src]; failed {
				continue
			}
			rel, err := filepath.Rel(prevDir, src)
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue
			}
			slashRel := filepath.ToSlash(rel)
			if slashRel == piManifestFile {
				continue
			}
			if _, isEmbedded := expectedDigests[slashRel]; isEmbedded && paths.IsSafeManifestRelPath(slashRel) {
				if rmErr := root.Remove(slashRel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
					errs = append(errs, rmErr)
				}
			}
		}

		// Relocate normal unlisted user files (never FailedPaths, never .manifest.json!).
		for _, src := range res.PreservedUnlisted {
			if _, failed := failedSet[src]; failed {
				continue
			}
			rel, err := filepath.Rel(prevDir, src)
			if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
				continue
			}
			slashRel := filepath.ToSlash(rel)
			if slashRel == piManifestFile {
				continue
			}
			fi, sErr := root.Lstat(slashRel)
			if sErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
				continue
			}
			dst := filepath.Join(activePkgDir, rel)
			if _, dstErr := os.Lstat(dst); dstErr == nil {
				continue
			} else if !errors.Is(dstErr, os.ErrNotExist) {
				errs = append(errs, dstErr)
				continue
			}
			if mkErr := os.MkdirAll(filepath.Dir(dst), 0o750); mkErr != nil {
				errs = append(errs, mkErr)
				continue
			}
			if mvErr := os.Rename(src, dst); mvErr != nil {
				errs = append(errs, mvErr)
			}
		}

		// Remove .manifest.json only when zero failures occurred and no embedded asset remains.
		if len(res.FailedPaths) == 0 && len(errs) == 0 {
			if mfi, mErr := root.Lstat(piManifestFile); mErr == nil && mfi.Mode()&os.ModeSymlink == 0 && mfi.Mode().IsRegular() {
				hasRemainingEmbedded := false
				for rel := range expectedDigests {
					if _, sErr := root.Lstat(rel); sErr == nil {
						hasRemainingEmbedded = true
						break
					}
				}
				if !hasRemainingEmbedded {
					if rmErr := root.Remove(piManifestFile); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
						errs = append(errs, rmErr)
					}
				}
			}
		}
	}

	_ = root.Close()
	removeEmptyTree(prevDir)
	return errors.Join(errs...)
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
	matched, err := verifyPiPackageDirStrict(pkgDir, version, expectedDigests)
	return matched && err == nil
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
		if err := checkMaxWriteBytes("embedded pi-package/"+clean, data, piAssetMaxBytes(clean)); err != nil {
			return err
		}
		sum := sha256.Sum256(data)
		files[clean] = data
		digests[clean] = hex.EncodeToString(sum[:])
		return nil
	})
	return files, digests, err
}

func verifyPiPackageDirStrict(pkgDir, version string, expectedDigests map[string]string) (bool, error) {
	root, err := paths.OpenPinnedRoot(pkgDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer func() { _ = root.Close() }()

	rawManifest, err := paths.ReadBoundedRegularFileInRoot(root, piManifestFile, paths.BoundedReadOptions{
		MaxBytes:       paths.MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, fmt.Errorf("read %s: %w", piManifestFile, err)
	}
	var m piPackageManifest
	if err := json.Unmarshal(rawManifest, &m); err != nil {
		return false, nil
	}
	if m.BinaryVersion != version || len(m.Files) != len(expectedDigests) {
		return false, nil
	}
	for rel, wantSum := range expectedDigests {
		if m.Files[rel] != wantSum {
			return false, nil
		}
		diskData, rErr := paths.ReadBoundedRegularFileInRoot(root, rel, paths.BoundedReadOptions{
			MaxBytes:       piAssetMaxBytes(rel),
			StrictSnapshot: true,
			RejectSymlink:  true,
		})
		if rErr != nil {
			if errors.Is(rErr, os.ErrNotExist) {
				return false, nil
			}
			return false, fmt.Errorf("read %s: %w", rel, rErr)
		}
		gotSum := sha256.Sum256(diskData)
		if hex.EncodeToString(gotSum[:]) != wantSum {
			return false, nil
		}
	}
	return true, nil
}

// EnsureManagedPiPackageForUpdate refreshes an ALREADY-INSTALLED managed Pi package under
// L1a (SH) -> L1b (SH) -> bin/agent-hud-publish.flock -> pi-package.lock with stable binary
// identity verification, shared .prev* candidate recovery, and in-lock no-downgrade protection.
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

	fsys := s.piPackageFS
	if fsys == nil {
		fsys = agenthud.PiPackageFS
	}
	ver := expected.Version
	if strings.TrimSpace(ver) == "" {
		ver = s.binaryVersion
	}
	pkgDir, updated, preservedNewer, err := ensureEmbeddedPiPackageLocked(dd, fsys, ver, true)
	if err != nil {
		if errors.Is(err, errPiPackageNotInstalled) {
			act.Status = "skipped"
			act.Message = "not_installed"
			return act, nil
		}
		act.Target = filepath.Join(dd, piPackageDirName)
		act.Status = "failed"
		act.Message = err.Error()
		return act, err
	}
	act.Target = pkgDir
	if preservedNewer {
		act.Status = "skipped"
		act.Message = "newer_version_preserved"
		return act, nil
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
