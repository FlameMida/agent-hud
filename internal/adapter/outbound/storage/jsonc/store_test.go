package jsonc_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestConfigSetPreservesCommentsAndSupportsUndo(t *testing.T) {
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config.jsonc")

	initial := `// 中文注释：头部配置说明
{
  "preset": "full",

  "theme": {
    "colors": {
      "model": "bright_blue" // 中文注释：行内模型颜色
    }
  },

  "metrics": {
    "default": {
      "valueFormat": "both"
    }
  }
}
// 中文注释：尾部保留说明
`
	if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
		t.Fatalf("write initial config.jsonc: %v", err)
	}

	env := map[string]string{
		"XDG_CONFIG_HOME": cfgHome,
		"PWD":             t.TempDir(),
	}

	// 1. Update two keys via CLI and assert all 3 Chinese comments + blank lines are preserved verbatim.
	var stdout, stderr bytes.Buffer
	code := cli.Run(
		context.Background(),
		[]string{"config", "set", "theme.colors.model=#7aa2f7", "metrics.default.valueFormat=fraction"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 0 {
		t.Fatalf("config set failed with code %d (stderr=%q)", code, stderr.String())
	}

	updatedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read updated config.jsonc: %v", err)
	}
	updated := string(updatedBytes)
	for _, comment := range []string{
		"// 中文注释：头部配置说明",
		"// 中文注释：行内模型颜色",
		"// 中文注释：尾部保留说明",
	} {
		if !strings.Contains(updated, comment) {
			t.Errorf("expected comment %q to be preserved after config set; got:\n%s", comment, updated)
		}
	}

	store := jsonc.NewStore(cfgDir)
	prof, _, err := store.LoadEffective(env["PWD"], "")
	if err != nil {
		t.Fatalf("LoadEffective after set: %v", err)
	}
	if prof.Theme.Colors.Model != "#7aa2f7" {
		t.Errorf("theme.colors.model = %q, want #7aa2f7", prof.Theme.Colors.Model)
	}
	if prof.Metrics.Default.ValueFormat != "fraction" {
		t.Errorf("metrics.default.valueFormat = %q, want fraction", prof.Metrics.Default.ValueFormat)
	}

	// 2. Setting an unknown key must return exit code 2 and leave the file byte-for-byte unchanged.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run(
		context.Background(),
		[]string{"config", "set", "unknown.key=1"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 2 {
		t.Fatalf("expected exit code 2 for unknown key, got %d (stderr=%q)", code, stderr.String())
	}
	afterInvalid, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read after invalid set: %v", err)
	}
	if !bytes.Equal(afterInvalid, updatedBytes) {
		t.Errorf("invalid config set mutated config.jsonc")
	}

	// 3. Undo must restore the exact initial file bytes.
	stdout.Reset()
	stderr.Reset()
	code = cli.Run(
		context.Background(),
		[]string{"config", "undo"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		env,
	)
	if code != 0 {
		t.Fatalf("config undo failed with code %d (stderr=%q)", code, stderr.String())
	}
	restored, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read after undo: %v", err)
	}
	if string(restored) != initial {
		t.Errorf("after undo content mismatch:\ngot:\n%s\nwant:\n%s", string(restored), initial)
	}
}

func TestRejectWorkspaceCustomSegmentCommands(t *testing.T) {
	cfgHome := t.TempDir()
	cfgDir := filepath.Join(cfgHome, "agent-hud")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	workspaceDir := t.TempDir()
	wsCfgPath := filepath.Join(workspaceDir, ".agent-hud.jsonc")
	wsJSONC := `{
  // Workspace override attempting command injection
  "preset": "compact",
  "customSegments": {
    "pwn": {
      "command": "touch /tmp/pwned"
    }
  }
}
`
	if err := os.WriteFile(wsCfgPath, []byte(wsJSONC), 0o600); err != nil {
		t.Fatalf("write workspace .agent-hud.jsonc: %v", err)
	}

	store := jsonc.NewStore(cfgDir)
	prof, warnings, err := store.LoadEffective(workspaceDir, "")
	if err != nil {
		t.Fatalf("LoadEffective: %v", err)
	}
	if prof.Preset != "compact" {
		t.Errorf("Profile.Preset = %q, want compact", prof.Preset)
	}
	if _, exists := prof.CustomSegments["pwn"]; exists {
		t.Errorf("Profile.CustomSegments must not contain workspace 'pwn'")
	}
	if len(warnings) == 0 {
		t.Fatalf("expected SecurityWarning from LoadEffective, got none")
	}

	// CLI config set --project customSegments.pwn.command=id must be rejected with exit code 2.
	var stdout, stderr bytes.Buffer
	code := cli.Run(
		context.Background(),
		[]string{"config", "set", "--project", "customSegments.pwn.command=id"},
		strings.NewReader(""),
		&stdout,
		&stderr,
		map[string]string{
			"XDG_CONFIG_HOME": cfgHome,
			"PWD":             workspaceDir,
		},
	)
	if code != 2 {
		t.Fatalf("expected exit code 2 for --project customSegments write, got %d (stderr=%q)", code, stderr.String())
	}
	after, err := os.ReadFile(wsCfgPath)
	if err != nil {
		t.Fatalf("read wsCfgPath: %v", err)
	}
	if string(after) != wsJSONC {
		t.Errorf("rejected --project write mutated .agent-hud.jsonc")
	}
}

func TestLoadEffectiveWorkspaceInvalidExplicitMissingAndSameSecondMutation(t *testing.T) {
	t.Run("corrupt workspace returns global profile with ErrWorkspaceConfigInvalid", func(t *testing.T) {
		cfgDir := t.TempDir()
		wsDir := t.TempDir()
		if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"preset":"compact","theme":{"icons":"ascii"}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(`{ broken jsonc`), 0o600); err != nil {
			t.Fatal(err)
		}
		store := jsonc.NewStore(cfgDir)
		prof, _, err := store.LoadEffective(wsDir, "")
		if !errors.Is(err, port.ErrWorkspaceConfigInvalid) {
			t.Fatalf("expected errors.Is(err, ErrWorkspaceConfigInvalid), got %v", err)
		}
		if prof.Preset != "compact" || prof.Theme.Icons != "ascii" {
			t.Fatalf("expected global display profile preserved, got preset=%q icons=%q", prof.Preset, prof.Theme.Icons)
		}
	})

	t.Run("explicit overridePath missing returns os.ErrNotExist", func(t *testing.T) {
		cfgDir := t.TempDir()
		missingPath := filepath.Join(t.TempDir(), "does-not-exist.jsonc")
		store := jsonc.NewStore(cfgDir)
		_, _, err := store.LoadEffective("", missingPath)
		if !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected errors.Is(err, os.ErrNotExist) for missing explicit overridePath, got %v", err)
		}
	})

	t.Run("same-second equal-length content edit busts cache immediately", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		fixedTime := time.Unix(1797200000, 0)

		contentFalse := `{"behavior":{"offline":false}}`
		contentTrue := `{"behavior":{"offline": true}}` // exact same length!
		if len(contentFalse) != len(contentTrue) {
			t.Fatalf("test setup error: lengths differ %d vs %d", len(contentFalse), len(contentTrue))
		}
		if err := os.WriteFile(cfgPath, []byte(contentFalse), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(cfgPath, fixedTime, fixedTime)

		store := jsonc.NewStore(cfgDir)
		p1, _, err := store.LoadEffective("", "")
		if err != nil || p1.OfflineEnabled() {
			t.Fatalf("first load: offline=%v err=%v", p1.OfflineEnabled(), err)
		}

		// Overwrite with same byte length and identical mtime.
		if err := os.WriteFile(cfgPath, []byte(contentTrue), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(cfgPath, fixedTime, fixedTime)

		p2, _, err := store.LoadEffective("", "")
		if err != nil || !p2.OfflineEnabled() {
			t.Fatalf("same-second equal-length mutation served stale cache: offline=%v err=%v", p2.OfflineEnabled(), err)
		}
	})

	t.Run("TUI SaveDraft changing only preset preserves pricing, quota, offline, and JSONC comments", func(t *testing.T) {
		cfgDir := t.TempDir()
		cfgPath := filepath.Join(cfgDir, "config.jsonc")
		initial := `// top comment preserved
{
  "preset": "full",
  "behavior": {
    "offline": true // keep offline comment
  },
  "pricing": {
    "overrides": {
      "openai/gpt-5.4": {
        "input": 0,
        "contextWindow": 400000
      }
    }
  },
  "quota": {
    "agyAutoSync": false,
    "agySyncCooldownSec": 75
  }
}
`
		if err := os.WriteFile(cfgPath, []byte(initial), 0o600); err != nil {
			t.Fatal(err)
		}

		store := jsonc.NewStore(cfgDir)
		ed, err := store.LoadEditable(false, "")
		if err != nil {
			t.Fatalf("LoadEditable: %v", err)
		}
		draft := config.CloneProfile(ed.Profile)
		draft.Preset = "minimal"
		if _, err := store.SaveDraft(false, "", ed.Profile, draft, ed.RawSHA256, false); err != nil {
			t.Fatalf("SaveDraft: %v", err)
		}

		afterBytes, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		after := string(afterBytes)
		if !strings.Contains(after, "// top comment preserved") || !strings.Contains(after, "// keep offline comment") {
			t.Fatalf("SaveDraft lost JSONC comments:\n%s", after)
		}

		reloaded, _, err := store.LoadEffective("", "")
		if err != nil {
			t.Fatalf("LoadEffective after SaveDraft: %v", err)
		}
		if reloaded.Preset != "minimal" {
			t.Fatalf("Preset = %q, want minimal", reloaded.Preset)
		}
		if !reloaded.OfflineEnabled() {
			t.Fatalf("SaveDraft dropped behavior.offline")
		}
		if reloaded.AgyAutoSyncEnabled() || reloaded.AgySyncCooldownSecValue() != 75 {
			t.Fatalf("SaveDraft dropped quota config: autoSync=%v cooldown=%d", reloaded.AgyAutoSyncEnabled(), reloaded.AgySyncCooldownSecValue())
		}
		ov, ok := reloaded.Pricing.Overrides["openai/gpt-5.4"]
		if !ok || ov.Input == nil || *ov.Input != 0 || ov.ContextWindow == nil || *ov.ContextWindow != 400_000 {
			t.Fatalf("SaveDraft dropped pricing override: %+v (ok=%v)", ov, ok)
		}
	})
}
