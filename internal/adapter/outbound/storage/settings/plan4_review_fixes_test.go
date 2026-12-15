package settings_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestPlan4ReviewSymlinkBackupAndWireStateRefusedNotFollowed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink test")
	}
	env, tmp := isolatedSettingsEnv(t)
	dataDir := paths.DataDir(env)
	victimPi := filepath.Join(tmp, "victim-pi.txt")
	victimClaudeBk := filepath.Join(tmp, "victim-claude-bk.txt")
	victimWS := filepath.Join(tmp, "victim-ws.txt")
	for _, v := range []string{victimPi, victimClaudeBk, victimWS} {
		if err := os.WriteFile(v, []byte("keep-me"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	bkDir := filepath.Join(dataDir, "backups")
	wsDir := filepath.Join(dataDir, "wire-state")
	_ = os.MkdirAll(bkDir, 0o700)
	_ = os.MkdirAll(wsDir, 0o700)
	if err := os.Symlink(victimPi, filepath.Join(bkDir, "pi-wire.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victimClaudeBk, filepath.Join(bkDir, "claude-statusline.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victimWS, filepath.Join(wsDir, "claude.json")); err != nil {
		t.Fatal(err)
	}

	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	lease, err := paths.AcquireDataExclusiveLease(env)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()

	// FinalizeHostUninstall must refuse symlink pi-wire.json and leave victimPi untouched.
	if err := store.FinalizeHostUninstall("pi", lease); err == nil {
		t.Fatalf("expected FinalizeHostUninstall to refuse symlink pi-wire.json")
	}
	if _, err := os.Stat(victimPi); err != nil {
		t.Fatalf("FinalizeHostUninstall deleted symlink target %s: %v", victimPi, err)
	}

	// UnwireForUninstall on missing claude settings must refuse symlink wire-state/claude.json and leave victimWS untouched.
	if _, err := store.UnwireForUninstall("claude", port.HostUninstallOptions{DataLease: lease}); err == nil {
		t.Fatalf("expected UnwireForUninstall to refuse symlink wire-state/claude.json")
	}
	if _, err := os.Stat(victimWS); err != nil {
		t.Fatalf("UnwireForUninstall deleted symlink target %s: %v", victimWS, err)
	}
}

func TestPlan4ReviewCodexArrayAndDottedKeyProviderRoundTrip(t *testing.T) {
	cases := []struct {
		name  string
		input string
		check func(t *testing.T, doc map[string]any)
	}{
		{
			name:  "array_unknown_provider",
			input: "[tui]\nstatus_line_provider = [\"foo\", \"bar\"]\n",
			check: func(t *testing.T, doc map[string]any) {
				tui := doc["tui"].(map[string]any)
				arr, ok := tui["status_line_provider"].([]any)
				if !ok || len(arr) != 2 || arr[0] != "foo" || arr[1] != "bar" {
					t.Fatalf("restored array mismatch: %#v", tui["status_line_provider"])
				}
			},
		},
		{
			name:  "dotted_key_provider",
			input: "tui.status_line_provider.server = \"ext\"\ntui.status_line_provider.tool = \"sl\"\n",
			check: func(t *testing.T, doc map[string]any) {
				tui := doc["tui"].(map[string]any)
				prov, ok := tui["status_line_provider"].(map[string]any)
				if !ok || prov["server"] != "ext" || prov["tool"] != "sl" {
					t.Fatalf("restored dotted key mismatch: %#v", tui["status_line_provider"])
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			env, tmp := isolatedSettingsEnv(t)
			cfgPath := filepath.Join(env["CODEX_HOME"], "config.toml")
			_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
			if err := os.WriteFile(cfgPath, []byte(tc.input), 0o600); err != nil {
				t.Fatal(err)
			}
			bin := filepath.Join(tmp, "agent-hud")
			store := settings.NewJSONSettingsStore(settings.WithEnv(env))
			if _, err := store.Wire("codex", bin, true); err != nil {
				t.Fatalf("wire --replace failed: %v", err)
			}
			if _, err := store.Unwire("codex"); err != nil {
				t.Fatalf("unwire failed: %v", err)
			}
			raw, err := os.ReadFile(cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			var doc map[string]any
			if _, err := toml.Decode(string(raw), &doc); err != nil {
				t.Fatalf("restored TOML invalid: %v\n%s", err, raw)
			}
			tc.check(t, doc)
		})
	}
}

func TestPlan4ReviewNoSkillWireStateWriteErrorReported(t *testing.T) {
	env, tmp := isolatedSettingsEnv(t)
	bin := filepath.Join(tmp, "agent-hud")
	wsWrites := 0
	store := settings.NewJSONSettingsStore(
		settings.WithEnv(env),
		settings.WithWriteAtomicHook(func(target string, _ []byte) error {
			if strings.Contains(target, "wire-state") {
				wsWrites++
				if wsWrites >= 2 {
					return errors.New("injected wire-state failure")
				}
			}
			return nil
		}),
	)
	res, err := store.WireWithOptions("claude", bin, port.WireOptions{SkipSkill: true})
	if err != nil {
		t.Fatalf("expected non-fatal skill wire-state error, got err=%v", err)
	}
	if res.SkillStatus != "error" || !strings.Contains(res.SkillError, "wire-state") {
		t.Fatalf("expected SkillStatus=error when --no-skill wire-state write fails, got %+v", res)
	}
}

func TestPlan4ReviewUnwireForUninstallDoesNotCreateMissingHostDirs(t *testing.T) {
	env, tmp := isolatedSettingsEnv(t)
	store := settings.NewJSONSettingsStore(settings.WithEnv(env))
	lease, err := paths.AcquireDataExclusiveLease(env)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()

	// Seed an orphan wire-state/claude.json with no claude dir: it must still be removed without creating claude/.
	wsDir := filepath.Join(paths.DataDir(env), "wire-state")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	orphanWS := filepath.Join(wsDir, "claude.json")
	if err := os.WriteFile(orphanWS, []byte(`{"host":"claude"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, h := range []string{"claude", "agy", "codex", "pi"} {
		res, uErr := store.UnwireForUninstall(h, port.HostUninstallOptions{DataLease: lease})
		if uErr != nil {
			t.Fatalf("UnwireForUninstall(%s) unexpected err: %v", h, uErr)
		}
		if h != "claude" && res.Status != "skipped" {
			t.Fatalf("UnwireForUninstall(%s) status = %q, want skipped", h, res.Status)
		}
	}
	if _, err := os.Lstat(orphanWS); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected orphan wire-state/claude.json to be removed, err=%v", err)
	}
	for _, dir := range []string{
		env["CLAUDE_CONFIG_DIR"],
		env["ANTIGRAVITY_CLI_CONFIG_DIR"],
		filepath.Dir(env["ANTIGRAVITY_HOOKS_PATH"]),
		env["ANTIGRAVITY_SKILLS_DIR"],
		env["CODEX_HOME"],
		env["PI_CODING_AGENT_DIR"],
	} {
		if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("UnwireForUninstall created missing host dir %s (err=%v)", dir, err)
		}
	}

	// Non-ENOENT parent stat error (e.g. untraversable grandparent on POSIX) must fail closed.
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		lockedParent := filepath.Join(tmp, "no-traverse")
		if err := os.MkdirAll(lockedParent, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockedParent, 0o000); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Chmod(lockedParent, 0o700) }()

		env2, _ := isolatedSettingsEnv(t)
		env2["CLAUDE_CONFIG_DIR"] = filepath.Join(lockedParent, "claude")
		lease2, err := paths.AcquireDataExclusiveLease(env2)
		if err != nil {
			t.Fatal(err)
		}
		defer lease2.Release()
		store2 := settings.NewJSONSettingsStore(settings.WithEnv(env2))
		if _, err := store2.UnwireForUninstall("claude", port.HostUninstallOptions{DataLease: lease2}); err == nil {
			t.Fatalf("expected UnwireForUninstall to fail closed when parent stat hits EACCES")
		}
	}
}
