package app_test

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/custom"
	gitcol "github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/sysmem"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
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

type doctorProberFunc func(ctx context.Context) (port.DaemonCheck, error)

func (f doctorProberFunc) Probe(ctx context.Context) (port.DaemonCheck, error) {
	return f(ctx)
}

func newTestDoctorAndRepairHarness(t *testing.T, version string, sockPath string) (
	env map[string]string,
	cfgDir string,
	cacheDir string,
	dataDir string,
	wsDir string,
	doctorSvc *app.DoctorService,
	repairSvc *app.RepairService,
) {
	t.Helper()

	tmp := t.TempDir()
	cfgHome := filepath.Join(tmp, "xdg-cfg")
	cacheHome := filepath.Join(tmp, "xdg-cache")
	dataHome := filepath.Join(tmp, "xdg-data")
	wsDir = filepath.Join(tmp, "workspace")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	env = map[string]string{
		"HOME":                   tmp,
		"XDG_CONFIG_HOME":        cfgHome,
		"XDG_CACHE_HOME":         cacheHome,
		"XDG_DATA_HOME":          dataHome,
		"PI_CODING_AGENT_DIR":    filepath.Join(tmp, "pi-agent"),
		"CODEX_HOME":             filepath.Join(tmp, "codex-home"),
		"ANTIGRAVITY_HOOKS_PATH": filepath.Join(tmp, ".gemini", "config", "hooks.json"),
		"PWD":                    wsDir,
	}
	if sockPath != "" {
		env["AGENT_HUD_SOCKET"] = sockPath
	}

	cfgDir = paths.ConfigDir(env)
	cacheDir = paths.CacheDir(env)
	dataDir = paths.DataDir(env)

	tr, _ := i18n.NewEmbedTranslator(filepath.Join(cfgDir, "locales"))
	cfgStore := jsonc.NewStore(cfgDir)
	fileCache := cache.NewFileCache(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	hookStore := cache.NewHookEventStore(cacheDir)
	builder := layout.NewBuilder(tr)
	emitter := ansi.NewEmitter()
	uiEmitter := uitree.NewEmitter()

	hosts := map[string]port.HostNormalizer{
		"claude": claude.NewNormalizer(),
		"agy":    agy.NewNormalizer(),
		"pi":     pi.NewNormalizer(),
		"codex":  codex.NewNormalizer(),
	}
	collectors := []port.Collector{
		gitcol.NewCollector(fileCache, 200*time.Millisecond),
		transcript.NewCollector(fileCache, transcript.WithEnv(env)),
		workspace.NewCollector(fileCache),
		sysmem.NewCollector(fileCache),
	}

	renderSvc := app.NewRenderService(hosts, cfgStore, collectors, ledger, quotaSnap, builder, emitter, tr)
	renderSvc.SetCustomSegmentRunner(custom.NewRunner(fileCache))
	renderSvc.SetNamedEmitter("uitree", uiEmitter)
	renderSvc.SetSessionSnapshotStore(sessionSnap)
	renderSvc.SetHookEventStore(hookStore)

	binPath := filepath.Join(tmp, "bin", "agent-hud")
	settingsStore := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, version),
	)

	doctorSvc = app.NewDoctorService(version, cfgStore, renderSvc, settingsStore)
	if sockPath != "" {
		doctorSvc.SetDaemonProber(doctorProberFunc(func(ctx context.Context) (port.DaemonCheck, error) {
			return daemon.Probe(ctx, sockPath, 150*time.Millisecond)
		}))
	}

	var daemonCtrl port.DaemonController
	if sockPath != "" {
		daemonCtrl = daemon.NewController(sockPath, cacheDir)
	}

	repairSvc = app.NewRepairService(
		version,
		binPath,
		cfgStore,
		settingsStore,
		doctorSvc,
		daemonCtrl,
		func(now time.Time) app.OrphanSweepReport {
			rep := paths.SweepOrphans(paths.SweepDirs{
				CacheDir:  cacheDir,
				DataDir:   dataDir,
				ConfigDir: cfgDir,
			}, now)
			return app.OrphanSweepReport{
				RemovedTemp:        rep.RemovedTemp,
				RemovedLocks:       rep.RemovedLocks,
				Skipped:            rep.Skipped,
				IncompleteDomains:  rep.IncompleteDomains,
				BinaryBlockReason:  rep.BinaryBlockReason,
				BinaryBlockMessage: rep.BinaryBlockMessage,
			}
		},
	)

	return env, cfgDir, cacheDir, dataDir, wsDir, doctorSvc, repairSvc
}

func countFilesInDir(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	if _, err := os.Stat(root); os.IsNotExist(err) {
		return nil
	}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			found = append(found, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
	return found
}

func newShortRepairSocketPath(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		return `\\.\pipe\ahud-rep-` + strconv.Itoa(os.Getpid()) + `-` + strconv.FormatInt(time.Now().UnixNano(), 10)
	}
	dir, err := os.MkdirTemp("/tmp", "ahud-rep-*")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return filepath.Join(dir, "d.sock")
}

func findRepairAction(actions []port.RepairAction, id string) (port.RepairAction, bool) {
	for _, a := range actions {
		if a.ID == id {
			return a, true
		}
	}
	return port.RepairAction{}, false
}

func findHostCheck(hosts []port.HostCheck, host string) (port.HostCheck, bool) {
	for _, h := range hosts {
		if h.Host == host {
			return h, true
		}
	}
	return port.HostCheck{}, false
}

func TestDoctorReadOnlyZeroDiskSideEffectsAndRedactsCommand(t *testing.T) {
	env, cfgDir, cacheDir, _, wsDir, doctorSvc, _ := newTestDoctorAndRepairHarness(t, "2.0.0", "")
	sentinelFile := filepath.Join(wsDir, "doctor-ran-custom-cmd")

	// Global config with an active customSegments command that creates sentinelFile if executed.
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	globalCfg := `{
  "layout": {
    "rows": [
      { "left": ["model", "context", "custom:sentinel"], "right": ["git"] }
    ]
  },
  "customSegments": {
    "sentinel": {
      "command": ` + strconv.Quote("touch "+sentinelFile) + `,
      "timeoutMs": 500
    }
  }
}
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(globalCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	// Guard against silent fixture schema drift: verify custom:sentinel is genuinely active in loaded rows.
	loadedProf, _, loadErr := jsonc.NewStore(cfgDir).LoadEffective(wsDir, "")
	if loadErr != nil {
		t.Fatalf("LoadEffective globalCfg failed: %v", loadErr)
	}
	foundSentinelInLayout := false
	for _, r := range loadedProf.EffectiveRows("claude", 100) {
		for _, seg := range r.Left {
			if seg == "custom:sentinel" {
				foundSentinelInLayout = true
			}
		}
	}
	if !foundSentinelInLayout {
		t.Fatalf("test fixture broken: custom:sentinel not active in EffectiveRows: %+v", loadedProf.EffectiveRows("claude", 100))
	}

	// Third-party Claude statusLine containing credentials and an email.
	claudeSettingsPath := filepath.Join(env["HOME"], ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(claudeSettingsPath), 0o700); err != nil {
		t.Fatal(err)
	}
	foreignCmd := `/usr/local/bin/other-hud --header "Bearer sk-secret123456" --user dev@example.com`
	claudeJSON, _ := json.MarshalIndent(map[string]any{
		"statusLine": map[string]any{
			"type":    "command",
			"command": foreignCmd,
		},
	}, "", "  ")
	if err := os.WriteFile(claudeSettingsPath, claudeJSON, 0o600); err != nil {
		t.Fatal(err)
	}

	// Ensure cacheDir starts completely empty.
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		t.Fatal(err)
	}

	report, err := doctorSvc.Diagnose(context.Background(), "all", wsDir)
	if err != nil {
		t.Fatalf("Diagnose failed: %v", err)
	}
	if !report.OK || !report.ConfigValid || !report.SmokeRenderOK {
		t.Fatalf("expected OK/ConfigValid/SmokeRenderOK true, got %+v", report)
	}

	// 1. Zero files created inside cacheDir.
	if files := countFilesInDir(t, cacheDir); len(files) != 0 {
		t.Fatalf("read-only doctor created files in cacheDir: %v", files)
	}

	// 2. Global customSegments command MUST NOT be executed by doctor.
	if _, statErr := os.Stat(sentinelFile); !os.IsNotExist(statErr) {
		t.Fatalf("read-only doctor executed global customSegments command (%s exists)", sentinelFile)
	}

	// 3. Foreign Claude statusLine command MUST be redacted and ownership metadata mapped.
	cc, ok := findHostCheck(report.Hosts, "claude")
	if !ok {
		t.Fatalf("claude host missing from report: %+v", report.Hosts)
	}
	if !cc.ForeignOwner || cc.Ownership != "foreign" {
		t.Fatalf("expected claude ForeignOwner=true Ownership=foreign, got %+v", cc)
	}
	if strings.Contains(cc.Command, "sk-secret") || strings.Contains(cc.Command, "Bearer") || strings.Contains(cc.Command, "dev@example.com") {
		t.Fatalf("HostCheck.Command leaked sensitive data: %q", cc.Command)
	}
	if !strings.Contains(cc.Command, "***") {
		t.Fatalf("expected HostCheck.Command to contain redaction marker '***', got %q", cc.Command)
	}
}

func TestRepairServiceIdempotentPostConditionsAndProtectsForeignOwners(t *testing.T) {
	t.Run("ScenarioA_OrphansPiAgyForeignClaudeUnwiredCodexAndIdempotency", func(t *testing.T) {
		sockPath := newShortRepairSocketPath(t)
		env, _, cacheDir, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.0.0", sockPath)

		// 1. Create stale orphan .tmp-* file (>60s old) in cacheDir.
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		orphanTmp := filepath.Join(cacheDir, ".tmp-stale-123")
		if err := os.WriteFile(orphanTmp, []byte("orphan"), 0o600); err != nil {
			t.Fatal(err)
		}
		oldTime := time.Now().Add(-5 * time.Minute)
		if err := os.Chtimes(orphanTmp, oldTime, oldTime); err != nil {
			t.Fatal(err)
		}

		// 2. Invalid legacy Pi npm:agent-hud entry (preserving object filter and third-party pkg).
		piSettingsPath := filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json")
		if err := os.MkdirAll(filepath.Dir(piSettingsPath), 0o700); err != nil {
			t.Fatal(err)
		}
		piOrig := `{"packages":[{"source":"npm:agent-hud@1.0.0","skills":[]},"npm:other-pkg"]}`
		if err := os.WriteFile(piSettingsPath, []byte(piOrig), 0o600); err != nil {
			t.Fatal(err)
		}

		// 3. Owned Agy statusLine WITHOUT official hooks in ~/.gemini/config/hooks.json (preserve "orca-status").
		agySettingsPath := filepath.Join(env["HOME"], ".gemini", "antigravity-cli", "settings.json")
		if err := os.MkdirAll(filepath.Dir(agySettingsPath), 0o700); err != nil {
			t.Fatal(err)
		}
		agySettingsJSON := `{"statusLine":{"type":"command","command":"/usr/local/bin/agent-hud render --host agy"}}`
		if err := os.WriteFile(agySettingsPath, []byte(agySettingsJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		agyHooksPath := env["ANTIGRAVITY_HOOKS_PATH"]
		if err := os.MkdirAll(filepath.Dir(agyHooksPath), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(agyHooksPath, []byte(`{"orca-status":{"PreToolUse":[]}}`), 0o600); err != nil {
			t.Fatal(err)
		}

		// 4. Foreign third-party Claude statusLine (must be protected and skipped).
		claudeSettingsPath := filepath.Join(env["HOME"], ".claude", "settings.json")
		if err := os.MkdirAll(filepath.Dir(claudeSettingsPath), 0o700); err != nil {
			t.Fatal(err)
		}
		foreignClaudeRaw := `{"statusLine":{"type":"command","command":"/opt/custom/hud --token sk-secret999999"}}`
		if err := os.WriteFile(claudeSettingsPath, []byte(foreignClaudeRaw), 0o600); err != nil {
			t.Fatal(err)
		}

		// 5. Codex is unwired (config.toml does not exist; must NEVER be auto-wired).
		codexConfigPath := filepath.Join(env["CODEX_HOME"], "config.toml")

		// First repair run.
		rep, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("Repair failed: %v", err)
		}
		if !rep.OK {
			t.Fatalf("expected RepairReport.OK=true, got %+v", rep)
		}

		// Verify orphan sweep fixed and file removed.
		if a, ok := findRepairAction(rep.Actions, "orphans.sweep"); !ok || a.Status != "fixed" {
			t.Fatalf("expected orphans.sweep=fixed, got %+v", rep.Actions)
		}
		if _, statErr := os.Stat(orphanTmp); !os.IsNotExist(statErr) {
			t.Fatalf("orphan temp file still exists after repair")
		}

		// Verify Pi migration fixed and post-check Wired==true.
		if a, ok := findRepairAction(rep.Actions, "host.pi"); !ok || a.Status != "fixed" {
			t.Fatalf("expected host.pi=fixed, got %+v", rep.Actions)
		}
		piCheck, ok := findHostCheck(rep.PostReport.Hosts, "pi")
		if !ok || !piCheck.Wired {
			t.Fatalf("expected post-check pi Wired=true, got %+v", piCheck)
		}
		piAfterRaw, err := os.ReadFile(piSettingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(piAfterRaw), "npm:agent-hud") || !strings.Contains(string(piAfterRaw), "npm:other-pkg") || !strings.Contains(string(piAfterRaw), `"skills"`) {
			t.Fatalf("unexpected migrated pi settings.json: %s", string(piAfterRaw))
		}

		// Verify Agy hooks fixed and post-check HooksWired==true while preserving orca-status.
		if a, ok := findRepairAction(rep.Actions, "host.agy.hooks"); !ok || a.Status != "fixed" {
			t.Fatalf("expected host.agy.hooks=fixed, got %+v", rep.Actions)
		}
		agyCheck, ok := findHostCheck(rep.PostReport.Hosts, "agy")
		if !ok || !agyCheck.Wired || !agyCheck.HooksWired {
			t.Fatalf("expected post-check agy Wired=true HooksWired=true, got %+v", agyCheck)
		}
		agyHooksRaw, err := os.ReadFile(agyHooksPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(agyHooksRaw), `"orca-status"`) || !strings.Contains(string(agyHooksRaw), `"agent-hud"`) {
			t.Fatalf("unexpected agy hooks.json: %s", string(agyHooksRaw))
		}

		// Verify foreign Claude was skipped and untouched, with redacted post-report command.
		if a, ok := findRepairAction(rep.Actions, "host.claude"); !ok || a.Status != "skipped" {
			t.Fatalf("expected foreign host.claude=skipped, got %+v", rep.Actions)
		}
		claudeAfter, err := os.ReadFile(claudeSettingsPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(claudeAfter) != foreignClaudeRaw {
			t.Fatalf("foreign Claude settings were modified! got=%s want=%s", string(claudeAfter), foreignClaudeRaw)
		}
		ccCheck, _ := findHostCheck(rep.PostReport.Hosts, "claude")
		if strings.Contains(ccCheck.Command, "sk-secret999999") {
			t.Fatalf("post-report leaked Claude command secret: %q", ccCheck.Command)
		}

		// Verify unwired Codex was skipped and never auto-wired.
		if a, ok := findRepairAction(rep.Actions, "host.codex"); !ok || a.Status != "skipped" {
			t.Fatalf("expected unwired host.codex=skipped, got %+v", rep.Actions)
		}
		if _, statErr := os.Stat(codexConfigPath); !os.IsNotExist(statErr) {
			t.Fatalf("unwired Codex was auto-wired by doctor --fix!")
		}

		// Record file mtimes before second idempotent run.
		piStat1, _ := os.Stat(piSettingsPath)
		agyHooksStat1, _ := os.Stat(agyHooksPath)
		time.Sleep(15 * time.Millisecond)

		// Second run: every single action MUST be "skipped" with zero extra disk rewrites.
		rep2, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("second Repair failed: %v", err)
		}
		if !rep2.OK {
			t.Fatalf("second Repair expected OK=true, got %+v", rep2)
		}
		for _, a := range rep2.Actions {
			if a.Status != "skipped" {
				t.Fatalf("second idempotent run expected all skipped, got %+v", a)
			}
		}
		piStat2, _ := os.Stat(piSettingsPath)
		agyHooksStat2, _ := os.Stat(agyHooksPath)
		if !piStat2.ModTime().Equal(piStat1.ModTime()) {
			t.Fatalf("idempotent run unnecessarily rewrote pi settings.json")
		}
		if !agyHooksStat2.ModTime().Equal(agyHooksStat1.ModTime()) {
			t.Fatalf("idempotent run unnecessarily rewrote agy hooks.json")
		}
	})

	t.Run("ScenarioB_CorruptGlobalConfigWithoutUndoFailsAndPreservesOriginal", func(t *testing.T) {
		_, cfgDir, _, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.0.0", "")
		if err := os.MkdirAll(cfgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		corruptBody := `{ "preset": "full", CORRUPT_JSONC`
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		if err := os.WriteFile(cfgPath, []byte(corruptBody), 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("Repair returned unexpected error: %v", err)
		}
		if rep.OK {
			t.Fatalf("expected RepairReport.OK=false when corrupt config has no valid undo, got %+v", rep)
		}
		if a, ok := findRepairAction(rep.Actions, "config.recover"); !ok || a.Status != "failed" {
			t.Fatalf("expected config.recover=failed, got %+v", rep.Actions)
		}
		gotBody, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(gotBody) != corruptBody {
			t.Fatalf("corrupt config.jsonc was modified despite lacking valid undo: got=%q want=%q", string(gotBody), corruptBody)
		}
	})

	t.Run("ScenarioC_CorruptGlobalConfigWithValidUndoBacksUpAndRestores", func(t *testing.T) {
		_, cfgDir, _, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.0.0", "")
		if err := os.MkdirAll(cfgDir, 0o700); err != nil {
			t.Fatal(err)
		}
		corruptBody := `{ "thresholds": { "context": { "warn": 90, "critical": 70 } } }`
		undoBody := "{\n  \"preset\": \"compact\"\n}\n"
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		undoPath := filepath.Join(cfgDir, "config.undo.jsonc")
		if err := os.WriteFile(cfgPath, []byte(corruptBody), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(undoPath, []byte(undoBody), 0o600); err != nil {
			t.Fatal(err)
		}

		rep, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("Repair failed: %v", err)
		}
		if !rep.OK || !rep.PostReport.ConfigValid {
			t.Fatalf("expected OK=true & PostReport.ConfigValid=true, got %+v", rep)
		}
		if a, ok := findRepairAction(rep.Actions, "config.recover"); !ok || a.Status != "fixed" {
			t.Fatalf("expected config.recover=fixed, got %+v", rep.Actions)
		}

		restored, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if string(restored) != undoBody {
			t.Fatalf("restored config = %q, want %q", string(restored), undoBody)
		}
		backups, err := filepath.Glob(filepath.Join(cfgDir, "config.corrupt-*.jsonc"))
		if err != nil || len(backups) != 1 {
			t.Fatalf("expected 1 config.corrupt-*.jsonc backup, got %v (err=%v)", backups, err)
		}
		backupBytes, err := os.ReadFile(backups[0])
		if err != nil {
			t.Fatal(err)
		}
		if string(backupBytes) != corruptBody {
			t.Fatalf("backup content = %q, want %q", string(backupBytes), corruptBody)
		}
	})

	t.Run("ScenarioD_DaemonIdleSkippedAndOutdatedShutDownWithoutSpawningIdle", func(t *testing.T) {
		sockPath := newShortRepairSocketPath(t)
		_, _, cacheDir, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.0.0", sockPath)

		// D1: No daemon running and no stale socket -> skipped and NEVER spawns a daemon.
		repIdle, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("idle Repair failed: %v", err)
		}
		if !repIdle.OK {
			t.Fatalf("expected idle Repair OK=true, got %+v", repIdle)
		}
		if a, ok := findRepairAction(repIdle.Actions, "daemon.recycle"); !ok || a.Status != "skipped" {
			t.Fatalf("expected daemon.recycle=skipped when idle, got %+v", repIdle.Actions)
		}
		if repIdle.PostReport.Daemon != nil && repIdle.PostReport.Daemon.Running {
			t.Fatalf("doctor --fix must NEVER spawn an idle daemon")
		}
		if runtime.GOOS != "windows" {
			if _, statErr := os.Stat(sockPath); !os.IsNotExist(statErr) {
				t.Fatalf("doctor --fix created daemon socket while idle")
			}
		}

		// D2: Running outdated daemon (1.5.0 < 2.0.0) -> gracefully shut down ("fixed") and NO replacement spawned.
		if err := os.MkdirAll(cacheDir, 0o700); err != nil {
			t.Fatal(err)
		}
		srvCtx, srvCancel := context.WithCancel(context.Background())
		defer srvCancel()
		srvDone := make(chan error, 1)
		go func() {
			srv := daemon.NewServer(daemon.ServerConfig{
				SocketPath:  sockPath,
				CacheDir:    cacheDir,
				IdleTimeout: 5 * time.Second,
				Version:     "1.5.0",
			})
			srvDone <- srv.Run(srvCtx)
		}()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if pr, pErr := daemon.Probe(context.Background(), sockPath, 100*time.Millisecond); pErr == nil && pr.Running {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		repOutdated, err := repairSvc.Repair(context.Background(), "all", wsDir)
		if err != nil {
			t.Fatalf("outdated daemon Repair failed: %v", err)
		}
		if !repOutdated.OK {
			t.Fatalf("expected Repair OK=true after shutting down outdated daemon, got %+v", repOutdated)
		}
		if a, ok := findRepairAction(repOutdated.Actions, "daemon.recycle"); !ok || a.Status != "fixed" {
			t.Fatalf("expected daemon.recycle=fixed, got %+v", repOutdated.Actions)
		}
		if repOutdated.PostReport.Daemon != nil && repOutdated.PostReport.Daemon.Running {
			t.Fatalf("outdated daemon still running or replacement idle daemon was spawned: %+v", repOutdated.PostReport.Daemon)
		}

		select {
		case <-srvDone:
		case <-time.After(2 * time.Second):
			t.Fatalf("outdated daemon server goroutine did not exit after graceful shutdown")
		}
	})
}

func TestDoctorAllFiveSemanticDriftRulesAndIndependentSkillRepair(t *testing.T) {
	ctx := context.Background()
	env, _, _, _, wsDir, doctorSvc, repairSvc := newTestDoctorAndRepairHarness(t, "1.0.0", "")
	tmp := env["HOME"]
	env["CLAUDE_CONFIG_DIR"] = filepath.Join(tmp, "claude")
	env["ANTIGRAVITY_CLI_CONFIG_DIR"] = filepath.Join(tmp, "agy")
	env["ANTIGRAVITY_SKILLS_DIR"] = filepath.Join(tmp, "agy-skills")

	// Rebuild doctorSvc/repairSvc with explicit env dirs already mapped into the shared env map,
	// and construct a dedicated settingsStore pointing at the same env.
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"),
	)
	doctorSvc.SetBinaryInspector(paths.NewBinaryManager(), env)

	customAgyBin := "/custom/bin/agent-hud"
	claudeBin := "/usr/local/bin/agent-hud"

	if _, err := store.WireWithOptions("claude", claudeBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire claude: %v", err)
	}
	if _, err := store.WireWithOptions("agy", customAgyBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire agy: %v", err)
	}
	if _, err := store.WireWithOptions("codex", claudeBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire codex: %v", err)
	}
	if _, err := store.WireWithOptions("pi", claudeBin, port.WireOptions{}); err != nil {
		t.Fatalf("wire pi: %v", err)
	}

	hostCheck := func(host string) port.HostCheck {
		t.Helper()
		rep, err := doctorSvc.Diagnose(ctx, host, wsDir)
		if err != nil {
			t.Fatalf("Diagnose(%s): %v", host, err)
		}
		if len(rep.Hosts) != 1 {
			t.Fatalf("Diagnose(%s) hosts len=%d", host, len(rep.Hosts))
		}
		return rep.Hosts[0]
	}

	// Negative 1: unrelated field edit keeps wireStateDrift == false.
	claudeSP := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
	cRaw, _ := os.ReadFile(claudeSP)
	var cDoc map[string]any
	_ = json.Unmarshal(cRaw, &cDoc)
	cDoc["model"] = "claude-sonnet-4"
	cOut, _ := json.MarshalIndent(cDoc, "", "  ")
	_ = os.WriteFile(claudeSP, cOut, 0o600)
	if hc := hostCheck("claude"); !hc.WireStatePresent || hc.WireStateDrift {
		t.Fatalf("unrelated edit triggered drift: %+v", hc)
	}

	// Negative 2: --no-skill keeps wireStateDrift == false even if skill is removed.
	if _, err := store.WireWithOptions("claude", claudeBin, port.WireOptions{SkipSkill: true}); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(env["CLAUDE_CONFIG_DIR"], "skills", "agent-hud", "SKILL.md"))
	if hc := hostCheck("claude"); hc.SkillStatus != "skipped_opt_out" || hc.WireStateDrift {
		t.Fatalf("opt-out triggered drift: %+v", hc)
	}
	// Restore claude skill opt-in for subsequent rule checks.
	if _, err := store.WireWithOptions("claude", claudeBin, port.WireOptions{}); err != nil {
		t.Fatal(err)
	}

	// Rule 3 positive: managed SKILL.md modified externally -> drift == true.
	codexSkill := filepath.Join(env["CODEX_HOME"], "skills", "agent-hud", "SKILL.md")
	if err := os.WriteFile(codexSkill, []byte("# externally edited\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if hc := hostCheck("codex"); !hc.WireStateDrift || hc.SkillStatus != "foreign_preserved" {
		t.Fatalf("rule 3 (skill externally modified) expected drift=true foreign_preserved, got %+v", hc)
	}

	// Rule 2 positive: hooks removed while wire-state recorded hooksInstalled=true -> drift == true.
	_ = os.Remove(env["ANTIGRAVITY_HOOKS_PATH"])
	_ = os.Remove(filepath.Join(env["ANTIGRAVITY_SKILLS_DIR"], "agent-hud", "SKILL.md"))
	if hc := hostCheck("agy"); !hc.WireStateDrift || hc.SkillStatus != "missing" {
		t.Fatalf("rule 2 (missing hooks/skill) expected drift=true skill=missing, got %+v", hc)
	}

	// Rule 4 positive: statusLine command binary path changed (still owned) -> drift == true.
	cRaw2, _ := os.ReadFile(claudeSP)
	_ = os.WriteFile(claudeSP, []byte(strings.ReplaceAll(string(cRaw2), claudeBin, "/opt/other/agent-hud")), 0o600)
	if hc := hostCheck("claude"); !hc.WireStateDrift {
		t.Fatalf("rule 4 (command changed) expected drift=true, got %+v", hc)
	}

	// Rule 1 positive: primary slot overwritten by foreign owner -> drift == true.
	_ = os.WriteFile(claudeSP, []byte(`{"statusLine":{"type":"command","command":"other-hud"}}`), 0o600)
	if hc := hostCheck("claude"); !hc.WireStateDrift {
		t.Fatalf("rule 1 (foreign slot) expected drift=true, got %+v", hc)
	}

	// Rule 5 positive: Pi package source removed -> drift == true.
	piSP := filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json")
	_ = os.WriteFile(piSP, []byte(`{"packages":[]}`), 0o600)
	if hc := hostCheck("pi"); !hc.WireStateDrift {
		t.Fatalf("rule 5 (pi source removed) expected drift=true, got %+v", hc)
	}

	// Full diagnose JSON check: explicit binary.inPath=false & pathGuidance!="", zero lock creation on isolated env.
	env["PATH"] = "/usr/bin:/bin"
	repAll, err := doctorSvc.Diagnose(ctx, "all", wsDir)
	if err != nil {
		t.Fatal(err)
	}
	if !repAll.OK || repAll.Binary == nil || repAll.Binary.InPath || repAll.Binary.PathGuidance == "" {
		t.Fatalf("unexpected binary status in doctor report: %+v", repAll.Binary)
	}
	rawJSON, _ := json.Marshal(repAll)
	if !strings.Contains(string(rawJSON), `"inPath":false`) {
		t.Fatalf("expected explicit inPath:false in raw JSON: %s", string(rawJSON))
	}

	// Independent Agy hooks + skill repair via RepairService, preserving /custom/bin/agent-hud, then idempotent second run.
	rep1, err := repairSvc.Repair(ctx, "agy", wsDir)
	if err != nil {
		t.Fatalf("Repair(agy) #1: %v", err)
	}
	if a, ok := findRepairAction(rep1.Actions, "host.agy.hooks"); !ok || a.Status != "fixed" {
		t.Fatalf("expected host.agy.hooks=fixed, got %+v", rep1.Actions)
	}
	if a, ok := findRepairAction(rep1.Actions, "host.agy.skill"); !ok || a.Status != "fixed" {
		t.Fatalf("expected host.agy.skill=fixed, got %+v", rep1.Actions)
	}
	hooksBytes, _ := os.ReadFile(env["ANTIGRAVITY_HOOKS_PATH"])
	if !strings.Contains(string(hooksBytes), customAgyBin) {
		t.Fatalf("expected Agy hooks repair to preserve %s, got:\n%s", customAgyBin, string(hooksBytes))
	}
	if len(rep1.PostReport.Hosts) != 1 || rep1.PostReport.Hosts[0].SkillStatus != "installed_managed" || rep1.PostReport.Hosts[0].WireStateDrift {
		t.Fatalf("unexpected Agy post-repair host state: %+v", rep1.PostReport.Hosts)
	}

	rep2, err := repairSvc.Repair(ctx, "agy", wsDir)
	if err != nil {
		t.Fatalf("Repair(agy) #2: %v", err)
	}
	for _, a := range rep2.Actions {
		if a.Status != "skipped" {
			t.Fatalf("second Repair(agy) action %s = %q, want skipped (%+v)", a.ID, a.Status, rep2.Actions)
		}
	}
}

func TestRepairServiceSurfacesIncompleteSweepCorruptWireStateAndStandaloneSkill(t *testing.T) {
	ctx := context.Background()

	// (a) IncompleteDomains > 0 (both real lock contention and direct OrphanSweepReport) MUST NOT emit benign skip message.
	t.Run("incomplete_sweep_domains_never_reports_benign_empty", func(t *testing.T) {
		env, _, cacheDir, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.2.0", "")
		_ = env
		_ = os.MkdirAll(cacheDir, 0o700)
		unlockL2, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
		if err != nil || !acq {
			t.Fatalf("hold L2 EX: %v", err)
		}
		repLocked, err := repairSvc.Repair(ctx, "all", wsDir)
		unlockL2()
		if err != nil {
			t.Fatalf("Repair locked: %v", err)
		}
		if a, ok := findRepairAction(repLocked.Actions, "orphans.sweep"); !ok || a.Message == "no stale temp files or dead locks found" {
			t.Fatalf("locked sweep must not emit foldable clean message, got %+v", a)
		}

		// Direct synthetic IncompleteDomains=1 check
		directSvc := app.NewRepairService("2.2.0", "", nil, nil, nil, nil, func(time.Time) app.OrphanSweepReport {
			return app.OrphanSweepReport{IncompleteDomains: 1}
		})
		repDirect, err := directSvc.Repair(ctx, "all", wsDir)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := findRepairAction(repDirect.Actions, "orphans.sweep"); !ok || !strings.Contains(a.Message, "orphan sweep incomplete") {
			t.Fatalf("synthetic IncompleteDomains=1 expected 'orphan sweep incomplete', got %+v", a)
		}
	})

	// (b) Corrupt PATH metadata via RepairService -> path.symlink: failed with "corrupt_metadata: ..." prefix.
	if runtime.GOOS != "windows" {
		t.Run("corrupt_path_metadata_preserves_structured_prefix", func(t *testing.T) {
			env, _, _, dataDir, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.2.0", "")
			binDir := filepath.Join(dataDir, "bin")
			_ = os.MkdirAll(binDir, 0o755)
			_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), []byte("#!/bin/sh\necho ok\n"), 0o755)
			_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte("{corrupt"), 0o600)

			pm := paths.NewPathManager()
			repairSvc.SetPathConfigurator(pm, env)
			rep, err := repairSvc.Repair(ctx, "all", wsDir)
			if err != nil {
				t.Fatal(err)
			}
			a, ok := findRepairAction(rep.Actions, "path.symlink")
			if !ok || a.Status != "failed" || !strings.HasPrefix(a.Message, "corrupt_metadata:") {
				t.Fatalf("expected path.symlink failed with corrupt_metadata: prefix, got %+v", a)
			}
		})
	}

	// (c) Standalone foreign Agy SKILL.md, unreadable Skill, and corrupt wire-state/agy.json produce explicit actions.
	t.Run("standalone_foreign_skill_and_corrupt_wire_state", func(t *testing.T) {
		env, _, _, dataDir, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.2.0", "")
		agySkillDir := filepath.Join(env["HOME"], ".gemini", "config", "skills", "agent-hud")
		_ = os.MkdirAll(agySkillDir, 0o700)
		_ = os.WriteFile(filepath.Join(agySkillDir, "SKILL.md"), []byte("# user custom skill\n"), 0o600)

		wsDirData := filepath.Join(dataDir, "wire-state")
		_ = os.MkdirAll(wsDirData, 0o700)
		_ = os.WriteFile(filepath.Join(wsDirData, "agy.json"), []byte("{corrupt-agy-ws"), 0o600)

		rep, err := repairSvc.Repair(ctx, "agy", wsDir)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := findRepairAction(rep.Actions, "host.agy.skill"); !ok || a.Status != "skipped" || !strings.Contains(a.Message, "foreign_preserved") {
			t.Fatalf("expected explicit host.agy.skill skipped/foreign_preserved, got %+v", rep.Actions)
		}
		if a, ok := findRepairAction(rep.Actions, "host.agy.wire_state"); !ok || a.Status != "failed" {
			t.Fatalf("expected explicit host.agy.wire_state failed, got %+v", rep.Actions)
		}
	})

	// (d) Partially-enabled owned Codex (Ownership=="owned" && !Wired && SkillStatus=="error") -> host.codex.skill: failed, OK=false.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		t.Run("partial_owned_codex_skill_error_surfaces_failure", func(t *testing.T) {
			env, _, _, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.2.0", "")
			codexHome := env["CODEX_HOME"]
			_ = os.MkdirAll(codexHome, 0o700)
			// Owned MCP server configured, but tui.status_line_provider NOT configured -> Ownership="owned", Wired=false.
			partialTOML := "[mcp_servers.agent-hud]\ncommand = \"/usr/local/bin/agent-hud\"\nargs = [\"mcp\"]\nenabled = true\n"
			_ = os.WriteFile(filepath.Join(codexHome, "config.toml"), []byte(partialTOML), 0o600)

			// Make codex SKILL.md unreadable so classifySkillReadOnly returns SkillStatus="error".
			skillDir := filepath.Join(codexHome, "skills", "agent-hud")
			_ = os.MkdirAll(skillDir, 0o700)
			skillFile := filepath.Join(skillDir, "SKILL.md")
			_ = os.WriteFile(skillFile, []byte("# skill\n"), 0o000)
			t.Cleanup(func() { _ = os.Chmod(skillFile, 0o600) })

			rep, err := repairSvc.Repair(ctx, "codex", wsDir)
			if err != nil {
				t.Fatal(err)
			}
			a, ok := findRepairAction(rep.Actions, "host.codex.skill")
			if !ok || a.Status != "failed" || rep.OK {
				t.Fatalf("partial owned codex expected host.codex.skill=failed & rep.OK=false, got act=%+v rep.OK=%v actions=%+v", a, rep.OK, rep.Actions)
			}
		})
	}

	// (e) Adversarial third-party provider literal containing "corrupt_wire_state:" with valid readable wire-state MUST NOT trigger wire_state failure.
	t.Run("adversarial_foreign_provider_literal_does_not_false_positive_wire_state", func(t *testing.T) {
		env, _, _, _, wsDir, _, repairSvc := newTestDoctorAndRepairHarness(t, "2.2.0", "")
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		// First wire codex cleanly so valid readable wire-state/codex.json exists.
		if _, err := store.WireWithOptions("codex", "/usr/local/bin/agent-hud", port.WireOptions{}); err != nil {
			t.Fatal(err)
		}
		// Overwrite config.toml with adversarial foreign status_line_provider literal containing "corrupt_wire_state:".
		advTOML := "[tui]\nstatus_line_provider = \"corrupt_wire_state: third-party-hud\"\n"
		if err := os.WriteFile(filepath.Join(env["CODEX_HOME"], "config.toml"), []byte(advTOML), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := repairSvc.Repair(ctx, "codex", wsDir)
		if err != nil {
			t.Fatal(err)
		}
		if a, ok := findRepairAction(rep.Actions, "host.codex.wire_state"); ok {
			t.Fatalf("adversarial foreign literal falsely triggered host.codex.wire_state: %+v", a)
		}
		if a, ok := findRepairAction(rep.Actions, "host.codex"); !ok || a.Status != "skipped" || !strings.Contains(a.Message, "protected codex configuration") {
			t.Fatalf("expected protected codex configuration action, got %+v", rep.Actions)
		}
	})
}
