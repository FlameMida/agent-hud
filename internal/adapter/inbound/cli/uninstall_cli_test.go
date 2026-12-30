package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/mcp"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

func uninstallTestEnv(t *testing.T) (map[string]string, string) {
	t.Helper()
	root, err := os.MkdirTemp("", "ahu-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	extBinDir := filepath.Join(root, "extbin")
	env := map[string]string{
		"HOME":                       root,
		"XDG_CONFIG_HOME":            filepath.Join(root, "cfg"),
		"XDG_CACHE_HOME":             filepath.Join(root, "cache"),
		"XDG_DATA_HOME":              filepath.Join(root, "data"),
		"CLAUDE_CONFIG_DIR":          filepath.Join(root, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(root, "agy-cli"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(root, "agy-cfg", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(root, "agy-cfg", "skills"),
		"CODEX_HOME":                 filepath.Join(root, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(root, "pi"),
		"AGENT_HUD_SOCKET":           filepath.Join(root, "cache", "agent-hud", "daemon.sock"),
		"AGENT_HUD_BIN":              "",
		"AGENT_HUD_PACKAGE_DIR":      "",
		"PATH":                       extBinDir + string(os.PathListSeparator) + "/usr/bin:/bin",
	}
	return env, root
}

func uWriteFile(t *testing.T, p, body string, perm os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), perm); err != nil {
		t.Fatal(err)
	}
}

func uSHA(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func uRunCLI(runner *cli.Runner, env map[string]string, args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := runner.Run(context.Background(), args, strings.NewReader(""), &out, &errBuf, env)
	return code, out.String(), errBuf.String()
}

func uInstallManagedBinary(t *testing.T, env map[string]string, body string) string {
	t.Helper()
	return uInstallManagedBinaryWithGen(t, env, body, "1111111111111111")
}

func uInstallManagedBinaryWithGen(t *testing.T, env map[string]string, body, publishGenID string) string {
	t.Helper()
	binPath := paths.StableBinaryPath(env)
	uWriteFile(t, binPath, body, 0o755)
	meta, _ := json.Marshal(paths.ManagedBinaryMetadata{
		SchemaVersion:   1,
		BinaryName:      filepath.Base(binPath),
		SHA256:          uSHA(body),
		InstalledAtUnix: time.Now().Unix(),
		PublishGenID:    publishGenID,
	})
	uWriteFile(t, filepath.Join(filepath.Dir(binPath), ".agent-hud-managed.json"), string(meta), 0o600)
	return binPath
}

func newUninstallTestRunner(env map[string]string, extraOpts ...cli.RunnerOption) *cli.Runner {
	memWin := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
	opts := []cli.RunnerOption{
		cli.WithPathOptions(
			paths.WithWinEnvPathStore(memWin),
			paths.WithDisallowRealWindowsRegistry(),
		),
	}
	opts = append(opts, extraOpts...)
	return cli.NewDefaultRunnerWithOptions(env, opts...)
}

func uDeadPID(t *testing.T) int {
	t.Helper()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/c", "exit", "0")
	} else {
		cmd = exec.Command("true")
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Wait()
	return pid
}

func uAssertNoDirOrLock(t *testing.T, root string, forbidden ...string) {
	t.Helper()
	for _, p := range forbidden {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("expected %s not to exist (zero-lock/zero-write), err=%v", p, err)
		}
	}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && (strings.HasSuffix(d.Name(), ".flock") || strings.HasSuffix(d.Name(), ".lock") || d.Name() == "uninstall-journal.json") {
			t.Fatalf("unexpected lock/journal created during read-only/blocked op: %s", p)
		}
		return nil
	})
}

func TestCLIUninstallPlanReadOnlyDependenciesCodexPluginAndWorkspaceNotice(t *testing.T) {
	env, root := uninstallTestEnv(t)
	stableBin := paths.StableBinaryPath(env)

	// Claude wired to stable binary.
	uWriteFile(t, filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"),
		fmt.Sprintf(`{"statusLine":{"type":"command","command":"%s render --host claude"}}`, stableBin), 0o600)
	// Codex: foreign primary slot, enabled plugins."agent-hud@local", no local [mcp_servers.agent-hud].
	uWriteFile(t, filepath.Join(env["CODEX_HOME"], "config.toml"),
		"[tui]\nstatus_line_provider = \"other\"\n\n[plugins.\"agent-hud@local\"]\nenabled = true\n", 0o600)
	// Pi: local custom agent-hud package implicitly referencing stable binary.
	localPkg := filepath.Join(root, "my-agent-hud")
	uWriteFile(t, filepath.Join(localPkg, "package.json"), `{"name":"agent-hud","pi":{"extensions":["adapters/pi/index.ts"]}}`, 0o600)
	uWriteFile(t, filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json"),
		fmt.Sprintf(`{"packages":[%q]}`, localPkg), 0o600)
	// Workspace config.
	cwd := filepath.Join(root, "ws")
	uWriteFile(t, filepath.Join(cwd, ".agent-hud.jsonc"), `{"theme":{"name":"nord"}}`, 0o600)

	runner := cli.NewDefaultRunner(env)
	code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--plan", "--purge", "all", "--cwd", cwd, "--json")
	if code != 0 {
		t.Fatalf("plan exit=%d stderr=%s stdout=%s", code, stderr, stdout)
	}

	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("unmarshal plan: %v\nstdout=%s", err, stdout)
	}
	if raw["requiresConfirmPurge"] != true {
		t.Fatalf("requiresConfirmPurge = %v, want true", raw["requiresConfirmPurge"])
	}
	if raw["hasUnfinishedJournal"] != false {
		t.Fatalf("hasUnfinishedJournal = %v, want false", raw["hasUnfinishedJournal"])
	}
	deps, ok := raw["dependencies"].([]any)
	if !ok || len(deps) != 4 {
		t.Fatalf("dependencies = %#v, want 4", raw["dependencies"])
	}
	seenCodex, seenAgyHooks, seenPi := false, false, false
	for _, item := range deps {
		m := item.(map[string]any)
		if _, has := m["pendingRestoreDigests"]; !has {
			t.Fatalf("missing pendingRestoreDigests on %v", m["host"])
		}
		switch m["host"] {
		case "codex":
			seenCodex = true
			if m["pluginEnabled"] != true || m["referencesManagedBinary"] != true {
				t.Fatalf("codex dep = %#v, want pluginEnabled=true & referencesManagedBinary=true", m)
			}
			if m["primarySlotOwnership"] != "foreign" {
				t.Fatalf("codex primarySlotOwnership = %v, want foreign", m["primarySlotOwnership"])
			}
		case "agy":
			if v, ok := m["resolvedHooksTarget"].(string); ok && v != "" {
				seenAgyHooks = true
			}
		case "pi":
			if m["referencesManagedBinary"] == true {
				seenPi = true
			}
		}
	}
	if !seenCodex || !seenAgyHooks || !seenPi {
		t.Fatalf("missing expected dep signals: codex=%v agyHooks=%v pi=%v", seenCodex, seenAgyHooks, seenPi)
	}
	followups := fmt.Sprintf("%v", raw["manualFollowups"])
	if !strings.Contains(followups, ".agent-hud.jsonc") {
		t.Fatalf("manualFollowups missing workspace config notice: %v", raw["manualFollowups"])
	}

	// Zero directory / lock / journal creation.
	uAssertNoDirOrLock(t, root, paths.DataDir(env), paths.CacheDir(env), paths.ConfigDir(env))
}

func TestCLIUninstallApplyBlocksPreChecksCodexPluginAndPiZeroLockZeroWrite(t *testing.T) {
	expectBlocked := func(t *testing.T, env map[string]string, root, wantCode string, args ...string) {
		t.Helper()
		runner := cli.NewDefaultRunner(env)
		code, stdout, stderr := uRunCLI(runner, env, args...)
		if code != 2 {
			t.Fatalf("args=%v exit=%d want 2; stdout=%s stderr=%s", args, code, stdout, stderr)
		}
		var envObj map[string]any
		if err := json.Unmarshal([]byte(strings.TrimSpace(stdout)), &envObj); err != nil {
			t.Fatalf("args=%v invalid JSON: %v stdout=%s", args, err, stdout)
		}
		if envObj["errorCode"] != wantCode {
			t.Fatalf("args=%v errorCode=%v want %q; stdout=%s", args, envObj["errorCode"], wantCode, stdout)
		}
		uAssertNoDirOrLock(t, root, paths.DataDir(env), paths.CacheDir(env), paths.ConfigDir(env))
	}

	t.Run("missing_confirm_purge", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		expectBlocked(t, env, root, "purge_confirmation_required", "uninstall", "--apply", "--purge-cache", "--json")
	})

	t.Run("codex_mcp_unwired_primary", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		stableBin := paths.StableBinaryPath(env)
		uWriteFile(t, filepath.Join(env["CODEX_HOME"], "config.toml"),
			fmt.Sprintf("[tui]\nstatus_line_provider = \"other\"\n\n[mcp_servers.agent-hud]\ncommand = %q\nargs = [\"mcp\"]\n", stableBin), 0o600)
		expectBlocked(t, env, root, "active_hosts_depend_on_target", "uninstall", "--apply", "--hosts", "claude", "--purge-binary", "--confirm-purge", "--json")
	})

	t.Run("codex_plugin_enabled_only", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		uWriteFile(t, filepath.Join(env["CODEX_HOME"], "config.toml"),
			"[plugins.\"agent-hud@local\"]\nenabled = true\n", 0o600)
		expectBlocked(t, env, root, "active_hosts_depend_on_target", "uninstall", "--apply", "--hosts", "claude", "--purge-binary", "--confirm-purge", "--json")
	})

	t.Run("pi_corrupt_managed_pkg_ref", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		piPkgDir := filepath.Join(paths.DataDir(env), "pi-package")
		uWriteFile(t, filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json"),
			fmt.Sprintf(`{"packages":[%q]}`, piPkgDir), 0o600)
		expectBlocked(t, env, root, "active_hosts_depend_on_target", "uninstall", "--apply", "--hosts", "claude", "--purge-pi-package", "--confirm-purge", "--json")
	})

	t.Run("pi_custom_local_pkg_implicit_binary", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		localPkg := filepath.Join(root, "custom-agent-hud")
		uWriteFile(t, filepath.Join(localPkg, "package.json"), `{"name":"agent-hud","pi":{"extensions":["adapters/pi/index.ts"]}}`, 0o600)
		uWriteFile(t, filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json"),
			fmt.Sprintf(`{"packages":[%q]}`, localPkg), 0o600)
		expectBlocked(t, env, root, "active_hosts_depend_on_target", "uninstall", "--apply", "--hosts", "claude", "--purge-binary", "--confirm-purge", "--json")
	})

	t.Run("invalid_args", func(t *testing.T) {
		cases := [][]string{
			{"uninstall", "--json"},
			{"uninstall", "--plan", "--apply", "--json"},
			{"uninstall", "--apply", "--expected-run-id", "abc", "--json"},
			{"uninstall", "--apply", "--purge", "bad", "--confirm-purge", "--json"},
		}
		for _, tc := range cases {
			env, root := uninstallTestEnv(t)
			expectBlocked(t, env, root, "invalid_args", tc...)
		}
	})
}

func TestCLIUninstallApplyPreservesForeignPrimarySlotsAndPartialBackups(t *testing.T) {
	env, _ := uninstallTestEnv(t)
	stableBin := uInstallManagedBinary(t, env, "bin-v1")

	// Agy: wire first, then overwrite statusLine with foreign owner and add sibling "orca-status".
	setupStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	if _, err := setupStore.Wire("agy", stableBin, false); err != nil {
		t.Fatal(err)
	}
	agySettings := filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
	uWriteFile(t, agySettings, `{"statusLine":{"type":"command","command":"foreign-hud"}}`, 0o600)
	agyHooks := env["ANTIGRAVITY_HOOKS_PATH"]
	hRaw, err := os.ReadFile(agyHooks)
	if err != nil {
		t.Fatal(err)
	}
	var hDoc map[string]any
	if err := json.Unmarshal(hRaw, &hDoc); err != nil {
		t.Fatal(err)
	}
	hDoc["orca-status"] = map[string]any{"Stop": []map[string]any{{"type": "command", "command": "orca-status stop"}}}
	hBytes, _ := json.Marshal(hDoc)
	uWriteFile(t, agyHooks, string(hBytes), 0o600)

	// Codex: foreign provider + tui_extensions_statusline=true + own MCP + dual-field backup.
	codexCfg := filepath.Join(env["CODEX_HOME"], "config.toml")
	uWriteFile(t, codexCfg, fmt.Sprintf(`[features]
tui_extensions_statusline = true

[tui]
status_line_provider = "foreign-provider"

[mcp_servers.agent-hud]
command = %q
args = ["mcp"]
`, stableBin), 0o600)
	codexBkPath := filepath.Join(paths.DataDir(env), "backups", "codex-statusline.json")
	canonCodexCfg, _ := paths.ResolveCanonicalTarget(codexCfg)
	codexBk, _ := json.Marshal(map[string]any{
		"host":                "codex",
		"settingsPath":        canonCodexCfg,
		"backedUpAt":          "2026-12-15T00:00:00Z",
		"hadPrevious":         true,
		"previousProviderRaw": `"default"`,
		"providerPending":     true,
		"mcpPending":          true,
		"featurePrevious":     "false",
	})
	uWriteFile(t, codexBkPath, string(codexBk), 0o600)

	runner := cli.NewDefaultRunner(env)
	code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--hosts", "agy,codex", "--json")
	if code != 0 {
		t.Fatalf("apply exit=%d stderr=%s stdout=%s", code, stderr, stdout)
	}
	var rep port.UninstallReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("unmarshal report: %v\n%s", err, stdout)
	}
	if !rep.OK {
		t.Fatalf("expected OK=true, got %+v", rep)
	}
	statuses := map[string]string{}
	for _, st := range rep.Steps {
		statuses[st.ID] = st.Status
	}
	if statuses["host.agy"] != "partial_foreign_preserved" || statuses["host.codex"] != "partial_foreign_preserved" {
		t.Fatalf("unexpected statuses: %+v", statuses)
	}

	gotAgy, _ := os.ReadFile(agySettings)
	if !strings.Contains(string(gotAgy), "foreign-hud") {
		t.Fatalf("agy foreign statusLine lost: %s", gotAgy)
	}
	gotHooks, _ := os.ReadFile(agyHooks)
	if strings.Contains(string(gotHooks), "agent-hud") || !strings.Contains(string(gotHooks), "orca-status") {
		t.Fatalf("agy hooks mismatch: %s", gotHooks)
	}
	gotCodex, _ := os.ReadFile(codexCfg)
	if !strings.Contains(string(gotCodex), "foreign-provider") || !strings.Contains(string(gotCodex), "tui_extensions_statusline = true") {
		t.Fatalf("codex foreign slot/feature lost: %s", gotCodex)
	}
	if strings.Contains(string(gotCodex), "[mcp_servers.agent-hud]") {
		t.Fatalf("codex owned MCP not removed: %s", gotCodex)
	}
	gotBk, err := os.ReadFile(codexBkPath)
	if err != nil || !strings.Contains(string(gotBk), "previousProviderRaw") {
		t.Fatalf("codex unconsumed provider backup lost: err=%v body=%s", err, gotBk)
	}
}

type fakeDaemonCtrl struct {
	mu           sync.Mutex
	shutdownFn   func(ctx context.Context, requestID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error)
	inspectFn    func(requestID, expectedInstanceID string) (port.DaemonShutdownReceipt, bool, error)
	removeFn     func(requestID string) error
	isPIDDeadFn  func(pid int) bool
	shutdownCall int
	removedIDs   []string
}

func (f *fakeDaemonCtrl) Shutdown(ctx context.Context, requestID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
	f.mu.Lock()
	f.shutdownCall++
	fn := f.shutdownFn
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, requestID, onBeforeIPC)
	}
	return port.DaemonShutdownResult{Action: "not_running"}, nil
}

func (f *fakeDaemonCtrl) InspectLastShutdownReceipt(requestID, expectedInstanceID string) (port.DaemonShutdownReceipt, bool, error) {
	if f.inspectFn != nil {
		return f.inspectFn(requestID, expectedInstanceID)
	}
	return port.DaemonShutdownReceipt{}, false, nil
}

func (f *fakeDaemonCtrl) RemoveShutdownReceipt(requestID string) error {
	f.mu.Lock()
	f.removedIDs = append(f.removedIDs, requestID)
	fn := f.removeFn
	f.mu.Unlock()
	if fn != nil {
		return fn(requestID)
	}
	return nil
}

func (f *fakeDaemonCtrl) IsPIDDead(pid int) bool {
	if f.isPIDDeadFn != nil {
		return f.isPIDDeadFn(pid)
	}
	return true
}

func TestCLIUninstallApplyResumeRunIDGuardReceiptIsolationCrossCacheMCPAndPreservation(t *testing.T) {
	t.Run("partial_failure_resume_guards_and_preservation", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		cfgDir := paths.ConfigDir(env)
		cacheDir := paths.CacheDir(env)
		dataDir := paths.DataDir(env)

		// Wire Claude and Agy via real store with injectable write failure hook.
		var failMu sync.Mutex
		failClaude := false
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
			settings.WithWriteAtomicHook(func(target string, _ []byte) error {
				failMu.Lock()
				defer failMu.Unlock()
				if failClaude && (strings.Contains(target, "claude-settings.json") || strings.Contains(target, filepath.Join("claude", "settings.json"))) {
					return errors.New("injected claude write error")
				}
				return nil
			}),
		)
		// Symlink claude settings & agy hooks to real files so we can test drift.
		realClaude := filepath.Join(root, "real-claude-settings.json")
		uWriteFile(t, realClaude, `{}`, 0o600)
		_ = os.MkdirAll(env["CLAUDE_CONFIG_DIR"], 0o700)
		claudeLink := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
		if runtime.GOOS != "windows" {
			if err := os.Symlink(realClaude, claudeLink); err != nil {
				t.Fatal(err)
			}
		}
		realHooks := filepath.Join(root, "real-agy-hooks.json")
		uWriteFile(t, realHooks, `{}`, 0o600)
		_ = os.MkdirAll(filepath.Dir(env["ANTIGRAVITY_HOOKS_PATH"]), 0o700)
		if runtime.GOOS != "windows" {
			if err := os.Symlink(realHooks, env["ANTIGRAVITY_HOOKS_PATH"]); err != nil {
				t.Fatal(err)
			}
		}

		if _, err := store.Wire("claude", stableBin, false); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Wire("agy", stableBin, false); err != nil {
			t.Fatal(err)
		}

		// Extract real embedded pi-package and place user-extra.txt.
		piPkgDir, _, err := settings.EnsureEmbeddedPiPackage(dataDir, agenthud.PiPackageFS, "1.0.0")
		if err != nil {
			t.Fatal(err)
		}
		piUserExtra := filepath.Join(piPkgDir, "user-extra.txt")
		uWriteFile(t, piUserExtra, "keep-pi", 0o600)

		// Populate removable and preserved files.
		uWriteFile(t, filepath.Join(cfgDir, "config.jsonc"), `{"theme":{"name":"nord"}}`, 0o600)
		uWriteFile(t, filepath.Join(cacheDir, "daily-cost-v2.json"), `{}`, 0o600)
		uWriteFile(t, filepath.Join(cacheDir, "sync-state", ".stub-12345678", "open"), "sh", 0o600)
		preserved := []string{
			filepath.Join(cfgDir, "config.mybackup.jsonc"),
			filepath.Join(cfgDir, "locales", "custom.json"),
			filepath.Join(cacheDir, "daily-cost-notes.json.bak"),
			filepath.Join(cacheDir, "quota-notes.json"),
			filepath.Join(cacheDir, "quota-snapshot-notes.json"),
			filepath.Join(cacheDir, "sync-state", ".stub-12345678", "user-extra"),
			filepath.Join(dataDir, "backups", "pi-statusline.json"),
			piUserExtra,
		}
		for _, p := range preserved {
			uWriteFile(t, p, "keep", 0o600)
		}
		extBin := filepath.Join(root, "extbin", "agent-hud")
		uWriteFile(t, extBin, "ext", 0o755)

		cleaner := paths.NewUninstallCleaner(env)
		binMgr := paths.NewBinaryManager()
		daemonCtrl := daemon.NewController(env["AGENT_HUD_SOCKET"], cacheDir)
		svc := app.NewUninstallService("1.0.0", store, daemonCtrl, cleaner, binMgr)
		runner := cli.NewRunner(cli.Deps{Uninstall: svc})

		// (2) --resume without journal -> exit 2 no_uninstall_journal.
		if code, out, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--json"); code != 2 || !strings.Contains(out, "no_uninstall_journal") {
			t.Fatalf("no journal resume: code=%d out=%s", code, out)
		}

		// (1) First run fails on Claude write error -> exit 1 partial_failure, Agy done, Phase B blocked.
		failMu.Lock()
		failClaude = true
		failMu.Unlock()
		code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--purge", "all", "--confirm-purge", "--json")
		if code != 1 {
			t.Fatalf("first apply exit=%d want 1; out=%s err=%s", code, stdout, stderr)
		}
		var rep1 port.UninstallReport
		if err := json.Unmarshal([]byte(stdout), &rep1); err != nil {
			t.Fatal(err)
		}
		if rep1.ErrorCode != "partial_failure" || rep1.RunID == "" {
			t.Fatalf("rep1 = %+v", rep1)
		}
		st1 := map[string]string{}
		for _, s := range rep1.Steps {
			st1[s.ID] = s.Status
		}
		if st1["host.agy"] != "done" || st1["host.claude"] != "failed" || st1["purge.cache"] != "blocked_by_prior_failure" || st1["purge.binary"] != "blocked_by_prior_failure" {
			t.Fatalf("st1 = %+v", st1)
		}

		// (3) Unfinished journal without --resume -> exit 2 unfinished_uninstall_journal.
		if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--json"); c != 2 || !strings.Contains(o, "unfinished_uninstall_journal") {
			t.Fatalf("missing --resume: code=%d out=%s", c, o)
		}

		// (4a) --expected-run-id mismatch (unlocked pre-check).
		if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", "wrong-run-id", "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_run_id_mismatch") {
			t.Fatalf("precheck runId mismatch: code=%d out=%s", c, o)
		}

		// (4b) --expected-run-id mismatch (in-lock re-verification after concurrent journal replacement).
		origJournal, hasJ, err := cleaner.LoadJournal()
		if err != nil || !hasJ {
			t.Fatalf("load journal: %v %v", hasJ, err)
		}
		svc.SetBeforeLockHook(func() {
			swapped := origJournal
			swapped.RunID = "concurrently-replaced-run-id"
			_ = cleaner.SaveJournal(swapped)
		})
		if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_run_id_mismatch") {
			t.Fatalf("in-lock runId mismatch: code=%d out=%s", c, o)
		}
		svc.SetBeforeLockHook(nil)
		if err := cleaner.SaveJournal(origJournal); err != nil {
			t.Fatal(err)
		}

		// (5) Conflicting --hosts -> exit 2 resume_plan_mismatch.
		if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--hosts", "claude", "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_plan_mismatch") {
			t.Fatalf("plan mismatch: code=%d out=%s", c, o)
		}

		// (8) Inherited purge journal without --confirm-purge -> exit 2 purge_confirmation_required.
		if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--json"); c != 2 || !strings.Contains(o, "purge_confirmation_required") {
			t.Fatalf("resume missing confirm-purge: code=%d out=%s", c, o)
		}

		// (7a) Drift XDG_CONFIG_HOME -> exit 2 resume_target_drift.
		envDrift := make(map[string]string, len(env))
		for k, v := range env {
			envDrift[k] = v
		}
		envDrift["XDG_CONFIG_HOME"] = filepath.Join(root, "cfg-other")
		rDrift := cli.NewDefaultRunner(envDrift)
		if c, o, _ := uRunCLI(rDrift, envDrift, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_target_drift") {
			t.Fatalf("cfg drift: code=%d out=%s", c, o)
		}

		if runtime.GOOS != "windows" {
			// (7b) Drift claude settings symlink -> resume_target_drift.
			altClaude := filepath.Join(root, "alt-claude-settings.json")
			uWriteFile(t, altClaude, `{}`, 0o600)
			_ = os.Remove(claudeLink)
			_ = os.Symlink(altClaude, claudeLink)
			if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_target_drift") {
				t.Fatalf("claude symlink drift: code=%d out=%s", c, o)
			}
			_ = os.Remove(claudeLink)
			_ = os.Symlink(realClaude, claudeLink)

			// (7c) Drift agy hooks symlink -> resume_target_drift.
			altHooks := filepath.Join(root, "alt-agy-hooks.json")
			uWriteFile(t, altHooks, `{}`, 0o600)
			_ = os.Remove(env["ANTIGRAVITY_HOOKS_PATH"])
			_ = os.Symlink(altHooks, env["ANTIGRAVITY_HOOKS_PATH"])
			if c, o, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json"); c != 2 || !strings.Contains(o, "resume_target_drift") {
				t.Fatalf("agy hooks symlink drift: code=%d out=%s", c, o)
			}
			_ = os.Remove(env["ANTIGRAVITY_HOOKS_PATH"])
			_ = os.Symlink(realHooks, env["ANTIGRAVITY_HOOKS_PATH"])
		}

		// (10) Re-wire Agy externally, lift Claude failure, resume -> exit 0, everything cleaned, user files preserved.
		if _, err := store.Wire("agy", stableBin, false); err != nil {
			t.Fatal(err)
		}
		failMu.Lock()
		failClaude = false
		failMu.Unlock()
		c2, out2, err2 := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json")
		if c2 != 0 {
			t.Fatalf("resume exit=%d err=%s out=%s", c2, err2, out2)
		}
		var rep2 port.UninstallReport
		_ = json.Unmarshal([]byte(out2), &rep2)
		if !rep2.OK || !rep2.Resumed {
			t.Fatalf("rep2 = %+v", rep2)
		}
		if _, hasJ, _ := cleaner.LoadJournal(); hasJ {
			t.Fatalf("expected journal removed after successful resume")
		}
		if _, err := os.Stat(stableBin); !os.IsNotExist(err) {
			t.Fatalf("expected stable binary removed")
		}
		// Agy re-wiring was detected and re-unwired.
		agyRaw, _ := os.ReadFile(filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json"))
		if strings.Contains(string(agyRaw), "agent-hud") {
			t.Fatalf("agy was not re-unwired on resume: %s", agyRaw)
		}
		for _, p := range append(preserved, extBin) {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("preserved file missing after resume: %s (%v)", p, err)
			}
		}

		// Run SweepOrphans & EnsureEmbeddedPiPackage afterwards: preserved user files must survive!
		_ = paths.SweepOrphans(paths.SweepDirs{CacheDir: cacheDir, DataDir: dataDir, ConfigDir: cfgDir}, time.Now().Add(5*time.Minute))
		if _, _, err := settings.EnsureEmbeddedPiPackage(dataDir, agenthud.PiPackageFS, "1.0.0"); err != nil {
			t.Fatal(err)
		}
		for _, p := range preserved {
			if _, err := os.Stat(p); err != nil {
				t.Fatalf("preserved file lost after SweepOrphans/EnsureEmbeddedPiPackage: %s (%v)", p, err)
			}
		}
	})

	t.Run("partial_hosts_resume_omits_hosts", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		fail := true
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithWriteAtomicHook(func(target string, _ []byte) error {
				if fail && strings.Contains(target, "claude") {
					return errors.New("fail claude")
				}
				return nil
			}),
		)
		fail = false
		_, _ = store.Wire("claude", stableBin, false)
		_, _ = store.Wire("agy", stableBin, false)
		fail = true
		svc := app.NewUninstallService("1.0.0", store, &fakeDaemonCtrl{}, paths.NewUninstallCleaner(env), paths.NewBinaryManager())
		r := cli.NewRunner(cli.Deps{Uninstall: svc})
		if c, _, _ := uRunCLI(r, env, "uninstall", "--apply", "--hosts", "claude", "--json"); c != 1 {
			t.Fatalf("expected exit 1, got %d", c)
		}
		fail = false
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--resume", "--json"); c != 0 {
			t.Fatalf("resume exit=%d out=%s", c, o)
		}
		// Agy MUST remain wired because original request was --hosts claude only.
		agyRaw, _ := os.ReadFile(filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json"))
		if !strings.Contains(string(agyRaw), "agent-hud") {
			t.Fatalf("agy was unexpectedly unwired during --hosts claude resume: %s", agyRaw)
		}
	})

	t.Run("daemon_latch_replacement_and_isolated_receipt", func(t *testing.T) {
		// (9a) Daemon A flush fails, then not_running -> daemon_flush_unverified exit 1.
		env, _ := uninstallTestEnv(t)
		deadPID := uDeadPID(t)
		fc := &fakeDaemonCtrl{
			shutdownFn: func(_ context.Context, reqID string, onBeforeIPC func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
				_ = onBeforeIPC(port.DaemonTargetInfo{Running: true, PID: deadPID, InstanceID: "inst-A", HasShutdownCap: true})
				return port.DaemonShutdownResult{Action: "failed", Reason: "flush_unverified", RequestID: reqID}, errors.New("flush failed")
			},
			isPIDDeadFn: func(int) bool { return true },
		}
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		cleaner := paths.NewUninstallCleaner(env)
		svc := app.NewUninstallService("1.0.0", store, fc, cleaner, paths.NewBinaryManager())
		r := cli.NewRunner(cli.Deps{Uninstall: svc})
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--purge-cache", "--confirm-purge", "--json"); c != 1 || !strings.Contains(o, "daemon_flush_unverified") {
			t.Fatalf("9a first: c=%d o=%s", c, o)
		}
		// Now daemon is not_running and receipt is missing -> MUST still fail daemon_flush_unverified!
		fc.shutdownFn = func(context.Context, string, func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
			return port.DaemonShutdownResult{Action: "not_running"}, nil
		}
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json"); c != 1 || !strings.Contains(o, "daemon_flush_unverified") {
			t.Fatalf("9a resume: c=%d o=%s", c, o)
		}

		// (9b) Replacement Daemon B (inst-B) running -> MUST NOT accept B's receipt for inst-A!
		fc.inspectFn = func(_, _ string) (port.DaemonShutdownReceipt, bool, error) {
			return port.DaemonShutdownReceipt{InstanceID: "inst-B", OK: true}, false, nil
		}
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json"); c != 1 || !strings.Contains(o, "daemon_flush_unverified") {
			t.Fatalf("9b resume: c=%d o=%s", c, o)
		}

		// (9c) Daemon A wrote isolated receipt r1 before crash; replacement B wrote daemon-last-shutdown.json and r2.
		// Using real daemon.Controller against real cache dir.
		envC, _ := uninstallTestEnv(t)
		cacheC := paths.CacheDir(envC)
		cleanerC := paths.NewUninstallCleaner(envC)
		r1 := "0123456789abcdef0123456789abcdef"
		r2 := "fedcba9876543210fedcba9876543210"
		recA, _ := json.Marshal(port.DaemonShutdownReceipt{
			InstanceID:        "inst-A",
			PID:               deadPID,
			RequestID:         r1,
			OK:                true,
			StageErrors:       []string{},
			PersistenceErrors: []string{},
			CompletedAtUnixMs: time.Now().UnixMilli(),
		})
		recB, _ := json.Marshal(port.DaemonShutdownReceipt{
			InstanceID:        "inst-B",
			PID:               deadPID,
			RequestID:         r2,
			OK:                false,
			StageErrors:       []string{"boom"},
			PersistenceErrors: []string{},
			CompletedAtUnixMs: time.Now().UnixMilli(),
		})
		recAPath := filepath.Join(cacheC, "daemon-shutdown-receipt-"+r1+".json")
		uWriteFile(t, recAPath, string(recA), 0o600)
		uWriteFile(t, filepath.Join(cacheC, "daemon-last-shutdown.json"), string(recB), 0o600)
		uWriteFile(t, filepath.Join(cacheC, "daemon-shutdown-receipt-"+r2+".json"), string(recB), 0o600)
		targetsC := cleanerC.ResolveBaseTargets()
		storeC := settings.NewJSONSettingsStore(settings.WithEnv(envC))
		depClaude, _ := storeC.InspectHostDependencies("claude")
		targetsC.HostSettings["claude"] = depClaude.SettingsPath
		targetsC.ResolvedHostSettingsTargets["claude"] = depClaude.ResolvedSettingsTarget
		targetsC.HostHooks["claude"] = depClaude.HooksPath
		targetsC.ResolvedHostHooksTargets["claude"] = depClaude.ResolvedHooksTarget
		targetsC.HostSkills["claude"] = depClaude.SkillPath
		jC := port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         "run-9c",
			StartedAtUnix: time.Now().Unix(),
			UpdatedAtUnix: time.Now().Unix(),
			Request: port.UninstallJournalRequest{
				Hosts:           []string{"claude"},
				PurgeCache:      true,
				ResolvedTargets: targetsC,
			},
			Steps: []port.UninstallJournalStep{
				{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "done"},
				{
					ID:                     "daemon.shutdown",
					Phase:                  "phase_a",
					Target:                 "daemon",
					Status:                 "in_progress",
					ShutdownRequestID:      r1,
					DaemonInstanceID:       "inst-A",
					DaemonInstancePID:      deadPID,
					UnresolvedFlushFailure: true,
				},
				{ID: "purge.cache", Phase: "phase_b", Target: "cache", Status: "pending"},
			},
		}
		if err := cleanerC.SaveJournal(jC); err != nil {
			t.Fatal(err)
		}
		rC := cli.NewDefaultRunner(envC)
		if c, o, e := uRunCLI(rC, envC, "uninstall", "--apply", "--resume", "--expected-run-id", "run-9c", "--confirm-purge", "--json"); c != 0 {
			t.Fatalf("9c resume exit=%d err=%s out=%s", c, e, o)
		}
		if _, err := os.Stat(recAPath); !os.IsNotExist(err) {
			t.Fatalf("9c expected r1 receipt cleaned on completion")
		}
	})

	t.Run("pi_multiset_rewire_resume_and_finalize", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		pkgA := filepath.Join(root, "pkg-a", "agent-hud")
		pkgB := filepath.Join(root, "pkg-b", "agent-hud")
		pkgManaged := filepath.Join(root, "pkg-managed", "agent-hud")
		pkgNew := filepath.Join(root, "pkg-new", "agent-hud")
		for _, d := range []string{pkgA, pkgB, pkgManaged, pkgNew} {
			uWriteFile(t, filepath.Join(d, "package.json"), `{"name":"agent-hud","pi":{"extensions":["adapters/pi/index.ts"]}}`, 0o600)
		}
		piSettings := filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json")
		uWriteFile(t, piSettings, fmt.Sprintf(`{"packages":[%q,"npm:unrelated-pkg",%q,%q]}`, pkgA, pkgB, pkgA), 0o600)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")

		failClaude := false
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
			settings.WithWriteAtomicHook(func(target string, _ []byte) error {
				if failClaude && strings.Contains(target, "claude") {
					return errors.New("fail claude")
				}
				return nil
			}),
		)
		if _, err := store.WireWithOptions("pi", stableBin, port.WireOptions{PackageDir: pkgManaged}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Wire("claude", stableBin, false); err != nil {
			t.Fatal(err)
		}

		failClaude = true
		svc := app.NewUninstallService("1.0.0", store, &fakeDaemonCtrl{}, paths.NewUninstallCleaner(env), paths.NewBinaryManager())
		r := cli.NewRunner(cli.Deps{Uninstall: svc})
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--hosts", "pi,claude", "--json"); c != 1 {
			t.Fatalf("first pi+claude apply: c=%d o=%s", c, o)
		}
		// pi-wire.json MUST still exist (deferred until finalize).
		piBk := filepath.Join(paths.DataDir(env), "backups", "pi-wire.json")
		if _, err := os.Stat(piBk); err != nil {
			t.Fatalf("expected deferred pi-wire.json preserved before finalize: %v", err)
		}
		// External plain wire followed by explicit --package-dir pkgNew.
		if _, err := store.WireWithOptions("pi", stableBin, port.WireOptions{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.WireWithOptions("pi", stableBin, port.WireOptions{PackageDir: pkgNew}); err != nil {
			t.Fatal(err)
		}
		// Resume -> restores [A, unrelated, B, A] and removes pi-wire.json on finalize.
		failClaude = false
		if c, o, e := uRunCLI(r, env, "uninstall", "--apply", "--resume", "--json"); c != 0 {
			t.Fatalf("resume pi+claude: c=%d e=%s o=%s", c, e, o)
		}
		var doc struct {
			Packages []string `json:"packages"`
		}
		rawPi, _ := os.ReadFile(piSettings)
		if err := json.Unmarshal(rawPi, &doc); err != nil {
			t.Fatal(err)
		}
		want := []string{pkgA, "npm:unrelated-pkg", pkgB, pkgA}
		if len(doc.Packages) != len(want) {
			t.Fatalf("pi packages = %#v, want %#v", doc.Packages, want)
		}
		for i := range want {
			if doc.Packages[i] != want[i] {
				t.Fatalf("pi packages[%d] = %q, want %q (full=%#v)", i, doc.Packages[i], want[i], doc.Packages)
			}
		}
		if _, err := os.Stat(piBk); !os.IsNotExist(err) {
			t.Fatalf("expected pi-wire.json deleted after FinalizeHostUninstall")
		}
	})

	t.Run("cross_cache_active_mcp_blocks_purge_binary_and_windows_lock_exit_codes", func(t *testing.T) {
		env1, root := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env1, "bin-v1")
		env2 := make(map[string]string, len(env1))
		for k, v := range env1 {
			env2[k] = v
		}
		env2["XDG_CACHE_HOME"] = filepath.Join(root, "cache-other")
		env2["AGENT_HUD_SOCKET"] = filepath.Join(root, "cache-other", "agent-hud", "daemon.sock")

		pr, pw := io.Pipe()
		srv := mcp.NewServer(mcp.Options{Version: "1.0.0", BaseEnv: env2})
		ctx, cancel := context.WithCancel(context.Background())
		doneCh := make(chan error, 1)
		go func() {
			doneCh <- srv.Serve(ctx, pr, io.Discard)
		}()
		// Wait deterministically without grabbing LOCK_EX (which would race against Serve's 0ms LOCK_SH):
		// Serve acquires L1b/L2 before spawning its stdin reader, and io.Pipe.Write unblocks only once read.
		readyCh := make(chan error, 1)
		go func() {
			_, wErr := pw.Write([]byte("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"))
			readyCh <- wErr
		}()
		select {
		case wErr := <-readyCh:
			if wErr != nil {
				t.Fatalf("write MCP readiness probe: %v", wErr)
			}
		case sErr := <-doneCh:
			t.Fatalf("MCP server exited before becoming ready: %v", sErr)
		case <-time.After(2 * time.Second):
			cancel()
			_ = pw.Close()
			t.Fatalf("timed out waiting for MCP server to read readiness probe")
		}
		r1 := cli.NewDefaultRunner(env1)
		c, out, _ := uRunCLI(r1, env1, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json")
		cancel()
		_ = pw.Close()
		<-doneCh
		if c != 1 || !strings.Contains(out, "uninstall_in_progress") {
			t.Fatalf("cross-cache MCP should block --purge-binary with exit 1: c=%d out=%s", c, out)
		}
		if _, err := os.Stat(stableBin); err != nil {
			t.Fatalf("stable binary was removed while MCP held L1b: %v", err)
		}

		// Clean journal then test Windows running-exe lock -> exit 0 manualActionRequired=true, vs generic EACCES -> exit 1.
		_ = paths.NewUninstallCleaner(env1).RemoveJournal()
		errLock := errors.New("sharing violation")
		errPerm := errors.New("EACCES")
		store := settings.NewJSONSettingsStore(settings.WithEnv(env1))
		cWinLock := paths.NewUninstallCleaner(env1,
			paths.WithRemoveFileFn(func(string) error { return errLock }),
			paths.WithRunningExeLockedPredicate(func(err error) bool { return errors.Is(err, errLock) }),
		)
		rWin := cli.NewRunner(cli.Deps{Uninstall: app.NewUninstallService("1.0.0", store, &fakeDaemonCtrl{}, cWinLock, paths.NewBinaryManager())})
		if cw, ow, _ := uRunCLI(rWin, env1, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json"); cw != 0 || !strings.Contains(ow, `"manualActionRequired": true`) {
			t.Fatalf("windows lock: c=%d out=%s", cw, ow)
		}
		cWinPerm := paths.NewUninstallCleaner(env1,
			paths.WithRemoveFileFn(func(string) error { return errPerm }),
			paths.WithRunningExeLockedPredicate(func(err error) bool { return errors.Is(err, errLock) }),
		)
		rPerm := cli.NewRunner(cli.Deps{Uninstall: app.NewUninstallService("1.0.0", store, &fakeDaemonCtrl{}, cWinPerm, paths.NewBinaryManager())})
		if cp, op, _ := uRunCLI(rPerm, env1, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json"); cp != 1 || !strings.Contains(op, `"failed"`) {
			t.Fatalf("generic perm error: c=%d out=%s", cp, op)
		}
	})

	t.Run("phase_b_cache_failure_blocks_binary_and_xdg_overlap_repo_overlap", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		shared := filepath.Join(root, "xdg-shared")
		env["XDG_CONFIG_HOME"] = shared
		env["XDG_CACHE_HOME"] = shared
		env["XDG_DATA_HOME"] = shared
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		cfgFile := filepath.Join(paths.ConfigDir(env), "config.jsonc")
		uWriteFile(t, cfgFile, `{"theme":{"name":"nord"}}`, 0o600)
		// Live cache lock forces purge.cache to fail and MUST block purge.binary.
		liveLock := filepath.Join(paths.CacheDir(env), "daily-cost-v2.json.lock")
		uWriteFile(t, liveLock, fmt.Sprintf("%d-1\n", os.Getpid()), 0o600)

		r := cli.NewDefaultRunner(env)
		c, out, _ := uRunCLI(r, env, "uninstall", "--apply", "--purge-cache", "--purge-binary", "--confirm-purge", "--json")
		_ = os.Remove(liveLock)
		if c != 1 {
			t.Fatalf("expected exit 1 on purge.cache failure, got %d out=%s", c, out)
		}
		var rep port.UninstallReport
		_ = json.Unmarshal([]byte(out), &rep)
		st := map[string]string{}
		for _, s := range rep.Steps {
			st[s.ID] = s.Status
		}
		if st["purge.cache"] != "failed" || st["purge.binary"] != "blocked_by_prior_failure" {
			t.Fatalf("expected purge.cache failed & purge.binary blocked, got %+v", st)
		}
		if _, err := os.Stat(stableBin); err != nil {
			t.Fatalf("stable binary was removed despite purge.cache failure")
		}
		if _, err := os.Stat(cfgFile); err != nil {
			t.Fatalf("config.jsonc was removed in overlapping XDG dir when only cache+binary requested")
		}

		// Repo overlap -> exit 0 with manualActionRequired=true, binary preserved.
		_ = paths.NewUninstallCleaner(env).RemoveJournal()
		goMod := filepath.Join(paths.DataDir(env), "go.mod")
		uWriteFile(t, goMod, "module example.com/test\n", 0o600)
		cr, or, _ := uRunCLI(r, env, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json")
		if cr != 0 || !strings.Contains(or, `"manualActionRequired": true`) {
			t.Fatalf("repo overlap: c=%d out=%s", cr, or)
		}
		if _, err := os.Stat(stableBin); err != nil {
			t.Fatalf("repo overlap binary was deleted")
		}
	})

	t.Run("posix_chmod_readonly_claude_dir_blocks_phase_b", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires non-root POSIX permissions")
		}
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		if _, err := store.Wire("claude", stableBin, false); err != nil {
			t.Fatal(err)
		}
		claudeDir := env["CLAUDE_CONFIG_DIR"]
		if err := os.Chmod(claudeDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(claudeDir, 0o700) })

		r := cli.NewDefaultRunner(env)
		c, out, _ := uRunCLI(r, env, "uninstall", "--apply", "--hosts", "claude", "--purge-binary", "--confirm-purge", "--json")
		if c != 1 || !strings.Contains(out, "partial_failure") {
			t.Fatalf("chmod readonly dir: c=%d out=%s", c, out)
		}
		if _, err := os.Stat(stableBin); err != nil {
			t.Fatalf("binary removed despite readonly claude dir failure")
		}
	})
}

func TestUninstallPurgeBinary_DualCheckpointReinstallSameSHAGuardAndPreservedPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink & zshrc uninstall integration test runs on Unix")
	}

	// Scenario A: stable binary + managed symlink + dead orphan .upd + ~/.zshrc block -> zero lock self-conflict cleanup;
	// live PID .upd fails; third-party replaced symlink returns done and appears in steps[].preservedPaths.
	t.Run("scenario_A_clean_and_foreign_symlink_preserved_paths", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		env["SHELL"] = "/bin/zsh"
		stableBin := uInstallManagedBinaryWithGen(t, env, "#!/bin/sh\necho 'agent-hud 2.0.3'\n", "aaaaaaaaaaaaaaaa")
		zshrc := filepath.Join(root, ".zshrc")
		uWriteFile(t, zshrc, "# my zshrc\n", 0o600)

		pm := paths.NewPathManager(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry())
		if _, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{}); err != nil {
			t.Fatalf("InstallPath: %v", err)
		}
		deadPID := uDeadPID(t)
		deadUpd := filepath.Join(filepath.Dir(stableBin), fmt.Sprintf(".agent-hud.upd.%d.%d.1234", time.Now().Unix()-120, deadPID))
		uWriteFile(t, deadUpd, "dead-stage", 0o600)

		// Replace managed symlink with third-party symlink -> must appear in steps[].preservedPaths!
		symPath := filepath.Join(root, ".local", "bin", "agent-hud")
		foreignBin := filepath.Join(root, "foreign-agent-hud")
		uWriteFile(t, foreignBin, "foreign", 0o755)
		_ = os.Remove(symPath)
		if err := os.Symlink(foreignBin, symPath); err != nil {
			t.Fatal(err)
		}

		// Live PID .upd blocks purge.binary with exit 1!
		liveUpd := filepath.Join(filepath.Dir(stableBin), fmt.Sprintf(".agent-hud.upd.%d.%d.9999", time.Now().Unix(), os.Getpid()))
		uWriteFile(t, liveUpd, "live-stage", 0o600)
		runner := newUninstallTestRunner(env)
		if code, out, _ := uRunCLI(runner, env, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json"); code != 1 {
			t.Fatalf("live .upd should fail purge.binary: code=%d out=%s", code, out)
		}
		_ = os.Remove(liveUpd)
		_ = paths.NewUninstallCleaner(env, paths.WithUninstallPathConfigurator(pm)).RemoveJournal()

		// Now run clean uninstall --purge-binary -> exit 0, deadUpd/binary/meta/zshrc-block cleaned, foreign symlink in preservedPaths!
		code, out, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json")
		if code != 0 {
			t.Fatalf("clean purge.binary failed: code=%d stderr=%s out=%s", code, stderr, out)
		}
		var rep port.UninstallReport
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("unmarshal report: %v\n%s", err, out)
		}
		if _, err := os.Lstat(stableBin); !os.IsNotExist(err) {
			t.Fatalf("stable binary not removed")
		}
		if _, err := os.Lstat(deadUpd); !os.IsNotExist(err) {
			t.Fatalf("dead orphan .upd not removed")
		}
		zAfter, _ := os.ReadFile(zshrc)
		if strings.Contains(string(zAfter), "# >>> agent-hud >>>") || !strings.Contains(string(zAfter), "# my zshrc") {
			t.Fatalf("unexpected .zshrc after uninstall: %q", string(zAfter))
		}
		foundPreserved := false
		for _, st := range rep.Steps {
			if st.ID == "purge.binary" {
				for _, pp := range st.PreservedPaths {
					if strings.Contains(pp, "agent-hud") && strings.Contains(pp, ".local") {
						foundPreserved = true
					}
				}
			}
		}
		if !foundPreserved {
			t.Fatalf("expected foreign symlink in purge.binary steps[].preservedPaths, got report=%+v", rep.Steps)
		}
	})

	// Scenario B: binary deleted via dual checkpoint, PATH hard I/O error fails (exit 1, BinaryRemoved=true),
	// switch SHELL=/bin/bash and --resume -> NO resume_target_drift, cleans remaining artifacts, merges historical affectedPaths!
	t.Run("scenario_B_binary_removed_then_path_io_fail_resume_across_shell_change", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("requires non-root permissions for chmod")
		}
		env, root := uninstallTestEnv(t)
		zdot := filepath.Join(root, "zdot")
		_ = os.MkdirAll(zdot, 0o700)
		env["SHELL"] = "/bin/zsh"
		env["ZDOTDIR"] = zdot
		stableBin := uInstallManagedBinaryWithGen(t, env, "#!/bin/sh\necho 'agent-hud 2.0.3'\n", "bbbbbbbbbbbbbbbb")
		zshrc := filepath.Join(zdot, ".zshrc")
		uWriteFile(t, zshrc, "# keep\n", 0o600)
		pm := paths.NewPathManager(paths.WithWinEnvPathStore(paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)), paths.WithDisallowRealWindowsRegistry())
		if _, err := pm.InstallPath(context.Background(), env, port.PathInstallOptions{}); err != nil {
			t.Fatalf("InstallPath: %v", err)
		}
		// Make ZDOTDIR read-only so writing temp rc next to .zshrc fails with EACCES AFTER binary is removed!
		if err := os.Chmod(zdot, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(zdot, 0o700) })

		runner := newUninstallTestRunner(env)
		code1, out1, _ := uRunCLI(runner, env, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json")
		_ = os.Chmod(zdot, 0o700)
		if code1 != 1 {
			t.Fatalf("expected exit 1 on PATH hard I/O error: code=%d out=%s", code1, out1)
		}
		// Binary was deleted and journal retains BinaryRemoved=true!
		if _, err := os.Lstat(stableBin); !os.IsNotExist(err) {
			t.Fatalf("expected binary deleted before PATH error")
		}
		j, ok, err := paths.NewUninstallCleaner(env).LoadJournal()
		if err != nil || !ok {
			t.Fatalf("expected journal retained after PATH I/O error: ok=%v err=%v", ok, err)
		}
		binStepRemoved := false
		for _, st := range j.Steps {
			if st.ID == "purge.binary" && st.BinaryRemoved && st.BinaryDeleteAttempted {
				binStepRemoved = true
			}
		}
		if !binStepRemoved {
			t.Fatalf("expected BinaryDeleteAttempted=true & BinaryRemoved=true in journal, got %+v", j.Steps)
		}

		// Switch SHELL=/bin/bash and --resume -> must NOT report resume_target_drift!
		env["SHELL"] = "/bin/bash"
		runner2 := newUninstallTestRunner(env)
		code2, out2, stderr2 := uRunCLI(runner2, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json")
		if code2 != 0 {
			t.Fatalf("resume after SHELL change failed: code=%d stderr=%s out=%s", code2, stderr2, out2)
		}
		var rep2 port.UninstallReport
		_ = json.Unmarshal([]byte(out2), &rep2)
		mergedBinPath := false
		for _, st := range rep2.Steps {
			if st.ID == "purge.binary" {
				for _, ap := range st.AffectedPaths {
					if strings.HasSuffix(ap, "/agent-hud") && strings.Contains(ap, "/data/") {
						mergedBinPath = true
					}
				}
			}
		}
		if !mergedBinPath {
			t.Fatalf("expected historical deleted binary path merged into resume affectedPaths, got %+v", rep2.Steps)
		}
		if z2, _ := os.ReadFile(zshrc); strings.Contains(string(z2), "# >>> agent-hud >>>") {
			t.Fatalf("expected .zshrc managed block removed on resume, got %q", string(z2))
		}
	})

	// Scenarios C6, C7, C8a, C8b end-to-end CLI verification!
	t.Run("scenario_C6_real_legacy_v1_journal_preserves_reinstalled_binary_and_resumes_cache", func(t *testing.T) {
		env, root := uninstallTestEnv(t)
		cacheDir := paths.CacheDir(env)
		dataDir := paths.DataDir(env)
		cfgDir := paths.ConfigDir(env)
		uWriteFile(t, filepath.Join(cacheDir, "pricing-catalog.json"), `{}`, 0o600)
		uWriteFile(t, filepath.Join(cacheDir, "update-stage", ".stage-99999999-1700000000-aabbccdd.bin"), "stale", 0o600)
		stableBin := uInstallManagedBinaryWithGen(t, env, "reinstalled-v2", "cccccccccccccccc")
		// Also create an unfrozen managed symlink to prove C6 NEVER infers/deletes unfrozen PATH!
		symPath := filepath.Join(root, ".local", "bin", "agent-hud")
		_ = os.MkdirAll(filepath.Dir(symPath), 0o700)
		_ = os.Symlink(stableBin, symPath)

		canonData, _ := paths.ResolveCanonicalTarget(dataDir)
		canonCache, _ := paths.ResolveCanonicalTarget(cacheDir)
		canonCfg, _ := paths.ResolveCanonicalTarget(cfgDir)
		canonBin, _ := paths.ResolveCanonicalTarget(stableBin)
		canonPi, _ := paths.ResolveCanonicalTarget(filepath.Join(dataDir, "pi-package"))
		canonSock, _ := paths.ResolveCanonicalTarget(paths.RuntimeSocketPath(env))

		// Collect authentic legacy HEAD v1 host targets (without any new T04 freeze/checkpoint/updateStageDir fields!).
		hsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
		hostSettings := map[string]string{}
		resolvedSettings := map[string]string{}
		hostHooks := map[string]string{}
		resolvedHooks := map[string]string{}
		hostSkills := map[string]string{}
		for _, h := range []string{"claude", "agy", "pi", "codex"} {
			dep, _ := hsStore.InspectHostDependencies(h)
			hostSettings[h] = dep.SettingsPath
			resolvedSettings[h] = dep.ResolvedSettingsTarget
			hostHooks[h] = dep.HooksPath
			resolvedHooks[h] = dep.ResolvedHooksTarget
			hostSkills[h] = dep.SkillPath
		}
		hsJSON, _ := json.Marshal(hostSettings)
		rsJSON, _ := json.Marshal(resolvedSettings)
		hhJSON, _ := json.Marshal(hostHooks)
		rhJSON, _ := json.Marshal(resolvedHooks)
		hkJSON, _ := json.Marshal(hostSkills)

		// Authentic legacy HEAD v1 uninstall-journal.json (zero new freeze/checkpoint/updateStageDir fields!).
		rawV1Journal := fmt.Sprintf(`{
  "schemaVersion": 1,
  "runId": "0123456789abcdef0123456789abcdef",
  "startedAtUnix": 1700000000,
  "updatedAtUnix": 1700000000,
  "request": {
    "hosts": ["claude", "agy", "pi", "codex"],
    "purgeCache": true,
    "purgeConfig": false,
    "purgePiPackage": false,
    "purgeBinary": true,
    "purgeAll": false,
    "resolvedTargets": {
      "configDir": %q,
      "cacheDir": %q,
      "dataDir": %q,
      "stableBinaryPath": %q,
      "socketPath": %q,
      "piPackageDir": %q,
      "hostSettings": %s,
      "resolvedHostSettingsTargets": %s,
      "hostHooks": %s,
      "resolvedHostHooksTargets": %s,
      "hostSkills": %s
    }
  },
  "steps": [
    {"id": "host.claude", "phase": "phase_a", "target": "claude", "status": "done", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "host.agy", "phase": "phase_a", "target": "agy", "status": "done", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "host.pi", "phase": "phase_a", "target": "pi", "status": "done", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "host.codex", "phase": "phase_a", "target": "codex", "status": "done", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "daemon.shutdown", "phase": "phase_a", "target": "daemon", "status": "skipped", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "purge.cache", "phase": "phase_b", "target": "cache", "status": "pending", "affectedPaths": [], "expectedRestoredSources": []},
    {"id": "purge.binary", "phase": "phase_b", "target": "binary", "status": "pending", "affectedPaths": [], "expectedRestoredSources": []}
  ]
}`, canonCfg, canonCache, canonData, canonBin, canonSock, canonPi, hsJSON, rsJSON, hhJSON, rhJSON, hkJSON)
		uWriteFile(t, filepath.Join(dataDir, "uninstall-journal.json"), rawV1Journal, 0o600)

		runner := newUninstallTestRunner(env)
		code, out, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json")
		if code != 0 {
			t.Fatalf("C6 legacy v1 resume failed: code=%d stderr=%s out=%s", code, stderr, out)
		}
		var rep port.UninstallReport
		_ = json.Unmarshal([]byte(out), &rep)
		st := map[string]port.UninstallStepResult{}
		for _, s := range rep.Steps {
			st[s.ID] = s
		}
		if st["purge.cache"].Status != "done" {
			t.Fatalf("C6 expected purge.cache=done, got %+v", st["purge.cache"])
		}
		if st["purge.binary"].Status != "manual_required" || !strings.Contains(st["purge.binary"].Message, "target_reinstalled") {
			t.Fatalf("C6 expected purge.binary manual_required (target_reinstalled), got %+v", st["purge.binary"])
		}
		if _, err := os.Lstat(stableBin); err != nil {
			t.Fatalf("C6 deleted reinstalled binary!")
		}
		if _, err := os.Lstat(symPath); err != nil {
			t.Fatalf("C6 inferred/deleted unfrozen symlink!")
		}
	})

	t.Run("scenario_C8a_and_C8b_legacy_dead_lock_invalidation_and_tx_priority", func(t *testing.T) {
		// C8a: legacy dead lock + G1 metadata (no tx) -> SweepOrphans persists G1 in invalidated-gen -> --resume returns manual_required (target_reinstalled).
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinaryWithGen(t, env, "same-sha-body", "1111111111111111")
		binDir := filepath.Dir(stableBin)
		deadPID := uDeadPID(t)

		// Interrupt Phase A to produce a real frozen journal with G1!
		claudeDir := env["CLAUDE_CONFIG_DIR"]
		uWriteFile(t, filepath.Join(claudeDir, "settings.json"), fmt.Sprintf(`{"statusLine":{"type":"command","command":"%s render --host claude"}}`, stableBin), 0o600)
		_ = os.Chmod(claudeDir, 0o500)
		runner := newUninstallTestRunner(env)
		if c, out, _ := uRunCLI(runner, env, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json"); c != 1 {
			_ = os.Chmod(claudeDir, 0o700)
			t.Fatalf("expected Phase A failure to create journal: c=%d out=%s", c, out)
		}
		_ = os.Chmod(claudeDir, 0o700)

		// Legacy non-transactional publisher leaves dead lock + same G1 metadata (no tx).
		uWriteFile(t, filepath.Join(binDir, "agent-hud.lock"), fmt.Sprintf("pid=%d\n", deadPID), 0o600)
		_ = paths.SweepOrphans(paths.SweepDirs{DataDir: paths.DataDir(env)}, time.Now())
		invRaw, err := os.ReadFile(filepath.Join(binDir, ".agent-hud-gen-invalidated.json"))
		if err != nil || !strings.Contains(string(invRaw), "1111111111111111") {
			t.Fatalf("C8a expected G1 in .agent-hud-gen-invalidated.json, got %q err=%v", string(invRaw), err)
		}

		c8aCode, c8aOut, _ := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json")
		if c8aCode != 0 {
			t.Fatalf("C8a resume exit=%d out=%s", c8aCode, c8aOut)
		}
		var rep8a port.UninstallReport
		_ = json.Unmarshal([]byte(c8aOut), &rep8a)
		for _, s := range rep8a.Steps {
			if s.ID == "purge.binary" && (s.Status != "manual_required" || !strings.Contains(s.Message, "target_reinstalled")) {
				t.Fatalf("C8a expected manual_required (target_reinstalled), got %+v", s)
			}
		}
		if _, err := os.Lstat(stableBin); err != nil {
			t.Fatalf("C8a deleted binary!")
		}

		// C8b: legacy dead lock + open rollback_pending/R0c tx -> SweepOrphans writes G1 + BinaryBlockReason -> --resume returns failed (exit 1)!
		envB, _ := uninstallTestEnv(t)
		stableBinB := uInstallManagedBinaryWithGen(t, envB, "same-sha-b", "2222222222222222")
		binDirB := filepath.Dir(stableBinB)
		claudeDirB := envB["CLAUDE_CONFIG_DIR"]
		uWriteFile(t, filepath.Join(claudeDirB, "settings.json"), fmt.Sprintf(`{"statusLine":{"type":"command","command":"%s render --host claude"}}`, stableBinB), 0o600)
		_ = os.Chmod(claudeDirB, 0o500)
		runnerB := newUninstallTestRunner(envB)
		if c, out, _ := uRunCLI(runnerB, envB, "uninstall", "--apply", "--purge-binary", "--confirm-purge", "--json"); c != 1 {
			_ = os.Chmod(claudeDirB, 0o700)
			t.Fatalf("C8b phase A fail: c=%d out=%s", c, out)
		}
		_ = os.Chmod(claudeDirB, 0o700)

		txB, _ := json.Marshal(paths.PublishTx{
			SchemaVersion: 1, TxID: "aaaaaaaaaaaaaaaa", PID: deadPID, State: "rollback_pending",
			TargetName: filepath.Base(stableBinB), TmpName: fmt.Sprintf(".agent-hud.upd.1700000000.%d.a001", deadPID),
			OldSHA256: uSHA("same-sha-b"), NewSHA256: uSHA("new-b"),
			OldPublishGenID: "2222222222222222", NewPublishGenID: "3333333333333333",
			NewVersion: "2.0.3", CreatedAtUnix: 1700000000,
		})
		uWriteFile(t, filepath.Join(binDirB, ".agent-hud-publish-tx.json"), string(txB), 0o600)
		uWriteFile(t, filepath.Join(binDirB, "agent-hud.lock"), fmt.Sprintf("pid=%d\n", deadPID), 0o600)

		swB := paths.SweepOrphans(paths.SweepDirs{DataDir: paths.DataDir(envB)}, time.Now())
		if swB.BinaryBlockReason != "unrecoverable_publish_tx" {
			t.Fatalf("C8b SweepOrphans BlockReason=%q, want unrecoverable_publish_tx", swB.BinaryBlockReason)
		}
		c8bCode, c8bOut, _ := uRunCLI(runnerB, envB, "uninstall", "--apply", "--resume", "--confirm-purge", "--json")
		if c8bCode != 1 {
			t.Fatalf("C8b expected exit 1 (failed), got %d out=%s", c8bCode, c8bOut)
		}
		if _, err := os.Lstat(stableBinB); err != nil {
			t.Fatalf("C8b deleted binary!")
		}
		if invB, err := os.ReadFile(filepath.Join(binDirB, ".agent-hud-gen-invalidated.json")); err != nil || !strings.Contains(string(invB), "2222222222222222") {
			t.Fatalf("C8b expected G1 retained in invalidated-gen, got %q err=%v", string(invB), err)
		}
	})
}

func TestUninstallPurgeCache_ActiveUpdateL2AndOrphanedUpdateFlock(t *testing.T) {
	// 1. Active Stage 1 (L2 SH + update.flock EX) blocks uninstall --purge-cache at Phase B domain lock with uninstall_in_progress (exit 1)!
	t.Run("active_stage1_l2_sh_blocks_purge_cache", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		cacheDir := paths.CacheDir(env)
		uWriteFile(t, filepath.Join(cacheDir, "sync-state", "update.json"), `{"schemaVersion":1}`, 0o600)

		uL2, acqL2, err := paths.TryAcquireSharedLock(paths.LifecycleCacheLockPath(cacheDir))
		if err != nil || !acqL2 {
			t.Fatalf("acquire L2 SH: %v", err)
		}
		defer uL2()
		uUpd, acqU, err := paths.TryAcquireFileLock(filepath.Join(cacheDir, "sync-state", "update.flock"))
		if err != nil || !acqU {
			t.Fatalf("acquire update.flock EX: %v", err)
		}
		defer uUpd()

		runner := newUninstallTestRunner(env)
		code, out, _ := uRunCLI(runner, env, "uninstall", "--apply", "--purge-cache", "--confirm-purge", "--json")
		if code != 1 || !strings.Contains(out, "uninstall_in_progress") {
			t.Fatalf("expected exit 1 uninstall_in_progress, got code=%d out=%s", code, out)
		}
		if _, ok, _ := paths.NewUninstallCleaner(env).LoadJournal(); !ok {
			t.Fatalf("expected journal retained after uninstall_in_progress")
		}
	})

	// 2. Orphaned update.flock EX without L2 -> Pass 1 fails closed; idle cleans update.json & update-stage/.stage-* preserving update.flock!
	t.Run("orphaned_update_flock_and_idle_cleanup", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		cacheDir := paths.CacheDir(env)
		updJSON := filepath.Join(cacheDir, "sync-state", "update.json")
		updFlock := filepath.Join(cacheDir, "sync-state", "update.flock")
		stageFile := filepath.Join(cacheDir, "update-stage", fmt.Sprintf(".stage-%d-1700000000-1234abcd.bin", uDeadPID(t)))
		uWriteFile(t, updJSON, `{"schemaVersion":1}`, 0o600)
		uWriteFile(t, stageFile, "staged", 0o600)

		uOrph, acq, err := paths.TryAcquireFileLock(updFlock)
		if err != nil || !acq {
			t.Fatalf("lock orphaned update.flock: %v", err)
		}
		runner := newUninstallTestRunner(env)
		code, out, _ := uRunCLI(runner, env, "uninstall", "--apply", "--purge-cache", "--confirm-purge", "--json")
		uOrph()
		if code != 1 {
			t.Fatalf("expected exit 1 on orphaned update.flock, got code=%d out=%s", code, out)
		}
		if _, err := os.Lstat(updJSON); err != nil {
			t.Fatalf("update.json deleted despite orphaned update.flock!")
		}

		// Resume when idle -> removes update.json and stageFile while preserving update.flock!
		code2, out2, stderr2 := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--confirm-purge", "--json")
		if code2 != 0 {
			t.Fatalf("idle resume purge-cache failed: code=%d stderr=%s out=%s", code2, stderr2, out2)
		}
		if _, err := os.Lstat(updJSON); !os.IsNotExist(err) {
			t.Fatalf("update.json not removed on idle purge-cache")
		}
		if _, err := os.Lstat(stageFile); !os.IsNotExist(err) {
			t.Fatalf("update-stage/.stage-* not removed on idle purge-cache")
		}
		if _, err := os.Lstat(updFlock); err != nil {
			t.Fatalf("update.flock must be preserved!")
		}
	})
}

func TestCLIUninstallResume_PreCheckRejectsFrozenPathParentSymlinkBeforeBinaryDelete(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink parent drift test")
	}
	env, root := uninstallTestEnv(t)
	dd := paths.DataDir(env)
	binDir := filepath.Join(dd, "bin")
	if err := os.MkdirAll(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	stableBin := filepath.Join(binDir, "agent-hud")
	binBytes := []byte("#!/bin/sh\necho agent-hud 2.0.2\n")
	if err := os.WriteFile(stableBin, binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	binSum := sha256.Sum256(binBytes)
	binSHA := hex.EncodeToString(binSum[:])
	metaBytes, _ := json.Marshal(paths.ManagedBinaryMetadata{
		SchemaVersion:   1,
		BinaryName:      "agent-hud",
		SHA256:          binSHA,
		InstalledAtUnix: 1700000000,
		PublishGenID:    "1122334455667788",
	})
	if err := os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), metaBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	// Install managed PATH first so FrozenPath.SymlinkPath is captured (~/.local/bin/agent-hud).
	winMem := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
	r := cli.NewDefaultRunnerWithOptions(env, cli.WithPathOptions(
		paths.WithWinEnvPathStore(winMem),
		paths.WithDisallowRealWindowsRegistry(),
	))
	var pOut, pErr bytes.Buffer
	if code := r.Run(context.Background(), []string{"path", "install", "--json"}, nil, &pOut, &pErr, env); code != 0 {
		t.Fatalf("path install failed: code=%d out=%s err=%s", code, pOut.String(), pErr.String())
	}

	// Make claude settings fail Phase A by wiring claude then making its dir read-only so uninstall creates journal before Phase B!
	claudeSettings := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
	_ = os.MkdirAll(filepath.Dir(claudeSettings), 0o700)
	_ = os.WriteFile(claudeSettings, []byte(`{"statusLine":{"type":"command","command":"`+stableBin+` render --host claude"}}`), 0o600)
	_ = os.Chmod(filepath.Dir(claudeSettings), 0o500)
	defer func() { _ = os.Chmod(filepath.Dir(claudeSettings), 0o700) }()

	var u1Out, u1Err bytes.Buffer
	code1 := r.Run(context.Background(), []string{"uninstall", "--apply", "--hosts", "claude", "--purge-binary", "--confirm-purge", "--json"}, nil, &u1Out, &u1Err, env)
	if code1 != 1 {
		t.Fatalf("expected Phase A failure creating journal, got code=%d out=%s err=%s", code1, u1Out.String(), u1Err.String())
	}
	var rep1 port.UninstallReport
	if err := json.Unmarshal(u1Out.Bytes(), &rep1); err != nil || rep1.RunID == "" {
		t.Fatalf("expected journal runId from failed Phase A: err=%v out=%s", err, u1Out.String())
	}
	// Restore claude dir permissions so resume could proceed if pre-check didn't catch the symlink drift!
	_ = os.Chmod(filepath.Dir(claudeSettings), 0o700)

	// Now replace ~/.local/bin (parent of FrozenPath.SymlinkPath) with a symlink!
	localBin := filepath.Join(root, ".local", "bin")
	if err := os.RemoveAll(localBin); err != nil {
		t.Fatal(err)
	}
	otherDir := filepath.Join(root, "hijacked-bin")
	_ = os.MkdirAll(otherDir, 0o700)
	if err := os.Symlink(otherDir, localBin); err != nil {
		t.Fatal(err)
	}

	// Resume MUST fail at pre-check with resume_target_drift (exit 2) BEFORE deleting stableBin!
	var u2Out, u2Err bytes.Buffer
	code2 := r.Run(context.Background(), []string{
		"uninstall", "--apply", "--resume", "--expected-run-id", rep1.RunID, "--confirm-purge", "--json",
	}, nil, &u2Out, &u2Err, env)
	if code2 != 2 {
		t.Fatalf("expected exit 2 (resume_target_drift) on FrozenPath parent symlink drift, got code=%d out=%s err=%s", code2, u2Out.String(), u2Err.String())
	}
	if !strings.Contains(u2Out.String(), "resume_target_drift") {
		t.Fatalf("expected resume_target_drift in output, got %s", u2Out.String())
	}
	if _, err := os.Lstat(stableBin); err != nil {
		t.Fatalf("stable binary was deleted before pre-check caught FrozenPath parent symlink drift! err=%v", err)
	}
}

func TestInvalidSocketEnvBlocksDaemonDoctorFixAndUninstallBeforeAnySideEffect(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX socket & orphan side-effect matrix")
	}

	setupWorkspace := func(t *testing.T, sockEnv string) (env map[string]string, orphanPath, claudeSettings, journalPath string) {
		t.Helper()
		env, _ = uninstallTestEnv(t)
		env["AGENT_HUD_SOCKET"] = sockEnv

		cacheDir := paths.CacheDir(env)
		dataDir := paths.DataDir(env)
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		// Seed a cleanable orphan temp file (>3m old, matching both SweepOrphans and PurgeCache .tmp-<digits> whitelist).
		orphanPath = filepath.Join(cacheDir, ".tmp-12345")
		uWriteFile(t, orphanPath, "orphan", 0o600)
		oldMod := time.Now().Add(-5 * time.Minute)
		_ = os.Chtimes(orphanPath, oldMod, oldMod)

		// Seed a wired Claude settings file that doctor --fix / uninstall would modify if allowed to run.
		claudeSettings = filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
		uWriteFile(t, claudeSettings, `{"statusLine":{"type":"command","command":"/usr/local/bin/agent-hud render --host claude"}}`, 0o600)

		journalPath = filepath.Join(dataDir, "uninstall-journal.json")
		return env, orphanPath, claudeSettings, journalPath
	}

	badSock := "/tmp/bad\nsocket.sock"

	// 1. `agent-hud daemon` (via cli.Run fast path) rejects invalid AGENT_HUD_SOCKET BEFORE SweepOrphans!
	t.Run("daemon_env_zero_side_effects", func(t *testing.T) {
		env, orphanPath, _, _ := setupWorkspace(t, badSock)
		var out, errBuf bytes.Buffer
		code := cli.Run(context.Background(), []string{"daemon", "--idle-timeout", "1s"}, nil, &out, &errBuf, env)
		if code != 2 {
			t.Fatalf("daemon with invalid AGENT_HUD_SOCKET exit=%d, want 2 (stderr=%q)", code, errBuf.String())
		}
		if _, err := os.Lstat(orphanPath); err != nil {
			t.Fatalf("daemon ran SweepOrphans despite invalid AGENT_HUD_SOCKET! err=%v", err)
		}
	})

	// 2. `agent-hud daemon --socket` with control char rejects BEFORE SweepOrphans!
	t.Run("daemon_flag_zero_side_effects", func(t *testing.T) {
		env, orphanPath, _, _ := setupWorkspace(t, "")
		delete(env, "AGENT_HUD_SOCKET")
		var out, errBuf bytes.Buffer
		code := cli.Run(context.Background(), []string{"daemon", "--socket", "/tmp/bad\tsock.sock", "--idle-timeout", "1s"}, nil, &out, &errBuf, env)
		if code != 2 {
			t.Fatalf("daemon --socket with control char exit=%d, want 2 (stderr=%q)", code, errBuf.String())
		}
		if _, err := os.Lstat(orphanPath); err != nil {
			t.Fatalf("daemon --socket ran SweepOrphans despite control char! err=%v", err)
		}
	})

	// 3. `agent-hud doctor --fix` rejects invalid AGENT_HUD_SOCKET BEFORE RepairService.Repair (zero orphan/host edits)!
	t.Run("doctor_fix_zero_side_effects", func(t *testing.T) {
		env, orphanPath, claudeSettings, _ := setupWorkspace(t, badSock)
		beforeClaude, _ := os.ReadFile(claudeSettings)
		var out, errBuf bytes.Buffer
		code := cli.Run(context.Background(), []string{"doctor", "--fix", "--json"}, nil, &out, &errBuf, env)
		if code == 0 {
			t.Fatalf("doctor --fix with invalid AGENT_HUD_SOCKET must exit non-0 (out=%s err=%s)", out.String(), errBuf.String())
		}
		if _, err := os.Lstat(orphanPath); err != nil {
			t.Fatalf("doctor --fix swept orphan file despite invalid AGENT_HUD_SOCKET! err=%v", err)
		}
		afterClaude, _ := os.ReadFile(claudeSettings)
		if string(afterClaude) != string(beforeClaude) {
			t.Fatalf("doctor --fix modified claude settings despite invalid AGENT_HUD_SOCKET")
		}
	})

	// 4. Read-only `agent-hud doctor --json` preserves exit 0 with non-blocking daemon warning.
	t.Run("doctor_readonly_warns_and_exits_0", func(t *testing.T) {
		env, orphanPath, _, _ := setupWorkspace(t, badSock)
		var out, errBuf bytes.Buffer
		code := cli.Run(context.Background(), []string{"doctor", "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("read-only doctor with invalid AGENT_HUD_SOCKET exit=%d, want 0 (out=%s err=%s)", code, out.String(), errBuf.String())
		}
		var rep port.DoctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("unmarshal doctor report: %v (raw=%s)", err, out.String())
		}
		if rep.Daemon == nil || strings.TrimSpace(rep.Daemon.Warning) == "" {
			t.Fatalf("expected non-blocking Daemon.Warning in read-only doctor, got %+v", rep.Daemon)
		}
		if _, err := os.Lstat(orphanPath); err != nil {
			t.Fatalf("read-only doctor touched orphan file: %v", err)
		}
	})

	// 5. `agent-hud uninstall --plan --json` reports blocking reason; `--apply --purge all --confirm-purge --json`
	//    exits 2 with exact errorCode="invalid_socket_path", zero journal, zero host modification, zero cleanup.
	t.Run("uninstall_blocked_and_valid_control_group_succeeds", func(t *testing.T) {
		env, orphanPath, claudeSettings, journalPath := setupWorkspace(t, badSock)
		beforeClaude, _ := os.ReadFile(claudeSettings)
		runner := newUninstallTestRunner(env)

		pCode, pOut, pErr := uRunCLI(runner, env, "uninstall", "--plan", "--json")
		if pCode != 0 {
			t.Fatalf("uninstall --plan exit=%d, want 0 (err=%s)", pCode, pErr)
		}
		var plan port.UninstallPlan
		if err := json.Unmarshal([]byte(pOut), &plan); err != nil {
			t.Fatalf("unmarshal plan: %v (raw=%s)", err, pOut)
		}
		if plan.OK || !strings.Contains(strings.Join(plan.BlockingReasons, " "), "invalid_socket_path") {
			t.Fatalf("expected plan blocked with invalid_socket_path, got OK=%v reasons=%v", plan.OK, plan.BlockingReasons)
		}

		aCode, aOut, aErr := uRunCLI(runner, env, "uninstall", "--apply", "--purge", "all", "--confirm-purge", "--json")
		if aCode != 2 {
			t.Fatalf("uninstall --apply with invalid AGENT_HUD_SOCKET exit=%d, want 2 (out=%s err=%s)", aCode, aOut, aErr)
		}
		var errDoc map[string]any
		if err := json.Unmarshal([]byte(aOut), &errDoc); err != nil {
			t.Fatalf("unmarshal uninstall error JSON: %v (raw=%s)", err, aOut)
		}
		if errDoc["errorCode"] != "invalid_socket_path" {
			t.Fatalf("uninstall errorCode = %v, want invalid_socket_path (raw=%s)", errDoc["errorCode"], aOut)
		}
		if _, err := os.Lstat(journalPath); !os.IsNotExist(err) {
			t.Fatalf("uninstall created journal despite invalid_socket_path: err=%v", err)
		}
		if _, err := os.Lstat(orphanPath); err != nil {
			t.Fatalf("uninstall modified cache despite invalid_socket_path: err=%v", err)
		}
		afterClaude, _ := os.ReadFile(claudeSettings)
		if string(afterClaude) != string(beforeClaude) {
			t.Fatalf("uninstall modified claude settings despite invalid_socket_path")
		}

		// Valid-socket control group with --purge all enters normal uninstall and succeeds.
		validSock := filepath.Join(paths.CacheDir(env), "daemon.sock")
		envValid, orphanValid, claudeValid, _ := setupWorkspace(t, validSock)
		validRunner := newUninstallTestRunner(envValid)
		vCode, vOut, vErr := uRunCLI(validRunner, envValid, "uninstall", "--apply", "--purge", "all", "--confirm-purge", "--json")
		if vCode != 0 {
			t.Fatalf("valid-socket control group uninstall exit=%d, want 0 (out=%s err=%s)", vCode, vOut, vErr)
		}
		if _, err := os.Lstat(orphanValid); !os.IsNotExist(err) {
			t.Fatalf("valid-socket control group should have purged cache orphan, err=%v", err)
		}
		afterValidClaude, _ := os.ReadFile(claudeValid)
		if strings.Contains(string(afterValidClaude), "agent-hud") {
			t.Fatalf("valid-socket control group should have unwired claude: %s", string(afterValidClaude))
		}
	})

	// 6. Hot-path `render` and `hook` still exit 0 even with invalid AGENT_HUD_SOCKET.
	t.Run("render_and_hook_exit_0", func(t *testing.T) {
		env, _, _, _ := setupWorkspace(t, badSock)
		var out, errBuf bytes.Buffer
		rCode := cli.Run(context.Background(), []string{"render", "--host", "claude"}, strings.NewReader(`{"model":{"display_name":"Sonnet"}}`), &out, &errBuf, env)
		if rCode != 0 {
			t.Fatalf("render exit=%d, want 0", rCode)
		}
		hCode := cli.Run(context.Background(), []string{"hook", "--host", "claude", "--event", "Stop"}, strings.NewReader(`{"session_id":"s1"}`), &out, &errBuf, env)
		if hCode != 0 {
			t.Fatalf("hook exit=%d, want 0", hCode)
		}
	})
}

func TestLegacyRuntimeSocketJournalDriftEmitsManualResumeHint(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX runtime socket drift test")
	}
	env, root := uninstallTestEnv(t)
	delete(env, "AGENT_HUD_SOCKET")
	rtDir := filepath.Join(root, "rt")
	if err := os.MkdirAll(rtDir, 0o700); err != nil {
		t.Fatal(err)
	}
	env["XDG_RUNTIME_DIR"] = rtDir

	dataDir := paths.DataDir(env)
	cacheDir := paths.CacheDir(env)
	cfgDir := paths.ConfigDir(env)
	canonData, _ := paths.ResolveCanonicalTarget(dataDir)
	canonCache, _ := paths.ResolveCanonicalTarget(cacheDir)
	canonCfg, _ := paths.ResolveCanonicalTarget(cfgDir)
	canonBin, _ := paths.ResolveCanonicalTarget(paths.StableBinaryPath(env))
	canonPi, _ := paths.ResolveCanonicalTarget(filepath.Join(dataDir, "pi-package"))
	legacySock, _ := paths.ResolveCanonicalTarget(filepath.Join(rtDir, "agent-hud", "daemon.sock"))

	hsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	hostSettings := map[string]string{}
	resolvedSettings := map[string]string{}
	hostHooks := map[string]string{}
	resolvedHooks := map[string]string{}
	hostSkills := map[string]string{}
	for _, h := range []string{"claude", "agy", "pi", "codex"} {
		dep, _ := hsStore.InspectHostDependencies(h)
		hostSettings[h] = dep.SettingsPath
		resolvedSettings[h] = dep.ResolvedSettingsTarget
		hostHooks[h] = dep.HooksPath
		resolvedHooks[h] = dep.ResolvedHooksTarget
		hostSkills[h] = dep.SkillPath
	}

	j := port.UninstallJournal{
		SchemaVersion: 1,
		RunID:         "abcdef0123456789abcdef0123456789",
		StartedAtUnix: 1700000000,
		UpdatedAtUnix: 1700000000,
		Request: port.UninstallJournalRequest{
			Hosts: []string{"claude", "agy", "pi", "codex"},
			ResolvedTargets: port.UninstallJournalTargets{
				ConfigDir:                   canonCfg,
				CacheDir:                    canonCache,
				DataDir:                     canonData,
				StableBinaryPath:            canonBin,
				SocketPath:                  legacySock,
				PiPackageDir:                canonPi,
				HostSettings:                hostSettings,
				ResolvedHostSettingsTargets: resolvedSettings,
				HostHooks:                   hostHooks,
				ResolvedHostHooksTargets:    resolvedHooks,
				HostSkills:                  hostSkills,
			},
		},
		Steps: []port.UninstallJournalStep{
			{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "done", AffectedPaths: []string{}, ExpectedRestoredSources: []string{}},
			{ID: "host.agy", Phase: "phase_a", Target: "agy", Status: "done", AffectedPaths: []string{}, ExpectedRestoredSources: []string{}},
			{ID: "host.pi", Phase: "phase_a", Target: "pi", Status: "done", AffectedPaths: []string{}, ExpectedRestoredSources: []string{}},
			{ID: "host.codex", Phase: "phase_a", Target: "codex", Status: "done", AffectedPaths: []string{}, ExpectedRestoredSources: []string{}},
			{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "pending", AffectedPaths: []string{}, ExpectedRestoredSources: []string{}},
		},
	}
	raw, _ := json.MarshalIndent(j, "", "  ")
	uWriteFile(t, filepath.Join(dataDir, "uninstall-journal.json"), string(raw), 0o600)

	runner := newUninstallTestRunner(env)
	code, out, errStr := uRunCLI(runner, env, "uninstall", "--apply", "--resume", "--json")
	if code != 2 {
		t.Fatalf("resume with legacy runtime socket drift exit=%d, want 2 (out=%s err=%s)", code, out, errStr)
	}
	if !strings.Contains(out, "resume_target_drift") || !strings.Contains(out, "AGENT_HUD_SOCKET=") {
		t.Fatalf("expected resume_target_drift with AGENT_HUD_SOCKET manual resume hint, got %s", out)
	}
}

func TestUninstallCodexBackupAttributionMatchedAndLegacyRejected(t *testing.T) {
	// 1. Matched settingsPath attribution succeeds and consumes/preserves dual fields cleanly.
	t.Run("matched_settings_path_succeeds", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v2")
		codexCfg := filepath.Join(env["CODEX_HOME"], "config.toml")
		uWriteFile(t, codexCfg, fmt.Sprintf(`[features]
tui_extensions_statusline = true

[tui]
status_line_provider = "foreign-provider"

[mcp_servers.agent-hud]
command = %q
args = ["mcp"]
`, stableBin), 0o600)
		canonCodexCfg, _ := paths.ResolveCanonicalTarget(codexCfg)
		codexBkPath := filepath.Join(paths.DataDir(env), "backups", "codex-statusline.json")
		codexBk, _ := json.Marshal(map[string]any{
			"host":                "codex",
			"settingsPath":        canonCodexCfg,
			"backedUpAt":          "2026-12-15T00:00:00Z",
			"hadPrevious":         true,
			"previousProviderRaw": `"default"`,
			"providerPending":     true,
			"mcpPending":          true,
			"featurePrevious":     "false",
		})
		uWriteFile(t, codexBkPath, string(codexBk), 0o600)

		runner := newUninstallTestRunner(env)
		code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--hosts", "codex", "--json")
		if code != 0 {
			t.Fatalf("matched codex uninstall exit=%d want 0 (stdout=%s stderr=%s)", code, stdout, stderr)
		}
		gotCfg, _ := os.ReadFile(codexCfg)
		if strings.Contains(string(gotCfg), "[mcp_servers.agent-hud]") {
			t.Fatalf("owned MCP should have been removed: %s", string(gotCfg))
		}
		if gotBk, err := os.ReadFile(codexBkPath); err != nil || !strings.Contains(string(gotBk), "previousProviderRaw") {
			t.Fatalf("unconsumed provider backup must remain: err=%v body=%s", err, string(gotBk))
		}
	})

	// 2. Legacy unattributed codex backup (missing settingsPath) MUST fail closed and preserve backup & config.toml untouched!
	t.Run("legacy_unattributed_backup_rejected_fail_closed", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v2")
		codexCfg := filepath.Join(env["CODEX_HOME"], "config.toml")
		origCfg := fmt.Sprintf(`[features]
tui_extensions_statusline = true

[tui]
status_line_provider = "foreign-provider"

[mcp_servers.agent-hud]
command = %q
args = ["mcp"]
`, stableBin)
		uWriteFile(t, codexCfg, origCfg, 0o600)
		codexBkPath := filepath.Join(paths.DataDir(env), "backups", "codex-statusline.json")
		origBk := `{"host":"codex","backedUpAt":"2026-12-15T00:00:00Z","hadPrevious":true,"previousProviderRaw":"\"default\"","providerPending":true,"mcpPending":true,"featurePrevious":"false"}`
		uWriteFile(t, codexBkPath, origBk, 0o600)

		runner := newUninstallTestRunner(env)
		code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--hosts", "codex", "--json")
		if code == 0 {
			t.Fatalf("legacy unattributed codex backup MUST fail closed, got exit 0 (stdout=%s stderr=%s)", stdout, stderr)
		}
		if gotBk, err := os.ReadFile(codexBkPath); err != nil || string(gotBk) != origBk {
			t.Fatalf("legacy backup must be preserved verbatim: err=%v got=%s", err, string(gotBk))
		}
		if gotCfg, _ := os.ReadFile(codexCfg); string(gotCfg) != origCfg {
			t.Fatalf("codex config.toml must not be mutated when backup attribution fails: %s", string(gotCfg))
		}
	})
}

func TestUninstallPreservedPathsReconciledCLI(t *testing.T) {
	env, _ := uninstallTestEnv(t)
	stableBin := uInstallManagedBinary(t, env, "bin-v2")
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
	)
	if _, err := store.WireWithOptions("pi", stableBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire pi: %v", err)
	}
	piBk := filepath.Join(paths.DataDir(env), "backups", "pi-wire.json")
	if _, err := os.Stat(piBk); err != nil {
		t.Fatalf("expected pi-wire.json before uninstall: %v", err)
	}

	runner := newUninstallTestRunner(env)
	code, stdout, stderr := uRunCLI(runner, env, "uninstall", "--apply", "--hosts", "pi", "--purge", "all", "--confirm-purge", "--json")
	if code != 0 {
		t.Fatalf("uninstall pi --purge all exit=%d want 0 (stdout=%s stderr=%s)", code, stdout, stderr)
	}
	var rep port.UninstallReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatalf("parse report: %v (stdout=%s)", err, stdout)
	}
	for _, st := range rep.Steps {
		if st.ID == "purge.data_residuals" {
			for _, p := range st.PreservedPaths {
				if strings.HasSuffix(filepath.ToSlash(p), "backups/pi-wire.json") {
					t.Fatalf("deleted pi-wire.json leaked into purge.data_residuals.PreservedPaths: %+v", st.PreservedPaths)
				}
			}
		}
	}
}
