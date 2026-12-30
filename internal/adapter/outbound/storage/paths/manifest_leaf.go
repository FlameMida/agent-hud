package paths

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const piPackageManifestFile = ".manifest.json"

type packageManifest struct {
	BinaryVersion string            `json:"binaryVersion"`
	Files         map[string]string `json:"files"`
}

// ResolveCanonicalTarget resolves p to its canonical filesystem path, distinguishing
// truly missing leaf paths (resolved via the deepest existing ancestor's EvalSymlinks)
// from broken symlinks (which fail closed with an error). Local trailing spaces in
// path components are preserved verbatim.
func ResolveCanonicalTarget(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", errors.New("path cannot be empty")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if _, lErr := os.Lstat(abs); lErr == nil {
		return filepath.EvalSymlinks(abs)
	} else if !errors.Is(lErr, os.ErrNotExist) {
		return "", lErr
	}

	cur := abs
	var tail []string
	for {
		parent := filepath.Dir(cur)
		base := filepath.Base(cur)
		if parent == cur {
			return "", fmt.Errorf("cannot resolve existing ancestor for %q", p)
		}
		tail = append(tail, base)
		cur = parent
		if _, lErr := os.Lstat(cur); lErr == nil {
			resolvedAnc, rErr := filepath.EvalSymlinks(cur)
			if rErr != nil {
				return "", rErr
			}
			ancInfo, sErr := os.Stat(resolvedAnc)
			if sErr != nil {
				return "", sErr
			}
			if !ancInfo.IsDir() {
				return "", fmt.Errorf("ancestor %q is not a directory", resolvedAnc)
			}
			for i := len(tail) - 1; i >= 0; i-- {
				resolvedAnc = filepath.Join(resolvedAnc, tail[i])
			}
			return resolvedAnc, nil
		} else if !errors.Is(lErr, os.ErrNotExist) {
			return "", lErr
		}
	}
}

// OpenPinnedRoot opens dir via os.OpenRoot and verifies via Lstat + root.Stat(".") + os.SameFile
// that dir is a non-symlink directory whose identity did not change between check and open.
func OpenPinnedRoot(dir string) (*os.Root, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("directory cannot be empty")
	}
	expectedInfo, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if expectedInfo.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("refusing to open symlink directory %q", dir)
	}
	if !expectedInfo.IsDir() {
		return nil, fmt.Errorf("path %q is not a directory", dir)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	openedInfo, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	if openedInfo.Mode()&os.ModeSymlink != 0 || !os.SameFile(expectedInfo, openedInfo) {
		_ = root.Close()
		return nil, fmt.Errorf("directory identity changed while opening %q", dir)
	}
	return root, nil
}

// WriteFilePinned atomically writes baseName inside canonicalParent using an identity-pinned os.Root.
func WriteFilePinned(canonicalParent, baseName string, data []byte, perm os.FileMode) error {
	if strings.TrimSpace(baseName) == "" || baseName == "." || baseName == ".." || strings.ContainsAny(baseName, `/\`) {
		return fmt.Errorf("invalid target filename %q", baseName)
	}
	if err := os.MkdirAll(canonicalParent, 0o700); err != nil {
		return err
	}
	root, err := OpenPinnedRoot(canonicalParent)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	tmpName, err := randomTempName(".agent-hud-settings-")
	if err != nil {
		return err
	}
	f, err := root.OpenFile(tmpName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = root.Remove(tmpName)
		}
	}()
	if err := f.Chmod(perm); err != nil {
		_ = f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := root.Rename(tmpName, baseName); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// ReadPinnedDirEntries reads directory entries directly from an identity-pinned os.Root handle.
func ReadPinnedDirEntries(root *os.Root) ([]os.DirEntry, error) {
	if root == nil {
		return nil, os.ErrInvalid
	}
	f, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return f.ReadDir(-1)
}

// RemoveFilePinned removes a non-symlink file or empty directory baseName inside canonicalParent
// via an identity-pinned os.Root. Missing parent or target returns nil; symlinks fail closed.
func RemoveFilePinned(canonicalParent, baseName string) error {
	return removeEntryPinned(canonicalParent, baseName, false)
}

// RemoveRegularFilePinned removes a non-symlink regular file baseName inside canonicalParent
// via an identity-pinned os.Root. Missing parent or target returns nil; symlinks and non-regular files fail closed.
func RemoveRegularFilePinned(canonicalParent, baseName string) error {
	return removeEntryPinned(canonicalParent, baseName, true)
}

func removeEntryPinned(canonicalParent, baseName string, regularOnly bool) error {
	if strings.TrimSpace(baseName) == "" || baseName == "." || baseName == ".." || strings.ContainsAny(baseName, `/\`) {
		return fmt.Errorf("invalid target filename %q", baseName)
	}
	root, err := OpenPinnedRoot(canonicalParent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer func() { _ = root.Close() }()

	fi, lErr := root.Lstat(baseName)
	if lErr != nil {
		if errors.Is(lErr, os.ErrNotExist) {
			return nil
		}
		return lErr
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to remove symlink %q", baseName)
	}
	if regularOnly && !fi.Mode().IsRegular() {
		return fmt.Errorf("refusing to remove non-regular file %q", baseName)
	}
	if err := root.Remove(baseName); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func randomTempName(prefix string) (string, error) {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(buf[:]), nil
}

// IsSafeManifestRelPath verifies a slash-separated manifest entry is a clean non-escaping relative path.
func IsSafeManifestRelPath(rel string) bool {
	if rel == "" || strings.Contains(rel, `\`) || strings.HasPrefix(rel, "/") {
		return false
	}
	clean := path.Clean(rel)
	if clean == "." || clean == ".." || clean == piPackageManifestFile || strings.HasPrefix(clean, "../") || strings.Contains(clean, "/../") {
		return false
	}
	return clean == rel
}

// CleanManifestResult classifies every path processed by CleanManifestOwnedDirDetailed.
type CleanManifestResult struct {
	Removed           []string
	PreservedUnlisted []string
	PreservedModified []string
	FailedPaths       []string
}

func manifestAssetMaxBytes(rel string) int64 {
	if path.Base(rel) == "SKILL.md" {
		return MaxStateFileBytes
	}
	return MaxConfigFileBytes
}

// CleanManifestOwnedDir deletes only regular files inside dir that are listed in .manifest.json
// with matching SHA-256 digests (plus .manifest.json once every listed entry is verified/removed),
// then removes empty subdirectories bottom-up and removes dir itself only if completely empty.
// Unlisted, symlinked, modified, or unreadable/oversized files are preserved untouched and never removed.
func CleanManifestOwnedDir(dir string) (removed, preserved []string, err error) {
	res, err := CleanManifestOwnedDirDetailed(dir)
	seen := make(map[string]struct{}, len(res.PreservedUnlisted)+len(res.PreservedModified)+len(res.FailedPaths)+1)
	for _, list := range [][]string{res.PreservedUnlisted, res.PreservedModified, res.FailedPaths} {
		for _, p := range list {
			if _, ok := seen[p]; !ok {
				seen[p] = struct{}{}
				preserved = append(preserved, p)
			}
		}
	}
	if strings.TrimSpace(dir) != "" {
		manifestFullPath := filepath.Join(dir, piPackageManifestFile)
		if _, ok := seen[manifestFullPath]; !ok {
			if _, statErr := os.Lstat(manifestFullPath); statErr == nil {
				preserved = append(preserved, manifestFullPath)
			}
		}
	}
	sort.Strings(preserved)
	return res.Removed, preserved, err
}

// CleanManifestOwnedDirDetailed cleans manifest-verified files inside dir using an identity-pinned
// os.Root and strict bounded reads, separating unlisted user files, confirmed digest-mismatched
// managed files, and read/size/symlink/remove failures without ever deleting failed paths.
func CleanManifestOwnedDirDetailed(dir string) (CleanManifestResult, error) {
	var res CleanManifestResult
	if strings.TrimSpace(dir) == "" {
		return res, nil
	}
	fi, statErr := os.Lstat(dir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return res, nil
		}
		return res, statErr
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		res.FailedPaths = []string{dir}
		return res, fmt.Errorf("refusing to clean non-directory or symlink %q", dir)
	}

	root, openErr := OpenPinnedRoot(dir)
	if openErr != nil {
		res.FailedPaths = []string{dir}
		return res, openErr
	}

	var firstErr error
	recordErr := func(e error) {
		if e != nil {
			firstErr = errors.Join(firstErr, e)
		}
	}

	manifestFullPath := filepath.Join(dir, piPackageManifestFile)
	manifestValid := false
	var manifest packageManifest

	rawManifest, mReadErr := ReadBoundedRegularFileInRoot(root, piPackageManifestFile, BoundedReadOptions{
		MaxBytes:       MaxStateFileBytes,
		StrictSnapshot: true,
		RejectSymlink:  true,
	})
	if mReadErr == nil {
		if uErr := json.Unmarshal(rawManifest, &manifest); uErr != nil || manifest.Files == nil {
			res.FailedPaths = append(res.FailedPaths, manifestFullPath)
			if uErr != nil {
				recordErr(fmt.Errorf("parse %s: %w", piPackageManifestFile, uErr))
			} else {
				recordErr(fmt.Errorf("parse %s: missing files map", piPackageManifestFile))
			}
		} else {
			manifestValid = true
		}
	} else if !errors.Is(mReadErr, os.ErrNotExist) {
		res.FailedPaths = append(res.FailedPaths, manifestFullPath)
		recordErr(fmt.Errorf("read %s: %w", piPackageManifestFile, mReadErr))
	}

	if manifestValid {
		rels := make([]string, 0, len(manifest.Files))
		for rel := range manifest.Files {
			rels = append(rels, rel)
		}
		sort.Strings(rels)

		allManifestHandled := true
		for _, rel := range rels {
			wantSHA := strings.ToLower(strings.TrimSpace(manifest.Files[rel]))
			if !IsSafeManifestRelPath(rel) || len(wantSHA) != 64 {
				allManifestHandled = false
				recordErr(fmt.Errorf("invalid manifest entry %q", rel))
				continue
			}
			fullPath := filepath.Join(dir, filepath.FromSlash(rel))
			data, rErr := ReadBoundedRegularFileInRoot(root, rel, BoundedReadOptions{
				MaxBytes:       manifestAssetMaxBytes(rel),
				StrictSnapshot: true,
				RejectSymlink:  true,
			})
			if rErr != nil {
				if errors.Is(rErr, os.ErrNotExist) {
					continue
				}
				allManifestHandled = false
				res.FailedPaths = append(res.FailedPaths, fullPath)
				recordErr(fmt.Errorf("verify %s: %w", rel, rErr))
				continue
			}
			sum := sha256.Sum256(data)
			if hex.EncodeToString(sum[:]) != wantSHA {
				allManifestHandled = false
				res.PreservedModified = append(res.PreservedModified, fullPath)
				continue
			}
			if rmErr := root.Remove(rel); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				allManifestHandled = false
				res.FailedPaths = append(res.FailedPaths, fullPath)
				recordErr(rmErr)
				continue
			}
			res.Removed = append(res.Removed, fullPath)
		}

		if allManifestHandled {
			if rmErr := root.Remove(piPackageManifestFile); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
				res.FailedPaths = append(res.FailedPaths, manifestFullPath)
				recordErr(rmErr)
			} else {
				res.Removed = append(res.Removed, manifestFullPath)
			}
		}
	}

	// Collect remaining subdirectories and unlisted entries via pinned root FS.
	var dirs []string
	classified := make(map[string]struct{}, len(res.PreservedModified)+len(res.FailedPaths)+1)
	for _, p := range res.PreservedModified {
		classified[p] = struct{}{}
	}
	for _, p := range res.FailedPaths {
		classified[p] = struct{}{}
	}
	if manifestValid {
		// When .manifest.json is retained solely because another managed entry was modified or failed,
		// do not misclassify the package's own manifest as an unlisted user file.
		classified[manifestFullPath] = struct{}{}
	}
	_ = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			full := filepath.Join(dir, filepath.FromSlash(p))
			if _, ok := classified[full]; !ok {
				classified[full] = struct{}{}
				res.FailedPaths = append(res.FailedPaths, full)
			}
			recordErr(walkErr)
			return nil
		}
		if p == "." {
			return nil
		}
		if d.IsDir() {
			dirs = append(dirs, p)
			return nil
		}
		full := filepath.Join(dir, filepath.FromSlash(p))
		if _, ok := classified[full]; !ok {
			classified[full] = struct{}{}
			res.PreservedUnlisted = append(res.PreservedUnlisted, full)
		}
		return nil
	})

	sort.Slice(dirs, func(i, j int) bool {
		di := strings.Count(dirs[i], "/")
		dj := strings.Count(dirs[j], "/")
		if di != dj {
			return di > dj
		}
		return dirs[i] > dirs[j]
	})
	for _, relDir := range dirs {
		if rmErr := root.Remove(relDir); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			// Non-empty directory with preserved entries is intentionally retained.
			continue
		}
	}

	remEntries, rdErr := ReadPinnedDirEntries(root)
	isEmpty := rdErr == nil && len(remEntries) == 0
	_ = root.Close()

	// Remove the directory itself only when confirmed empty and no read/verify failures occurred.
	if isEmpty && len(res.FailedPaths) == 0 {
		if rmErr := os.Remove(dir); rmErr != nil && !errors.Is(rmErr, os.ErrNotExist) {
			if cur, cErr := os.ReadDir(dir); cErr == nil && len(cur) == 0 {
				recordErr(rmErr)
			}
		}
	}
	sort.Strings(res.Removed)
	sort.Strings(res.PreservedUnlisted)
	sort.Strings(res.PreservedModified)
	sort.Strings(res.FailedPaths)
	return res, firstErr
}
