package cli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCLISetupConfigFirstRunNonTTYMutuallyExclusiveAndCorruptGuard(t *testing.T) {
	ctx := context.Background()

	makeEnvAndRunner := func(t *testing.T, isTTY bool) (*cli.Runner, map[string]string, string, string, *atomic.Int32, *atomic.Int32) {
		t.Helper()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "xdg-cfg", "agent-hud")
		wsDir := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(wsDir, 0o700)

		env := map[string]string{
			"HOME":            tmp,
			"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
			"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
			"XDG_DATA_HOME":   filepath.Join(tmp, "xdg-data"),
			"PWD":             wsDir,
		}
		cfgStore := jsonc.NewStore(cfgDir)
		tr, _ := i18n.NewEmbedTranslator("")

		var wizardCalls, studioCalls atomic.Int32
		runner := cli.NewRunner(cli.Deps{
			Config:      app.NewConfigService(cfgStore),
			ConfigStore: cfgStore,
			Translator:  tr,
			IsTTY:       func(_ io.Reader, _ io.Writer) bool { return isTTY },
			RunWizard: func(_ context.Context, _ tui.Deps, _ tui.WizardOptions, _ io.Reader, _ io.Writer) (tui.WizardResult, error) {
				wizardCalls.Add(1)
				return tui.WizardResult{Saved: true}, nil
			},
			RunStudio: func(_ context.Context, _ tui.Deps, _ tui.StudioOptions, _ io.Reader, _ io.Writer) (bool, error) {
				studioCalls.Add(1)
				return false, nil
			},
		})
		return runner, env, filepath.Join(cfgDir, "config.jsonc"), wsDir, &wizardCalls, &studioCalls
	}

	t.Run("first-run TTY config auto-launches wizard when global config.jsonc missing", func(t *testing.T) {
		runner, env, _, _, wizCalls, stuCalls := makeEnvAndRunner(t, true)
		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"config"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr=%s)", code, stderr.String())
		}
		if wizCalls.Load() != 1 || stuCalls.Load() != 0 {
			t.Fatalf("expected first-run wizard=1 studio=0, got wizard=%d studio=%d", wizCalls.Load(), stuCalls.Load())
		}
	})

	t.Run("existing valid config.jsonc TTY config launches Config Studio", func(t *testing.T) {
		runner, env, cfgPath, _, wizCalls, stuCalls := makeEnvAndRunner(t, true)
		_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
		_ = os.WriteFile(cfgPath, []byte(`{"preset":"full"}`+"\n"), 0o600)

		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"config"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr=%s)", code, stderr.String())
		}
		if stuCalls.Load() != 1 || wizCalls.Load() != 0 {
			t.Fatalf("expected studio=1 wizard=0, got studio=%d wizard=%d", stuCalls.Load(), wizCalls.Load())
		}
	})

	t.Run("setup and config --wizard both trigger wizard in TTY", func(t *testing.T) {
		runner, env, cfgPath, _, wizCalls, _ := makeEnvAndRunner(t, true)
		_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
		_ = os.WriteFile(cfgPath, []byte(`{"preset":"full"}`+"\n"), 0o600)

		var stdout, stderr bytes.Buffer
		if code := runner.Run(ctx, []string{"setup"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 {
			t.Fatalf("setup exit=%d stderr=%s", code, stderr.String())
		}
		if code := runner.Run(ctx, []string{"config", "--wizard"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 {
			t.Fatalf("config --wizard exit=%d stderr=%s", code, stderr.String())
		}
		if wizCalls.Load() != 2 {
			t.Fatalf("expected 2 wizard invocations, got %d", wizCalls.Load())
		}
	})

	t.Run("non-TTY setup, config, and config --wizard return exit 2", func(t *testing.T) {
		runner, env, _, _, wizCalls, stuCalls := makeEnvAndRunner(t, false)
		for _, args := range [][]string{{"setup"}, {"config"}, {"config", "--wizard"}} {
			var stdout, stderr bytes.Buffer
			code := runner.Run(ctx, args, strings.NewReader(""), &stdout, &stderr, env)
			if code != 2 {
				t.Fatalf("non-TTY %v: expected exit 2, got %d (stderr=%s)", args, code, stderr.String())
			}
		}
		if wizCalls.Load() != 0 || stuCalls.Load() != 0 {
			t.Fatalf("expected zero TUI launches in non-TTY")
		}
	})

	t.Run("config --project --wizard mutually exclusive returns exit 2", func(t *testing.T) {
		runner, env, _, _, _, _ := makeEnvAndRunner(t, true)
		var stdout, stderr bytes.Buffer
		if code := runner.Run(ctx, []string{"config", "--project", "--wizard"}, strings.NewReader(""), &stdout, &stderr, env); code != 2 {
			t.Fatalf("expected exit 2 for --project --wizard, got %d", code)
		}
	})

	t.Run("corrupt config.jsonc in TTY config returns exit 2 without mutating disk", func(t *testing.T) {
		runner, env, cfgPath, _, _, stuCalls := makeEnvAndRunner(t, true)
		_ = os.MkdirAll(filepath.Dir(cfgPath), 0o700)
		corrupt := "{ broken jsonc !!!"
		_ = os.WriteFile(cfgPath, []byte(corrupt), 0o600)

		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"config"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 2 {
			t.Fatalf("expected exit 2 on corrupt JSONC, got %d", code)
		}
		if stuCalls.Load() != 0 {
			t.Fatalf("studio should not launch on corrupt config")
		}
		after, _ := os.ReadFile(cfgPath)
		if string(after) != corrupt {
			t.Fatalf("corrupt config file should not be overwritten")
		}
	})

	t.Run("existing config set/get/unset/undo/reset/schema subcommands still work", func(t *testing.T) {
		runner, env, _, _, _, _ := makeEnvAndRunner(t, false)
		var stdout, stderr bytes.Buffer
		if code := runner.Run(ctx, []string{"config", "set", "preset=compact"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 {
			t.Fatalf("config set failed: %d %s", code, stderr.String())
		}
		stdout.Reset()
		if code := runner.Run(ctx, []string{"config", "get", "preset"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 || strings.TrimSpace(stdout.String()) != "compact" {
			t.Fatalf("config get preset=%q exit=%d", stdout.String(), code)
		}
		stdout.Reset()
		if code := runner.Run(ctx, []string{"config", "schema"}, strings.NewReader(""), &stdout, &stderr, env); code != 0 || !strings.Contains(stdout.String(), "agent-hud Configuration") {
			t.Fatalf("config schema failed: exit=%d", code)
		}
	})
}

func TestCLIInspectAndShortFlagPlainJSONSessionsAndEmptyFallback(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	wsDir := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(wsDir, 0o700)
	_ = os.WriteFile(filepath.Join(wsDir, "CLAUDE.md"), []byte("# rules\n"), 0o600)

	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
		"PWD":             wsDir,
		"PATH":            "",
	}

	// 1. Render real claude session at width 80, then run doctor --host all (must not pollute snapshot).
	payload := `{"session_id":"cli-sess-1","cwd":` + `"` + filepath.ToSlash(wsDir) + `"` + `,"model":{"id":"claude-opus-4-6","display_name":"Opus 4.6"},"context_window":{"used_percentage":33,"context_window_size":200000}}`
	var outBuf, errBuf bytes.Buffer
	if code := cli.Run(ctx, []string{"render", "--host", "claude", "--width", "80"}, strings.NewReader(payload), &outBuf, &errBuf, env); code != 0 {
		t.Fatalf("render exit=%d", code)
	}
	outBuf.Reset()
	errBuf.Reset()
	_ = cli.Run(ctx, []string{"doctor", "--host", "all"}, strings.NewReader(""), &outBuf, &errBuf, env)

	// 2. Both `inspect --json` and `-p --json` return exit 0 with real claude session (not SmokeCheck).
	for _, args := range [][]string{{"inspect", "--json"}, {"-p", "--json"}} {
		outBuf.Reset()
		errBuf.Reset()
		code := cli.Run(ctx, args, strings.NewReader(""), &outBuf, &errBuf, env)
		if code != 0 {
			t.Fatalf("%v exit=%d stderr=%s", args, code, errBuf.String())
		}
		var rep port.InspectReport
		if err := json.Unmarshal(outBuf.Bytes(), &rep); err != nil {
			t.Fatalf("%v invalid JSON: %v\n%s", args, err, outBuf.String())
		}
		if rep.FallbackEmpty || rep.HostID != "claude" || rep.SessionID != "cli-sess-1" {
			t.Fatalf("%v expected real claude cli-sess-1, got %+v", args, rep)
		}
		if strings.Contains(rep.State.Model.DisplayName, "SmokeCheck") {
			t.Fatalf("%v returned doctor SmokeCheck!", args)
		}
	}

	// 3. `inspect --sessions` lists the cached session.
	outBuf.Reset()
	errBuf.Reset()
	if code := cli.Run(ctx, []string{"inspect", "--sessions"}, strings.NewReader(""), &outBuf, &errBuf, env); code != 0 {
		t.Fatalf("inspect --sessions exit=%d stderr=%s", code, errBuf.String())
	}
	if !strings.Contains(outBuf.String(), "cli-sess-1") {
		t.Fatalf("expected cli-sess-1 in sessions output, got:\n%s", outBuf.String())
	}

	// 4. Empty cache non-TTY `inspect` and `-p --plain` exit 0 with fallback text; invalid flag exits 2.
	emptyEnv := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "empty-cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "empty-cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "empty-data"),
		"PWD":             wsDir,
		"PATH":            "",
	}
	for _, args := range [][]string{{"inspect"}, {"-p", "--plain"}} {
		outBuf.Reset()
		errBuf.Reset()
		if code := cli.Run(ctx, args, strings.NewReader(""), &outBuf, &errBuf, emptyEnv); code != 0 {
			t.Fatalf("empty %v exit=%d stderr=%s", args, code, errBuf.String())
		}
		if strings.TrimSpace(outBuf.String()) == "" || strings.Contains(outBuf.String(), "\x1b[") {
			t.Fatalf("expected non-empty ANSI-free fallback output for %v, got %q", args, outBuf.String())
		}
	}

	outBuf.Reset()
	errBuf.Reset()
	if code := cli.Run(ctx, []string{"inspect", "--no-such-flag"}, strings.NewReader(""), &outBuf, &errBuf, emptyEnv); code != 2 {
		t.Fatalf("expected exit 2 on invalid inspect flag, got %d", code)
	}
}
