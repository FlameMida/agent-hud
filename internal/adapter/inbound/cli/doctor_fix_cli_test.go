package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCLIDoctorFixJSONExitCodes(t *testing.T) {
	tmp := t.TempDir()
	cfgHome := filepath.Join(tmp, "cfg")
	cacheHome := filepath.Join(tmp, "cache")
	dataHome := filepath.Join(tmp, "data")
	wsDir := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sockPath := newTestCLISocketPath(t, "ahfix")

	env := map[string]string{
		"HOME":                   tmp,
		"XDG_CONFIG_HOME":        cfgHome,
		"XDG_CACHE_HOME":         cacheHome,
		"XDG_DATA_HOME":          dataHome,
		"PI_CODING_AGENT_DIR":    filepath.Join(tmp, "pi-agent"),
		"CODEX_HOME":             filepath.Join(tmp, "codex-home"),
		"ANTIGRAVITY_HOOKS_PATH": filepath.Join(tmp, ".gemini", "config", "hooks.json"),
		"AGENT_HUD_SOCKET":       sockPath,
		"PWD":                    wsDir,
	}

	// Prepare an orphan temp file and an owned Agy statusLine missing hooks.
	cacheDir := filepath.Join(cacheHome, "agent-hud")
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphanPath := filepath.Join(cacheDir, ".tmp-cli-orphan")
	if err := os.WriteFile(orphanPath, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldMod := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(orphanPath, oldMod, oldMod); err != nil {
		t.Fatal(err)
	}

	agySettingsPath := filepath.Join(tmp, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(agySettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agySettingsPath, []byte(`{"statusLine":{"type":"command","command":"/usr/local/bin/agent-hud render --host agy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. doctor --fix --json succeeds with exit code 0 and structured port.RepairReport JSON.
	var out, errBuf bytes.Buffer
	code := cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --fix --json exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var rep port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal RepairReport JSON: %v (raw=%s)", err, out.String())
	}
	if !rep.OK || !rep.PostReport.OK {
		t.Fatalf("expected RepairReport OK=true, got %+v", rep)
	}
	foundOrphanFixed := false
	foundAgyHooksFixed := false
	for _, a := range rep.Actions {
		if a.ID == "orphans.sweep" && a.Status == "fixed" {
			foundOrphanFixed = true
		}
		if a.ID == "host.agy.hooks" && a.Status == "fixed" {
			foundAgyHooksFixed = true
		}
	}
	if !foundOrphanFixed || !foundAgyHooksFixed {
		t.Fatalf("expected orphans.sweep and host.agy.hooks fixed, got %+v", rep.Actions)
	}

	// 2. Second run is idempotent -> exit 0 and every action is "skipped".
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("second doctor --fix --json exit = %d, want 0", code)
	}
	var rep2 port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &rep2); err != nil {
		t.Fatalf("unmarshal second RepairReport: %v", err)
	}
	if !rep2.OK {
		t.Fatalf("expected second RepairReport OK=true, got %+v", rep2)
	}
	for _, a := range rep2.Actions {
		if a.Status != "skipped" {
			t.Fatalf("expected all actions skipped on second run, got %+v", a)
		}
	}

	// 3. Corrupt global config.jsonc with NO undo -> exit code 1, ok=false, corrupt original preserved.
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	corruptRaw := `{ "preset": "full", BROKEN`
	cfgPath := filepath.Join(cfgDir, "config.jsonc")
	if err := os.WriteFile(cfgPath, []byte(corruptRaw), 0o600); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
	if code != 1 {
		t.Fatalf("doctor --fix --json with unrecoverable corrupt config exit = %d, want 1 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var repFail port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &repFail); err != nil {
		t.Fatalf("unmarshal failed RepairReport: %v", err)
	}
	if repFail.OK {
		t.Fatalf("expected repFail.OK=false, got %+v", repFail)
	}
	foundConfigFailed := false
	for _, a := range repFail.Actions {
		if a.ID == "config.recover" && a.Status == "failed" {
			foundConfigFailed = true
		}
	}
	if !foundConfigFailed {
		t.Fatalf("expected config.recover=failed, got %+v", repFail.Actions)
	}
	stillCorrupt, _ := os.ReadFile(cfgPath)
	if string(stillCorrupt) != corruptRaw {
		t.Fatalf("corrupt config modified despite failing repair: %q", string(stillCorrupt))
	}

	// 4. Provide valid config.undo.jsonc -> doctor --fix --host agy --json restores config, returns exit 0, scopes hosts to agy.
	if err := os.WriteFile(filepath.Join(cfgDir, "config.undo.jsonc"), []byte("{\"preset\":\"minimal\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--host", "agy", "--json"}, nil, &out, &errBuf, env)
	if code != 0 {
		t.Fatalf("doctor --fix with valid undo exit = %d, want 0 (stdout=%s stderr=%s)", code, out.String(), errBuf.String())
	}
	var repRecovered port.RepairReport
	if err := json.Unmarshal(out.Bytes(), &repRecovered); err != nil {
		t.Fatalf("unmarshal recovered RepairReport: %v", err)
	}
	if !repRecovered.OK || !repRecovered.PostReport.ConfigValid {
		t.Fatalf("expected OK=true ConfigValid=true, got %+v", repRecovered)
	}
	if len(repRecovered.PostReport.Hosts) != 1 || repRecovered.PostReport.Hosts[0].Host != "agy" {
		t.Fatalf("expected --host agy scoped postReport, got %+v", repRecovered.PostReport.Hosts)
	}

	// 5. Invalid --host returns exit 2.
	out.Reset()
	errBuf.Reset()
	code = cli.Run(context.Background(), []string{"doctor", "--fix", "--host", "unknown"}, nil, &out, &errBuf, env)
	if code != 2 {
		t.Fatalf("doctor --fix --host unknown exit = %d, want 2", code)
	}
	if !strings.Contains(errBuf.String(), "invalid host filter") {
		t.Fatalf("expected invalid host filter message, got %q", errBuf.String())
	}
}

func findRepairAction(actions []port.RepairAction, id string) (port.RepairAction, bool) {
	for _, a := range actions {
		if a.ID == id {
			return a, true
		}
	}
	return port.RepairAction{}, false
}

func TestCLIDoctorFix_RepairsRegisteredBrokenSymlinkRecoversTxAndSkipsUnregisteredOrForeign(t *testing.T) {
	newIsolatedEnv := func(t *testing.T) (string, map[string]string) {
		t.Helper()
		tmp := t.TempDir()
		wsDir := filepath.Join(tmp, "ws")
		if err := os.MkdirAll(wsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{
			"HOME":                   tmp,
			"XDG_CONFIG_HOME":        filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":         filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":          filepath.Join(tmp, "data"),
			"PI_CODING_AGENT_DIR":    filepath.Join(tmp, "pi-agent"),
			"CODEX_HOME":             filepath.Join(tmp, "codex-home"),
			"ANTIGRAVITY_HOOKS_PATH": filepath.Join(tmp, ".gemini", "config", "hooks.json"),
			"AGENT_HUD_SOCKET":       newTestCLISocketPath(t, "ahfix2"),
			"SHELL":                  "/bin/zsh",
			"PATH":                   "/usr/bin:/bin",
			"PWD":                    wsDir,
		}
		return tmp, env
	}

	writeManagedStableBin := func(t *testing.T, env map[string]string, publishGenID string) (binDir, stablePath, binName, sha string) {
		t.Helper()
		binDir = filepath.Join(paths.DataDir(env), "bin")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		binName = "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		stablePath = filepath.Join(binDir, binName)
		content := []byte("#!/bin/sh\necho agent-hud 2.0.2\n")
		if err := os.WriteFile(stablePath, content, 0o755); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		sha = hex.EncodeToString(sum[:])
		meta := `{"schemaVersion":1,"binaryName":"` + binName + `","sha256":"` + sha + `","publishGenId":"` + publishGenID + `","installedAtUnix":1700000000}`
		if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), []byte(meta), 0o600); err != nil {
			t.Fatal(err)
		}
		return binDir, stablePath, binName, sha
	}

	t.Run("1_repairs_registered_missing_symlink_without_touching_zshrc", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX managed symlink repair subtest")
		}
		tmp, env := newIsolatedEnv(t)
		binDir, stablePath, _, binSHA := writeManagedStableBin(t, env, "1111222233334444")

		zshrcPath := filepath.Join(tmp, ".zshrc")
		zshrcOrig := "# existing user zshrc\nexport FOO=bar\n"
		if err := os.WriteFile(zshrcPath, []byte(zshrcOrig), 0o600); err != nil {
			t.Fatal(err)
		}

		symlinkPath := filepath.Join(tmp, ".local", "bin", "agent-hud")
		pathMeta := `{"schemaVersion":1,"installGenId":"aaaabbbbccccdddd","binarySha256":"` + binSHA + `","binaryPublishGenId":"1111222233334444","goos":"` + runtime.GOOS + `","symlinkPath":"` + symlinkPath + `","symlinkTarget":"` + stablePath + `","rcFiles":[]}`
		if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte(pathMeta), 0o600); err != nil {
			t.Fatal(err)
		}

		winMem := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
		runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(paths.WithWinEnvPathStore(winMem), paths.WithDisallowRealWindowsRegistry()))

		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("doctor --fix --json exit = %d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		var rep port.RepairReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal RepairReport: %v", err)
		}
		act, ok := findRepairAction(rep.Actions, "path.symlink")
		if !ok || act.Status != "fixed" {
			t.Fatalf("expected path.symlink status=fixed, got ok=%v act=%+v all=%+v", ok, act, rep.Actions)
		}
		if rep.PostReport.Binary == nil || rep.PostReport.Binary.ManagedSymlinkStatus != "ok" {
			t.Fatalf("postReport.binary.managedSymlinkStatus = %+v, want ok", rep.PostReport.Binary)
		}
		target, err := os.Readlink(symlinkPath)
		if err != nil || target != stablePath {
			t.Fatalf("repaired symlink Readlink = %q (err=%v), want %q", target, err, stablePath)
		}
		gotZshrc, _ := os.ReadFile(zshrcPath)
		if string(gotZshrc) != zshrcOrig {
			t.Fatalf("doctor --fix must NOT modify .zshrc; got %q, want %q", string(gotZshrc), zshrcOrig)
		}
	})

	t.Run("2_skips_unregistered_opt_out_and_foreign_regular_file", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX managed symlink skip subtest")
		}
		// 2a: Unregistered (no .agent-hud-path-managed.json) -> skipped.
		_, envUnreg := newIsolatedEnv(t)
		writeManagedStableBin(t, envUnreg, "1111222233334444")
		r1 := cli.NewDefaultRunnerWithOptions(envUnreg, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
		var out1, err1 bytes.Buffer
		if code := r1.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out1, &err1, envUnreg); code != 0 {
			t.Fatalf("unregistered exit=%d out=%s err=%s", code, out1.String(), err1.String())
		}
		var rep1 port.RepairReport
		_ = json.Unmarshal(out1.Bytes(), &rep1)
		if act, ok := findRepairAction(rep1.Actions, "path.symlink"); !ok || act.Status != "skipped" {
			t.Fatalf("unregistered path.symlink = %+v (ok=%v), want skipped", act, ok)
		}

		// 2b: Registered but AGENT_HUD_NO_MODIFY_PATH=1 -> skipped.
		tmpOpt, envOpt := newIsolatedEnv(t)
		envOpt["AGENT_HUD_NO_MODIFY_PATH"] = "1"
		binDirOpt, stableOpt, _, shaOpt := writeManagedStableBin(t, envOpt, "1111222233334444")
		linkOpt := filepath.Join(tmpOpt, ".local", "bin", "agent-hud")
		_ = os.WriteFile(filepath.Join(binDirOpt, ".agent-hud-path-managed.json"), []byte(`{"schemaVersion":1,"installGenId":"aaaabbbbccccdddd","binarySha256":"`+shaOpt+`","binaryPublishGenId":"1111222233334444","goos":"`+runtime.GOOS+`","symlinkPath":"`+linkOpt+`","symlinkTarget":"`+stableOpt+`","rcFiles":[]}`), 0o600)
		r2 := cli.NewDefaultRunnerWithOptions(envOpt, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
		var out2, err2 bytes.Buffer
		if code := r2.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out2, &err2, envOpt); code != 0 {
			t.Fatalf("opt-out exit=%d out=%s err=%s", code, out2.String(), err2.String())
		}
		var rep2 port.RepairReport
		_ = json.Unmarshal(out2.Bytes(), &rep2)
		if act, ok := findRepairAction(rep2.Actions, "path.symlink"); !ok || act.Status != "skipped" {
			t.Fatalf("opt-out path.symlink = %+v (ok=%v), want skipped", act, ok)
		}
		if _, err := os.Lstat(linkOpt); !os.IsNotExist(err) {
			t.Fatalf("opt-out must not create symlink, lstat err=%v", err)
		}

		// 2c: Registered but third-party regular file occupies symlinkPath -> skipped & foreign preserved.
		tmpFor, envFor := newIsolatedEnv(t)
		binDirFor, stableFor, _, shaFor := writeManagedStableBin(t, envFor, "1111222233334444")
		linkFor := filepath.Join(tmpFor, ".local", "bin", "agent-hud")
		_ = os.MkdirAll(filepath.Dir(linkFor), 0o755)
		foreignBytes := "#!/bin/sh\necho third-party\n"
		_ = os.WriteFile(linkFor, []byte(foreignBytes), 0o755)
		_ = os.WriteFile(filepath.Join(binDirFor, ".agent-hud-path-managed.json"), []byte(`{"schemaVersion":1,"installGenId":"aaaabbbbccccdddd","binarySha256":"`+shaFor+`","binaryPublishGenId":"1111222233334444","goos":"`+runtime.GOOS+`","symlinkPath":"`+linkFor+`","symlinkTarget":"`+stableFor+`","rcFiles":[]}`), 0o600)
		r3 := cli.NewDefaultRunnerWithOptions(envFor, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
		var out3, err3 bytes.Buffer
		if code := r3.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out3, &err3, envFor); code != 0 {
			t.Fatalf("foreign exit=%d out=%s err=%s", code, out3.String(), err3.String())
		}
		var rep3 port.RepairReport
		_ = json.Unmarshal(out3.Bytes(), &rep3)
		if act, ok := findRepairAction(rep3.Actions, "path.symlink"); !ok || act.Status != "skipped" {
			t.Fatalf("foreign path.symlink = %+v (ok=%v), want skipped", act, ok)
		}
		gotForeign, _ := os.ReadFile(linkFor)
		if string(gotForeign) != foreignBytes {
			t.Fatalf("foreign regular file was modified: %q", string(gotForeign))
		}
	})

	t.Run("3_orphans_sweep_recovers_open_tx_and_cleans_stage_locktmp_and_old_exe", func(t *testing.T) {
		_, env := newIsolatedEnv(t)
		binDir, _, binName, binSHA := writeManagedStableBin(t, env, "1111222233334444")

		// Open publish tx in state=new_activated (target already holds new binary -> roll-forward provenance & delete tx).
		tmpName := ".agent-hud.upd.1700000000.99999999.abcd"
		oldName := ""
		if runtime.GOOS == "windows" {
			tmpName += ".exe"
			oldName = ".agent-hud.old.1700000000.99999999.bcde.exe"
		}
		txPath := filepath.Join(binDir, ".agent-hud-publish-tx.json")
		txJSON := `{"schemaVersion":1,"txId":"0123456789abcdef","pid":99999999,"state":"new_activated","targetName":"` + binName + `","oldName":"` + oldName + `","tmpName":"` + tmpName + `","oldSha256":"` + binSHA + `","newSha256":"` + binSHA + `","oldPublishGenId":"1111222233334444","newPublishGenId":"5555666677778888","newVersion":"2.0.3","createdAtUnix":1700000000}`
		if err := os.WriteFile(txPath, []byte(txJSON), 0o600); err != nil {
			t.Fatal(err)
		}

		// Expired update-stage file (dead PID + old mtime), dead PID .agent-hud.lock.tmp.*, and unlocked .agent-hud.old.*.exe.
		stageDir := filepath.Join(paths.CacheDir(env), "update-stage")
		if err := os.MkdirAll(stageDir, 0o700); err != nil {
			t.Fatal(err)
		}
		stageFile := filepath.Join(stageDir, ".stage-99999999-1700000000-deadbeef.bin")
		if err := os.WriteFile(stageFile, []byte("stale"), 0o600); err != nil {
			t.Fatal(err)
		}
		oldMod := time.Now().Add(-20 * time.Minute)
		_ = os.Chtimes(stageFile, oldMod, oldMod)

		lockTmp := filepath.Join(binDir, ".agent-hud.lock.tmp.99999999.deadbeef")
		if err := os.WriteFile(lockTmp, []byte("pid=99999999-modern-1700000000-1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		oldExe := filepath.Join(binDir, ".agent-hud.old.1700000000.99999999.abcd.exe")
		if err := os.WriteFile(oldExe, []byte("old-exe"), 0o600); err != nil {
			t.Fatal(err)
		}

		runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("doctor --fix exit=%d want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		var rep port.RepairReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if act, ok := findRepairAction(rep.Actions, "orphans.sweep"); !ok || act.Status != "fixed" {
			t.Fatalf("orphans.sweep = %+v (ok=%v), want fixed", act, ok)
		}
		for _, gone := range []string{txPath, stageFile, lockTmp, oldExe} {
			if _, err := os.Lstat(gone); !os.IsNotExist(err) {
				t.Fatalf("expected %s to be recovered/cleaned, lstat err=%v", gone, err)
			}
		}
	})

	t.Run("4_combined_fault_lock_unknown_and_cache_tmp_fails_orphans_sweep_without_masking", func(t *testing.T) {
		_, env := newIsolatedEnv(t)
		binDir, _, _, _ := writeManagedStableBin(t, env, "1111222233334444")

		// 0-byte LockUnknown bin/agent-hud.lock.
		lockPath := filepath.Join(binDir, "agent-hud.lock")
		if err := os.WriteFile(lockPath, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		// Safely removable expired cache temp file.
		cacheDir := paths.CacheDir(env)
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cacheTmp := filepath.Join(cacheDir, ".tmp-combined-fault")
		if err := os.WriteFile(cacheTmp, []byte("old"), 0o600); err != nil {
			t.Fatal(err)
		}
		oldMod := time.Now().Add(-5 * time.Minute)
		_ = os.Chtimes(cacheTmp, oldMod, oldMod)

		runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
		if code != 1 {
			t.Fatalf("combined fault doctor --fix exit = %d, want 1 (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		var rep port.RepairReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		// Cache temp file MUST still have been cleaned.
		if _, err := os.Lstat(cacheTmp); !os.IsNotExist(err) {
			t.Fatalf("expected cache temp file %s to be cleaned, err=%v", cacheTmp, err)
		}
		// LockUnknown file MUST be preserved untouched!
		if fi, err := os.Lstat(lockPath); err != nil || fi.Size() != 0 {
			t.Fatalf("LockUnknown %s must be preserved untouched, fi=%v err=%v", lockPath, fi, err)
		}
		// orphans.sweep MUST report failed (NEVER masked as fixed) and RepairReport.OK MUST be false!
		act, ok := findRepairAction(rep.Actions, "orphans.sweep")
		if !ok || act.Status != "failed" {
			t.Fatalf("combined fault orphans.sweep = %+v (ok=%v), want status=failed", act, ok)
		}
		if rep.OK {
			t.Fatalf("combined fault RepairReport.OK = true, want false")
		}
	})

	t.Run("5_corrupt_or_symlink_gen_invalidated_no_lock_no_tx_fails_orphans_sweep_and_preserves_bin", func(t *testing.T) {
		for _, mode := range []string{"corrupt", "symlink"} {
			if mode == "symlink" && runtime.GOOS == "windows" {
				continue
			}
			t.Run(mode, func(t *testing.T) {
				tmp, env := newIsolatedEnv(t)
				binDir, _, _, _ := writeManagedStableBin(t, env, "1111222233334444")

				invPath := filepath.Join(binDir, ".agent-hud-gen-invalidated.json")
				if mode == "corrupt" {
					if err := os.WriteFile(invPath, []byte("{broken-json"), 0o600); err != nil {
						t.Fatal(err)
					}
				} else {
					target := filepath.Join(tmp, "outside.json")
					_ = os.WriteFile(target, []byte(`{"schemaVersion":1,"invalidatedPublishGenIds":[]}`), 0o600)
					if err := os.Symlink(target, invPath); err != nil {
						t.Fatal(err)
					}
				}
				oldExe := filepath.Join(binDir, ".agent-hud.old.1700000000.99999999.abcd.exe")
				if err := os.WriteFile(oldExe, []byte("keep-me"), 0o600); err != nil {
					t.Fatal(err)
				}

				runner := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry()))
				var out, errBuf bytes.Buffer
				code := runner.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
				if code != 1 {
					t.Fatalf("%s doctor --fix exit = %d, want 1 (out=%s err=%s)", mode, code, out.String(), errBuf.String())
				}
				var rep port.RepairReport
				if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
					t.Fatalf("unmarshal: %v", err)
				}
				act, ok := findRepairAction(rep.Actions, "orphans.sweep")
				if !ok || act.Status != "failed" {
					t.Fatalf("%s orphans.sweep = %+v (ok=%v), want status=failed", mode, act, ok)
				}
				if rep.OK {
					t.Fatalf("%s RepairReport.OK = true, want false", mode)
				}
				// Corrupt/symlink file and binary-domain .old file MUST both be preserved untouched.
				if _, err := os.Lstat(invPath); err != nil {
					t.Fatalf("%s invalidated record must be preserved, err=%v", mode, err)
				}
				if mode == "corrupt" {
					raw, _ := os.ReadFile(invPath)
					if string(raw) != "{broken-json" {
						t.Fatalf("corrupt invalidated record was modified: %q", string(raw))
					}
				}
				if _, err := os.Lstat(oldExe); err != nil {
					t.Fatalf("%s binary-domain .old file must NOT be swept when gen-invalidated is invalid, err=%v", mode, err)
				}
			})
		}
	})
}
