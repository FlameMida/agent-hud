package settings_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	agenthud "github.com/FlameMida/agent-hud"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestConcurrentCrossTargetFirstWireRollbackAndLockOrderSafety(t *testing.T) {
	// 1. Concurrent cross-target first wire (Pi embedded package + rollback on failure):
	//    one succeeds with attributed pi-wire.json, the other fails closed without clobbering or deleting winner's backup.
	t.Run("pi_concurrent_cross_target_wire_and_rollback", func(t *testing.T) {
		root := t.TempDir()
		dataHome := filepath.Join(root, "data")
		piA := filepath.Join(root, "pi-a")
		piB := filepath.Join(root, "pi-b")
		_ = os.MkdirAll(piA, 0o700)
		_ = os.MkdirAll(piB, 0o700)
		_ = os.WriteFile(filepath.Join(piA, "settings.json"), []byte(`{"packages":[]}`), 0o600)
		_ = os.WriteFile(filepath.Join(piB, "settings.json"), []byte(`{"packages":[]}`), 0o600)

		envA := map[string]string{"HOME": root, "XDG_DATA_HOME": dataHome, "PI_CODING_AGENT_DIR": piA}
		envB := map[string]string{"HOME": root, "XDG_DATA_HOME": dataHome, "PI_CODING_AGENT_DIR": piB}
		bin := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")

		storeA := settings.NewJSONSettingsStore(
			settings.WithEnv(envA),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		storeB := settings.NewJSONSettingsStore(
			settings.WithEnv(envB),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
			settings.WithWriteAtomicHook(func(target string, _ []byte) error {
				if strings.HasSuffix(filepath.ToSlash(target), "/pi-b/settings.json") {
					return errors.New("injected pi-b settings write failure")
				}
				return nil
			}),
		)

		var wg sync.WaitGroup
		var errA, errB error
		start := make(chan struct{})
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, errA = storeA.Wire("pi", bin, false)
		}()
		go func() {
			defer wg.Done()
			<-start
			_, errB = storeB.Wire("pi", bin, false)
		}()
		close(start)
		wg.Wait()

		// B MUST fail (either injected write error or cross-target mismatch); A MUST succeed AND pi-wire.json MUST remain intact and bound to A!
		if errB == nil {
			t.Fatalf("expected pi-b wire to fail")
		}
		if errA != nil {
			t.Fatalf("expected pi-a wire to succeed cleanly without backup clobber/rollback loss, got %v", errA)
		}
		bkPath := filepath.Join(dataHome, "agent-hud", "backups", "pi-wire.json")
		rawBk, rErr := os.ReadFile(bkPath)
		if rErr != nil {
			t.Fatalf("pi-wire.json missing after concurrent pi-b rollback: %v", rErr)
		}
		var rec struct {
			SettingsPath string `json:"settingsPath"`
		}
		if uErr := json.Unmarshal(rawBk, &rec); uErr != nil || rec.SettingsPath == "" {
			t.Fatalf("pi-wire.json missing settingsPath attribution: %s (err=%v)", string(rawBk), uErr)
		}
		canonA, _ := paths.ResolveCanonicalTarget(filepath.Join(piA, "settings.json"))
		canonRec, _ := paths.ResolveCanonicalTarget(rec.SettingsPath)
		if canonRec != canonA {
			t.Fatalf("pi-wire.json settingsPath = %q, want %q", canonRec, canonA)
		}
	})

	// 2. Concurrent cross-target Codex first wire: winner publishes attributed backup, loser fails closed preserving winner's backup.
	t.Run("codex_concurrent_cross_target_first_wire", func(t *testing.T) {
		root := t.TempDir()
		dataHome := filepath.Join(root, "data")
		codexA := filepath.Join(root, "codex-a")
		codexB := filepath.Join(root, "codex-b")
		_ = os.MkdirAll(codexA, 0o700)
		_ = os.MkdirAll(codexB, 0o700)
		_ = os.WriteFile(filepath.Join(codexA, "config.toml"), []byte("[tui]\nstatus_line_provider = \"default\"\n"), 0o600)
		_ = os.WriteFile(filepath.Join(codexB, "config.toml"), []byte("[tui]\nstatus_line_provider = \"default\"\n"), 0o600)

		bin := filepath.Join(dataHome, "agent-hud", "bin", "agent-hud")
		storeA := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{"HOME": root, "XDG_DATA_HOME": dataHome, "CODEX_HOME": codexA}))
		storeB := settings.NewJSONSettingsStore(settings.WithEnv(map[string]string{"HOME": root, "XDG_DATA_HOME": dataHome, "CODEX_HOME": codexB}))

		var wg sync.WaitGroup
		var errA, errB error
		start := make(chan struct{})
		wg.Add(2)
		go func() { defer wg.Done(); <-start; _, errA = storeA.Wire("codex", bin, false) }()
		go func() { defer wg.Done(); <-start; _, errB = storeB.Wire("codex", bin, false) }()
		close(start)
		wg.Wait()

		if (errA == nil) == (errB == nil) {
			t.Fatalf("expected exactly one cross-target Codex wire to win and one to fail closed: errA=%v errB=%v", errA, errB)
		}
		bkPath := filepath.Join(dataHome, "agent-hud", "backups", "codex-statusline.json")
		rawBk, rErr := os.ReadFile(bkPath)
		if rErr != nil {
			t.Fatalf("codex backup missing: %v", rErr)
		}
		var rec struct {
			SettingsPath string `json:"settingsPath"`
		}
		if uErr := json.Unmarshal(rawBk, &rec); uErr != nil || rec.SettingsPath == "" {
			t.Fatalf("codex backup missing settingsPath: %s", string(rawBk))
		}
		wantWinner := filepath.Join(codexA, "config.toml")
		if errB == nil {
			wantWinner = filepath.Join(codexB, "config.toml")
		}
		canonWin, _ := paths.ResolveCanonicalTarget(wantWinner)
		canonRec, _ := paths.ResolveCanonicalTarget(rec.SettingsPath)
		if canonRec != canonWin {
			t.Fatalf("codex backup settingsPath=%q, want winner %q", canonRec, canonWin)
		}
	})

	// 3. Interleaved wire / unwire / EnsureManagedSkillOnly concurrency across Claude/Agy/Codex without lock-order cycles.
	t.Run("interleaved_wire_unwire_and_skill_no_deadlock", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		bin := filepath.Join(paths.DataDir(env), "bin", "agent-hud")
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		for _, h := range []string{"claude", "agy", "codex"} {
			if _, err := store.Wire(h, bin, false); err != nil {
				t.Fatalf("initial Wire(%s): %v", h, err)
			}
		}
		var wg sync.WaitGroup
		for _, h := range []string{"claude", "agy", "codex"} {
			host := h
			wg.Add(3)
			go func() {
				defer wg.Done()
				for i := 0; i < 4; i++ {
					_, _ = store.Wire(host, bin, false)
				}
			}()
			go func() {
				defer wg.Done()
				for i := 0; i < 4; i++ {
					_, _ = store.Unwire(host)
				}
			}()
			go func() {
				defer wg.Done()
				for i := 0; i < 4; i++ {
					_, _ = store.EnsureManagedSkillOnly(host)
				}
			}()
		}
		wg.Wait()
	})

	// 4. Ordinary unwire when BOTH backup and wire-state are absent:
	//    MUST still remove owned statusLine and Claude hooks AND MUST NOT create empty <DataDir>/wire-state/!
	t.Run("unwire_without_backup_or_wire_state_removes_owned_entries_without_creating_wire_state_dir", func(t *testing.T) {
		env, _ := isolatedSettingsEnv(t)
		claudeSettings := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
		_ = os.MkdirAll(filepath.Dir(claudeSettings), 0o700)
		raw := `{
  "statusLine": {"type": "command", "command": "/usr/local/bin/agent-hud render --host claude"},
  "hooks": {
    "Stop": [{"matcher": "", "hooks": [{"type": "command", "command": "/usr/local/bin/agent-hud hook --host claude --event stop", "timeout": 2}]}]
  }
}`
		_ = os.WriteFile(claudeSettings, []byte(raw), 0o600)

		store := settings.NewJSONSettingsStore(settings.WithEnv(env))
		if _, err := store.Unwire("claude"); err != nil {
			t.Fatalf("Unwire(claude) failed: %v", err)
		}
		after, _ := os.ReadFile(claudeSettings)
		if strings.Contains(string(after), "agent-hud") {
			t.Fatalf("expected owned statusLine and Claude hooks removed, got: %s", string(after))
		}
		wsDir := filepath.Join(paths.DataDir(env), "wire-state")
		if _, err := os.Lstat(wsDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("ordinary unwire with no backup and no wire-state must NOT create %s (err=%v)", wsDir, err)
		}
	})
}

func TestCrossTargetUnwireHooksSkillAndFinalizeRejectMismatchAndPreserveBackup(t *testing.T) {
	// 1. Wire directory A (creating backups & wire-state bound to A), then switch to directory B and verify:
	//    unwire, UnwireForUninstall, FinalizeHostUninstall, EnsureHooksOnly, EnsureManagedSkillOnly, EnsureManagedSkillForUpdate
	//    all fail closed preserving A's backup & wire-state and never mutating B!
	t.Run("cross_target_switch_A_to_B_blocks_all_consumers", func(t *testing.T) {
		root := t.TempDir()
		dataHome := filepath.Join(root, "data")
		binDir := filepath.Join(dataHome, "agent-hud", "bin")
		binName := filepath.Base(paths.StableBinaryPath(map[string]string{"HOME": root, "XDG_DATA_HOME": dataHome}))
		binPath := filepath.Join(binDir, binName)
		_ = os.MkdirAll(binDir, 0o700)
		_ = os.WriteFile(binPath, []byte("bin-v2"), 0o755)
		binSum := sha256.Sum256([]byte("bin-v2"))
		binSHAStr := hex.EncodeToString(binSum[:])
		binMeta, _ := json.Marshal(paths.ManagedBinaryMetadata{
			SchemaVersion:   1,
			BinaryName:      binName,
			SHA256:          binSHAStr,
			InstalledAtUnix: 1700000000,
			PublishGenID:    "1111222233334444",
		})
		_ = os.WriteFile(filepath.Join(binDir, ".agent-hud-managed.json"), binMeta, 0o600)

		makeHostDirs := func(tag string) map[string]string {
			base := filepath.Join(root, tag)
			return map[string]string{
				"HOME":                       root,
				"XDG_DATA_HOME":              dataHome,
				"CLAUDE_CONFIG_DIR":          filepath.Join(base, "claude"),
				"ANTIGRAVITY_CLI_CONFIG_DIR": filepath.Join(base, "agy-cli"),
				"ANTIGRAVITY_HOOKS_PATH":     filepath.Join(base, "agy-cfg", "hooks.json"),
				"ANTIGRAVITY_SKILLS_DIR":     filepath.Join(base, "agy-cfg", "skills"),
				"CODEX_HOME":                 filepath.Join(base, "codex"),
				"PI_CODING_AGENT_DIR":        filepath.Join(base, "pi"),
			}
		}

		envA := makeHostDirs("dirA")
		envB := makeHostDirs("dirB")

		// Seed foreign owners in A so all 4 backup files are created with SettingsPath/TargetPath bound to A.
		_ = os.MkdirAll(envA["CLAUDE_CONFIG_DIR"], 0o700)
		_ = os.WriteFile(filepath.Join(envA["CLAUDE_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"type":"command","command":"other-claude"}}`), 0o600)
		_ = os.MkdirAll(envA["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
		_ = os.WriteFile(filepath.Join(envA["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json"), []byte(`{"statusLine":{"type":"command","command":"other-agy"}}`), 0o600)
		_ = os.MkdirAll(filepath.Dir(envA["ANTIGRAVITY_HOOKS_PATH"]), 0o700)
		_ = os.WriteFile(envA["ANTIGRAVITY_HOOKS_PATH"], []byte(`{"agent-hud":{"Stop":[{"type":"command","command":"other-hook"}]}}`), 0o600)
		_ = os.MkdirAll(envA["CODEX_HOME"], 0o700)
		_ = os.WriteFile(filepath.Join(envA["CODEX_HOME"], "config.toml"), []byte("[tui]\nstatus_line_provider = \"other-codex\"\n"), 0o600)
		_ = os.MkdirAll(envA["PI_CODING_AGENT_DIR"], 0o700)
		_ = os.WriteFile(filepath.Join(envA["PI_CODING_AGENT_DIR"], "settings.json"), []byte(`{"packages":[]}`), 0o600)

		storeA := settings.NewJSONSettingsStore(
			settings.WithEnv(envA),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		for _, h := range []string{"claude", "agy", "codex", "pi"} {
			if _, err := storeA.Wire(h, binPath, true); err != nil {
				t.Fatalf("Wire A (%s): %v", h, err)
			}
		}

		// Seed owned configs in B (simulating user switched config dir to B).
		_ = os.MkdirAll(envB["CLAUDE_CONFIG_DIR"], 0o700)
		claudeB := filepath.Join(envB["CLAUDE_CONFIG_DIR"], "settings.json")
		claudeBOrig := `{"statusLine":{"type":"command","command":"` + binPath + ` render --host claude"}}`
		_ = os.WriteFile(claudeB, []byte(claudeBOrig), 0o600)

		_ = os.MkdirAll(envB["ANTIGRAVITY_CLI_CONFIG_DIR"], 0o700)
		agyB := filepath.Join(envB["ANTIGRAVITY_CLI_CONFIG_DIR"], "settings.json")
		_ = os.WriteFile(agyB, []byte(`{"statusLine":{"type":"command","command":"`+binPath+` render --host agy"}}`), 0o600)

		_ = os.MkdirAll(envB["CODEX_HOME"], 0o700)
		codexB := filepath.Join(envB["CODEX_HOME"], "config.toml")
		codexBOrig := "[features]\ntui_extensions_statusline = true\n[tui]\nstatus_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n[mcp_servers.agent-hud]\ncommand = \"" + binPath + "\"\nargs = [\"mcp\"]\n"
		_ = os.WriteFile(codexB, []byte(codexBOrig), 0o600)

		_ = os.MkdirAll(envB["PI_CODING_AGENT_DIR"], 0o700)
		piB := filepath.Join(envB["PI_CODING_AGENT_DIR"], "settings.json")
		piBOrig := `{"packages":["npm:agent-hud"]}`
		_ = os.WriteFile(piB, []byte(piBOrig), 0o600)

		storeB := settings.NewJSONSettingsStore(
			settings.WithEnv(envB),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)

		// Snapshot all 4 backups from A to verify none are deleted or altered.
		bkDir := filepath.Join(dataHome, "agent-hud", "backups")
		bkFiles := []string{
			filepath.Join(bkDir, "claude-statusline.json"),
			filepath.Join(bkDir, "agy-statusline.json"),
			filepath.Join(bkDir, "agy-hooks.json"),
			filepath.Join(bkDir, "codex-statusline.json"),
			filepath.Join(bkDir, "pi-wire.json"),
		}
		bkBefore := map[string]string{}
		for _, p := range bkFiles {
			b, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("missing A backup %s: %v", p, err)
			}
			bkBefore[p] = string(b)
		}

		// (a) Ordinary unwire in B MUST fail closed for all 4 hosts.
		for _, h := range []string{"claude", "agy", "codex", "pi"} {
			if _, err := storeB.Unwire(h); err == nil {
				t.Fatalf("Unwire(%s) in dir B MUST fail closed when dir A backup exists", h)
			}
		}

		// (b) EnsureHooksOnly in B MUST fail closed for claude and agy.
		for _, h := range []string{"claude", "agy"} {
			if err := storeB.EnsureHooksOnly(h, binPath); err == nil {
				t.Fatalf("EnsureHooksOnly(%s) in dir B MUST fail closed on wire-state/backup target mismatch", h)
			}
		}

		// (c) EnsureManagedSkillOnly in B MUST fail closed on wire-state target mismatch.
		for _, h := range []string{"claude", "agy", "codex"} {
			if _, err := storeB.EnsureManagedSkillOnly(h); err == nil {
				t.Fatalf("EnsureManagedSkillOnly(%s) in dir B MUST fail closed on wire-state target mismatch", h)
			}
		}

		// (d) EnsureManagedSkillForUpdate in B MUST fail closed when wire-state belongs to dir A!
		exp := port.ExpectedBinaryIdentity{Version: "2.2.0", SHA256: binSHAStr}
		for _, h := range []string{"claude", "agy", "codex"} {
			act, err := storeB.EnsureManagedSkillForUpdate(h, exp)
			if err == nil || act.Status != "failed" {
				t.Fatalf("EnsureManagedSkillForUpdate(%s) in dir B MUST fail closed on dir A wire-state mismatch: act=%+v err=%v", h, act, err)
			}
		}

		// (e) UnwireForUninstall & FinalizeHostUninstall in B MUST fail closed and preserve A's backups!
		lease, lErr := paths.AcquireDataExclusiveLease(envB)
		if lErr != nil {
			t.Fatal(lErr)
		}
		defer lease.Release()
		for _, h := range []string{"claude", "agy", "codex", "pi"} {
			if _, err := storeB.UnwireForUninstall(h, port.HostUninstallOptions{DataLease: lease, DeferBackupRemoval: true}); err == nil {
				t.Fatalf("UnwireForUninstall(%s) in dir B MUST fail closed when dir A backup exists", h)
			}
		}
		if err := storeB.FinalizeHostUninstall("pi", lease); err == nil {
			t.Fatalf("FinalizeHostUninstall(pi) in dir B MUST fail closed when pi-wire.json belongs to dir A")
		}

		// Verify all A backups and B configs stayed completely untouched!
		for _, p := range bkFiles {
			got, err := os.ReadFile(p)
			if err != nil || string(got) != bkBefore[p] {
				t.Fatalf("dir A backup %s was altered or deleted: err=%v", p, err)
			}
		}
		if got, _ := os.ReadFile(claudeB); string(got) != claudeBOrig {
			t.Fatalf("claude B settings modified on cross-target rejection: %s", string(got))
		}
		if got, _ := os.ReadFile(codexB); string(got) != codexBOrig {
			t.Fatalf("codex B config modified on cross-target rejection: %s", string(got))
		}
		if got, _ := os.ReadFile(piB); string(got) != piBOrig {
			t.Fatalf("pi B settings modified on cross-target rejection: %s", string(got))
		}
	})

	// 2. Corrupt backup and legacy unattributed backup fail closed without losing backup;
	//    oversized > 4 MiB package.json error propagates across Pi wire/unwire/inspect chains;
	//    oversized > 4 MiB settings write is rejected pre-write.
	t.Run("corrupt_legacy_backup_and_4MiB_bounds", func(t *testing.T) {
		env, root := isolatedSettingsEnv(t)
		store := settings.NewJSONSettingsStore(
			settings.WithEnv(env),
			settings.WithEmbeddedPiPackage(agenthud.PiPackageFS, "2.2.0"),
		)
		binPath := filepath.Join(paths.DataDir(env), "bin", "agent-hud")

		// Corrupt Codex backup must NOT be silently folded to "no backup".
		codexCfg := filepath.Join(env["CODEX_HOME"], "config.toml")
		_ = os.MkdirAll(filepath.Dir(codexCfg), 0o700)
		_ = os.WriteFile(codexCfg, []byte("[tui]\nstatus_line_provider = \"default\"\n"), 0o600)
		codexBk := filepath.Join(paths.DataDir(env), "backups", "codex-statusline.json")
		_ = os.MkdirAll(filepath.Dir(codexBk), 0o700)
		_ = os.WriteFile(codexBk, []byte("{corrupt-backup-json"), 0o600)
		if _, err := store.Wire("codex", binPath, false); err == nil {
			t.Fatalf("Wire(codex) MUST reject corrupt codex-statusline.json instead of folding to no backup")
		}
		if _, err := store.Unwire("codex"); err == nil {
			t.Fatalf("Unwire(codex) MUST reject corrupt codex-statusline.json instead of folding to no backup")
		}
		if got, _ := os.ReadFile(codexBk); string(got) != "{corrupt-backup-json" {
			t.Fatalf("corrupt codex backup was overwritten: %q", string(got))
		}

		// Oversized > 4 MiB package.json inside user's Pi package propagates error on Wire (no silent replacement).
		oversizedPkgDir := filepath.Join(root, "huge-user-pi-pkg")
		_ = os.MkdirAll(oversizedPkgDir, 0o700)
		_ = os.WriteFile(filepath.Join(oversizedPkgDir, "package.json"), []byte(`{"name":"agent-hud"}`+strings.Repeat(" ", int(paths.MaxConfigFileBytes))), 0o600)
		piSettings := filepath.Join(env["PI_CODING_AGENT_DIR"], "settings.json")
		_ = os.MkdirAll(filepath.Dir(piSettings), 0o700)
		_ = os.WriteFile(piSettings, []byte(`{"packages":[`+strconvQuote(oversizedPkgDir)+`]}`), 0o600)
		if _, err := store.Wire("pi", binPath, false); !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("Wire(pi) with >4MiB user package.json err = %v, want ErrFileTooLarge", err)
		}

		// Oversized > 4 MiB settings.json rejected on Wire without truncation.
		claudeSettings := filepath.Join(env["CLAUDE_CONFIG_DIR"], "settings.json")
		_ = os.MkdirAll(filepath.Dir(claudeSettings), 0o700)
		_ = os.WriteFile(claudeSettings, []byte(`{"theme":"ok"}`+strings.Repeat(" ", int(paths.MaxConfigFileBytes))), 0o600)
		if _, err := store.Wire("claude", binPath, false); !errors.Is(err, paths.ErrFileTooLarge) {
			t.Fatalf("Wire(claude) with >4MiB settings.json err = %v, want ErrFileTooLarge", err)
		}

		// Pre-write > 4 MiB guard: settings just below 4 MiB that exceeds 4 MiB after adding statusLine/hooks -> rejected cleanly without writing backup or modifying file.
		if runtime.GOOS != "windows" {
			bigPad := strings.Repeat("X", int(paths.MaxConfigFileBytes)-40)
			nearLimit := `{"big":"` + bigPad + `"}`
			_ = os.WriteFile(claudeSettings, []byte(nearLimit), 0o600)
			if _, err := store.Wire("claude", binPath, false); !errors.Is(err, paths.ErrFileTooLarge) {
				t.Fatalf("Wire(claude) pushing settings over 4 MiB err = %v, want ErrFileTooLarge", err)
			}
			if got, _ := os.ReadFile(claudeSettings); string(got) != nearLimit {
				t.Fatalf("near-limit claude settings.json was mutated despite write-side 4 MiB guard")
			}
		}
	})
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
