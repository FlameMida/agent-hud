package jsonc_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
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
