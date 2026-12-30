package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPlan4ReviewConfigNilStdoutPatchLimitAndExitCodes(t *testing.T) {
	env, _ := uninstallTestEnv(t)
	r := cli.NewDefaultRunner(env)

	// 1. nil stdout must not panic on --json.
	if code := r.Run(context.Background(), []string{"config", "inspect", "--json"}, strings.NewReader(""), nil, nil, env); code != 0 {
		t.Fatalf("config inspect --json nil stdout exit=%d, want 0", code)
	}

	// 2. Config == nil with --json emits JSON error envelope and does not panic on nil stderr.
	var out bytes.Buffer
	rNil := cli.NewRunner(cli.Deps{})
	if code := rNil.Run(context.Background(), []string{"config", "inspect", "--json"}, strings.NewReader(""), &out, nil, env); code != 1 || !strings.Contains(out.String(), `"errorCode"`) {
		t.Fatalf("Config==nil --json: code=%d out=%s", code, out.String())
	}

	// 3. --patch-json > 256 KiB rejected with exit 2.
	huge := `{"set":{"theme.name":"` + strings.Repeat("a", 262145) + `"}}`
	if c, _, _ := uRunCLI(r, env, "config", "apply", "--patch-json", huge, "--json"); c != 2 {
		t.Fatalf("huge --patch-json exit=%d, want 2", c)
	}

	// 4. config set under L3 LOCK_EX exits 1 (not 2).
	unlockL3, acq, err := paths.TryAcquireFileLock(paths.LifecycleConfigLockPath(paths.ConfigDir(env)))
	if err != nil || !acq {
		t.Fatalf("lock L3: %v %v", acq, err)
	}
	cSet, _, _ := uRunCLI(r, env, "config", "set", "theme.name=nord")
	unlockL3()
	if cSet != 1 {
		t.Fatalf("config set under L3 EX exit=%d, want 1", cSet)
	}

	// 5. config inspect --project with empty cwd -> errorCode invalid_args (not corrupt_config).
	cEmpty, outEmpty, _ := uRunCLI(r, env, "config", "inspect", "--project", "--json")
	if cEmpty != 2 || !strings.Contains(outEmpty, "invalid_args") {
		t.Fatalf("config inspect --project empty cwd: c=%d out=%s", cEmpty, outEmpty)
	}
}

func TestPlan4ReviewUninstallSubsetBackupResumeSkillAndDaemon(t *testing.T) {
	// (a) Unselected codex preserved backup is NOT deleted by --hosts claude --purge all.
	t.Run("subset_purge_all_preserves_unselected_backup", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		codexBk := filepath.Join(paths.DataDir(env), "backups", "codex-statusline.json")
		uWriteFile(t, codexBk, `{"host":"codex","providerPending":true}`, 0o600)
		uWriteFile(t, filepath.Join(env["CODEX_HOME"], "config.toml"), "[tui]\nstatus_line_provider = \"foreign\"\n", 0o600)
		r := cli.NewDefaultRunner(env)
		if c, o, e := uRunCLI(r, env, "uninstall", "--apply", "--hosts", "claude", "--purge", "all", "--confirm-purge", "--json"); c != 0 {
			t.Fatalf("subset purge all: c=%d e=%s o=%s", c, e, o)
		}
		if _, err := os.Stat(codexBk); err != nil {
			t.Fatalf("unselected codex backup deleted by --hosts claude --purge all: %v", err)
		}
	})

	// (b) --resume re-unwires host.claude when managed SKILL.md reappeared (installed_managed) without owned statusLine.
	t.Run("resume_reunwires_installed_managed_skill", func(t *testing.T) {
		env, _ := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		store := settings.NewJSONSettingsStore(settings.WithEnv(env), settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "1.0.0"))
		if _, err := store.Wire("claude", stableBin, false); err != nil {
			t.Fatal(err)
		}
		// Remove statusLine only, keeping installed_managed SKILL.md + wire-state.
		uWriteFile(t, filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"), `{}`, 0o600)
		skillPath := filepath.Join(env["CLAUDE_CONFIG_DIR"], "skills", "agent-hud", "SKILL.md")
		if _, err := os.Stat(skillPath); err != nil {
			t.Fatalf("expected skill installed: %v", err)
		}
		cleaner := paths.NewUninstallCleaner(env)
		targets := cleaner.ResolveBaseTargets()
		dep, _ := store.InspectHostDependencies("claude")
		targets.HostSettings["claude"] = dep.SettingsPath
		targets.ResolvedHostSettingsTargets["claude"] = dep.ResolvedSettingsTarget
		targets.HostHooks["claude"] = dep.HooksPath
		targets.ResolvedHostHooksTargets["claude"] = dep.ResolvedHooksTarget
		targets.HostSkills["claude"] = dep.SkillPath
		j := port.UninstallJournal{
			SchemaVersion: 1,
			RunID:         "run-skill",
			StartedAtUnix: time.Now().Unix(),
			UpdatedAtUnix: time.Now().Unix(),
			Request:       port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets},
			Steps: []port.UninstallJournalStep{
				{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "done"},
				{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "pending"},
			},
		}
		_ = cleaner.SaveJournal(j)
		r := cli.NewDefaultRunner(env)
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--resume", "--expected-run-id", "run-skill", "--json"); c != 0 {
			t.Fatalf("resume exit=%d out=%s", c, o)
		}
		if _, err := os.Stat(skillPath); !os.IsNotExist(err) {
			t.Fatalf("installed_managed SKILL.md was NOT removed on resume")
		}
	})

	// (c) DaemonInstancePID <= 0 fails closed with daemon_flush_unverified.
	// (d) !hasAnyPurge still shuts down replacement daemon B after clearing valid A latch.
	// (e) Live same-instance retry rotates to a NEW requestId.
	t.Run("daemon_pid_zero_replacement_and_new_reqid", func(t *testing.T) {
		mkJournal := func(env map[string]string, pid int, reqID string) {
			cleaner := paths.NewUninstallCleaner(env)
			targets := cleaner.ResolveBaseTargets()
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			dep, _ := store.InspectHostDependencies("claude")
			targets.HostSettings["claude"] = dep.SettingsPath
			targets.ResolvedHostSettingsTargets["claude"] = dep.ResolvedSettingsTarget
			targets.HostHooks["claude"] = dep.HooksPath
			targets.ResolvedHostHooksTargets["claude"] = dep.ResolvedHooksTarget
			targets.HostSkills["claude"] = dep.SkillPath
			_ = cleaner.SaveJournal(port.UninstallJournal{
				SchemaVersion: 1,
				RunID:         "run-d",
				StartedAtUnix: time.Now().Unix(),
				UpdatedAtUnix: time.Now().Unix(),
				Request:       port.UninstallJournalRequest{Hosts: []string{"claude"}, ResolvedTargets: targets},
				Steps: []port.UninstallJournalStep{
					{ID: "host.claude", Phase: "phase_a", Target: "claude", Status: "done"},
					{ID: "daemon.shutdown", Phase: "phase_a", Target: "daemon", Status: "in_progress", ShutdownRequestID: reqID, DaemonInstanceID: "inst-A", DaemonInstancePID: pid, UnresolvedFlushFailure: true},
				},
			})
		}
		r1 := "0123456789abcdef0123456789abcdef"

		// (c) pid=0
		env0, _ := uninstallTestEnv(t)
		mkJournal(env0, 0, r1)
		fc0 := &fakeDaemonCtrl{
			inspectFn: func(reqID, instID string) (port.DaemonShutdownReceipt, bool, error) {
				return port.DaemonShutdownReceipt{OK: true, RequestID: reqID, InstanceID: instID, PID: 123}, true, nil
			},
		}
		r0 := cli.NewRunner(cli.Deps{Uninstall: app.NewUninstallService("1.0.0", settings.NewJSONSettingsStore(settings.WithEnv(env0)), fc0, paths.NewUninstallCleaner(env0), paths.NewBinaryManager())})
		if c, o, _ := uRunCLI(r0, env0, "uninstall", "--apply", "--resume", "--json"); c != 1 || !strings.Contains(o, "daemon_flush_unverified") {
			t.Fatalf("pid=0 must fail closed: c=%d o=%s", c, o)
		}

		// (d) !hasAnyPurge still invokes Shutdown for potential replacement daemon B.
		envD, _ := uninstallTestEnv(t)
		mkJournal(envD, 4242, r1)
		fcD := &fakeDaemonCtrl{
			inspectFn: func(reqID, instID string) (port.DaemonShutdownReceipt, bool, error) {
				return port.DaemonShutdownReceipt{OK: true, RequestID: reqID, InstanceID: instID, PID: 4242}, true, nil
			},
			isPIDDeadFn: func(int) bool { return true },
		}
		rD := cli.NewRunner(cli.Deps{Uninstall: app.NewUninstallService("1.0.0", settings.NewJSONSettingsStore(settings.WithEnv(envD)), fcD, paths.NewUninstallCleaner(envD), paths.NewBinaryManager())})
		if c, o, _ := uRunCLI(rD, envD, "uninstall", "--apply", "--resume", "--json"); c != 0 {
			t.Fatalf("resume !hasAnyPurge: c=%d o=%s", c, o)
		}
		if fcD.shutdownCall == 0 {
			t.Fatalf("expected Shutdown called to stop any replacement daemon B even without --purge")
		}

		// (e) Live same-instance retry uses a NEW requestId.
		envE, _ := uninstallTestEnv(t)
		mkJournal(envE, 4242, r1)
		var seenReqID string
		alive := true
		fcE := &fakeDaemonCtrl{
			isPIDDeadFn: func(int) bool { return !alive },
			shutdownFn: func(_ context.Context, reqID string, onBefore func(port.DaemonTargetInfo) error) (port.DaemonShutdownResult, error) {
				if err := onBefore(port.DaemonTargetInfo{Running: true, PID: 4242, InstanceID: "inst-A"}); err != nil {
					return port.DaemonShutdownResult{Action: "failed"}, err
				}
				seenReqID = reqID
				alive = false
				return port.DaemonShutdownResult{Action: "shutdown", RequestID: reqID}, nil
			},
			inspectFn: func(reqID, instID string) (port.DaemonShutdownReceipt, bool, error) {
				if !alive && reqID == seenReqID {
					return port.DaemonShutdownReceipt{OK: true, RequestID: reqID, InstanceID: instID, PID: 4242}, true, nil
				}
				return port.DaemonShutdownReceipt{}, false, nil
			},
		}
		rE := cli.NewRunner(cli.Deps{Uninstall: app.NewUninstallService("1.0.0", settings.NewJSONSettingsStore(settings.WithEnv(envE)), fcE, paths.NewUninstallCleaner(envE), paths.NewBinaryManager())})
		if c, o, _ := uRunCLI(rE, envE, "uninstall", "--apply", "--resume", "--json"); c != 0 {
			t.Fatalf("live retry: c=%d o=%s", c, o)
		}
		if seenReqID == "" || seenReqID == r1 {
			t.Fatalf("expected retry to rotate requestId away from %s, got %s", r1, seenReqID)
		}
	})

	// (f) Symlink CacheDir fails pre-check (exit 2) before Phase A modifies Claude settings.
	t.Run("symlink_cache_dir_blocked_before_phase_a", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX symlink test")
		}
		env, root := uninstallTestEnv(t)
		stableBin := uInstallManagedBinary(t, env, "bin-v1")
		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		_, _ = store.Wire("claude", stableBin, false)
		realCache := filepath.Join(root, "real-cache")
		_ = os.MkdirAll(realCache, 0o700)
		cacheDir := paths.CacheDir(env)
		_ = os.MkdirAll(filepath.Dir(cacheDir), 0o700)
		_ = os.Symlink(realCache, cacheDir)

		r := cli.NewDefaultRunner(env)
		if c, o, _ := uRunCLI(r, env, "uninstall", "--apply", "--hosts", "claude", "--purge-cache", "--confirm-purge", "--json"); c != 2 {
			t.Fatalf("expected exit 2 on symlink CacheDir pre-check, got c=%d o=%s", c, o)
		}
		raw, _ := os.ReadFile(filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json"))
		if !strings.Contains(string(raw), "agent-hud") {
			t.Fatalf("Phase A unwired claude despite symlink CacheDir pre-check failure")
		}
		var _ = json.Unmarshal
		var _ = fmt.Sprintf
	})
}
