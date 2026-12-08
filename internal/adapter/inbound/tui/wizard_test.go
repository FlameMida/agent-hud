package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubDoctor struct {
	report port.DoctorReport
}

func (d stubDoctor) Diagnose(_ context.Context, _ string, _ string) (port.DoctorReport, error) {
	return d.report, nil
}

type wireCall struct {
	host    string
	replace bool
}

type spyWire struct {
	calls []wireCall
}

func (w *spyWire) Wire(ctx context.Context, host string, replace bool) (port.WireResult, error) {
	return w.WireWithOptions(ctx, host, port.WireOptions{Replace: replace})
}

func (w *spyWire) WireWithOptions(_ context.Context, host string, opts port.WireOptions) (port.WireResult, error) {
	w.calls = append(w.calls, wireCall{host: host, replace: opts.Replace})
	return port.WireResult{Host: host, Replaced: opts.Replace}, nil
}

func (w *spyWire) Unwire(_ context.Context, host string) (port.UnwireResult, error) {
	return port.UnwireResult{Host: host}, nil
}

func TestWizardFiveStepFlowDetectedPreselectAndForeignConfirm(t *testing.T) {
	makeDeps := func(t *testing.T) (tui.Deps, *spyWire, string, string) {
		t.Helper()
		tmp := t.TempDir()
		cfgDir := filepath.Join(tmp, "cfg")
		cwd := filepath.Join(tmp, "ws")
		_ = os.MkdirAll(cwd, 0o700)
		cfgStore := jsonc.NewStore(cfgDir)
		tr, _ := i18n.NewEmbedTranslator("")
		builder := layout.NewBuilder(tr)
		prevSvc := app.NewPreviewService(cfgStore, builder, ansi.NewEmitter(), tr)
		cfgSvc := app.NewConfigService(cfgStore)
		wireSpy := &spyWire{}

		// Only claude (Detected=true, Wired=false) and agy (Detected=true, ForeignOwner=true);
		// pi and codex are NOT installed (Detected=false).
		docStub := stubDoctor{
			report: port.DoctorReport{
				Hosts: []port.HostCheck{
					{Host: "claude", Detected: true, Wired: false, ForeignOwner: false, SettingsPath: "~/.claude/settings.json"},
					{Host: "agy", Detected: true, Wired: false, ForeignOwner: true, SettingsPath: "~/.gemini/antigravity-cli/settings.json"},
					{Host: "pi", Detected: false, Wired: false, ForeignOwner: false},
					{Host: "codex", Detected: false, Wired: false, ForeignOwner: false},
				},
			},
		}

		return tui.Deps{
			Config:     cfgSvc,
			Preview:    prevSvc,
			Doctor:     docStub,
			Wire:       wireSpy,
			Translator: tr,
		}, wireSpy, filepath.Join(cfgDir, "config.jsonc"), cwd
	}

	t.Run("default preselects ONLY detected conflict-free host, live zh-CN switch, and foreign decline branch", func(t *testing.T) {
		deps, wireSpy, cfgPath, cwd := makeDeps(t)
		m := tui.NewWizardModel(deps, tui.WizardOptions{CWD: cwd, Env: map[string]string{}})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

		// Pre-selected hosts MUST contain ONLY "claude" (NOT uninstalled pi/codex, NOT foreign agy).
		pre := m.SelectedHosts()
		if len(pre) != 1 || pre[0] != "claude" {
			t.Fatalf("expected pre-selected hosts=[claude], got %v", pre)
		}

		// Switch locale to zh-CN in Step 1 -> View immediately renders Chinese labels + property paths.
		m.SetLocale("zh-CN")
		vZh := plainView(m)
		if !strings.Contains(vZh, "引导") || !strings.Contains(vZh, "locale") {
			t.Fatalf("expected Chinese wizard title and property path 'locale', got:\n%s", vZh)
		}

		// Manually check "agy" (ForeignOwner=true) along with "claude" and submit Step 5.
		m.SetSelectedHosts([]string{"claude", "agy"})
		m.SubmitStep5ForTest()
		if !m.ForeignConfirmOpen() {
			t.Fatalf("expected foreign-owner confirmation modal to open when agy is selected")
		}
		if !strings.Contains(plainView(m), "statusLine") {
			t.Fatalf("expected confirmation modal to warn about third-party statusLine")
		}

		// Decline branch ('n'): wires ONLY claude (Replace=false), NEVER wires agy!
		m.Update(pressRune('n'))
		if m.ForeignConfirmOpen() {
			t.Fatalf("expected confirmation modal to close after decline")
		}
		if len(wireSpy.calls) != 1 || wireSpy.calls[0].host != "claude" || wireSpy.calls[0].replace {
			t.Fatalf("expected decline branch to wire ONLY claude with Replace=false, got %+v", wireSpy.calls)
		}

		// Saved config.jsonc MUST exist and contain $schema and zh-CN.
		saved, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatalf("expected config.jsonc to be saved: %v", err)
		}
		if !strings.Contains(string(saved), `"$schema"`) || !strings.Contains(string(saved), `"zh-CN"`) {
			t.Fatalf("expected saved config.jsonc to contain $schema and zh-CN, got:\n%s", string(saved))
		}
	})

	t.Run("foreign confirm accept branch wires agy with Replace=true", func(t *testing.T) {
		deps, wireSpy, _, cwd := makeDeps(t)
		m := tui.NewWizardModel(deps, tui.WizardOptions{CWD: cwd, Env: map[string]string{}})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

		m.SetSelectedHosts([]string{"claude", "agy"})
		m.SubmitStep5ForTest()
		if !m.ForeignConfirmOpen() {
			t.Fatalf("expected foreign confirmation modal")
		}
		// Accept branch ('y'): wires claude (Replace=false) and agy (Replace=true).
		m.Update(pressRune('y'))
		if len(wireSpy.calls) != 2 {
			t.Fatalf("expected 2 wire calls (claude + agy), got %+v", wireSpy.calls)
		}
		var agyReplaced, claudeSafe bool
		for _, c := range wireSpy.calls {
			if c.host == "agy" && c.replace {
				agyReplaced = true
			}
			if c.host == "claude" && !c.replace {
				claudeSafe = true
			}
		}
		if !agyReplaced || !claudeSafe {
			t.Fatalf("expected agy Replace=true and claude Replace=false, got %+v", wireSpy.calls)
		}
	})

	t.Run("shortcut g skips directly to Config Studio without writing config", func(t *testing.T) {
		deps, wireSpy, cfgPath, cwd := makeDeps(t)
		m := tui.NewWizardModel(deps, tui.WizardOptions{CWD: cwd, Env: map[string]string{}})
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

		_, cmd := m.Update(pressRune('g'))
		if cmd == nil {
			t.Fatalf("expected 'g' shortcut to return tea.Quit cmd")
		}
		if !m.Result().OpenStudio || m.Result().Saved {
			t.Fatalf("expected OpenStudio=true, Saved=false, got %+v", m.Result())
		}
		if len(wireSpy.calls) != 0 {
			t.Fatalf("expected zero wire calls when skipping to studio")
		}
		if _, err := os.Stat(cfgPath); !os.IsNotExist(err) {
			t.Fatalf("expected no config.jsonc written when skipping to studio")
		}
	})
}
