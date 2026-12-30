package paths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func TestCleanManifestOwnedDirDetailedSeparatesUnlistedModifiedAndReadErrors(t *testing.T) {
	shaHex := func(b []byte) string {
		sum := sha256.Sum256(b)
		return hex.EncodeToString(sum[:])
	}
	writeFile := func(t *testing.T, p string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Separates matched removed, unlisted user file, confirmed modified managed file, and >4MiB / >1MiB read errors.
	t.Run("separates_unlisted_modified_and_oversized_assets", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "pi-package")
		okData := []byte(`{"name":"agent-hud"}`)
		modOrig := []byte("original-index-ts")
		bigOrig := []byte("original-big-asset")
		skillOrig := []byte("# original skill")

		writeFile(t, filepath.Join(dir, "package.json"), okData)
		writeFile(t, filepath.Join(dir, "adapters", "pi", "index.ts"), []byte("user-modified-index-ts"))
		writeFile(t, filepath.Join(dir, "adapters", "pi", "huge.ts"), []byte(strings.Repeat("H", int(paths.MaxConfigFileBytes)+1)))
		writeFile(t, filepath.Join(dir, "skills", "agent-hud", "SKILL.md"), []byte(strings.Repeat("S", int(paths.MaxStateFileBytes)+1)))
		writeFile(t, filepath.Join(dir, "user-note.txt"), []byte("keep me"))

		manifestBytes, _ := json.Marshal(map[string]any{
			"binaryVersion": "2.0.0",
			"files": map[string]string{
				"package.json":              shaHex(okData),
				"adapters/pi/index.ts":      shaHex(modOrig),
				"adapters/pi/huge.ts":       shaHex(bigOrig),
				"skills/agent-hud/SKILL.md": shaHex(skillOrig),
			},
		})
		writeFile(t, filepath.Join(dir, ".manifest.json"), manifestBytes)

		res, err := paths.CleanManifestOwnedDirDetailed(dir)
		if !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("expected ErrFileTooLarge from oversized assets, got err=%v res=%+v", err, res)
		}

		pkgPath := filepath.Join(dir, "package.json")
		modPath := filepath.Join(dir, "adapters", "pi", "index.ts")
		hugePath := filepath.Join(dir, "adapters", "pi", "huge.ts")
		skillPath := filepath.Join(dir, "skills", "agent-hud", "SKILL.md")
		userPath := filepath.Join(dir, "user-note.txt")

		if !slices.Contains(res.Removed, pkgPath) {
			t.Fatalf("expected verified package.json removed, got Removed=%v", res.Removed)
		}
		if !slices.Contains(res.PreservedModified, modPath) {
			t.Fatalf("expected modified index.ts in PreservedModified, got %+v", res)
		}
		if !slices.Contains(res.PreservedUnlisted, userPath) {
			t.Fatalf("expected user-note.txt in PreservedUnlisted, got %+v", res)
		}
		manifestPath := filepath.Join(dir, ".manifest.json")
		if slices.Contains(res.PreservedUnlisted, manifestPath) {
			t.Fatalf("retained .manifest.json must not be misclassified as PreservedUnlisted: %+v", res)
		}
		if !slices.Contains(res.FailedPaths, hugePath) || !slices.Contains(res.FailedPaths, skillPath) {
			t.Fatalf("expected huge.ts (>4MiB) and SKILL.md (>1MiB) in FailedPaths, got %+v", res)
		}
		if slices.Contains(res.PreservedModified, hugePath) || slices.Contains(res.PreservedModified, skillPath) {
			t.Fatalf("failed reads must NEVER be misclassified as PreservedModified: %+v", res)
		}
		for _, mustExist := range []string{modPath, hugePath, skillPath, userPath, filepath.Join(dir, ".manifest.json")} {
			if _, statErr := os.Lstat(mustExist); statErr != nil {
				t.Fatalf("path %s must not be deleted: %v", mustExist, statErr)
			}
		}
	})

	// 2. Oversized > 1 MiB .manifest.json returns ErrFileTooLarge and deletes ZERO files.
	t.Run("oversized_manifest_rejected_without_deleting_anything", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "pi-package-bigm")
		asset := filepath.Join(dir, "package.json")
		manifest := filepath.Join(dir, ".manifest.json")
		writeFile(t, asset, []byte(`{"name":"agent-hud"}`))
		writeFile(t, manifest, []byte(strings.Repeat(" ", int(paths.MaxStateFileBytes)+1)))

		res, err := paths.CleanManifestOwnedDirDetailed(dir)
		if !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("expected ErrFileTooLarge on >1MiB manifest, got err=%v res=%+v", err, res)
		}
		if len(res.Removed) != 0 {
			t.Fatalf("oversized manifest must remove 0 files, got %v", res.Removed)
		}
		if !slices.Contains(res.FailedPaths, manifest) {
			t.Fatalf("expected manifest in FailedPaths, got %+v", res)
		}
		if _, statErr := os.Lstat(asset); statErr != nil {
			t.Fatalf("asset must remain untouched: %v", statErr)
		}
	})

	// 3. Unreadable asset (chmod 000) returns error in FailedPaths and is never deleted.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Run("unreadable_asset_classified_as_failed_and_preserved", func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "pi-package-unr")
			unr := filepath.Join(dir, "adapters", "pi", "locked.ts")
			writeFile(t, unr, []byte("locked"))
			manifestBytes, _ := json.Marshal(map[string]any{
				"binaryVersion": "2.0.0",
				"files": map[string]string{
					"adapters/pi/locked.ts": shaHex([]byte("locked")),
				},
			})
			writeFile(t, filepath.Join(dir, ".manifest.json"), manifestBytes)
			if err := os.Chmod(unr, 0o000); err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.Chmod(unr, 0o600) }()

			res, err := paths.CleanManifestOwnedDirDetailed(dir)
			if err == nil || !slices.Contains(res.FailedPaths, unr) {
				t.Fatalf("expected unreadable asset error in FailedPaths, got err=%v res=%+v", err, res)
			}
			if _, statErr := os.Lstat(unr); statErr != nil {
				t.Fatalf("unreadable asset must be preserved: %v", statErr)
			}
		})
	}
}
