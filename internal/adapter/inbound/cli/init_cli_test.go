package cli_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type initHarness struct {
	tmp           string
	env           map[string]string
	cfgDir        string
	dataDir       string
	cacheDir      string
	cfgStore      *jsonc.Store
	settingsStore *settings.JSONSettingsStore
	binMgr        *paths.BinaryManager
	runner        *cli.Runner
}

type hookBinaryInstaller struct {
	port.BinaryInstaller
	afterInstall func()
}

func (h hookBinaryInstaller) InstallToStable(ctx context.Context, version string, env map[string]string) (port.BinaryInstallResult, error) {
	res, err := h.BinaryInstaller.InstallToStable(ctx, version, env)
	if err == nil && h.afterInstall != nil {
		h.afterInstall()
	}
	return res, err
}

func newInitHarness(t *testing.T, fakeExe string, wrapBin func(port.BinaryInstaller) port.BinaryInstaller, wrapSettings func(port.HostSettingsStore) port.HostSettingsStore) *initHarness {
	t.Helper()
	tmp := t.TempDir()
	env := map[string]string{
		"HOME":                       tmp,
		"SHELL":                      "/bin/zsh",
		"PATH":                       "/usr/bin:/bin",
		"XDG_CONFIG_HOME":            filepath.Join(tmp, "xdg-cfg"),
		"XDG_CACHE_HOME":             filepath.Join(tmp, "xdg-cache"),
		"XDG_DATA_HOME":              filepath.Join(tmp, "xdg-data"),
		"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
		"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
		"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(tmp, "agy-hooks", "hooks.json"),
		"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
		"CODEX_HOME":                 filepath.Join(tmp, "codex"),
		"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
		"PWD":                        tmp,
	}
	return newInitHarnessWithEnv(t, tmp, env, fakeExe, wrapBin, wrapSettings)
}

func newInitHarnessWithEnv(t *testing.T, tmp string, env map[string]string, fakeExe string, wrapBin func(port.BinaryInstaller) port.BinaryInstaller, wrapSettings func(port.HostSettingsStore) port.HostSettingsStore) *initHarness {
	t.Helper()
	cfgDir := paths.ConfigDir(env)
	cacheDir := paths.CacheDir(env)
	dataDir := paths.DataDir(env)

	winStore := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
	pathMgr := paths.NewPathManager(
		paths.WithWinEnvPathStore(winStore),
		paths.WithDisallowRealWindowsRegistry(),
	)

	var binOpts []paths.BinaryOption
	binOpts = append(binOpts, paths.WithBinaryPathConfigurator(pathMgr))
	if fakeExe != "" {
		binOpts = append(binOpts, paths.WithExecutablePathFn(func() (string, error) { return fakeExe, nil }))
	}
	binMgr := paths.NewBinaryManager(binOpts...)
	var binInst port.BinaryInstaller = binMgr
	if wrapBin != nil {
		binInst = wrapBin(binInst)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	builder := layout.NewBuilder(tr)
	emitter := ansi.NewEmitter()
	uiEmitter := uitree.NewEmitter()
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
		"pi":     pi.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}
	renderSvc := app.NewRenderService(hosts, cfgStore, nil, ledger, quotaSnap, builder, emitter, tr)
	renderSvc.SetNamedEmitter("uitree", uiEmitter)

	previewSvc := app.NewPreviewService(cfgStore, builder, emitter, tr)
	previewSvc.SetNamedEmitter("uitree", uiEmitter)
	configSvc := app.NewConfigService(cfgStore)
	configSvc.SetPreviewUseCase(previewSvc)

	rawSettings := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.0.0"),
	)
	var stStore port.HostSettingsStore = rawSettings
	if wrapSettings != nil {
		stStore = wrapSettings(stStore)
	}

	doctorSvc := app.NewDoctorService("2.0.0", cfgStore, renderSvc, stStore)
	doctorSvc.SetBinaryInspector(binInst, env)
	initSvc := app.NewInitService("2.0.0", binInst, cfgStore, configSvc, stStore, doctorSvc)
	initSvc.SetPathConfigurator(pathMgr)

	runner := cli.NewRunner(cli.Deps{
		Render:           renderSvc,
		Preview:          previewSvc,
		Config:           configSvc,
		Init:             initSvc,
		Doctor:           doctorSvc,
		Wire:             app.NewWireService(stStore, paths.StableBinaryPath(env)),
		Path:             app.NewPathService(pathMgr),
		PathConfigurator: pathMgr,
		BinaryInstaller:  binInst,
		ConfigStore:      cfgStore,
		Translator:       tr,
	})
	return &initHarness{
		tmp:           tmp,
		env:           env,
		cfgDir:        cfgDir,
		dataDir:       dataDir,
		cacheDir:      cacheDir,
		cfgStore:      cfgStore,
		settingsStore: rawSettings,
		binMgr:        binMgr,
		runner:        runner,
	}
}

func makeFakeExecutable(t *testing.T, path string, body []byte) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func (h *initHarness) run(args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := h.runner.Run(context.Background(), args, nil, &out, &errBuf, h.env)
	return code, out.String(), errBuf.String()
}

func TestCLIInitDetectReadOnlyBinaryShadowingAndPathGuidance(t *testing.T) {
	tmp := t.TempDir()
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	fakeExe := makeFakeExecutable(t, filepath.Join(tmp, "dl", binName), []byte("fake-bin-v2"))
	h := newInitHarness(t, fakeExe, nil, nil)
	if err := os.MkdirAll(h.env["CLAUDE_CONFIG_DIR"], 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(h.env["CODEX_HOME"], 0o700); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := h.run("init", "--detect", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("init --detect exit=%d stderr=%q stdout=%s", code, stderr, stdout)
	}
	var raw map[string]any
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, stdout)
	}
	if raw["ok"] != true {
		t.Fatalf("expected ok=true, got %v", raw["ok"])
	}
	binMap, ok := raw["binary"].(map[string]any)
	if !ok {
		t.Fatalf("missing binary object: %s", stdout)
	}
	for _, k := range []string{"stableExists", "inPath", "stableDirInPath", "pathShadowed"} {
		v, exists := binMap[k]
		if !exists || v != false {
			t.Fatalf("binary.%s = (%v, exists=%v), want explicit false", k, v, exists)
		}
	}
	g, _ := binMap["pathGuidance"].(string)
	if runtime.GOOS == "windows" {
		if !strings.Contains(g, "$env:Path") {
			t.Fatalf("expected PowerShell pathGuidance, got %q", g)
		}
	} else if !strings.Contains(g, ".zshrc") {
		t.Fatalf("expected zsh pathGuidance, got %q", g)
	}
	cfgMap, _ := raw["config"].(map[string]any)
	if _, hasSHA := cfgMap["rawSha256"]; !hasSHA {
		t.Fatalf("missing config.rawSha256: %+v", cfgMap)
	}
	themes, _ := raw["themes"].([]any)
	if len(themes) != 6 {
		t.Fatalf("expected 6 themes, got %d (%v)", len(themes), themes)
	}
	hosts, _ := raw["hosts"].([]any)
	recByHost := map[string]bool{}
	for _, item := range hosts {
		hm := item.(map[string]any)
		recByHost[hm["host"].(string)] = hm["recommendedSelect"].(bool)
	}
	if !recByHost["claude"] || !recByHost["codex"] || recByHost["agy"] || recByHost["pi"] {
		t.Fatalf("unexpected recommendedSelect map: %+v", recByHost)
	}
	// Strictly read-only: zero config/cache/data dirs created.
	for _, dir := range []string{h.env["XDG_CONFIG_HOME"], h.env["XDG_CACHE_HOME"], h.env["XDG_DATA_HOME"]} {
		if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("init --detect created %s (err=%v)", dir, err)
		}
	}

	// Shadowing scenario: external bin before stableDir in PATH.
	extDir := filepath.Join(h.tmp, "ext-bin")
	makeFakeExecutable(t, filepath.Join(extDir, binName), []byte("old-ext"))
	stableDir := filepath.Join(h.dataDir, "bin")
	makeFakeExecutable(t, filepath.Join(stableDir, binName), []byte("fake-bin-v2"))
	h.env["PATH"] = extDir + string(os.PathListSeparator) + stableDir + string(os.PathListSeparator) + "/usr/bin"
	code2, stdout2, _ := h.run("init", "--detect", "--json")
	if code2 != 0 {
		t.Fatalf("shadowed detect exit=%d stdout=%s", code2, stdout2)
	}
	var raw2 map[string]any
	_ = json.Unmarshal([]byte(stdout2), &raw2)
	b2 := raw2["binary"].(map[string]any)
	if b2["inPath"] != true || b2["stableDirInPath"] != true || b2["pathShadowed"] != true {
		t.Fatalf("expected shadowed binary flags true, got %+v", b2)
	}
}

func TestCLIInitApplyExplicitForeignConflictZeroWriteExit3(t *testing.T) {
	h := newInitHarness(t, "", nil, nil)
	_ = os.MkdirAll(h.env["CLAUDE_CONFIG_DIR"], 0o700)
	_ = os.MkdirAll(h.env["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
	claudeSP := filepath.Join(h.env["CLAUDE_CONFIG_DIR"], "settings.json")
	origClaude := `{"statusLine":{"type":"command","command":"other-hud"}}`
	_ = os.WriteFile(claudeSP, []byte(origClaude), 0o600)

	code, stdout, _ := h.run("init", "--apply", "--hosts", "claude,agy", "--theme", "nord", "--json")
	if code != 3 {
		t.Fatalf("exit=%d, want 3; stdout=%s", code, stdout)
	}
	var rep port.InitApplyReport
	if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.OK || rep.ErrorCode != "foreign_conflict" || len(rep.ConflictHosts) != 1 || rep.ConflictHosts[0] != "claude" {
		t.Fatalf("unexpected conflict report: %+v", rep)
	}
	if b, _ := os.ReadFile(claudeSP); string(b) != origClaude {
		t.Fatalf("claude settings modified on conflict")
	}
	if _, err := os.Stat(filepath.Join(h.env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("agy settings created on conflict")
	}
	if _, err := os.Stat(h.env["XDG_CONFIG_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config dir created on conflict")
	}
	if _, err := os.Stat(h.env["XDG_DATA_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("data dir/lock created on conflict")
	}
}

func TestCLIInitApplyDefaultDetectedSkipsForeign(t *testing.T) {
	h := newInitHarness(t, "", nil, nil)
	_ = os.MkdirAll(h.env["CLAUDE_CONFIG_DIR"], 0o700)
	_ = os.MkdirAll(h.env["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
	claudeSP := filepath.Join(h.env["CLAUDE_CONFIG_DIR"], "settings.json")
	origClaude := `{"statusLine":{"type":"command","command":"other-hud"}}`
	_ = os.WriteFile(claudeSP, []byte(origClaude), 0o600)

	code, stdout, stderr := h.run("init", "--apply", "--theme", "tokyo-night", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit=%d stderr=%q stdout=%s", code, stderr, stdout)
	}
	if !strings.Contains(stdout, `"conflictHosts": []`) && !strings.Contains(stdout, `"conflictHosts":[]`) {
		t.Fatalf("expected non-null empty conflictHosts []: %s", stdout)
	}
	var rep port.InitApplyReport
	_ = json.Unmarshal([]byte(stdout), &rep)
	if !rep.OK || rep.ConfigAction != "created" {
		t.Fatalf("unexpected report: %+v", rep)
	}
	statusByHost := map[string]string{}
	for _, hr := range rep.Hosts {
		statusByHost[hr.Host] = hr.Status
	}
	if statusByHost["agy"] != "wired" || statusByHost["claude"] != "skipped_foreign" {
		t.Fatalf("unexpected host statuses: %+v", statusByHost)
	}
	if b, _ := os.ReadFile(claudeSP); string(b) != origClaude {
		t.Fatalf("foreign claude overwritten")
	}

	// Idempotent re-run -> configAction=="unchanged".
	code2, stdout2, _ := h.run("init", "--apply", "--theme", "tokyo-night", "--json")
	if code2 != 0 {
		t.Fatalf("rerun exit=%d stdout=%s", code2, stdout2)
	}
	var rep2 port.InitApplyReport
	_ = json.Unmarshal([]byte(stdout2), &rep2)
	if !rep2.OK || rep2.ConfigAction != "unchanged" {
		t.Fatalf("expected unchanged on rerun, got %+v", rep2)
	}
}

func TestCLIInitApplyInstallsBinaryProvenanceMergesConfigAndSyncsSkill(t *testing.T) {
	tmp := t.TempDir()
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	binBody := []byte("#!/bin/sh\necho fake-agent-hud\n")
	sum := sha256.Sum256(binBody)
	wantSHA := hex.EncodeToString(sum[:])
	fakeExe := makeFakeExecutable(t, filepath.Join(tmp, "src", binName), binBody)

	h := newInitHarness(t, fakeExe, nil, nil)
	zshrc := filepath.Join(h.tmp, ".zshrc")
	_ = os.WriteFile(zshrc, []byte("# user zshrc\n"), 0o600)

	// Pre-populate global config with a comment to confirm lossless comment preservation.
	_ = os.MkdirAll(h.cfgDir, 0o700)
	cfgPath := filepath.Join(h.cfgDir, "config.jsonc")
	_ = os.WriteFile(cfgPath, []byte("// keep my comment\n{\n  \"locale\": \"en\"\n}\n"), 0o600)

	code, stdout, stderr := h.run("init", "--apply", "--hosts", "claude,codex", "--theme", "tokyo-night", "--path-style", "fish", "--json")
	if code != 0 || stderr != "" {
		t.Fatalf("exit=%d stderr=%q stdout=%s", code, stderr, stdout)
	}
	var raw map[string]any
	_ = json.Unmarshal([]byte(stdout), &raw)
	binMap := raw["binary"].(map[string]any)
	if binMap["action"] != "installed" || binMap["pathGuidance"] == "" || binMap["wiredBinaryPath"] != paths.StableBinaryPath(h.env) {
		t.Fatalf("unexpected binary result: %+v", binMap)
	}
	postMap, _ := raw["postCheck"].(map[string]any)
	if postMap == nil || postMap["smokeRenderOk"] != true {
		t.Fatalf("expected postCheck.smokeRenderOk=true: %+v", postMap)
	}

	// Verify copied binary SHA-256 and provenance metadata.
	gotBin, err := os.ReadFile(paths.StableBinaryPath(h.env))
	if err != nil {
		t.Fatal(err)
	}
	gotSum := sha256.Sum256(gotBin)
	if hex.EncodeToString(gotSum[:]) != wantSHA {
		t.Fatalf("copied binary sha mismatch")
	}
	metaRaw, err := os.ReadFile(filepath.Join(h.dataDir, "bin", ".agent-hud-managed.json"))
	if err != nil || !strings.Contains(string(metaRaw), wantSHA) {
		t.Fatalf("missing/invalid provenance: %s err=%v", string(metaRaw), err)
	}

	// Verify config kept comment and added $schema, theme.name, layout.path.style.
	cfgRaw, _ := os.ReadFile(cfgPath)
	cfgStr := string(cfgRaw)
	for _, needle := range []string{"keep my comment", "$schema", "tokyo-night", "fish"} {
		if !strings.Contains(cfgStr, needle) {
			t.Fatalf("config missing %q:\n%s", needle, cfgStr)
		}
	}

	// Verify managed skills and wire-state exist for claude & codex, and managed PATH block was added to .zshrc (preserving user lines).
	for _, p := range []string{
		filepath.Join(h.env["CLAUDE_CONFIG_DIR"], "skills", "agent-hud", "SKILL.md"),
		filepath.Join(h.env["CODEX_HOME"], "skills", "agent-hud", "SKILL.md"),
		filepath.Join(h.dataDir, "wire-state", "claude.json"),
		filepath.Join(h.dataDir, "wire-state", "codex.json"),
	} {
		if _, err := os.Stat(p); err != nil {
			t.Fatalf("expected artifact %s: %v", p, err)
		}
	}
	if runtime.GOOS != "windows" {
		z, _ := os.ReadFile(zshrc)
		if !strings.Contains(string(z), "# user zshrc\n") || !strings.Contains(string(z), "# >>> agent-hud >>>") {
			t.Fatalf("expected managed PATH block appended to .zshrc while preserving existing content, got:\n%s", string(z))
		}
	}
}

func TestCLIInitApplyInstallsPathOptOutAntiDowngradeAndNonFatalIO(t *testing.T) {
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}

	// 1. Default init --apply writes managed PATH block; --no-modify-path preserves .zshrc and records opt_out.
	t.Run("no_modify_path_opt_out", func(t *testing.T) {
		tmp := t.TempDir()
		exe := makeFakeExecutable(t, filepath.Join(tmp, "src", binName), []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"))
		h := newInitHarness(t, exe, nil, nil)
		zshrc := filepath.Join(h.tmp, ".zshrc")
		_ = os.WriteFile(zshrc, []byte("# untouched\n"), 0o600)

		code, stdout, stderr := h.run("init", "--apply", "--hosts", "none", "--no-modify-path", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("opt-out init exit=%d stderr=%q stdout=%s", code, stderr, stdout)
		}
		var rep port.InitApplyReport
		if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
			t.Fatal(err)
		}
		if rep.Binary.PathConfigStatus != "opt_out" || rep.Binary.PathResult == nil || rep.Binary.PathResult.Reason != "opt_out" {
			t.Fatalf("expected opt_out path result, got status=%q res=%+v", rep.Binary.PathConfigStatus, rep.Binary.PathResult)
		}
		if z, _ := os.ReadFile(zshrc); string(z) != "# untouched\n" {
			t.Fatalf("--no-modify-path modified .zshrc: %q", string(z))
		}
	})

	// 2. Existing managed higher stable binary 2.0.3 is NOT downgraded by older 2.0.0 installer!
	t.Run("anti_downgrade_preserves_newer_stable", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX script version probe test")
		}
		tmp := t.TempDir()
		olderExe := makeFakeExecutable(t, filepath.Join(tmp, "src", binName), []byte("#!/bin/sh\necho \"agent-hud 2.0.0\"\n"))
		h := newInitHarness(t, olderExe, nil, nil)
		newerBody := []byte("#!/bin/sh\necho \"agent-hud 2.0.3\"\n")
		stableBin := paths.StableBinaryPath(h.env)
		makeFakeExecutable(t, stableBin, newerBody)
		newerSum := sha256.Sum256(newerBody)
		metaRaw := `{"schemaVersion":1,"binaryName":"agent-hud","sha256":"` + hex.EncodeToString(newerSum[:]) + `","installedAtUnix":1700000000,"publishGenId":"1111222233334444"}`
		_ = os.WriteFile(filepath.Join(filepath.Dir(stableBin), ".agent-hud-managed.json"), []byte(metaRaw), 0o600)

		code, stdout, stderr := h.run("init", "--apply", "--hosts", "none", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("anti-downgrade init exit=%d stderr=%q stdout=%s", code, stderr, stdout)
		}
		var rep port.InitApplyReport
		_ = json.Unmarshal([]byte(stdout), &rep)
		if rep.Binary.Action != "up_to_date" || rep.Binary.Reason != "newer_stable_preserved" {
			t.Fatalf("expected newer_stable_preserved, got action=%q reason=%q", rep.Binary.Action, rep.Binary.Reason)
		}
		diskNow, _ := os.ReadFile(stableBin)
		if !bytes.Equal(diskNow, newerBody) {
			t.Fatalf("newer stable binary was downgraded!")
		}
	})

	// 3. Default Go .test binary skips InstallPath cleanly.
	t.Run("test_binary_skips_path", func(t *testing.T) {
		h := newInitHarness(t, "", nil, nil)
		zshrc := filepath.Join(h.tmp, ".zshrc")
		_ = os.WriteFile(zshrc, []byte("# untouched\n"), 0o600)
		code, stdout, stderr := h.run("init", "--apply", "--hosts", "none", "--json")
		if code != 0 || stderr != "" {
			t.Fatalf("test binary init exit=%d stderr=%q stdout=%s", code, stderr, stdout)
		}
		var rep port.InitApplyReport
		_ = json.Unmarshal([]byte(stdout), &rep)
		if rep.Binary.Action != "skipped" || rep.Binary.PathResult != nil {
			t.Fatalf("expected skipped binary with nil PathResult, got action=%q pathResult=%+v", rep.Binary.Action, rep.Binary.PathResult)
		}
		if z, _ := os.ReadFile(zshrc); string(z) != "# untouched\n" {
			t.Fatalf(".test binary skip unexpectedly modified .zshrc")
		}
	})

	// 4. Read-only $HOME hard I/O error during InstallPath is non-fatal (returns exit 0 and records PathResult warning).
	t.Run("readonly_home_nonfatal_path_warning", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX non-root read-only HOME test")
		}
		tmp := t.TempDir()
		exe := makeFakeExecutable(t, filepath.Join(tmp, "src", binName), []byte("#!/bin/sh\necho \"agent-hud 2.0.2\"\n"))
		roHome := filepath.Join(tmp, "ro-home")
		if err := os.MkdirAll(roHome, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(roHome, 0o700) })

		env := map[string]string{
			"HOME":            roHome,
			"SHELL":           "/bin/zsh",
			"PATH":            "/usr/bin:/bin",
			"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
			"PWD":             tmp,
		}
		winStore := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
		runner := cli.NewDefaultRunnerWithOptions(env,
			cli.WithPathOptions(paths.WithWinEnvPathStore(winStore), paths.WithDisallowRealWindowsRegistry()),
			cli.WithBinaryOptions(paths.WithExecutablePathFn(func() (string, error) { return exe, nil })),
		)
		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"init", "--apply", "--hosts", "none", "--json"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("read-only HOME init should succeed with non-fatal PATH warning, got exit=%d out=%s err=%s", code, out.String(), errBuf.String())
		}
		var rep port.InitApplyReport
		_ = json.Unmarshal(out.Bytes(), &rep)
		if !rep.OK || rep.Binary.PathResult == nil || rep.Binary.PathResult.OK {
			t.Fatalf("expected OK init with failed non-fatal PathResult, got ok=%v pathResult=%+v", rep.OK, rep.Binary.PathResult)
		}
	})

	// 5. CLI setup/config --no-modify-path combinations:
	//    - non-TTY setup --no-modify-path and config --wizard --no-modify-path -> exit 2 (non-TTY)
	//    - config --no-modify-path (without --wizard) -> exit 2 (invalid flag combination even if TTY!)
	t.Run("setup_and_config_no_modify_path_flag_matrix", func(t *testing.T) {
		tmp := t.TempDir()
		env := map[string]string{
			"HOME":            tmp,
			"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
			"PWD":             tmp,
		}
		winStore := paths.NewMemoryWinEnvPathStore("", paths.WinRegExpandSZ)
		runner := cli.NewDefaultRunnerWithOptions(env,
			cli.WithPathOptions(paths.WithWinEnvPathStore(winStore), paths.WithDisallowRealWindowsRegistry()),
		)
		for _, tc := range []struct {
			args     []string
			wantHint string
		}{
			{[]string{"setup", "--no-modify-path"}, "TTY"},
			{[]string{"config", "--wizard", "--no-modify-path"}, "TTY"},
			{[]string{"config", "--no-modify-path"}, "--wizard"},
		} {
			var out, errBuf bytes.Buffer
			code := runner.Run(context.Background(), tc.args, strings.NewReader(""), &out, &errBuf, env)
			if code != 2 {
				t.Fatalf("args %v exit=%d, want 2 (stderr=%q)", tc.args, code, errBuf.String())
			}
			if !strings.Contains(errBuf.String(), tc.wantHint) {
				t.Fatalf("args %v stderr=%q, want substring %q", tc.args, errBuf.String(), tc.wantHint)
			}
		}
	})
}

func TestCLIInitApplyNoInstallBinaryFallbackAndReleaseFilenameRejection(t *testing.T) {
	tmp := t.TempDir()
	binName := "agent-hud"
	if runtime.GOOS == "windows" {
		binName = "agent-hud.exe"
	}
	// Scenario A: recognizable basename -> fallback binds currentPath with action="skipped".
	customBin := makeFakeExecutable(t, filepath.Join(tmp, "custom", "bin", binName), []byte("x"))
	hA := newInitHarness(t, customBin, nil, nil)
	codeA, outA, _ := hA.run("init", "--apply", "--hosts", "claude", "--no-install-binary", "--json")
	if codeA != 0 {
		t.Fatalf("scene A exit=%d stdout=%s", codeA, outA)
	}
	var repA port.InitApplyReport
	_ = json.Unmarshal([]byte(outA), &repA)
	if repA.Binary.Action != "skipped" || repA.Binary.WiredBinaryPath != customBin {
		t.Fatalf("scene A binary = %+v, want skipped + %s", repA.Binary, customBin)
	}
	if _, err := os.Stat(paths.StableBinaryPath(hA.env)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scene A must not create stable binary")
	}

	// Scenario B: release asset filename -> exit 2 validation_error, zero writes.
	relBin := makeFakeExecutable(t, filepath.Join(tmp, "downloads", "agent-hud-darwin-arm64"), []byte("x"))
	hB := newInitHarness(t, relBin, nil, nil)
	codeB, outB, _ := hB.run("init", "--apply", "--hosts", "claude", "--no-install-binary", "--json")
	if codeB != 2 {
		t.Fatalf("scene B exit=%d, want 2; stdout=%s", codeB, outB)
	}
	var errEnv map[string]any
	_ = json.Unmarshal([]byte(outB), &errEnv)
	if errEnv["errorCode"] != "validation_error" {
		t.Fatalf("scene B errorCode = %v, want validation_error (%s)", errEnv["errorCode"], outB)
	}
	if _, err := os.Stat(hB.env["XDG_CONFIG_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scene B wrote config dir on validation_error")
	}
	if _, err := os.Stat(hB.env["XDG_DATA_HOME"]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scene B wrote data dir on validation_error")
	}
}

type hookSettingsStore struct {
	port.HostSettingsStore
	onBeforeWire func(host string)
}

func (h hookSettingsStore) WireWithOptions(host, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	if h.onBeforeWire != nil {
		h.onBeforeWire(host)
	}
	return h.HostSettingsStore.WireWithOptions(host, binaryPath, opts)
}

func TestCLIInitInvalidFlagsExplicitSHAAllSlotTamperAndTransactionWideDataLease(t *testing.T) {
	// (a) Invalid flags & corrupt config -> exit 2 with single-line JSON error envelope.
	h := newInitHarness(t, "", nil, nil)
	for _, tc := range []struct {
		name string
		args []string
		code string
	}{
		{"neither_mode", []string{"init", "--json"}, "invalid_args"},
		{"both_modes", []string{"init", "--detect", "--apply", "--json"}, "invalid_args"},
		{"replace_non_target", []string{"init", "--apply", "--hosts", "claude", "--replace-hosts", "agy", "--json"}, "invalid_args"},
		{"bad_theme", []string{"init", "--apply", "--hosts", "none", "--theme", "nope", "--json"}, "validation_error"},
	} {
		code, stdout, stderr := h.run(tc.args...)
		if code != 2 || stderr != "" {
			t.Fatalf("%s: exit=%d stderr=%q stdout=%s", tc.name, code, stderr, stdout)
		}
		if strings.Count(strings.TrimSuffix(stdout, "\n"), "\n") != 0 {
			t.Fatalf("%s: expected single-line JSON error envelope, got %q", tc.name, stdout)
		}
		var envObj map[string]any
		if err := json.Unmarshal([]byte(stdout), &envObj); err != nil || envObj["ok"] != false || envObj["errorCode"] != tc.code {
			t.Fatalf("%s: unexpected envelope %s", tc.name, stdout)
		}
	}

	// Corrupt config -> exit 2.
	_ = os.MkdirAll(h.cfgDir, 0o700)
	cfgPath := filepath.Join(h.cfgDir, "config.jsonc")
	_ = os.WriteFile(cfgPath, []byte("{corrupt"), 0o600)
	if code, stdout, _ := h.run("init", "--apply", "--hosts", "none", "--json"); code != 2 || !strings.Contains(stdout, `"corrupt_config"`) {
		t.Fatalf("corrupt config: exit=%d stdout=%s", code, stdout)
	}
	_ = os.WriteFile(cfgPath, []byte("{\"locale\":\"en\"}\n"), 0o600)

	// (b) Explicit stale --expected-sha256 even WITHOUT config flags -> config_conflict exit 1.
	if code, stdout, _ := h.run("init", "--apply", "--hosts", "none", "--expected-sha256", "deadbeef", "--json"); code != 1 || !strings.Contains(stdout, `"config_conflict"`) {
		t.Fatalf("stale explicit sha without config flags: exit=%d stdout=%s", code, stdout)
	}

	// Concurrent config write after pre-check (via beforeLockHook) without --expected-sha256 -> config_conflict exit 1.
	h.cfgStore.SetBeforeLockHook(func(project bool) {
		if !project {
			_ = os.WriteFile(cfgPath, []byte("{\"locale\":\"ja\"}\n"), 0o600)
		}
	})
	if code, stdout, _ := h.run("init", "--apply", "--hosts", "claude", "--theme", "nord", "--json"); code != 1 || !strings.Contains(stdout, `"config_conflict"`) {
		t.Fatalf("concurrent config edit: exit=%d stdout=%s", code, stdout)
	}
	h.cfgStore.SetBeforeLockHook(nil)

	// (c) Post-precheck ConflictDigest tamper (Agy hooks, Codex provider/remote MCP, unknown object) -> exit 3, remaining not_executed.
	for _, tc := range []struct {
		name   string
		host   string
		setup  func(env map[string]string)
		tamper func(env map[string]string)
	}{
		{
			name: "agy_hooks_tamper",
			host: "agy",
			setup: func(env map[string]string) {
				_ = os.MkdirAll(env["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
				_ = os.MkdirAll(filepath.Dir(env["ANTIGRAVITY_HOOKS_PATH"]), 0o700)
				_ = os.WriteFile(filepath.Join(env["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"type":"command","command":"f1"}}`), 0o600)
				_ = os.WriteFile(env["ANTIGRAVITY_HOOKS_PATH"], []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"h1"}]}}`), 0o600)
			},
			tamper: func(env map[string]string) {
				_ = os.WriteFile(env["ANTIGRAVITY_HOOKS_PATH"], []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"h2"}]}}`), 0o600)
			},
		},
		{
			name: "codex_provider_remote_mcp_tamper",
			host: "codex",
			setup: func(env map[string]string) {
				_ = os.MkdirAll(env["CODEX_HOME"], 0o700)
				_ = os.WriteFile(filepath.Join(env["CODEX_HOME"], "config.toml"), []byte("[tui]\nstatus_line_provider = { server = \"a\", tool = \"b\" }\n[mcp_servers.agent-hud]\nurl = \"https://a.example\"\n"), 0o600)
			},
			tamper: func(env map[string]string) {
				_ = os.WriteFile(filepath.Join(env["CODEX_HOME"], "config.toml"), []byte("[tui]\nstatus_line_provider = { server = \"a\", tool = \"b\" }\n[mcp_servers.agent-hud]\nurl = \"https://b.example\"\n"), 0o600)
			},
		},
		{
			name: "claude_unknown_object_tamper",
			host: "claude",
			setup: func(env map[string]string) {
				_ = os.MkdirAll(env["CLAUDE_CONFIG_DIR"], 0o700)
				_ = os.WriteFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"custom":1}}`), 0o600)
			},
			tamper: func(env map[string]string) {
				_ = os.WriteFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"custom":2}}`), 0o600)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hT *initHarness
			tampered := false
			hT = newInitHarness(t, "", nil, func(inner port.HostSettingsStore) port.HostSettingsStore {
				return hookSettingsStore{
					HostSettingsStore: inner,
					onBeforeWire: func(host string) {
						if host == tc.host && !tampered {
							tampered = true
							tc.tamper(hT.env)
						}
					},
				}
			})
			tc.setup(hT.env)
			other := "pi"
			code, stdout, _ := hT.run("init", "--apply", "--hosts", tc.host+","+other, "--replace-hosts", tc.host, "--json")
			if code != 3 {
				t.Fatalf("exit=%d, want 3; stdout=%s", code, stdout)
			}
			var rep port.InitApplyReport
			_ = json.Unmarshal([]byte(stdout), &rep)
			if rep.ErrorCode != "foreign_conflict" {
				t.Fatalf("errorCode=%q, want foreign_conflict", rep.ErrorCode)
			}
			byHost := map[string]string{}
			for _, hr := range rep.Hosts {
				byHost[hr.Host] = hr.Status
			}
			if byHost[tc.host] != "conflict" || byHost[other] != "not_executed" {
				t.Fatalf("expected conflict + not_executed, got %+v", byHost)
			}
		})
	}

	// (d) Exclusive lifecycle-data.flock blocks init --apply (including --no-install-binary) with uninstall_in_progress exit 1.
	t.Run("exclusive_data_lock_blocks_init", func(t *testing.T) {
		tmp := t.TempDir()
		binName := "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		customBin := makeFakeExecutable(t, filepath.Join(tmp, "bin", binName), []byte("x"))
		hL := newInitHarness(t, customBin, nil, nil)
		lease, err := paths.AcquireDataExclusiveLease(hL.env)
		if err != nil {
			t.Fatal(err)
		}
		defer lease.Release()
		for _, extra := range [][]string{{}, {"--no-install-binary"}} {
			args := append([]string{"init", "--apply", "--hosts", "claude", "--json"}, extra...)
			code, stdout, _ := hL.run(args...)
			if code != 1 || !strings.Contains(stdout, `"uninstall_in_progress"`) {
				t.Fatalf("args=%v exit=%d stdout=%s", args, code, stdout)
			}
		}
		if _, err := os.Stat(hL.env["XDG_CONFIG_HOME"]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("config written while uninstall lease held")
		}
	})

	// (e) Transaction-wide shared lease stays held AFTER InstallToStable returns and BEFORE WireWithOptions runs.
	t.Run("transaction_wide_data_shared_lease", func(t *testing.T) {
		tmp := t.TempDir()
		binName := "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		fakeExe := makeFakeExecutable(t, filepath.Join(tmp, "src", binName), []byte("bin"))
		var hLease *initHarness
		probeErr := make(chan error, 1)
		hLease = newInitHarness(t, fakeExe, func(inner port.BinaryInstaller) port.BinaryInstaller {
			return hookBinaryInstaller{
				BinaryInstaller: inner,
				afterInstall: func() {
					l, err := paths.AcquireDataExclusiveLease(hLease.env)
					if l != nil {
						l.Release()
					}
					probeErr <- err
				},
			}
		}, nil)
		code, stdout, _ := hLease.run("init", "--apply", "--hosts", "claude", "--json")
		if code != 0 {
			t.Fatalf("exit=%d stdout=%s", code, stdout)
		}
		if err := <-probeErr; !errors.Is(err, port.ErrUninstallInProgress) {
			t.Fatalf("concurrent AcquireDataExclusiveLease between InstallToStable and WireWithOptions got %v, want ErrUninstallInProgress", err)
		}
	})
}
