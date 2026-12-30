package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubDoctorUseCase struct {
	rep port.DoctorReport
	err error
}

func (s *stubDoctorUseCase) Diagnose(_ context.Context, _, _ string) (port.DoctorReport, error) {
	return s.rep, s.err
}

type stubRepairUseCase struct {
	rep port.RepairReport
	err error
}

func (s *stubRepairUseCase) Repair(_ context.Context, _, _ string) (port.RepairReport, error) {
	return s.rep, s.err
}

type stubDaemonCtrlForDoctorCLI struct {
	res port.DaemonShutdownResult
	err error
}

func (s *stubDaemonCtrlForDoctorCLI) Inspect(context.Context) port.DaemonCheck {
	return port.DaemonCheck{}
}
func (s *stubDaemonCtrlForDoctorCLI) ShutdownIfOutdated(context.Context, string) (port.DaemonShutdownResult, error) {
	return s.res, s.err
}

type stubSmokeRender struct{}

func (stubSmokeRender) Render(_ context.Context, req port.RenderRequest) ([]byte, error) {
	if req.Format == "uitree" {
		return []byte(`"ok"`), nil
	}
	return []byte("OK\n"), nil
}

func TestDoctorHumanOutputSectionsSafeFoldingForeignSkillCorruptMetaWireStateProbeFailure(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")
	enEnv := map[string]string{"AGENT_HUD_LOCALE": "en"}

	// Scenario A: Mixed warnings (update available, outdated daemon, Claude/Codex wired, Agy absent, Pi error with secret, security warning).
	t.Run("scenario_a_mixed_warnings_folding_and_redaction", func(t *testing.T) {
		rep := port.DoctorReport{
			OK:            true,
			BinaryVersion: "2.2.0",
			Binary: &port.BinaryStatus{
				StablePath:    "/home/u/.local/share/agent-hud/bin/agent-hud",
				StableExists:  true,
				InPath:        true,
				PathEffective: true,
			},
			Update: &port.UpdateCheck{
				Mode:            "auto",
				CurrentVersion:  "2.2.0",
				LatestVersion:   "2.2.1",
				UpdateAvailable: true,
			},
			ConfigValid:   true,
			SmokeRenderOK: true,
			Daemon: &port.DaemonCheck{
				Running:           true,
				Version:           "2.1.0",
				PID:               48210,
				ActiveConnections: 1,
				VersionMismatch:   true,
				Warning:           "running daemon version 2.1.0 differs from binary 2.2.0",
			},
			Hosts: []port.HostCheck{
				{Host: "claude", Detected: true, Wired: true, Ownership: "owned", SettingsPath: "/home/u/.claude/settings.json", StatusMessage: "wired"},
				{Host: "codex", Detected: true, Wired: true, Ownership: "owned", SettingsPath: "/home/u/.codex/config.toml", StatusMessage: "wired"},
				{Host: "agy", Detected: false, Wired: false, Ownership: "none", SkillStatus: "missing", StatusMessage: "not detected"},
				{Host: "pi", Detected: false, Wired: false, Ownership: "none", StatusMessage: "permission denied: sk-secret999999"},
			},
			SecurityWarnings: []config.SecurityWarning{
				{BlockedKey: "customSegments.evil", Reason: "blocked in project config"},
			},
		}
		r := NewRunner(Deps{Doctor: &stubDoctorUseCase{rep: rep}, Translator: tr})

		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, enEnv)
		if code != 0 || errBuf.Len() != 0 {
			t.Fatalf("doctor non-blocking warnings expected exit 0, got code=%d err=%q", code, errBuf.String())
		}
		s := out.String()
		// Must not contain legacy logfmt or ANSI escapes or secret token.
		for _, forbidden := range []string{"binary: stable=", "config_valid:", "smoke_render:", "host[claude]:", "\x1b[", "sk-secret999999"} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("doctor output contained forbidden token %q:\n%s", forbidden, s)
			}
		}
		// Agy is cleanly folded; Pi with inspect error MUST NOT be folded!
		if !strings.Contains(s, "Agy CLI") || !strings.Contains(s, "--verbose") {
			t.Fatalf("expected Agy CLI folded with --verbose hint:\n%s", s)
		}
		if !strings.Contains(s, "Pi") || !strings.Contains(s, "permission denied") {
			t.Fatalf("Pi with inspect error must NOT be folded:\n%s", s)
		}
		if !strings.Contains(s, "v2.2.1") || !strings.Contains(s, "customSegments.evil") {
			t.Fatalf("expected update and security warnings shown:\n%s", s)
		}

		// --verbose expands all 4 hosts.
		var outV, errV bytes.Buffer
		codeV := r.Run(ctx, []string{"doctor", "--verbose"}, nil, &outV, &errV, enEnv)
		if codeV != 0 || !strings.Contains(outV.String(), "not detected") {
			t.Fatalf("doctor --verbose expected expanded hosts, got code=%d:\n%s", codeV, outV.String())
		}
	})

	// Scenario B: Real DoctorService with failing DaemonProber (secret) and corrupt PATH metadata.
	t.Run("scenario_b_real_doctor_service_probe_failure_and_corrupt_path_meta", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX path symlink test")
		}
		tmp := t.TempDir()
		env := map[string]string{
			"HOME":             tmp,
			"XDG_CONFIG_HOME":  filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":   filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":    filepath.Join(tmp, "data"),
			"PATH":             filepath.Join(tmp, ".local", "bin") + ":/usr/bin:/bin",
			"AGENT_HUD_LOCALE": "en",
		}
		// Install real stable binary + valid symlink + corrupt .agent-hud-path-managed.json.
		srcBin := filepath.Join(tmp, "src-bin")
		_ = os.WriteFile(srcBin, []byte("#!/bin/sh\necho ok\n"), 0o755)
		installEnv := map[string]string{
			"HOME":                     tmp,
			"XDG_DATA_HOME":            env["XDG_DATA_HOME"],
			"AGENT_HUD_NO_MODIFY_PATH": "1",
		}
		pm := paths.NewPathManager()
		bm := paths.NewBinaryManager(paths.WithBinaryPathConfigurator(pm), paths.WithExecutablePathFn(func() (string, error) { return srcBin, nil }))
		if _, err := bm.InstallToStable(ctx, "2.2.0", installEnv); err != nil {
			t.Fatal(err)
		}
		localBin := filepath.Join(tmp, ".local", "bin")
		_ = os.MkdirAll(localBin, 0o755)
		_ = os.Symlink(filepath.Join(paths.DataDir(env), "bin", "agent-hud"), filepath.Join(localBin, "agent-hud"))
		_ = os.WriteFile(filepath.Join(paths.DataDir(env), "bin", ".agent-hud-path-managed.json"), []byte("{corrupt-meta"), 0o600)

		cfgStore := jsonc.NewStore(paths.ConfigDir(env))
		stStore := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
		docSvc := app.NewDoctorService("2.2.0", cfgStore, stubSmokeRender{}, stStore)
		docSvc.SetBinaryInspector(bm, env)
		docSvc.SetDaemonProber(daemonProberFunc(func(context.Context) (port.DaemonCheck, error) {
			return port.DaemonCheck{SocketPath: "/tmp/d.sock"}, errors.New("dial denied token sk-secret888888")
		}))

		r := NewRunner(Deps{Doctor: docSvc, Translator: tr})
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("doctor probe failure + corrupt meta must remain exit 0, got %d (err=%q)", code, errBuf.String())
		}
		s := out.String()
		if strings.Contains(s, "All checks passed") {
			t.Fatalf("doctor with probe error and corrupt metadata MUST NOT report 'All checks passed':\n%s", s)
		}
		if strings.Contains(s, "sk-secret888888") {
			t.Fatalf("doctor leaked secret from daemon probe error:\n%s", s)
		}
		if !strings.Contains(s, "corrupt_metadata") || !strings.Contains(s, "dial denied") {
			t.Fatalf("doctor must display both corrupt_metadata warning and daemon probe warning:\n%s", s)
		}
	})

	// Scenario C: Real JSONSettingsStore with standalone foreign Agy skill, corrupt wire-state/agy.json, and absent Pi (bundled_pi).
	t.Run("scenario_c_real_settings_foreign_skill_corrupt_wire_state_and_absent_pi", func(t *testing.T) {
		tmp := t.TempDir()
		env := map[string]string{
			"HOME":                       tmp,
			"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
			"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
			"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
			"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
			"CODEX_HOME":                 filepath.Join(tmp, "codex"),
			"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
			"PATH":                       "",
			"AGENT_HUD_LOCALE":           "en",
		}
		// Standalone third-party Agy SKILL.md + corrupt wire-state/agy.json.
		_ = os.MkdirAll(filepath.Join(env["ANTIGRAVITY_SKILLS_DIR"], "agent-hud"), 0o700)
		_ = os.WriteFile(filepath.Join(env["ANTIGRAVITY_SKILLS_DIR"], "agent-hud", "SKILL.md"), []byte("# third-party\n"), 0o600)
		_ = os.MkdirAll(filepath.Join(paths.DataDir(env), "wire-state"), 0o700)
		_ = os.WriteFile(filepath.Join(paths.DataDir(env), "wire-state", "agy.json"), []byte("{corrupt"), 0o600)

		cfgStore := jsonc.NewStore(paths.ConfigDir(env))
		stStore := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
		docSvc := app.NewDoctorService("2.2.0", cfgStore, stubSmokeRender{}, stStore)

		r := NewRunner(Deps{Doctor: docSvc, Translator: tr})
		var out, errBuf bytes.Buffer
		code := r.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, env)
		if code != 0 {
			t.Fatalf("code=%d err=%q", code, errBuf.String())
		}
		s := out.String()
		// Agy MUST be expanded (not folded), while Pi/Claude/Codex are cleanly folded!
		if !strings.Contains(s, "corrupt_wire_state") || !strings.Contains(s, "Agy CLI") {
			t.Fatalf("Agy with foreign skill & corrupt wire-state must NOT be folded:\n%s", s)
		}
		if !strings.Contains(s, "3 hosts not detected") {
			t.Fatalf("expected Claude/Pi/Codex (3 absent hosts, incl. Pi bundled_pi) folded cleanly:\n%s", s)
		}
	})
}

func TestDoctorFixHumanOutputRealRepairServiceMessagesForeignPreservedCorruptMetaSweepAndPostReport(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")

	buildEnvAndServices := func(t *testing.T, dCtrl port.DaemonController) (map[string]string, *app.DoctorService, *app.RepairService, *paths.PathManager) {
		t.Helper()
		tmp := t.TempDir()
		env := map[string]string{
			"HOME":                       tmp,
			"XDG_CONFIG_HOME":            filepath.Join(tmp, "cfg"),
			"XDG_CACHE_HOME":             filepath.Join(tmp, "cache"),
			"XDG_DATA_HOME":              filepath.Join(tmp, "data"),
			"CLAUDE_CONFIG_DIR":          filepath.Join(tmp, "claude"),
			"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(tmp, "agy"),
			"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(tmp, "agy-skills"),
			"CODEX_HOME":                 filepath.Join(tmp, "codex"),
			"PI_CODING_AGENT_DIR":        filepath.Join(tmp, "pi"),
			"PATH":                       "",
			"AGENT_HUD_LOCALE":           "en",
		}
		cfgStore := jsonc.NewStore(paths.ConfigDir(env))
		stStore := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"))
		docSvc := app.NewDoctorService("2.2.0", cfgStore, stubSmokeRender{}, stStore)
		pm := paths.NewPathManager()
		cacheDir := paths.CacheDir(env)
		dataDir := paths.DataDir(env)
		cfgDir := paths.ConfigDir(env)
		repSvc := app.NewRepairService("2.2.0", "/usr/local/bin/agent-hud", cfgStore, stStore, docSvc, dCtrl, func(now time.Time) app.OrphanSweepReport {
			sw := paths.SweepOrphans(paths.SweepDirs{CacheDir: cacheDir, DataDir: dataDir, ConfigDir: cfgDir}, now)
			return app.OrphanSweepReport{
				RemovedTemp:        sw.RemovedTemp,
				RemovedLocks:       sw.RemovedLocks,
				Skipped:            sw.Skipped,
				IncompleteDomains:  sw.IncompleteDomains,
				BinaryBlockReason:  sw.BinaryBlockReason,
				BinaryBlockMessage: sw.BinaryBlockMessage,
			}
		})
		repSvc.SetPathConfigurator(pm, env)
		return env, docSvc, repSvc, pm
	}

	// Scenario A: Healthy real RepairService + daemon.recycle real message variants + --verbose.
	t.Run("scenario_a_healthy_folding_and_daemon_recycle_messages", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			res      port.DaemonShutdownResult
			wantText string
		}{
			{"not_running_folds_all", port.DaemonShutdownResult{Action: "skipped", Reason: "not_running", Message: "companion daemon not running"}, "clean checks skipped"},
			{"removed_stale_socket", port.DaemonShutdownResult{Action: "removed_stale_socket", Message: "removed stale daemon socket"}, "removed stale daemon socket"},
			{"ipc_shutdown", port.DaemonShutdownResult{Action: "shutdown", Message: "gracefully shut down daemon 2.1.0 via IPC"}, "stopped outdated process"},
			{"unknown_fixed_neutral", port.DaemonShutdownResult{Action: "shutdown", Message: "custom daemon cleanup note"}, "cleaned companion daemon state"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				env, docSvc, repSvc, _ := buildEnvAndServices(t, &stubDaemonCtrlForDoctorCLI{res: tc.res})
				r := NewRunner(Deps{Doctor: docSvc, Repair: repSvc, Translator: tr})
				var out, errBuf bytes.Buffer
				code := r.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, env)
				if code != 0 || errBuf.Len() != 0 {
					t.Fatalf("code=%d err=%q out=%q", code, errBuf.String(), out.String())
				}
				s := out.String()
				if strings.Contains(s, "[skipped]") || strings.Contains(s, "[fixed]") {
					t.Fatalf("doctor --fix leaked legacy bracket format:\n%s", s)
				}
				if !strings.Contains(s, tc.wantText) {
					t.Fatalf("expected %q in output:\n%s", tc.wantText, s)
				}
			})
		}

		// --verbose expands all skipped actions.
		env, docSvc, repSvc, _ := buildEnvAndServices(t, &stubDaemonCtrlForDoctorCLI{
			res: port.DaemonShutdownResult{Action: "skipped", Reason: "not_running", Message: "companion daemon not running"},
		})
		r := NewRunner(Deps{Doctor: docSvc, Repair: repSvc, Translator: tr})
		var outV, errV bytes.Buffer
		if code := r.Run(ctx, []string{"doctor", "--fix", "--verbose"}, nil, &outV, &errV, env); code != 0 || !strings.Contains(outV.String(), "configuration is valid") {
			t.Fatalf("--verbose should expand clean skipped actions, code=%d:\n%s", code, outV.String())
		}
	})

	// Scenario B: Strict Status=="skipped" gate, lock contention sweep, foreign skill, corrupt PATH/invalid/inaccessible binDir, foreign/unknown skips.
	t.Run("scenario_b_non_benign_never_folded_and_end_to_end_faults", func(t *testing.T) {
		// 1. Status=="failed" or "fixed" with benign-looking message MUST NEVER be folded!
		repSynth := port.RepairReport{
			OK: false,
			Actions: []port.RepairAction{
				{ID: "config.recover", Status: "failed", Message: "configuration is valid"},
				{ID: "daemon.recycle", Status: "fixed", Message: "companion daemon not running"},
				{ID: "host.claude", Status: "skipped", Message: "protected claude configuration (foreign); doctor --fix never replaces third-party owners"},
				{ID: "host.agy.skill", Status: "skipped", Message: "skipped managed SKILL.md for agy (foreign_preserved)"},
				{ID: "path.symlink", Status: "skipped", Message: "skipped_foreign"},
				{ID: "daemon.recycle", Status: "skipped", Message: "running daemon 2.5.0 is newer than binary 2.2.0; refusing downgrade"},
				{ID: "orphans.sweep", Status: "skipped", Message: "unexpected custom skip reason"},
			},
			PostReport: port.DoctorReport{OK: true, BinaryVersion: "2.2.0", ConfigValid: true, SmokeRenderOK: true},
		}
		rSynth := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repSynth}, Translator: tr})
		var out, errBuf bytes.Buffer
		code := rSynth.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"})
		if code != 1 {
			t.Fatalf("failed action expected exit 1, got %d", code)
		}
		s := out.String()
		for _, mustShow := range []string{
			"configuration is valid",
			"protected claude configuration",
			"foreign_preserved",
			"skipped_foreign",
			"newer than binary",
			"unexpected custom skip reason",
		} {
			if !strings.Contains(s, mustShow) {
				t.Fatalf("non-benign item %q was folded/hidden:\n%s", mustShow, s)
			}
		}

		// 2. Real lock contention -> orphans.sweep not folded.
		envLock, docLock, repLock, _ := buildEnvAndServices(t, &stubDaemonCtrlForDoctorCLI{
			res: port.DaemonShutdownResult{Action: "skipped", Reason: "not_running", Message: "companion daemon not running"},
		})
		_ = os.MkdirAll(paths.CacheDir(envLock), 0o700)
		uL2, acq, lErr := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(paths.CacheDir(envLock)))
		if lErr != nil || !acq {
			t.Fatalf("hold L2 EX: %v", lErr)
		}
		rLock := NewRunner(Deps{Doctor: docLock, Repair: repLock, Translator: tr})
		var outL, errL bytes.Buffer
		_ = rLock.Run(ctx, []string{"doctor", "--fix"}, nil, &outL, &errL, envLock)
		uL2()
		if !strings.Contains(outL.String(), "orphan sweep incomplete") {
			t.Fatalf("locked sweep must not be folded:\n%s", outL.String())
		}

		// 3. Real corrupt PATH metadata / invalid binDir / inaccessible binDir -> exit 1 with structured prefix.
		if runtime.GOOS != "windows" {
			for _, kind := range []string{"corrupt_metadata", "invalid_bin_dir", "bin_dir_inaccessible"} {
				if kind == "bin_dir_inaccessible" && os.Geteuid() == 0 {
					continue
				}
				t.Run("e2e_path_"+kind, func(t *testing.T) {
					envP, docP, repP, _ := buildEnvAndServices(t, &stubDaemonCtrlForDoctorCLI{
						res: port.DaemonShutdownResult{Action: "skipped", Reason: "not_running", Message: "companion daemon not running"},
					})
					binDir := filepath.Join(paths.DataDir(envP), "bin")
					switch kind {
					case "corrupt_metadata":
						_ = os.MkdirAll(binDir, 0o755)
						_ = os.WriteFile(filepath.Join(binDir, "agent-hud"), []byte("#!/bin/sh\necho ok\n"), 0o755)
						_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-path-managed.json"), []byte("{corrupt"), 0o600)
					case "invalid_bin_dir":
						_ = os.MkdirAll(filepath.Dir(binDir), 0o755)
						_ = os.WriteFile(binDir, []byte("regular-file"), 0o600)
					case "bin_dir_inaccessible":
						_ = os.MkdirAll(binDir, 0o755)
						_ = os.Chmod(binDir, 0o000)
						t.Cleanup(func() { _ = os.Chmod(binDir, 0o755) })
					}
					rP := NewRunner(Deps{Doctor: docP, Repair: repP, Translator: tr})
					var oP, eP bytes.Buffer
					cP := rP.Run(ctx, []string{"doctor", "--fix"}, nil, &oP, &eP, envP)
					if cP != 1 || !strings.Contains(oP.String(), kind) {
						t.Fatalf("e2e %s expected exit 1 & prefix %q in output, got code=%d:\n%s", kind, kind, cP, oP.String())
					}
				})
			}
		}

		// 4. Even when rep.OK == true, PostReport non-benign notices (e.g. daemon probe warning / foreign skill) are surfaced.
		repOKWithPostNotice := port.RepairReport{
			OK: true,
			Actions: []port.RepairAction{
				{ID: "config.recover", Status: "skipped", Message: "configuration is valid"},
			},
			PostReport: port.DoctorReport{
				OK:            true,
				BinaryVersion: "2.2.0",
				ConfigValid:   true,
				SmokeRenderOK: true,
				Daemon:        &port.DaemonCheck{Warning: "probe timed out on /tmp/d.sock"},
			},
		}
		rPN := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repOKWithPostNotice}, Translator: tr})
		var oPN, ePN bytes.Buffer
		cPN := rPN.Run(ctx, []string{"doctor", "--fix"}, nil, &oPN, &ePN, map[string]string{"AGENT_HUD_LOCALE": "en"})
		if cPN != 0 || !strings.Contains(oPN.String(), "probe timed out") {
			t.Fatalf("rep.OK=true must still surface PostReport non-benign notice, code=%d:\n%s", cPN, oPN.String())
		}
	})

	// Scenario C: 0 failed actions but OK=false (PostReport.OK=false) -> exit 1 & incomplete banner + PostReport residual issues.
	t.Run("scenario_c_zero_failed_actions_but_post_report_not_ok", func(t *testing.T) {
		repPostFail := port.RepairReport{
			OK: false,
			Actions: []port.RepairAction{
				{ID: "orphans.sweep", Status: "skipped", Message: "no stale temp files or dead locks found"},
			},
			PostReport: port.DoctorReport{
				OK:            false,
				BinaryVersion: "2.2.0",
				ConfigValid:   false,
				ConfigError:   "invalid JSONC at line 3",
				SmokeRenderOK: false,
			},
		}
		rPF := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repPostFail}, Translator: tr})
		var out, errBuf bytes.Buffer
		code := rPF.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"})
		if code != 1 {
			t.Fatalf("PostReport.OK=false must exit 1, got %d", code)
		}
		s := out.String()
		if !strings.Contains(s, "Repair did not resolve all issues") || !strings.Contains(s, "invalid JSONC at line 3") {
			t.Fatalf("expected incomplete banner and PostReport residual error:\n%s", s)
		}
	})
}

func TestReviewFixRepairPostReportDedupAndZeroValueAndZhCNPathMsg(t *testing.T) {
	ctx := context.Background()
	tr, _ := i18n.NewEmbedTranslator("")

	// 1. When Actions already report corrupt_metadata, host.agy.skill foreign_preserved, and host.agy.wire_state,
	//    PostReport notices must deduplicate them instead of printing a duplicate Remaining diagnostics section.
	repDup := port.RepairReport{
		OK: false,
		Actions: []port.RepairAction{
			{ID: "path.symlink", Status: "failed", Message: "corrupt_metadata: unexpected EOF"},
			{ID: "host.agy.skill", Status: "skipped", Message: "skipped managed SKILL.md for agy (foreign_preserved)"},
			{ID: "host.agy.wire_state", Status: "failed", Message: "corrupt_wire_state: invalid char"},
		},
		PostReport: port.DoctorReport{
			OK:            true,
			BinaryVersion: "2.2.0",
			ConfigValid:   true,
			SmokeRenderOK: true,
			Binary:        &port.BinaryStatus{MetadataWarning: "corrupt_metadata: unexpected EOF"},
			Hosts: []port.HostCheck{
				{Host: "agy", SkillStatus: "foreign_preserved", WireStatePresent: true, WireStateDrift: true, StatusMessage: "corrupt_wire_state: invalid char"},
			},
		},
	}
	rDup := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repDup}, Translator: tr})
	var out, errBuf bytes.Buffer
	_ = rDup.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "zh-CN"})
	s := out.String()
	if strings.Contains(s, "残余关注项") {
		t.Fatalf("duplicate PostReport notices should be deduplicated when Actions already displayed them:\n%s", s)
	}
	// zh-CN path.symlink failure must include localized explanation AND preserve structured corrupt_metadata: prefix.
	if !strings.Contains(s, "corrupt_metadata:") || !strings.Contains(s, "受管 PATH 元数据损坏或不可读") {
		t.Fatalf("zh-CN path.symlink failure must include localized text and structured prefix:\n%s", s)
	}

	// 2. Zero-value PostReport with rep.OK == true must NOT falsely report invalid configuration.
	repZero := port.RepairReport{
		OK: true,
		Actions: []port.RepairAction{
			{ID: "config.recover", Status: "skipped", Message: "configuration is valid"},
		},
	}
	rZero := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repZero}, Translator: tr})
	out.Reset()
	_ = rZero.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"})
	if strings.Contains(out.String(), "invalid configuration") {
		t.Fatalf("zero-value PostReport with OK=true must not report invalid configuration:\n%s", out.String())
	}

	// 3. rep.OK == false, ConfigValid == true, SmokeRenderOK == false, BinaryVersion == "" must still report smoke_failed.
	repSmoke := port.RepairReport{
		OK: false,
		PostReport: port.DoctorReport{
			OK:            false,
			ConfigValid:   true,
			SmokeRenderOK: false,
		},
	}
	rSmoke := NewRunner(Deps{Repair: &stubRepairUseCase{rep: repSmoke}, Translator: tr})
	out.Reset()
	_ = rSmoke.Run(ctx, []string{"doctor", "--fix"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"})
	if !strings.Contains(out.String(), "smoke render failed") {
		t.Fatalf("smoke render failure must be reported even when BinaryVersion is empty:\n%s", out.String())
	}

	// 4. Undetected host unfolded because SkillStatus == "installed_managed" should show why it wasn't folded.
	docInstalled := port.DoctorReport{
		OK:            true,
		BinaryVersion: "2.2.0",
		ConfigValid:   true,
		SmokeRenderOK: true,
		Hosts: []port.HostCheck{
			{Host: "agy", Detected: false, Ownership: "none", SkillStatus: "installed_managed", StatusMessage: "not detected"},
		},
	}
	rDoc := NewRunner(Deps{Doctor: &stubDoctorUseCase{rep: docInstalled}, Translator: tr})
	out.Reset()
	_ = rDoc.Run(ctx, []string{"doctor"}, nil, &out, &errBuf, map[string]string{"AGENT_HUD_LOCALE": "en"})
	if !strings.Contains(out.String(), "skill:") {
		t.Fatalf("unfolded host with installed_managed skill should display skill status reason:\n%s", out.String())
	}
}
