package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestEnsureEmbeddedPiPackage7StateRecoveryAndUpdateAntiDowngrade(t *testing.T) {
	makeFS := func(indexBody string) fstest.MapFS {
		return fstest.MapFS{
			"package.json":              {Data: []byte(`{"name":"agent-hud","pi":{"extensions":["./adapters/pi/index.ts"]}}`)},
			"adapters/pi/index.ts":      {Data: []byte(indexBody)},
			"skills/agent-hud/SKILL.md": {Data: []byte("# agent-hud skill\n")},
		}
	}
	setupUpdateStore := func(t *testing.T, dataDir string, fsys fstest.MapFS, ver string) (*JSONSettingsStore, port.ExpectedBinaryIdentity) {
		t.Helper()
		binDir := filepath.Join(dataDir, "bin")
		_ = os.MkdirAll(binDir, 0o700)
		binBody := []byte("stable-binary-" + ver)
		binSum := sha256.Sum256(binBody)
		binSHA := hex.EncodeToString(binSum[:])
		binName := filepath.Base(paths.StableBinaryPath(map[string]string{
			"AGENT_HUD_DATA_DIR": dataDir,
		}))
		_ = os.WriteFile(filepath.Join(binDir, binName), binBody, 0o755)
		metaBytes, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion:   1,
			BinaryName:      binName,
			SHA256:          binSHA,
			InstalledAtUnix: 1700000000,
			PublishGenID:    "aabbccdd11223344",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), metaBytes, 0o600)
		store := NewJSONSettingsStore(
			settingsEnvOpt(dataDir),
			WithEmbeddedPiPackage(fsys, ver),
		)
		return store, port.ExpectedBinaryIdentity{Version: ver, SHA256: binSHA}
	}

	// State 1: Active exists & matches -> updated=false, ignores unrelated leftover .prev* without false multi-candidate block.
	t.Run("state1_active_intact_ignores_leftover_prev", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		fsV2 := makeFS("export const v = 2;")
		if _, upd, err := EnsureEmbeddedPiPackage(dd, fsV2, "2.0.0"); err != nil || !upd {
			t.Fatalf("seed: upd=%v err=%v", upd, err)
		}
		_ = os.MkdirAll(filepath.Join(dd, "pi-package.prev"), 0o700)
		_ = os.MkdirAll(filepath.Join(dd, "pi-package.prev-1700000000"), 0o700)

		_, upd, err := EnsureEmbeddedPiPackage(dd, fsV2, "2.0.0")
		if err != nil || upd {
			t.Fatalf("state1 = (upd=%v, err=%v), want (false, nil)", upd, err)
		}
	})

	// State 3: Active missing, single same-version .prev-1700000000:
	//   (a) exact content match -> updated=false;
	//   (b) self-consistent same-version with DIFFERENT content -> recovers then upgrades updated=true!
	t.Run("state3_same_version_identical_vs_content_diff", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		fsA := makeFS("export const content = 'A';")
		fsB := makeFS("export const content = 'B';")
		pkgDir, _, err := EnsureEmbeddedPiPackage(dd, fsA, "2.0.0")
		if err != nil {
			t.Fatal(err)
		}
		prevTs := filepath.Join(dd, "pi-package.prev-1700000000")
		if err := os.Rename(pkgDir, prevTs); err != nil {
			t.Fatal(err)
		}
		// (a) identical embedded content -> updated=false
		if _, upd, err := EnsureEmbeddedPiPackage(dd, fsA, "2.0.0"); err != nil || upd {
			t.Fatalf("state3 identical = (upd=%v, err=%v), want (false, nil)", upd, err)
		}
		// (b) same version 2.0.0, different embedded content -> must recover and upgrade (updated=true)!
		if err := os.Rename(pkgDir, prevTs); err != nil {
			t.Fatal(err)
		}
		if _, upd, err := EnsureEmbeddedPiPackage(dd, fsB, "2.0.0"); err != nil || !upd {
			t.Fatalf("state3 content diff = (upd=%v, err=%v), want (true, nil)", upd, err)
		}
		got, _ := os.ReadFile(filepath.Join(pkgDir, "adapters", "pi", "index.ts"))
		if string(got) != "export const content = 'B';" {
			t.Fatalf("state3 content diff did not upgrade content: %q", string(got))
		}
	})

	// State 4: Active missing, single valid OLDER (.prev-1700000000) or HIGHER version candidate:
	//   - older version recovers and upgrades in BOTH EnsureEmbeddedPiPackage and EnsureManagedPiPackageForUpdate;
	//   - higher version (3.0.0 > 2.0.0):
	//       * EnsureManagedPiPackageForUpdate (preserveNewer=true) recovers and returns skipped/newer_version_preserved (no downgrade!);
	//       * EnsureEmbeddedPiPackage (preserveNewer=false) recovers then aligns to 2.0.0 returning updated=true!
	t.Run("state4_older_and_higher_version_recovery_and_antidowngrade", func(t *testing.T) {
		fsOld := makeFS("export const v = 1;")
		fsCur := makeFS("export const v = 2;")
		fsNew := makeFS("export const v = 3;")

		// (a) Older version in EnsureManagedPiPackageForUpdate -> recovers & upgrades!
		ddOld := filepath.Join(t.TempDir(), "agent-hud")
		pkgOld, _, err := EnsureEmbeddedPiPackage(ddOld, fsOld, "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Rename(pkgOld, filepath.Join(ddOld, "pi-package.prev-1700000000"))
		storeOld, expOld := setupUpdateStore(t, ddOld, fsCur, "2.0.0")
		actOld, err := storeOld.EnsureManagedPiPackageForUpdate(expOld)
		if err != nil || actOld.Status != "fixed" {
			t.Fatalf("older candidate update = (%+v, %v), want fixed", actOld, err)
		}

		// (b) Higher version (3.0.0) in EnsureManagedPiPackageForUpdate -> recovers and preserves 3.0.0!
		ddHighUpd := filepath.Join(t.TempDir(), "agent-hud")
		pkgHigh, _, err := EnsureEmbeddedPiPackage(ddHighUpd, fsNew, "3.0.0")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Rename(pkgHigh, filepath.Join(ddHighUpd, "pi-package.prev-1700000000"))
		storeHigh, expHigh := setupUpdateStore(t, ddHighUpd, fsCur, "2.0.0")
		actHigh, err := storeHigh.EnsureManagedPiPackageForUpdate(expHigh)
		if err != nil || actHigh.Status != "skipped" || actHigh.Message != "newer_version_preserved" {
			t.Fatalf("higher candidate update = (%+v, %v), want skipped/newer_version_preserved", actHigh, err)
		}
		gotHigh, _ := os.ReadFile(filepath.Join(pkgHigh, "adapters", "pi", "index.ts"))
		if string(gotHigh) != "export const v = 3;" {
			t.Fatalf("EnsureManagedPiPackageForUpdate downgraded higher recovered package: %q", string(gotHigh))
		}

		// (c) Higher version (3.0.0) in EnsureEmbeddedPiPackage (preserveNewer=false) -> recovers then aligns to 2.0.0 (updated=true)!
		ddHighEmb := filepath.Join(t.TempDir(), "agent-hud")
		pkgHighEmb, _, err := EnsureEmbeddedPiPackage(ddHighEmb, fsNew, "3.0.0")
		if err != nil {
			t.Fatal(err)
		}
		_ = os.Rename(pkgHighEmb, filepath.Join(ddHighEmb, "pi-package.prev-1700000000"))
		if _, upd, err := EnsureEmbeddedPiPackage(ddHighEmb, fsCur, "2.0.0"); err != nil || !upd {
			t.Fatalf("EnsureEmbeddedPiPackage on higher candidate = (upd=%v, err=%v), want (true, nil)", upd, err)
		}
		if !VerifyEmbeddedPiPackage(pkgHighEmb, fsCur, "2.0.0") {
			t.Fatalf("EnsureEmbeddedPiPackage did not align active dir to 2.0.0 embedded FS")
		}
	})

	// State 5: Single candidate missing .manifest.json (or inconsistent digest) -> rejected & preserved!
	t.Run("state5_missing_manifest_rejected_and_preserved", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		prevDir := filepath.Join(dd, "pi-package.prev-1700000000")
		_ = os.MkdirAll(prevDir, 0o700)
		_ = os.WriteFile(filepath.Join(prevDir, "package.json"), []byte(`{"name":"agent-hud"}`), 0o600)

		if _, _, err := EnsureEmbeddedPiPackage(dd, agenthud.PiPackageFS, "2.0.0"); err == nil {
			t.Fatalf("expected error for candidate missing .manifest.json")
		}
		if _, statErr := os.Lstat(prevDir); statErr != nil {
			t.Fatalf("invalid candidate must be preserved: %v", statErr)
		}
	})

	// State 6: Multiple .prev* candidates when active dir missing -> rejected listing all candidates, all preserved!
	t.Run("state6_multi_candidates_rejected_and_preserved", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		fsV2 := makeFS("export const v = 2;")
		p1 := filepath.Join(dd, "pi-package.prev")
		p2 := filepath.Join(dd, "pi-package.prev-1700000000")
		_ = os.MkdirAll(p1, 0o700)
		_ = os.MkdirAll(p2, 0o700)

		cands, sErr := scanPiPackagePrevCandidates(dd)
		if sErr != nil || len(cands) != 2 {
			t.Fatalf("scanPiPackagePrevCandidates = (%v, %v), want 2", cands, sErr)
		}
		_, _, err := EnsureEmbeddedPiPackage(dd, fsV2, "2.0.0")
		if err == nil || !strings.Contains(err.Error(), p1) || !strings.Contains(err.Error(), p2) {
			t.Fatalf("expected multi-candidate error listing both paths, got %v", err)
		}
		if _, e1 := os.Lstat(p1); e1 != nil {
			t.Fatalf("candidate 1 deleted: %v", e1)
		}
		if _, e2 := os.Lstat(p2); e2 != nil {
			t.Fatalf("candidate 2 deleted: %v", e2)
		}
	})

	// State 7: Activate rename failure + rollback rename failure -> errors.Join returns BOTH errors!
	t.Run("state7_activate_and_rollback_double_error_joined", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		fsV1 := makeFS("export const v = 1;")
		fsV2 := makeFS("export const v = 2;")
		pkgDir, _, err := EnsureEmbeddedPiPackage(dd, fsV1, "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		actSentinel := errors.New("injected activate rename failure")
		rbSentinel := errors.New("injected rollback rename failure")
		restore := setPiSwapRenameHook(func(oldpath, newpath string) error {
			if newpath == pkgDir && strings.Contains(filepath.Base(oldpath), ".stage-") {
				return actSentinel
			}
			if newpath == pkgDir && strings.Contains(filepath.Base(oldpath), ".prev") {
				return rbSentinel
			}
			return os.Rename(oldpath, newpath)
		})
		defer restore()

		_, _, err = EnsureEmbeddedPiPackage(dd, fsV2, "2.0.0")
		if !errors.Is(err, actSentinel) || !errors.Is(err, rbSentinel) {
			t.Fatalf("expected errors.Join containing both activate and rollback errors, got %v", err)
		}
	})

	// cleanupPrevPiPackageDir returns error and NEVER deletes FailedPaths (e.g. >4MiB asset in prevDir).
	t.Run("cleanupPrevPiPackageDir_returns_error_and_preserves_failed_paths", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		prevDir := filepath.Join(dd, "pi-package.prev")
		activeDir := filepath.Join(dd, "pi-package")
		_ = os.MkdirAll(activeDir, 0o700)
		_ = os.MkdirAll(filepath.Join(prevDir, "adapters", "pi"), 0o700)

		bigAsset := filepath.Join(prevDir, "adapters", "pi", "index.ts")
		_ = os.WriteFile(bigAsset, []byte(strings.Repeat("B", int(paths.MaxConfigFileBytes)+1)), 0o600)
		manifestBytes, _ := json.Marshal(piPackageManifest{
			BinaryVersion: "1.0.0",
			Files: map[string]string{
				"adapters/pi/index.ts": strings.Repeat("a", 64),
			},
		})
		_ = os.WriteFile(filepath.Join(prevDir, piManifestFile), manifestBytes, 0o600)

		err := cleanupPrevPiPackageDir(prevDir, activeDir, map[string]string{
			"adapters/pi/index.ts": strings.Repeat("b", 64),
		})
		if !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("cleanupPrevPiPackageDir err = %v, want ErrFileTooLarge", err)
		}
		if _, statErr := os.Lstat(bigAsset); statErr != nil {
			t.Fatalf("cleanupPrevPiPackageDir MUST NOT delete FailedPaths asset: %v", statErr)
		}
	})

	// verifyManagedPiPackageSelfConsistent rejects corrupted file digest.
	t.Run("verifyManagedPiPackageSelfConsistent_rejects_corrupt_digest", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		pkgDir, _, err := EnsureEmbeddedPiPackage(dd, makeFS("export const ok = 1;"), "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := verifyManagedPiPackageSelfConsistent(pkgDir); err != nil {
			t.Fatalf("expected valid self-consistent dir, got %v", err)
		}
		_ = os.WriteFile(filepath.Join(pkgDir, "adapters", "pi", "index.ts"), []byte("tampered"), 0o600)
		if _, err := verifyManagedPiPackageSelfConsistent(pkgDir); err == nil {
			t.Fatalf("expected error on tampered digest")
		}
	})

	// Review-fix repro: EnsureManagedPiPackageForUpdate MUST check not_installed INSIDE pi-package.lock
	// so a concurrent swap window never falsely returns skipped/not_installed.
	t.Run("not_installed_check_serialized_under_pi_package_lock", func(t *testing.T) {
		dd := filepath.Join(t.TempDir(), "agent-hud")
		fsV1 := makeFS("export const v = 1;")
		fsV2 := makeFS("export const v = 2;")
		pkgDir, _, err := EnsureEmbeddedPiPackage(dd, fsV1, "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		store, exp := setupUpdateStore(t, dd, fsV2, "2.0.0")

		unlock, lErr := paths.AcquireFileLock(filepath.Join(dd, piPackageDirName+".lock"), piExtractLockAge, piExtractLockWait)
		if lErr != nil {
			t.Fatalf("AcquireFileLock: %v", lErr)
		}
		hidden := filepath.Join(dd, "swap-hidden-tmp")
		if err := os.Rename(pkgDir, hidden); err != nil {
			unlock()
			t.Fatal(err)
		}

		type updateOutcome struct {
			act port.PostApplyAction
			err error
		}
		done := make(chan updateOutcome, 1)
		go func() {
			act, err := store.EnsureManagedPiPackageForUpdate(exp)
			done <- updateOutcome{act: act, err: err}
		}()

		select {
		case res := <-done:
			_ = os.Rename(hidden, pkgDir)
			unlock()
			t.Fatalf("EnsureManagedPiPackageForUpdate bypassed pi-package.lock and returned early: %+v err=%v", res.act, res.err)
		case <-time.After(80 * time.Millisecond):
		}

		if err := os.Rename(hidden, pkgDir); err != nil {
			unlock()
			t.Fatal(err)
		}
		unlock()

		res := <-done
		if res.err != nil || res.act.Status != "fixed" {
			t.Fatalf("expected EnsureManagedPiPackageForUpdate to wait on pi-package.lock and update, got %+v err=%v", res.act, res.err)
		}
	})
}

func settingsEnvOpt(dataDir string) Option {
	return WithEnv(map[string]string{
		"AGENT_HUD_DATA_DIR": dataDir,
	})
}

func TestCrossTargetUnwireHooksSkillAndFinalizePiPackageDirErrorChains(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "oversized-pkg")
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o700)
	_ = os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"agent-hud"}`+strings.Repeat(" ", int(paths.MaxConfigFileBytes))), 0o600)

	// Chain 0: isAgentHUDPackageDir returns ErrFileTooLarge.
	if ok, err := isAgentHUDPackageDir(dir); ok || !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("isAgentHUDPackageDir = (%v, %v), want (false, ErrFileTooLarge)", ok, err)
	}
	// Chain 1: matchAgentHUDPiEntry & piConflictDigest propagate ErrFileTooLarge.
	rawEntry, _ := json.Marshal(dir)
	if _, err := piConflictDigest([]json.RawMessage{rawEntry}, "", "", "", ""); !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("piConflictDigest err = %v, want ErrFileTooLarge", err)
	}
	// Chain 2: isValidNonManagedUserPiSource propagates ErrFileTooLarge.
	if ok, err := isValidNonManagedUserPiSource(dir, "", "", ""); ok || !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("isValidNonManagedUserPiSource = (%v, %v), want (false, ErrFileTooLarge)", ok, err)
	}
	// Chain 3: findLocalAgentHUDRepo propagates ErrFileTooLarge.
	if got, err := findLocalAgentHUDRepo(filepath.Join(dir, "bin", "agent-hud")); got != "" || !errors.Is(err, paths.ErrFileTooLarge) {
		t.Fatalf("findLocalAgentHUDRepo = (%q, %v), want (\"\", ErrFileTooLarge)", got, err)
	}
}
