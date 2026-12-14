package tui_test

import (
	"os"
	"path/filepath"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/settings"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

// TestWizardDoesNotPreselectAHostWithANonCommandStatusLine runs the wizard over a REAL DoctorService
// (no stub report) on a machine whose qwen settings hold a user preset — a status line configured
// without a command. Only a non-empty command used to count as an existing status line, so doctor
// reported "not wired", the wizard pre-selected qwen, and submitting wired it with Replace=false
// and no confirmation: the user's preset was overwritten without asking and deleted on unwire.
// The host must now be reported as the foreign owner: not pre-selected, and selecting it requires
// the confirmation modal, which wires it with Replace=true only when accepted.
func TestWizardDoesNotPreselectAHostWithANonCommandStatusLine(t *testing.T) {
	home := t.TempDir()
	cfgDir := filepath.Join(home, "cfg")
	cwd := filepath.Join(home, "ws")
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}
	sp := filepath.Join(home, ".qwen", "settings.json")
	if err := os.MkdirAll(filepath.Dir(sp), 0o700); err != nil {
		t.Fatal(err)
	}
	const preset = "{\n  \"theme\": \"dark\",\n  \"ui\": { \"showTips\": false, \"statusLine\": {\"type\": \"preset\", \"items\": [\"model-with-reasoning\"]} }\n}\n"
	if err := os.WriteFile(sp, []byte(preset), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME": home, "USERPROFILE": home,
		"XDG_CONFIG_HOME": cfgDir, "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"),
		"PATH": "", "PWD": cwd,
		"CLAUDE_CONFIG_DIR": "", "CODEX_HOME": "", "PI_CODING_AGENT_DIR": "",
		"KIMI_CODE_HOME": "", "QWEN_HOME": "", "CURSOR_CONFIG_DIR": "", "GROK_HOME": "", "COPILOT_HOME": "",
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	prevSvc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)
	settingsStore := settings.NewJSONSettingsStore(settings.WithEnv(env))
	doctor := app.NewDoctorService("test", cfgStore, nil, settingsStore)

	// Premise: the real doctor reports qwen as the foreign owner with the preset described.
	rep, err := doctor.Diagnose(t.Context(), "all", cwd)
	if err != nil {
		t.Fatalf("Diagnose: %v", err)
	}
	var qwen *port.HostCheck
	for i := range rep.Hosts {
		if rep.Hosts[i].Host == "qwen" {
			qwen = &rep.Hosts[i]
		}
	}
	if qwen == nil || !qwen.Detected {
		t.Fatalf("premise: qwen must be detected through its settings file; report=%+v", rep.Hosts)
	}
	if qwen.Wired || !qwen.ForeignOwner || qwen.Command != "" {
		t.Fatalf("premise: a preset status line must read as an existing choice, got %+v", qwen)
	}

	// The wizard pre-selects nothing for qwen.
	m := tui.NewWizardModel(tui.Deps{Config: app.NewConfigService(cfgStore), Preview: prevSvc, Doctor: doctor, Wire: nil, Translator: tr},
		tui.WizardOptions{CWD: cwd, Env: env})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	for _, h := range m.SelectedHosts() {
		if h == "qwen" {
			t.Fatalf("qwen with a preset status line must not be pre-selected, got %v", m.SelectedHosts())
		}
	}

	// Selecting qwen on purpose requires the confirmation, and accepting it wires with
	// Replace=true through the REAL wire service: the preset is backed up and comes back on unwire.
	if err := os.WriteFile(sp, []byte(preset), 0o600); err != nil {
		t.Fatal(err)
	}
	wireSpy := &spyWire{}
	m = tui.NewWizardModel(tui.Deps{Config: app.NewConfigService(cfgStore), Preview: prevSvc, Doctor: doctor, Wire: wireSpy, Translator: tr},
		tui.WizardOptions{CWD: cwd, Env: env})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.SetSelectedHosts([]string{"qwen"})
	m.SubmitStep5ForTest()
	if !m.ForeignConfirmOpen() {
		t.Fatalf("selecting a host whose status line is a preset must open the confirmation modal")
	}
	if len(wireSpy.calls) != 0 {
		t.Fatalf("nothing may be wired before the confirmation: %+v", wireSpy.calls)
	}
	m.Update(pressRune('y'))
	if len(wireSpy.calls) != 1 || wireSpy.calls[0].host != "qwen" || !wireSpy.calls[0].replace {
		t.Fatalf("accepting the modal must wire qwen with Replace=true, got %+v", wireSpy.calls)
	}
	if !m.Result().Saved {
		t.Fatalf("accepting the modal must still save the configuration: %+v", m.Result())
	}

	// And the real store does what the modal promises: back up, replace, restore.
	wireSvc := app.NewWireService(settingsStore, "/opt/agent-hud")
	if _, err := wireSvc.WireWithOptions(t.Context(), "qwen", port.WireOptions{Replace: true}); err != nil {
		t.Fatalf("wire --replace: %v", err)
	}
	if un, err := wireSvc.Unwire(t.Context(), "qwen"); err != nil || !un.RestoredBackup {
		t.Fatalf("unwire: err=%v restored=%v, want the restore of the preset", err, un.RestoredBackup)
	}
	if got, err := os.ReadFile(sp); err != nil || string(got) != preset {
		t.Fatalf("the preset must come back byte for byte\nerr=%v\n got: %q\nwant: %q", err, got, preset)
	}
}
