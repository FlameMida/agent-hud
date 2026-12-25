package paths_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func isolatedPathEnv(home, dataDir string, extra map[string]string) map[string]string {
	env := map[string]string{
		"HOME":                     home,
		"USERPROFILE":              home,
		"LOCALAPPDATA":             filepath.Join(home, "AppData", "Local"),
		"AGENT_HUD_DATA_DIR":       dataDir,
		"AGENT_HUD_NO_MODIFY_PATH": "",
		"ZDOTDIR":                  "",
		"SHELL":                    "/bin/zsh",
		"PATH":                     "/usr/bin:/bin",
	}
	for k, v := range extra {
		env[k] = v
	}
	return env
}

func setupManagedStableBinary(t *testing.T, dataDir, goos, version, publishGenID string) (string, string) {
	t.Helper()
	binName := "agent-hud"
	if goos == "windows" {
		binName = "agent-hud.exe"
	}
	binDir := filepath.Join(dataDir, "bin")
	binPath, content := makeMockBinary(t, binDir, binName, version)
	sha := sha256Hex(content)
	meta := map[string]any{
		"schemaVersion":   1,
		"binaryName":      binName,
		"sha256":          sha,
		"installedAtUnix": 1700000000,
	}
	if publishGenID != "" {
		meta["publishGenId"] = publishGenID
	}
	raw, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return binPath, sha
}

func TestPathDataDirValidationAndEmptyStableBinaryPath(t *testing.T) {
	// Empty env -> StableBinaryPath MUST return "" (never bare "agent-hud" or "agent-hud.exe").
	if got := paths.StableBinaryPath(map[string]string{}); got != "" {
		t.Fatalf("StableBinaryPath(empty) = %q, want empty string", got)
	}

	// Ensure envVal never falls back to process os.Getenv when explicit env map is passed.
	t.Setenv("AGENT_HUD_DATA_DIR", filepath.Join(t.TempDir(), "from-process-env"))
	if got := paths.DataDir(map[string]string{}); got != "" {
		t.Fatalf("DataDir(empty explicit map) = %q, want empty string (must not fall back to os.Getenv)", got)
	}

	tmp := t.TempDir()
	validXDG := filepath.Join(tmp, "xdg")

	// Relative AGENT_HUD_DATA_DIR and Windows drive-relative C:rel MUST fail closed immediately
	// and NEVER fall back to XDG_DATA_HOME or HOME.
	for _, bad := range []string{"rel/dir", "C:rel", "   ", "/bad\npath", "/bad\x00path"} {
		env := map[string]string{
			"AGENT_HUD_DATA_DIR": bad,
			"XDG_DATA_HOME":      validXDG,
			"HOME":               tmp,
			"LOCALAPPDATA":       tmp,
		}
		if dd := paths.DataDir(env); dd != "" {
			t.Fatalf("DataDir(%q) = %q, want empty string (no fallback to HOME/XDG)", bad, dd)
		}
		if _, err := paths.ValidateDataDirEnv(env); err == nil {
			t.Fatalf("ValidateDataDirEnv(%q) succeeded, want error", bad)
		}
	}

	// Valid absolute AGENT_HUD_DATA_DIR with trailing space MUST be preserved verbatim without TrimSpace.
	if runtime.GOOS != "windows" {
		trailingSpaceDir := filepath.Join(tmp, "data with trailing ")
		env := map[string]string{
			"AGENT_HUD_DATA_DIR": trailingSpaceDir,
			"HOME":               tmp,
		}
		got, err := paths.ValidateDataDirEnv(env)
		if err != nil {
			t.Fatalf("ValidateDataDirEnv(trailing space) error = %v", err)
		}
		if got != trailingSpaceDir {
			t.Fatalf("ValidateDataDirEnv(trailing space) = %q, want verbatim %q", got, trailingSpaceDir)
		}
		if dd := paths.DataDir(env); dd != trailingSpaceDir {
			t.Fatalf("DataDir(trailing space) = %q, want verbatim %q", dd, trailingSpaceDir)
		}
		wantStable := filepath.Join(trailingSpaceDir, "bin", "agent-hud")
		if sp := paths.StableBinaryPath(env); sp != wantStable {
			t.Fatalf("StableBinaryPath(trailing space) = %q, want %q", sp, wantStable)
		}
	}
}

func TestPathManager_WindowsHKCUExpandSZIdempotentOwnershipAndLockFreeBroadcast(t *testing.T) {
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	dataDir := filepath.Join(tmp, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	stableBin, sha1 := setupManagedStableBinary(t, dataDir, "windows", "2.0.2", "1111222233334444")
	stableDir := filepath.Dir(stableBin)

	// 1. Disallow real Windows registry guard fails when no memory store is injected.
	guardPM := paths.NewPathManager(
		paths.WithPathGOOS("windows"),
		paths.WithDisallowRealWindowsRegistry(),
	)
	env := isolatedPathEnv(home, dataDir, map[string]string{"SHELL": ""})
	if rep, err := guardPM.InstallPath(context.Background(), env, port.PathInstallOptions{}); err == nil || rep.OK {
		t.Fatalf("expected real Windows registry guard to fail, got rep=%+v err=%v", rep, err)
	}

	// 2. Memory winEnvPathStore with REG_EXPAND_SZ containing %USERPROFILE%\bin.
	winStore := paths.NewMemoryWinEnvPathStore(`%USERPROFILE%\bin`, paths.WinRegExpandSZ)
	lockPath := filepath.Join(env["LOCALAPPDATA"], "agent-hud", "path-user.lock")
	pubLockPath := filepath.Join(dataDir, "bin", "agent-hud-publish.flock")

	broadcastSawUnlocked := false
	winStore.OnBroadcast = func(ctx context.Context) (bool, error) {
		// Verify both PATH Shared Lock and bin/agent-hud-publish.flock are released before broadcast!
		uPath, acqPath, errPath := paths.TryAcquireFileLock(lockPath)
		if errPath != nil || !acqPath {
			t.Errorf("PATH shared lock was still held during BroadcastEnvChange (acq=%v err=%v)", acqPath, errPath)
			return false, nil
		}
		uPath()
		uPub, acqPub, errPub := paths.TryAcquireFileLock(pubLockPath)
		if errPub != nil || !acqPub {
			t.Errorf("publish.flock was still held during BroadcastEnvChange (acq=%v err=%v)", acqPub, errPub)
			return false, nil
		}
		uPub()
		broadcastSawUnlocked = true
		return true, nil
	}

	pm := paths.NewPathManager(
		paths.WithPathGOOS("windows"),
		paths.WithWinEnvPathStore(winStore),
		paths.WithDisallowRealWindowsRegistry(),
	)

	// First install: appends <DataDir>\bin, keeps REG_EXPAND_SZ, records addedByAgentHUD=true, broadcasts after unlock.
	rep1, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
	if err != nil || !rep1.OK {
		t.Fatalf("first Windows InstallPath = (%+v, %v)", rep1, err)
	}
	if !rep1.BroadcastSent || !broadcastSawUnlocked {
		t.Fatalf("expected BroadcastSent=true after releasing locks, got sent=%v unlocked=%v", rep1.BroadcastSent, broadcastSawUnlocked)
	}
	val, vType, exists, _ := winStore.ReadUserPath()
	if !exists || vType != paths.WinRegExpandSZ {
		t.Fatalf("registry type = %d (exists=%v), want REG_EXPAND_SZ (%d)", vType, exists, paths.WinRegExpandSZ)
	}
	if !strings.Contains(val, `%USERPROFILE%\bin`) || !strings.Contains(val, stableDir) {
		t.Fatalf("registry Path = %q, want both %%USERPROFILE%%\\bin and %q", val, stableDir)
	}

	snap1, ok1, err := pm.SnapshotManagedPath(env)
	if err != nil || !ok1 || snap1 == nil {
		t.Fatalf("SnapshotManagedPath 1 = (%+v, %v, %v)", snap1, ok1, err)
	}
	if snap1.WindowsUserPath == nil || !snap1.WindowsUserPath.AddedByAgentHUD {
		t.Fatalf("expected AddedByAgentHUD=true, got %+v", snap1.WindowsUserPath)
	}
	if snap1.BinarySHA256 != sha1 || len(snap1.InstallGenID) != 16 {
		t.Fatalf("unexpected manifest 1: %+v", snap1)
	}

	// Second idempotent install (same binary): keeps addedByAgentHUD=true and same installGenId.
	rep2, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
	if err != nil || !rep2.OK {
		t.Fatalf("second Windows InstallPath = (%+v, %v)", rep2, err)
	}
	snap2, ok2, err := pm.SnapshotManagedPath(env)
	if err != nil || !ok2 || snap2.WindowsUserPath == nil || !snap2.WindowsUserPath.AddedByAgentHUD {
		t.Fatalf("second install must preserve AddedByAgentHUD=true, got %+v", snap2)
	}
	if snap2.InstallGenID != snap1.InstallGenID {
		t.Fatalf("idempotent rerun unexpectedly rotated installGenId: %q -> %q", snap1.InstallGenID, snap2.InstallGenID)
	}

	// Third install after binary SHA-256 changes: keeps addedByAgentHUD=true AND rotates installGenId!
	_, sha2 := setupManagedStableBinary(t, dataDir, "windows", "2.0.3", "5555666677778888")
	rep3, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
	if err != nil || !rep3.OK {
		t.Fatalf("third Windows InstallPath = (%+v, %v)", rep3, err)
	}
	snap3, ok3, err := pm.SnapshotManagedPath(env)
	if err != nil || !ok3 || snap3.WindowsUserPath == nil || !snap3.WindowsUserPath.AddedByAgentHUD {
		t.Fatalf("third install must keep AddedByAgentHUD=true, got %+v", snap3)
	}
	if snap3.BinarySHA256 != sha2 || snap3.InstallGenID == snap1.InstallGenID {
		t.Fatalf("expected installGenId rotation on binary SHA change: old=%q new=%q sha=%q", snap1.InstallGenID, snap3.InstallGenID, snap3.BinarySHA256)
	}

	// Uninstall: removes only <DataDir>\bin, keeps %USERPROFILE%\bin and REG_EXPAND_SZ.
	unRep, err := pm.UninstallPath(context.Background(), env)
	if err != nil || !unRep.OK || unRep.Action != "removed" {
		t.Fatalf("Windows UninstallPath = (%+v, %v)", unRep, err)
	}
	valAfter, vTypeAfter, _, _ := winStore.ReadUserPath()
	if vTypeAfter != paths.WinRegExpandSZ {
		t.Fatalf("after uninstall type = %d, want REG_EXPAND_SZ", vTypeAfter)
	}
	if valAfter != `%USERPROFILE%\bin` {
		t.Fatalf("after uninstall Path = %q, want %%USERPROFILE%%\\bin", valAfter)
	}

	// 3. Pre-existing entry (no prior managed record) -> REG_SZ literal comparison, addedByAgentHUD=false, uninstall preserves.
	winStoreSZ := paths.NewMemoryWinEnvPathStore(stableDir+`;%USERPROFILE%\bin`, paths.WinRegSZ)
	pmSZ := paths.NewPathManager(
		paths.WithPathGOOS("windows"),
		paths.WithWinEnvPathStore(winStoreSZ),
		paths.WithDisallowRealWindowsRegistry(),
	)
	repSZ, err := pmSZ.InstallPath(context.Background(), env, port.PathInstallOptions{})
	if err != nil || !repSZ.OK {
		t.Fatalf("REG_SZ InstallPath = (%+v, %v)", repSZ, err)
	}
	snapSZ, okSZ, _ := pmSZ.SnapshotManagedPath(env)
	if !okSZ || snapSZ.WindowsUserPath == nil || snapSZ.WindowsUserPath.AddedByAgentHUD {
		t.Fatalf("pre-existing entry must record AddedByAgentHUD=false, got %+v", snapSZ)
	}
	unRepSZ, err := pmSZ.UninstallPath(context.Background(), env)
	if err != nil || !unRepSZ.OK {
		t.Fatalf("REG_SZ UninstallPath = (%+v, %v)", unRepSZ, err)
	}
	valSZAfter, vTypeSZAfter, _, _ := winStoreSZ.ReadUserPath()
	if vTypeSZAfter != paths.WinRegSZ || !strings.Contains(valSZAfter, stableDir) {
		t.Fatalf("pre-existing entry must be preserved on uninstall, got val=%q type=%d", valSZAfter, vTypeSZAfter)
	}

	// 4. Semicolon in DataDir rejected on Windows.
	semiDataDir := filepath.Join(tmp, "bad;data")
	_, _ = setupManagedStableBinary(t, semiDataDir, "windows", "2.0.2", "aaaa1111bbbb2222")
	semiEnv := isolatedPathEnv(home, semiDataDir, map[string]string{"SHELL": ""})
	repSemi, errSemi := pm.InstallPath(context.Background(), semiEnv, port.PathInstallOptions{})
	if errSemi == nil || repSemi.OK {
		t.Fatalf("semicolon in Windows DataDir must be rejected, got rep=%+v err=%v", repSemi, errSemi)
	}
}

func TestPathManager_POSIXThreeStateSymlinkRCRaceCrossDataDirAndMetaRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink/rc tests run on Unix")
	}

	t.Run("symlink_four_state_and_final_remove_race", func(t *testing.T) {
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		dataDir := filepath.Join(tmp, "data")
		localBin := filepath.Join(home, ".local", "bin")
		if err := os.MkdirAll(localBin, 0o755); err != nil {
			t.Fatal(err)
		}
		env := isolatedPathEnv(home, dataDir, map[string]string{
			"PATH": localBin + ":/usr/bin:/bin",
		})
		pm := paths.NewPathManager(paths.WithPathGOOS("linux"))

		// 1) Missing stable binary with existing dangling symlink -> stable_binary_missing, zero deletion of symlink!
		linkPath := filepath.Join(localBin, "agent-hud")
		danglingTarget := filepath.Join(dataDir, "bin", "agent-hud")
		if err := os.Symlink(danglingTarget, linkPath); err != nil {
			t.Fatal(err)
		}
		repMiss, errMiss := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if errMiss == nil || repMiss.OK || repMiss.Reason != "stable_binary_missing" {
			t.Fatalf("missing binary InstallPath = (%+v, %v), want stable_binary_missing", repMiss, errMiss)
		}
		if _, lErr := os.Lstat(linkPath); lErr != nil {
			t.Fatalf("dangling symlink was touched when stable binary missing: %v", lErr)
		}
		_ = os.Remove(linkPath)

		// Now install real stable binary.
		stableBin, _ := setupManagedStableBinary(t, dataDir, "linux", "2.0.2", "aaaa111122223333")

		// 2) Foreign regular file -> skipped_foreign, untouched.
		if err := os.WriteFile(linkPath, []byte("foreign-binary"), 0o755); err != nil {
			t.Fatal(err)
		}
		repForeign, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repForeign.OK || repForeign.SymlinkAction != "skipped_foreign" {
			t.Fatalf("foreign regular file = (%+v, %v), want skipped_foreign", repForeign, err)
		}
		raw, _ := os.ReadFile(linkPath)
		if string(raw) != "foreign-binary" {
			t.Fatalf("foreign regular file modified: %q", string(raw))
		}
		_ = os.Remove(linkPath)

		// 3) Unmanaged lexically-equivalent dangling symlink (no path metadata!) -> skipped_foreign, ZERO deletion!
		// Build without filepath.Clean so "missing/.." stays in the symlink target and is truly dangling.
		lexicalTarget := filepath.Join(dataDir, "bin") + "/missing/../agent-hud"
		if err := os.Symlink(lexicalTarget, linkPath); err != nil {
			t.Fatal(err)
		}
		repLex, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repLex.OK || repLex.SymlinkAction != "skipped_foreign" {
			t.Fatalf("unmanaged lexical dangling symlink = (%+v, %v), want skipped_foreign", repLex, err)
		}
		gotTarget, rErr := os.Readlink(linkPath)
		if rErr != nil || gotTarget != lexicalTarget {
			t.Fatalf("unmanaged lexical dangling symlink was removed or altered: target=%q err=%v", gotTarget, rErr)
		}
		_ = os.Remove(linkPath)

		// 4) Valid install creates symlink, second call is up_to_date.
		repOK, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repOK.OK || repOK.SymlinkAction != "created" {
			t.Fatalf("valid install = (%+v, %v), want created", repOK, err)
		}
		repUp, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repUp.OK || repUp.SymlinkAction != "up_to_date" {
			t.Fatalf("second install = (%+v, %v), want up_to_date", repUp, err)
		}

		// 5) Managed dangling symlink repair with hook replacing symlink with foreign file right before root.Remove.
		// Point symlink to an old non-existent target AND register that exact target in .agent-hud-path-managed.json.
		oldDeadTarget := filepath.Join(dataDir, "bin", "old-missing-agent-hud")
		_ = os.Remove(linkPath)
		if err := os.Symlink(oldDeadTarget, linkPath); err != nil {
			t.Fatal(err)
		}
		metaPath := filepath.Join(dataDir, "bin", ".agent-hud-path-managed.json")
		metaRaw, _ := os.ReadFile(metaPath)
		var metaMap map[string]any
		_ = json.Unmarshal(metaRaw, &metaMap)
		metaMap["symlinkTarget"] = oldDeadTarget
		updatedMeta, _ := json.Marshal(metaMap)
		if err := os.WriteFile(metaPath, updatedMeta, 0o600); err != nil {
			t.Fatal(err)
		}

		racePM := paths.NewPathManager(
			paths.WithPathGOOS("linux"),
			paths.WithBeforeSymlinkRemoveHook(func(p string) {
				// Simulate concurrent replacement with a foreign regular file right before final verification & root.Remove!
				_ = os.Remove(p)
				_ = os.WriteFile(p, []byte("concurrent-foreign"), 0o755)
			}),
		)
		repRace, err := racePM.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repRace.OK || repRace.SymlinkAction != "skipped_foreign" {
			t.Fatalf("symlink remove race = (%+v, %v), want skipped_foreign", repRace, err)
		}
		gotForeign, rErr := os.ReadFile(linkPath)
		if rErr != nil || string(gotForeign) != "concurrent-foreign" {
			t.Fatalf("concurrent foreign file was removed during broken symlink repair: content=%q err=%v", string(gotForeign), rErr)
		}

		// Clean up foreign file and verify normal managed broken-link repair works when undisturbed.
		_ = os.Remove(linkPath)
		if err := os.Symlink(oldDeadTarget, linkPath); err != nil {
			t.Fatal(err)
		}
		repRepair, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repRepair.OK || repRepair.SymlinkAction != "repaired" {
			t.Fatalf("normal broken managed symlink repair = (%+v, %v), want repaired", repRepair, err)
		}
		repairedTarget, _ := os.Readlink(linkPath)
		if repairedTarget != stableBin {
			t.Fatalf("repaired symlink target = %q, want %q", repairedTarget, stableBin)
		}
	})

	t.Run("rc_symlink_concurrent_edit_fish_foreign_block_drift_and_meta_rollback", func(t *testing.T) {
		tmp := t.TempDir()
		home := filepath.Join(tmp, "home")
		dataDir := filepath.Join(tmp, "data")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		_, _ = setupManagedStableBinary(t, dataDir, "darwin", "2.0.2", "bbbb111122223333")
		env := isolatedPathEnv(home, dataDir, map[string]string{
			"SHELL": "/bin/zsh",
			"PATH":  "/usr/bin:/bin",
		})

		// 1) Symlink ~/.zshrc -> skipped_symlink, untouched.
		realTarget := filepath.Join(tmp, "external-zshrc")
		if err := os.WriteFile(realTarget, []byte("export FOO=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.Symlink(realTarget, zshrc); err != nil {
			t.Fatal(err)
		}
		pm := paths.NewPathManager(paths.WithPathGOOS("darwin"))
		repSym, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repSym.OK || repSym.RCAction != "skipped_symlink" {
			t.Fatalf("symlink .zshrc = (%+v, %v), want skipped_symlink", repSym, err)
		}
		_ = os.Remove(zshrc)

		// 2) Concurrent editor modification right before root.Rename -> skipped_concurrent_modification, editor save preserved!
		if err := os.WriteFile(zshrc, []byte("export A=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		racePM := paths.NewPathManager(
			paths.WithPathGOOS("darwin"),
			paths.WithBeforeRCCommitHook(func(p string) {
				_ = os.WriteFile(p, []byte("export A=1\n# editor saved concurrently\n"), 0o600)
			}),
		)
		repEditRace, err := racePM.InstallPath(context.Background(), env, port.PathInstallOptions{})
		if err != nil || !repEditRace.OK || repEditRace.RCAction != "skipped_concurrent_modification" {
			t.Fatalf("concurrent rc edit = (%+v, %v), want skipped_concurrent_modification", repEditRace, err)
		}
		gotRC, _ := os.ReadFile(zshrc)
		if !strings.Contains(string(gotRC), "# editor saved concurrently") || strings.Contains(string(gotRC), "# >>> agent-hud >>>") {
			t.Fatalf("editor concurrent edit was overwritten: %q", string(gotRC))
		}

		// 3) Unmarked conf.d/agent-hud.fish -> skipped_foreign; managed agent-hud.fish deleted on uninstall when empty.
		fishDir := filepath.Join(home, ".config", "fish", "conf.d")
		if err := os.MkdirAll(fishDir, 0o700); err != nil {
			t.Fatal(err)
		}
		fishFile := filepath.Join(fishDir, "agent-hud.fish")
		if err := os.WriteFile(fishFile, []byte("set -gx CUSTOM 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		fishEnv := isolatedPathEnv(home, dataDir, map[string]string{
			"SHELL": "/usr/local/bin/fish",
			"PATH":  "/usr/bin:/bin",
		})
		repFishForeign, err := pm.InstallPath(context.Background(), fishEnv, port.PathInstallOptions{})
		if err != nil || !repFishForeign.OK || repFishForeign.RCAction != "skipped_foreign" {
			t.Fatalf("unmarked agent-hud.fish = (%+v, %v), want skipped_foreign", repFishForeign, err)
		}
		_ = os.Remove(fishFile)
		repFishOK, err := pm.InstallPath(context.Background(), fishEnv, port.PathInstallOptions{})
		if err != nil || !repFishOK.OK || repFishOK.RCAction != "created" {
			t.Fatalf("managed agent-hud.fish install = (%+v, %v), want created", repFishOK, err)
		}
		unFish, err := pm.UninstallPath(context.Background(), fishEnv)
		if err != nil || !unFish.OK || unFish.Action != "removed" {
			t.Fatalf("managed agent-hud.fish uninstall = (%+v, %v), want removed", unFish, err)
		}
		if _, err := os.Lstat(fishFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected dedicated agent-hud.fish to be deleted when empty after uninstall, err=%v", err)
		}

		// 4) User modifies inside managed block (blockSha256 mismatch) -> uninstall preserves file!
		if err := os.WriteFile(zshrc, []byte("export BASE=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if rep, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{}); err != nil || !rep.OK {
			t.Fatalf("install zshrc = (%+v, %v)", rep, err)
		}
		rcBytes, _ := os.ReadFile(zshrc)
		drifted := strings.Replace(string(rcBytes), "# <<< agent-hud <<<", "# user tweak\n# <<< agent-hud <<<", 1)
		if err := os.WriteFile(zshrc, []byte(drifted), 0o600); err != nil {
			t.Fatal(err)
		}
		unDrift, err := pm.UninstallPath(context.Background(), env)
		if err != nil || !unDrift.OK {
			t.Fatalf("uninstall drifted block = (%+v, %v)", unDrift, err)
		}
		rcAfterDrift, _ := os.ReadFile(zshrc)
		if string(rcAfterDrift) != drifted {
			t.Fatalf("drifted managed block was modified on uninstall: %q", string(rcAfterDrift))
		}
		if len(unDrift.PreservedPaths) == 0 {
			t.Fatalf("expected drifted .zshrc in PreservedPaths, got %+v", unDrift)
		}

		// 5) Metadata write failure rolls back newly written symlink and rc block!
		tmp2 := t.TempDir()
		home2 := filepath.Join(tmp2, "home")
		data2 := filepath.Join(tmp2, "data")
		if err := os.MkdirAll(home2, 0o700); err != nil {
			t.Fatal(err)
		}
		_, _ = setupManagedStableBinary(t, data2, "darwin", "2.0.2", "cccc111122223333")
		zshrc2 := filepath.Join(home2, ".zshrc")
		origContent := "export KEEP=1\n"
		if err := os.WriteFile(zshrc2, []byte(origContent), 0o600); err != nil {
			t.Fatal(err)
		}
		env2 := isolatedPathEnv(home2, data2, map[string]string{
			"SHELL": "/bin/zsh",
			"PATH":  "/usr/bin:/bin",
		})
		failMetaPM := paths.NewPathManager(
			paths.WithPathGOOS("darwin"),
			paths.WithBeforeMetaWriteHook(func() error {
				return errors.New("simulated disk full on metadata write")
			}),
		)
		repFailMeta, errFailMeta := failMetaPM.InstallPath(context.Background(), env2, port.PathInstallOptions{})
		if errFailMeta == nil || repFailMeta.OK {
			t.Fatalf("expected metadata write error, got rep=%+v err=%v", repFailMeta, errFailMeta)
		}
		if _, err := os.Lstat(filepath.Join(home2, ".local", "bin", "agent-hud")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected newly created symlink to be rolled back on metadata write failure, err=%v", err)
		}
		gotRC2, _ := os.ReadFile(zshrc2)
		if string(gotRC2) != origContent {
			t.Fatalf("expected .zshrc to be rolled back to %q, got %q", origContent, string(gotRC2))
		}
	})

	t.Run("cross_datadir_different_tmpdir_concurrent_shared_lock", func(t *testing.T) {
		tmp := t.TempDir()
		home := filepath.Join(tmp, "shared-home")
		if err := os.MkdirAll(home, 0o700); err != nil {
			t.Fatal(err)
		}
		dataA := filepath.Join(tmp, "data-a")
		dataB := filepath.Join(tmp, "data-b")
		_, _ = setupManagedStableBinary(t, dataA, "darwin", "2.0.2", "aaaa000011112222")
		_, _ = setupManagedStableBinary(t, dataB, "darwin", "2.0.2", "bbbb000011112222")

		envA := isolatedPathEnv(home, dataA, map[string]string{
			"TMPDIR": filepath.Join(tmp, "tmp-a"),
			"SHELL":  "/bin/zsh",
			"PATH":   "/usr/bin:/bin",
		})
		envB := isolatedPathEnv(home, dataB, map[string]string{
			"TMPDIR": filepath.Join(tmp, "tmp-b"),
			"SHELL":  "/bin/zsh",
			"PATH":   "/usr/bin:/bin",
		})
		zshrc := filepath.Join(home, ".zshrc")
		if err := os.WriteFile(zshrc, []byte("export PRE=1\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		pm := paths.NewPathManager(paths.WithPathGOOS("darwin"))
		var wg sync.WaitGroup
		errs := make(chan error, 8)
		for i := 0; i < 4; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				if _, err := pm.InstallPath(context.Background(), envA, port.PathInstallOptions{}); err != nil {
					errs <- err
				}
			}()
			go func() {
				defer wg.Done()
				if _, err := pm.InstallPath(context.Background(), envB, port.PathInstallOptions{}); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatalf("concurrent InstallPath error: %v", e)
		}
		raw, err := os.ReadFile(zshrc)
		if err != nil {
			t.Fatal(err)
		}
		content := string(raw)
		if strings.Count(content, "# >>> agent-hud >>>") != 1 || strings.Count(content, "# <<< agent-hud <<<") != 1 {
			t.Fatalf("corrupted .zshrc after cross-DataDir concurrent runs:\n%s", content)
		}
	})
}

func TestPathManager_ReviewFixes_EmptyExpectedSHAWindowsDriftAndGuard(t *testing.T) {
	ctx := context.Background()

	t.Run("repair_for_update_fails_closed_on_empty_sha_or_unmanaged_meta", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX symlink subtest")
		}
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		env := isolatedPathEnv(tmp, dd, nil)
		stablePath, stableSHA := setupManagedStableBinary(t, dd, runtime.GOOS, "2.0.3", "1111222233334444")

		pm := paths.NewPathManager(
			paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
			paths.WithDisallowRealWindowsRegistry(),
		)
		if rep, err := pm.InstallPath(ctx, env, port.PathInstallOptions{}); err != nil || !rep.OK {
			t.Fatalf("InstallPath: rep=%+v err=%v", rep, err)
		}
		linkPath := filepath.Join(tmp, ".local", "bin", "agent-hud")
		_ = os.Remove(linkPath)

		// 1. Empty ExpectedSHA256 MUST fail closed without repairing symlink!
		repEmpty, errEmpty := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{Version: "2.0.3", SHA256: ""})
		if errEmpty == nil && repEmpty.Action == "installed" {
			t.Fatalf("RepairManagedSymlinkForUpdate with empty SHA256 must fail closed, got rep=%+v err=%v", repEmpty, errEmpty)
		}
		if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
			t.Fatalf("symlink should NOT be recreated when ExpectedSHA256 is empty")
		}

		// 2. Corrupt/mismatched .agent-hud-managed.json (even though stable binary bytes match stableSHA) -> superseded / no repair!
		_ = os.WriteFile(filepath.Join(dd, "bin", ".agent-hud-managed.json"), []byte(`{"schemaVersion":1,"binaryName":"agent-hud","sha256":"`+strings.Repeat("0", 64)+`","installedAtUnix":1700000000}`), 0o600)
		repMismatch, _ := pm.RepairManagedSymlinkForUpdate(ctx, env, port.ExpectedBinaryIdentity{Version: "2.0.3", SHA256: stableSHA})
		if repMismatch.Action == "installed" || repMismatch.SymlinkAction == "created" {
			t.Fatalf("RepairManagedSymlinkForUpdate must verify .agent-hud-managed.json ownership, got %+v (stable=%s)", repMismatch, stablePath)
		}
		if _, err := os.Lstat(linkPath); !os.IsNotExist(err) {
			t.Fatalf("symlink should NOT be recreated when .agent-hud-managed.json does not match live binary")
		}
	})

	t.Run("inspect_path_surfaces_disallow_real_windows_registry_guard", func(t *testing.T) {
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		env := isolatedPathEnv(tmp, dd, nil)
		pm := paths.NewPathManager(
			paths.WithPathGOOS("windows"),
			paths.WithDisallowRealWindowsRegistry(),
		)
		rep := pm.InspectPath(env)
		if rep.OK || rep.Action != "failed" || rep.Reason != "registry_guard" {
			t.Fatalf("InspectPath must surface disallowRealWinReg guard failure instead of swallowing, got %+v", rep)
		}
	})

	t.Run("windows_install_reports_drift_when_prev_meta_entry_differs", func(t *testing.T) {
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		env := isolatedPathEnv(tmp, dd, nil)
		_, stableSHA := setupManagedStableBinary(t, dd, "windows", "2.0.3", "1111222233334444")
		binDir := filepath.Join(dd, "bin")

		// Pre-write managed path metadata recording a DIFFERENT prior WindowsUserPath entry!
		prev := map[string]any{
			"schemaVersion":      1,
			"installGenId":       "aaaabbbbccccdddd",
			"binarySha256":       stableSHA,
			"binaryPublishGenId": "1111222233334444",
			"goos":               "windows",
			"rcFiles":            []any{},
			"windowsUserPath": map[string]any{
				"entry":           filepath.Join(tmp, "old-location", "bin"),
				"addedByAgentHUD": true,
			},
		}
		raw, _ := json.Marshal(prev)
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), raw, 0o600)

		winMem := paths.NewMemoryWinEnvPathStore(filepath.Join(tmp, "old-location", "bin"), paths.WinRegExpandSZ)
		pm := paths.NewPathManager(
			paths.WithPathGOOS("windows"),
			paths.WithWinEnvPathStore(winMem),
			paths.WithDisallowRealWindowsRegistry(),
		)
		rep, err := pm.InstallPath(ctx, env, port.PathInstallOptions{})
		if err != nil {
			t.Fatalf("InstallPath windows drift: %v (rep=%+v)", err, rep)
		}
		if len(rep.ManualFollowups) == 0 {
			t.Fatalf("expected drift manualFollowup when previous WindowsUserPath entry differs, got %+v", rep)
		}
	})

	t.Run("relative_zdotdir_falls_back_to_home_instead_of_cwd", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX ZDOTDIR subtest")
		}
		tmp := t.TempDir()
		dd := filepath.Join(tmp, "data")
		env := isolatedPathEnv(tmp, dd, map[string]string{
			"SHELL":   "/bin/zsh",
			"ZDOTDIR": "relative-zdotdir",
		})
		setupManagedStableBinary(t, dd, runtime.GOOS, "2.0.3", "1111222233334444")
		pm := paths.NewPathManager(
			paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)),
			paths.WithDisallowRealWindowsRegistry(),
		)
		rep, err := pm.InstallPath(ctx, env, port.PathInstallOptions{})
		if err != nil || !rep.OK {
			t.Fatalf("InstallPath with relative ZDOTDIR: rep=%+v err=%v", rep, err)
		}
		wantRC := filepath.Join(tmp, ".zshrc")
		if len(rep.RCFiles) != 1 || rep.RCFiles[0] != wantRC {
			t.Fatalf("expected relative ZDOTDIR to fall back to %q, got RCFiles=%v", wantRC, rep.RCFiles)
		}
	})
}
