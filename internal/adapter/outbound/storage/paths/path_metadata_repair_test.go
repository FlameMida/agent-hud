package paths_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func makeManagedBinEnv(t *testing.T) (env map[string]string, binDir, stableBin, sha string) {
	t.Helper()
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "xdg-data")
	srcDir := filepath.Join(tmp, "src-bin")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	binBytes := []byte("#!/bin/sh\necho ok\n")
	srcBin := filepath.Join(srcDir, "agent-hud")
	if err := os.WriteFile(srcBin, binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(binBytes)
	sha = hex.EncodeToString(sum[:])
	env = map[string]string{
		"HOME":                     tmp,
		"XDG_DATA_HOME":            dataHome,
		"SHELL":                    "/bin/zsh",
		"PATH":                     filepath.Join(tmp, ".local", "bin") + ":/usr/bin:/bin",
		"AGENT_HUD_NO_MODIFY_PATH": "1",
	}
	bm := paths.NewBinaryManager(paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }))
	res, err := bm.InstallToStable(context.Background(), "2.2.0", env)
	if err != nil {
		t.Fatalf("InstallToStable: %v (res=%+v)", err, res)
	}
	delete(env, "AGENT_HUD_NO_MODIFY_PATH")
	binDir = filepath.Join(dataHome, "agent-hud", "bin")
	stableBin = filepath.Join(binDir, "agent-hud")
	return env, binDir, stableBin, sha
}

func TestRepairManagedSymlinkDistinguishesCorruptMetaInvalidAndInaccessibleBinDir(t *testing.T) {
	ctx := context.Background()

	// Windows GOOS keeps skipped (not_applicable).
	t.Run("windows_not_applicable", func(t *testing.T) {
		tmp := t.TempDir()
		env := map[string]string{"HOME": tmp, "LOCALAPPDATA": filepath.Join(tmp, "LocalAppData")}
		pm := paths.NewPathManager(paths.WithPathGOOS("windows"))
		rep1, err1 := pm.RepairManagedSymlinkIfOwned(ctx, env)
		if err1 != nil || rep1.Action != "skipped" || rep1.Reason != "not_applicable" {
			t.Fatalf("windows RepairManagedSymlinkIfOwned = (%+v, %v), want skipped/not_applicable", rep1, err1)
		}
		rep2, err2 := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{
			Version: "2.2.0",
			SHA256:  strings.Repeat("a", 64),
		})
		if err2 != nil || rep2.Action != "skipped" || rep2.Reason != "not_applicable" {
			t.Fatalf("windows RepairManagedSymlinkForUpdate = (%+v, %v), want skipped/not_applicable", rep2, err2)
		}
	})

	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission/symlink cases run on POSIX")
	}

	pm := paths.NewPathManager()

	// (a) Accessible 0755 binDir with malformed JSON or unreadable 0000 .agent-hud-path-managed.json.
	t.Run("corrupt_metadata_json_both_modes", func(t *testing.T) {
		env, binDir, _, sha := makeManagedBinEnv(t)
		metaPath := filepath.Join(binDir, ".agent-hud-path-managed.json")
		if err := os.WriteFile(metaPath, []byte("{corrupt json!!!"), 0o600); err != nil {
			t.Fatal(err)
		}
		repNil, errNil := pm.RepairManagedSymlinkIfOwned(ctx, env)
		if errNil == nil || repNil.Action != "failed" || repNil.Reason != "corrupt_metadata" {
			t.Fatalf("expected==nil corrupt json = (%+v, %v), want failed/corrupt_metadata", repNil, errNil)
		}
		repExp, errExp := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{Version: "2.2.0", SHA256: sha})
		if errExp == nil || repExp.Action != "failed" || repExp.Reason != "corrupt_metadata" {
			t.Fatalf("expected!=nil corrupt json = (%+v, %v), want failed/corrupt_metadata", repExp, errExp)
		}
	})

	if os.Geteuid() != 0 {
		t.Run("unreadable_metadata_file_both_modes", func(t *testing.T) {
			env, binDir, _, sha := makeManagedBinEnv(t)
			metaPath := filepath.Join(binDir, ".agent-hud-path-managed.json")
			if err := os.WriteFile(metaPath, []byte(`{"schemaVersion":1,"symlinkPath":"/tmp/x"}`), 0o000); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(metaPath, 0o600) })

			repNil, errNil := pm.RepairManagedSymlinkIfOwned(ctx, env)
			if errNil == nil || repNil.Action != "failed" || repNil.Reason != "corrupt_metadata" {
				t.Fatalf("expected==nil 0000 meta = (%+v, %v), want failed/corrupt_metadata", repNil, errNil)
			}
			repExp, errExp := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{Version: "2.2.0", SHA256: sha})
			if errExp == nil || repExp.Action != "failed" || repExp.Reason != "corrupt_metadata" {
				t.Fatalf("expected!=nil 0000 meta = (%+v, %v), want failed/corrupt_metadata", repExp, errExp)
			}
		})
	}

	// (b) Symlink binDir and regular-file binDir -> failed (invalid_bin_dir).
	for _, kind := range []string{"symlink", "regular_file"} {
		t.Run("invalid_bin_dir_"+kind, func(t *testing.T) {
			tmp := t.TempDir()
			dataHome := filepath.Join(tmp, "xdg-data")
			appData := filepath.Join(dataHome, "agent-hud")
			if err := os.MkdirAll(appData, 0o755); err != nil {
				t.Fatal(err)
			}
			binDir := filepath.Join(appData, "bin")
			if kind == "symlink" {
				target := filepath.Join(tmp, "ext-bin")
				_ = os.MkdirAll(target, 0o755)
				if err := os.Symlink(target, binDir); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := os.WriteFile(binDir, []byte("not-a-dir"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			env := map[string]string{"HOME": tmp, "XDG_DATA_HOME": dataHome, "SHELL": "/bin/zsh"}
			repNil, errNil := pm.RepairManagedSymlinkIfOwned(ctx, env)
			if errNil == nil || repNil.Action != "failed" || repNil.Reason != "invalid_bin_dir" {
				t.Fatalf("%s expected==nil = (%+v, %v), want failed/invalid_bin_dir", kind, repNil, errNil)
			}
			repExp, errExp := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{
				Version: "2.2.0",
				SHA256:  strings.Repeat("a", 64),
			})
			if errExp == nil || repExp.Action != "failed" || repExp.Reason != "invalid_bin_dir" {
				t.Fatalf("%s expected!=nil = (%+v, %v), want failed/invalid_bin_dir", kind, repExp, errExp)
			}
		})
	}

	// (c) Inaccessible binDir modes: 0000, 0100, 0600 -> failed (bin_dir_inaccessible).
	if os.Geteuid() != 0 {
		for _, tc := range []struct {
			name string
			mode os.FileMode
		}{
			{"mode_0000", 0o000},
			{"mode_0100", 0o100},
			{"mode_0600", 0o600},
		} {
			t.Run("inaccessible_bin_dir_"+tc.name, func(t *testing.T) {
				env, binDir, _, sha := makeManagedBinEnv(t)
				if err := os.Chmod(binDir, tc.mode); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(binDir, 0o755) })

				repNil, errNil := pm.RepairManagedSymlinkIfOwned(ctx, env)
				if errNil == nil || repNil.Action != "failed" || repNil.Reason != "bin_dir_inaccessible" {
					t.Fatalf("%s expected==nil = (%+v, %v), want failed/bin_dir_inaccessible", tc.name, repNil, errNil)
				}
				repExp, errExp := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{
					Version: "2.2.0",
					SHA256:  sha,
				})
				if errExp == nil || repExp.Action != "failed" || repExp.Reason != "bin_dir_inaccessible" {
					t.Fatalf("%s expected!=nil = (%+v, %v), want failed/bin_dir_inaccessible", tc.name, repExp, errExp)
				}
			})
		}
	}

	// (d) Absent binDir & invalid expected SHA & concurrent superseded SHA mismatch.
	t.Run("absent_bin_dir_and_superseded", func(t *testing.T) {
		tmp := t.TempDir()
		dataHome := filepath.Join(tmp, "xdg-data")
		env := map[string]string{"HOME": tmp, "XDG_DATA_HOME": dataHome, "SHELL": "/bin/zsh"}

		repNil, errNil := pm.RepairManagedSymlinkIfOwned(ctx, env)
		if errNil != nil || repNil.Action != "skipped" || repNil.Reason != "not_managed" {
			t.Fatalf("absent binDir expected==nil = (%+v, %v), want skipped/not_managed", repNil, errNil)
		}
		repExp, errExp := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{
			Version: "2.2.0",
			SHA256:  strings.Repeat("b", 64),
		})
		if errExp != nil || repExp.Action != "skipped" || repExp.Reason != "superseded" {
			t.Fatalf("absent binDir expected!=nil = (%+v, %v), want skipped/superseded", repExp, errExp)
		}
		if _, err := os.Lstat(filepath.Join(dataHome, "agent-hud", "bin")); !os.IsNotExist(err) {
			t.Fatalf("absent binDir should not be created: err=%v", err)
		}

		// Empty/bad SHA fails immediately with invalid_expected_sha.
		repBadSHA, errBadSHA := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{
			Version: "2.2.0",
			SHA256:  "",
		})
		if errBadSHA == nil || repBadSHA.Action != "failed" || repBadSHA.Reason != "invalid_expected_sha" {
			t.Fatalf("empty expected SHA = (%+v, %v), want failed/invalid_expected_sha", repBadSHA, errBadSHA)
		}

		// Concurrent SHA mismatch short-circuits to superseded even when metadata is corrupt.
		env2, binDir2, _, _ := makeManagedBinEnv(t)
		_ = os.WriteFile(filepath.Join(binDir2, ".agent-hud-path-managed.json"), []byte("{corrupt"), 0o600)
		repSup, errSup := pm.RepairManagedSymlinkForUpdate(ctx, env2, port.ExpectedBinaryIdentity{
			Version: "2.2.0",
			SHA256:  strings.Repeat("c", 64),
		})
		if errSup != nil || repSup.Action != "skipped" || repSup.Reason != "superseded" {
			t.Fatalf("mismatched SHA = (%+v, %v), want skipped/superseded", repSup, errSup)
		}
	})
}

func TestInspectPathAndBinaryPreserveCorruptMetadataWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink inspection test")
	}
	env, binDir, stableBin, _ := makeManagedBinEnv(t)
	localBin := filepath.Join(env["HOME"], ".local", "bin")
	if err := os.MkdirAll(localBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(stableBin, filepath.Join(localBin, "agent-hud")); err != nil {
		t.Fatal(err)
	}
	// Corrupt .agent-hud-path-managed.json while effective PATH & symlink remain valid.
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte("{corrupt-meta"), 0o600); err != nil {
		t.Fatal(err)
	}

	pm := paths.NewPathManager()
	pRep := pm.InspectPath(env)
	if !pRep.OK || pRep.Action != "already_in_path" {
		t.Fatalf("InspectPath expected effective PATH preserved, got %+v", pRep)
	}
	if !strings.Contains(pRep.MetadataWarning, "corrupt_metadata") {
		t.Fatalf("InspectPath expected MetadataWarning containing corrupt_metadata, got %+v", pRep)
	}
	rawP, _ := json.Marshal(pRep)
	var pMap map[string]any
	if err := json.Unmarshal(rawP, &pMap); err != nil {
		t.Fatal(err)
	}
	for k := range pMap {
		if strings.EqualFold(k, "metadataWarning") {
			t.Fatalf("PathConfigReport.MetadataWarning leaked into public JSON: %s", string(rawP))
		}
	}

	bm := paths.NewBinaryManager(paths.WithBinaryPathConfigurator(pm))
	bSt := bm.InspectBinary("2.2.0", env)
	if !bSt.PathEffective || !strings.Contains(bSt.MetadataWarning, "corrupt_metadata") {
		t.Fatalf("InspectBinary expected PathEffective=true and MetadataWarning containing corrupt_metadata, got %+v", bSt)
	}
	rawB, _ := json.Marshal(bSt)
	var bMap map[string]any
	if err := json.Unmarshal(rawB, &bMap); err != nil {
		t.Fatal(err)
	}
	for k := range bMap {
		if strings.EqualFold(k, "metadataWarning") {
			t.Fatalf("BinaryStatus.MetadataWarning leaked into public JSON: %s", string(rawB))
		}
	}
}
