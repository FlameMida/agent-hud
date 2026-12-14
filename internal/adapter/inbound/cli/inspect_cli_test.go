package cli_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

type spyInspectConfigStore struct {
	port.ConfigStore
	mu              sync.Mutex
	loadEffectiveIn []string
}

func (s *spyInspectConfigStore) LoadEffective(cwd string, overridePath string) (config.Profile, []config.SecurityWarning, error) {
	s.mu.Lock()
	s.loadEffectiveIn = append(s.loadEffectiveIn, cwd)
	s.mu.Unlock()
	return s.ConfigStore.LoadEffective(cwd, overridePath)
}

func (s *spyInspectConfigStore) recordedCWDs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.loadEffectiveIn...)
}

func (s *spyInspectConfigStore) resetRecorded() {
	s.mu.Lock()
	s.loadEffectiveIn = nil
	s.mu.Unlock()
}

func TestInspectCLILocaleIsolationPlainNonTTYAndTUI(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "xdg-cfg", "agent-hud")
	cacheDir := filepath.Join(tmp, "xdg-cache", "agent-hud")
	wsDir := filepath.Join(tmp, "ws")
	for _, d := range []string{cfgDir, cacheDir, wsDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	// Global config sets locale="en"; current workspace .agent-hud.jsonc sets locale="ja".
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(`{"locale":"en"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, ".agent-hud.jsonc"), []byte(`{"locale":"ja"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Change process working directory to wsDir and set PWD="." so any bug that reads calling cwd
	// would pick up wsDir/.agent-hud.jsonc ("ja") instead of global ("en").
	t.Chdir(wsDir)
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "xdg-cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "xdg-cache"),
		"PWD":             ".",
		"LANG":            "ja_JP.UTF-8",
	}

	// Save a cached NoWorkspace=true session snapshot.
	snapStore := cache.NewSessionSnapshotStore(cacheDir)
	now := time.Now()
	if err := snapStore.SaveIfChanged(port.SessionSnapshot{
		HostID:         "codex",
		SessionID:      "no-ws-sess",
		NoWorkspace:    true,
		CapturedAtUnix: now.Unix(),
		State: hud.CanonicalState{
			HostID: "codex",
			Model:  hud.ModelInfo{DisplayName: "GPT-5"},
			Status: hud.AgentStatus{State: "ready"},
		},
	}, now); err != nil {
		t.Fatalf("save snapshot: %v", err)
	}

	rawCfgStore := jsonc.NewStore(cfgDir)
	spyCfg := &spyInspectConfigStore{ConfigStore: rawCfgStore}
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}

	inspectSvc := app.NewInspectService(
		snapStore,
		nil,
		cache.NewCostLedger(cacheDir),
		cache.NewQuotaSnapshotStore(cacheDir, 0),
	)
	inspectSvc.SetConfigStore(spyCfg)
	inspectSvc.SetTranslator(tr)

	assertOnlyEmptyCWDReads := func(t *testing.T, label string) {
		t.Helper()
		cwds := spyCfg.recordedCWDs()
		if len(cwds) == 0 {
			t.Fatalf("%s: expected LoadEffective to be called at least once", label)
		}
		for _, c := range cwds {
			if c != "" {
				t.Fatalf("%s: LoadEffective was called with non-empty cwd=%q (all=%v); must stay strictly isolated to \"\" for NoWorkspace snapshot", label, c, cwds)
			}
		}
	}

	t.Run("inspect --plain uses report.EffectiveLocale=en and never reads calling cwd", func(t *testing.T) {
		spyCfg.resetRecorded()
		runner := cli.NewRunner(cli.Deps{
			Inspect:     inspectSvc,
			ConfigStore: spyCfg,
			Translator:  tr,
			IsTTY:       func(_ io.Reader, _ io.Writer) bool { return true },
		})
		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"inspect", "--plain"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("inspect --plain exit=%d stderr=%q", code, stderr.String())
		}
		assertOnlyEmptyCWDReads(t, "inspect --plain")
		out := stdout.String()
		if !strings.Contains(out, "agent-hud Session Inspector") {
			t.Fatalf("expected English output in inspect --plain, got:\n%s", out)
		}
		if strings.Contains(out, "セッションインスペクター") {
			t.Fatalf("inspect --plain leaked workspace ja locale:\n%s", out)
		}
	})

	t.Run("non-TTY inspect uses report.EffectiveLocale=en and never reads calling cwd", func(t *testing.T) {
		spyCfg.resetRecorded()
		runner := cli.NewRunner(cli.Deps{
			Inspect:     inspectSvc,
			ConfigStore: spyCfg,
			Translator:  tr,
			IsTTY:       func(_ io.Reader, _ io.Writer) bool { return false },
		})
		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"inspect"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("non-TTY inspect exit=%d stderr=%q", code, stderr.String())
		}
		assertOnlyEmptyCWDReads(t, "non-TTY inspect")
		out := stdout.String()
		if !strings.Contains(out, "agent-hud Session Inspector") {
			t.Fatalf("expected English output in non-TTY inspect, got:\n%s", out)
		}
		if strings.Contains(out, "セッションインスペクター") {
			t.Fatalf("non-TTY inspect leaked workspace ja locale:\n%s", out)
		}
	})

	t.Run("interactive TUI inspect uses report.EffectiveLocale=en and never reads calling cwd", func(t *testing.T) {
		spyCfg.resetRecorded()
		var gotLocale string
		var renderedView string
		runner := cli.NewRunner(cli.Deps{
			Inspect:     inspectSvc,
			ConfigStore: spyCfg,
			Translator:  tr,
			IsTTY:       func(_ io.Reader, _ io.Writer) bool { return true },
			RunInspect: func(_ context.Context, deps tui.Deps, opts tui.InspectOptions, _ io.Reader, _ io.Writer) error {
				gotLocale = opts.Locale
				m := tui.NewInspectModel(deps, opts)
				m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
				renderedView = stripANSI(m.View().Content)
				return nil
			},
		})
		var stdout, stderr bytes.Buffer
		code := runner.Run(ctx, []string{"inspect"}, strings.NewReader(""), &stdout, &stderr, env)
		if code != 0 {
			t.Fatalf("interactive inspect exit=%d stderr=%q", code, stderr.String())
		}
		assertOnlyEmptyCWDReads(t, "interactive inspect")
		if gotLocale != "en" {
			t.Fatalf("expected interactive TUI inspect Locale=en, got %q", gotLocale)
		}
		if !strings.Contains(renderedView, "agent-hud Session Inspector") || strings.Contains(renderedView, "セッションインスペクター") {
			t.Fatalf("expected English interactive InspectModel view without ja leak, got:\n%s", renderedView)
		}
	})
}
