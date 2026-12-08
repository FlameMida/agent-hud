package settings_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
)

func TestWireProtectsForeignStatusLineAndUnwireRestores(t *testing.T) {
	t.Run("claude preserves 0600, symlink, unrelated keys, protects foreign owner, and restores on unwire", func(t *testing.T) {
		home := t.TempDir()
		dataHome := t.TempDir()
		claudeDir := filepath.Join(home, ".claude")
		if err := os.MkdirAll(claudeDir, 0o700); err != nil {
			t.Fatalf("mkdir .claude: %v", err)
		}

		// Create real settings target with 0600 and a symlink at ~/.claude/settings.json.
		realTarget := filepath.Join(t.TempDir(), "real-claude-settings.json")
		initialJSON := `{
  "theme": "dark",
  "statusLine": {
    "type": "command",
    "command": "/usr/local/bin/other-hud"
  }
}
`
		if err := os.WriteFile(realTarget, []byte(initialJSON), 0o600); err != nil {
			t.Fatalf("write real target: %v", err)
		}
		settingsLink := filepath.Join(claudeDir, "settings.json")
		if runtime.GOOS != "windows" {
			if err := os.Symlink(realTarget, settingsLink); err != nil {
				t.Fatalf("symlink settings.json: %v", err)
			}
		} else {
			if err := os.WriteFile(settingsLink, []byte(initialJSON), 0o600); err != nil {
				t.Fatalf("write settings.json: %v", err)
			}
		}

		env := map[string]string{
			"HOME":          home,
			"XDG_DATA_HOME": dataHome,
		}

		// 1. wire without --replace must return exit code 3 and leave settings.json untouched.
		var stdout, stderr bytes.Buffer
		code := cli.Run(context.Background(), []string{"wire", "--host", "claude"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 3 {
			t.Fatalf("wire without --replace exit code = %d, want 3 (stderr=%q)", code, stderr.String())
		}
		afterRefusal, err := os.ReadFile(settingsLink)
		if err != nil {
			t.Fatalf("read after refusal: %v", err)
		}
		if string(afterRefusal) != initialJSON {
			t.Errorf("refused wire mutated settings.json")
		}

		// 2. wire --replace succeeds (exit 0), keeps "theme": "dark", symlink, and 0600 mode.
		stdout.Reset()
		stderr.Reset()
		code = cli.Run(context.Background(), []string{"wire", "--host", "claude", "--replace"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("wire --replace exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}

		if runtime.GOOS != "windows" {
			lfi, err := os.Lstat(settingsLink)
			if err != nil {
				t.Fatalf("lstat settingsLink: %v", err)
			}
			if lfi.Mode()&os.ModeSymlink == 0 {
				t.Errorf("expected settings.json symlink to be preserved")
			}
			tfi, err := os.Stat(realTarget)
			if err != nil {
				t.Fatalf("stat realTarget: %v", err)
			}
			if tfi.Mode().Perm() != 0o600 {
				t.Errorf("settings target perm = %o, want 0600", tfi.Mode().Perm())
			}
		}

		wiredBytes, err := os.ReadFile(settingsLink)
		if err != nil {
			t.Fatalf("read wired settings: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(wiredBytes, &doc); err != nil {
			t.Fatalf("parse wired settings: %v", err)
		}
		if doc["theme"] != "dark" {
			t.Errorf("unrelated key theme = %v, want dark", doc["theme"])
		}
		sl, ok := doc["statusLine"].(map[string]any)
		if !ok {
			t.Fatalf("expected statusLine object, got %T", doc["statusLine"])
		}
		cmdStr, _ := sl["command"].(string)
		binName := "agent-hud"
		if runtime.GOOS == "windows" {
			binName = "agent-hud.exe"
		}
		wantBin := filepath.Join(dataHome, "agent-hud", "bin", binName)
		if !strings.Contains(cmdStr, wantBin) || !strings.Contains(cmdStr, "render --host claude") {
			t.Errorf("wired command = %q, want binary %q and 'render --host claude'", cmdStr, wantBin)
		}

		// 3. unwire restores original "/usr/local/bin/other-hud" command.
		stdout.Reset()
		stderr.Reset()
		code = cli.Run(context.Background(), []string{"unwire", "--host", "claude"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("unwire exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		restoredBytes, err := os.ReadFile(settingsLink)
		if err != nil {
			t.Fatalf("read restored settings: %v", err)
		}
		var restoredDoc map[string]any
		if err := json.Unmarshal(restoredBytes, &restoredDoc); err != nil {
			t.Fatalf("parse restored settings: %v", err)
		}
		rsl, _ := restoredDoc["statusLine"].(map[string]any)
		if rsl["command"] != "/usr/local/bin/other-hud" {
			t.Errorf("restored command = %v, want /usr/local/bin/other-hud", rsl["command"])
		}
		if restoredDoc["theme"] != "dark" {
			t.Errorf("theme after unwire = %v, want dark", restoredDoc["theme"])
		}
	})

	t.Run("agy sets enabled=true and stack_with_default=false and restores on unwire", func(t *testing.T) {
		home := t.TempDir()
		dataHome := t.TempDir()
		agyDir := filepath.Join(home, ".gemini", "antigravity-cli")
		if err := os.MkdirAll(agyDir, 0o700); err != nil {
			t.Fatalf("mkdir agyDir: %v", err)
		}
		agySettings := filepath.Join(agyDir, "settings.json")
		initialAgy := `{"statusLine":{"command":"/usr/local/bin/other-agy","enabled":true}}`
		if err := os.WriteFile(agySettings, []byte(initialAgy), 0o600); err != nil {
			t.Fatalf("write agy settings: %v", err)
		}

		env := map[string]string{
			"HOME":          home,
			"XDG_DATA_HOME": dataHome,
		}

		var stdout, stderr bytes.Buffer
		if code := cli.Run(context.Background(), []string{"wire", "--host", "agy"}, strings.NewReader(""), &stdout, &stderr, env); code != 3 {
			t.Fatalf("agy wire without --replace exit code = %d, want 3", code)
		}
		stdout.Reset()
		stderr.Reset()
		if code := cli.Run(context.Background(), []string{"wire", "--host", "agy", "--replace"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 {
			t.Fatalf("agy wire --replace exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}

		wiredBytes, err := os.ReadFile(agySettings)
		if err != nil {
			t.Fatalf("read wired agy settings: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(wiredBytes, &doc); err != nil {
			t.Fatalf("parse agy settings: %v", err)
		}
		sl, _ := doc["statusLine"].(map[string]any)
		if sl["enabled"] != true {
			t.Errorf("agy statusLine.enabled = %v, want true", sl["enabled"])
		}
		if sl["stack_with_default"] != false {
			t.Errorf("agy statusLine.stack_with_default = %v, want false", sl["stack_with_default"])
		}
		cmdStr, _ := sl["command"].(string)
		if !strings.Contains(cmdStr, "render --host agy") {
			t.Errorf("agy statusLine.command = %q, want 'render --host agy'", cmdStr)
		}

		stdout.Reset()
		stderr.Reset()
		if code := cli.Run(context.Background(), []string{"unwire", "--host", "agy"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 {
			t.Fatalf("agy unwire exit code = %d, want 0 (stderr=%q)", code, stderr.String())
		}
		restoredBytes, _ := os.ReadFile(agySettings)
		var restored map[string]any
		_ = json.Unmarshal(restoredBytes, &restored)
		rsl, _ := restored["statusLine"].(map[string]any)
		if rsl["command"] != "/usr/local/bin/other-agy" {
			t.Errorf("restored agy command = %v, want /usr/local/bin/other-agy", rsl["command"])
		}
	})
}
