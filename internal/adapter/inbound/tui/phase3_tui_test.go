package tui_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func assertViewportInvariants(t *testing.T, label string, m tea.Model, w, h int, footerNeedle string) []string {
	t.Helper()
	raw := m.View().Content
	plain := stripANSI.ReplaceAllString(raw, "")
	lines := strings.Split(plain, "\n")
	if len(lines) != h {
		t.Fatalf("%s (%dx%d): physical line count = %d, want exact %d\nview:\n%s", label, w, h, len(lines), h, plain)
	}
	for i, ln := range lines {
		if vw := uniseg.StringWidth(ln); vw > w {
			t.Fatalf("%s (%dx%d): line %d visible width %d > %d: %q", label, w, h, i, vw, w, ln)
		}
	}
	last := lines[h-1]
	if footerNeedle != "" && !strings.Contains(last, footerNeedle) {
		t.Fatalf("%s (%dx%d): expected footer pinned at line %d containing %q, got %q\nfull view:\n%s", label, w, h, h-1, footerNeedle, last, plain)
	}
	return lines
}

func TestStudioScopedInheritBaseSwitchLongUiTreeJSONAndTinyViewport16x10(t *testing.T) {
	origJSONC := `// global studio header comment
{
  "preset": "full",
  // keep sibling comment
  "locale": "en",
  "theme": {
    "name": "nord",
    "colors": {
      "model": "#FF5500"
    }
  },

  // parent hostOverrides comment
  "hostOverrides": {
    "codex": {
      "theme": {
        "name": "capsule"
      }
    }
  }
}
`
	deps, cfgPath, cwd := setupStudioDeps(t, origJSONC)
	m, err := tui.NewStudioModel(deps, tui.StudioOptions{
		CWD:           cwd,
		Env:           map[string]string{},
		ReducedMotion: true,
	})
	if err != nil {
		t.Fatalf("NewStudioModel: %v", err)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

	// 1. Switch to Section 6 and select codex host override layer (Left from base wraps to codex).
	m.Update(pressRune('6'))
	m.Update(pressCode(tea.KeyLeft))
	if got := m.PreviewState().Host(); got != "codex" {
		t.Fatalf("expected preview host switched to codex on host override selection, got %q", got)
	}

	// 2. Switch to Section 4 (Theme & Colors). Field 0 is theme.name.
	// Reset codex theme.name to inherit via Backspace -> empties hostOverrides.codex while keeping global nord + #FF5500.
	m.Update(pressRune('4'))
	m.Update(pressCode(tea.KeyBackspace))

	d := m.Draft()
	if d.HostOverrides != nil && d.HostOverrides["codex"] != nil {
		t.Fatalf("expected hostOverrides.codex removed when its sole field theme.name is reset to inherit, got %+v", d.HostOverrides["codex"])
	}
	if d.Theme.Name != "nord" || d.Theme.Colors.Model != "#FF5500" {
		t.Fatalf("expected global theme.name=nord and theme.colors.model=#FF5500 untouched, got %+v", d.Theme)
	}

	// Live preview must immediately reflect global nord + explicit #FF5500 (RGB 255;85;0) instead of capsule background SGR.
	rawView := m.View().Content
	if !strings.Contains(rawView, "255;85;0") {
		t.Fatalf("expected live preview after codex inherit fallback to include global #FF5500 (255;85;0) model color")
	}

	// 3. Explicitly switch back to base/global layer before editing Section 2!
	m.Update(pressRune('6'))
	m.Update(pressCode(tea.KeyRight)) // wraps from codex back to base

	// 4. Switch to Section 2, Tab twice into layout/path settings, and edit:
	//    index 0: paddingLeft -> 0 (default 2, Left twice)
	//    index 1: paddingRight (skip, also verify 'u' scoped reset leaves it nil)
	//    index 2: paddingTop -> 4 (default 0, Right 4 times)
	//    index 3: rowGap -> 2 (default 0, Right 2 times)
	//    index 6: path.style -> full (default tail, Right twice: tail -> fish -> full)
	m.Update(pressRune('2'))
	m.Update(pressCode(tea.KeyTab)) // rows -> palette
	m.Update(pressCode(tea.KeyTab)) // palette -> settings

	// paddingLeft: 2 -> 1 -> 0
	m.Update(pressCode(tea.KeyLeft))
	m.Update(pressCode(tea.KeyLeft))

	// paddingRight: bump then reset with 'u' to verify scoped inherit reset
	m.Update(pressCode(tea.KeyDown))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressRune('u'))

	// paddingTop: 0 -> 1 -> 2 -> 3 -> 4
	m.Update(pressCode(tea.KeyDown))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))

	// rowGap: 0 -> 1 -> 2
	m.Update(pressCode(tea.KeyDown))
	m.Update(pressCode(tea.KeyRight))
	m.Update(pressCode(tea.KeyRight))

	// skip alignMode (4), minGap (5) -> path.style (6)
	m.Update(pressCode(tea.KeyDown))
	m.Update(pressCode(tea.KeyDown))
	m.Update(pressCode(tea.KeyDown))
	// Default effective layout.path.style is "full"; Left -> "fish", then Right -> explicit "full".
	if got := m.Draft().EffectivePathStyle(); got != "full" {
		t.Fatalf("expected default effective layout.path.style=full, got %q", got)
	}
	m.Update(pressCode(tea.KeyLeft))
	if got := m.Draft().Layout.Path.Style; got != "fish" {
		t.Fatalf("expected KeyLeft on path.style to select fish, got %q", got)
	}
	m.Update(pressCode(tea.KeyRight))

	d = m.Draft()
	if d.HostOverrides != nil && d.HostOverrides["codex"] != nil {
		t.Fatalf("expected Section 2 edits in base layer NOT to recreate hostOverrides.codex, got %+v", d.HostOverrides)
	}
	if d.Layout.PaddingLeft == nil || *d.Layout.PaddingLeft != 0 {
		t.Fatalf("expected global layout.paddingLeft=0, got %v", d.Layout.PaddingLeft)
	}
	if d.Layout.PaddingRight != nil {
		t.Fatalf("expected layout.paddingRight reset to nil via 'u', got %v", *d.Layout.PaddingRight)
	}
	if d.Layout.PaddingTop == nil || *d.Layout.PaddingTop != 4 {
		t.Fatalf("expected global layout.paddingTop=4, got %v", d.Layout.PaddingTop)
	}
	if d.Layout.RowGap == nil || *d.Layout.RowGap != 2 {
		t.Fatalf("expected global layout.rowGap=2, got %v", d.Layout.RowGap)
	}
	if d.Layout.Path.Style != "full" {
		t.Fatalf("expected global layout.path.style=full, got %q", d.Layout.Path.Style)
	}

	// 5. Press 't' twice to cycle CompactTab -> UiTree and verify d.Format syncs to "uitree".
	m.Update(pressRune('t')) // 0 -> 1 (Narrow 80)
	if m.PreviewState().CompactTab != 1 || m.PreviewState().Format != "ansi" {
		t.Fatalf("after 1st 't': expected CompactTab=1 Format=ansi, got %+v", m.PreviewState())
	}
	m.Update(pressRune('t')) // 1 -> 2 (UiTree)
	if m.PreviewState().CompactTab != 2 || m.PreviewState().Format != "uitree" {
		t.Fatalf("after 2nd 't': expected CompactTab=2 Format=uitree, got %+v", m.PreviewState())
	}

	// 6. Verify physical viewport invariants across 120x36, 90x24, and 16x10 with long single-line UiTree JSON!
	for _, sz := range [][2]int{{120, 36}, {90, 24}, {16, 10}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		lines := assertViewportInvariants(t, "Studio-UiTree", m, sz[0], sz[1], "[1-7]")
		if sz[0] >= 90 {
			joined := strings.Join(lines, "\n")
			if !strings.Contains(joined, `"type"`) {
				t.Fatalf("Studio %dx%d: expected wrapped UiTree JSON visible in preview, got:\n%s", sz[0], sz[1], joined)
			}
		}
	}

	// Also verify modal at tiny 16x10 holds exact physical bounds.
	m.Update(tea.WindowSizeMsg{Width: 16, Height: 10})
	m.Update(pressRune('?'))
	if m.ActiveModal() != "help" {
		t.Fatalf("expected help modal open")
	}
	assertViewportInvariants(t, "Studio-Modal-16x10", m, 16, 10, "[1-7]")
	m.Update(pressCode(tea.KeyEscape))

	// 7. Save with Ctrl+S and assert hostOverrides.codex stayed cleanly removed and comments preserved 100%.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.Update(pressCtrl('s'))
	savedBytes, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("read saved config.jsonc: %v", err)
	}
	saved := string(savedBytes)
	if strings.Contains(saved, `"codex"`) || strings.Contains(saved, `"capsule"`) {
		t.Fatalf("expected hostOverrides.codex cleanly removed from saved config.jsonc, got:\n%s", saved)
	}
	for _, want := range []string{
		"// global studio header comment",
		"// keep sibling comment",
		"// parent hostOverrides comment",
		`"nord"`,
		`"#FF5500"`,
		`"paddingLeft": 0`,
		`"paddingTop": 4`,
		`"rowGap": 2`,
		`"style": "full"`,
	} {
		if !strings.Contains(saved, want) {
			t.Fatalf("expected saved config.jsonc to contain %q, got:\n%s", want, saved)
		}
	}

	// 8. Verify NO_COLOR env propagation into PreviewDock (zero TrueColor ANSI escape codes).
	mNoColor, err := tui.NewStudioModel(deps, tui.StudioOptions{
		CWD:           cwd,
		Env:           map[string]string{"NO_COLOR": "1"},
		ReducedMotion: true,
	})
	if err != nil {
		t.Fatalf("NewStudioModel(NO_COLOR): %v", err)
	}
	mNoColor.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	if strings.Contains(mNoColor.View().Content, "38;2;") {
		t.Fatalf("expected StudioOptions.Env NO_COLOR=1 forwarded into PreviewDock (no 38;2; TrueColor escapes)")
	}
}

func TestWizardInheritsGlobalLayoutAndTinyViewport16x10WithModal(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cwd := filepath.Join(tmp, "ws")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(cwd, 0o700); err != nil {
		t.Fatal(err)
	}

	// Write global config with 4-row layout + paddingTop=4 + rowGap=2 + nord theme.
	globalCfg := `{
  "preset": "full",
  "locale": "en",
  "theme": {
    "name": "nord"
  },
  "layout": {
    "paddingTop": 4,
    "rowGap": 2,
    "rows": [
      {"left": ["status", "model"], "right": ["duration"]},
      {"left": ["context", "project"], "right": ["cost"]},
      {"left": ["quota", "tokens"], "right": ["speed"]},
      {"left": ["tools", "agents"], "right": ["memory"]}
    ]
  }
}
`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(globalCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	builder := layout.NewBuilder(tr)
	prevSvc := app.NewPreviewService(cfgStore, builder, ansi.NewEmitter(), tr)
	prevSvc.SetNamedEmitter("uitree", uitree.NewEmitter())
	cfgSvc := app.NewConfigService(cfgStore)

	docStub := stubDoctor{
		report: port.DoctorReport{
			Hosts: []port.HostCheck{
				{Host: "claude", Detected: true, Wired: false, ForeignOwner: false},
				{Host: "agy", Detected: true, Wired: false, ForeignOwner: true},
				{Host: "pi", Detected: false},
				{Host: "codex", Detected: false},
			},
		},
	}

	m := tui.NewWizardModel(tui.Deps{
		Config:     cfgSvc,
		Preview:    prevSvc,
		Doctor:     docStub,
		Wire:       &spyWire{},
		Translator: tr,
	}, tui.WizardOptions{
		CWD:           cwd,
		Locale:        "en",
		Env:           map[string]string{},
		ReducedMotion: true,
	})

	// 1. At 120x36, verify Wizard preview reflects inherited global 4-row + top=4, gap=2 layout.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	lines120 := assertViewportInvariants(t, "Wizard-Normal", m, 120, 36, "[↑/↓]")
	// Inside the PreviewBox (lines bounded by │ ... │), count blank lines from paddingTop=4 + rowGap=2.
	blankPreviewLines := 0
	for _, ln := range lines120 {
		trimmed := strings.TrimSpace(ln)
		if strings.HasPrefix(trimmed, "│") && strings.HasSuffix(trimmed, "│") {
			inner := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(trimmed, "│"), "│"))
			if inner == "" {
				blankPreviewLines++
			}
		}
	}
	if blankPreviewLines < 4 {
		t.Fatalf("expected Wizard preview to reflect inherited global paddingTop=4 + rowGap=2 (at least 4 blank inner preview lines), got %d\nview:\n%s",
			blankPreviewLines, strings.Join(lines120, "\n"))
	}

	// 2. Verify normal Wizard step invariants at 90x24 and 16x10.
	for _, sz := range [][2]int{{90, 24}, {16, 10}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertViewportInvariants(t, "Wizard-Normal", m, sz[0], sz[1], "[↑/↓]")
	}

	// 3. Open foreignConfirmOpen modal and verify invariants at 120x36, 90x24, and 16x10!
	m.SetSelectedHosts([]string{"claude", "agy"})
	m.SubmitStep5ForTest()
	if !m.ForeignConfirmOpen() {
		t.Fatalf("expected foreignConfirmOpen=true")
	}
	for _, sz := range [][2]int{{120, 36}, {90, 24}, {16, 10}} {
		m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertViewportInvariants(t, "Wizard-ForeignModal", m, sz[0], sz[1], "[↑/↓]")
	}
}

func TestFormatInspectPlainUnknownContext(t *testing.T) {
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatal(err)
	}
	repUnknown := port.InspectReport{
		HostID:    "pi",
		SessionID: "s1",
		State: hud.CanonicalState{
			Context: hud.MetricRatio{
				Limit:       200_000,
				HasLimit:    true,
				UsedUnknown: true,
			},
		},
	}
	outUnknown := tui.FormatInspectPlain(repUnknown, tr, "en")
	if !strings.Contains(outUnknown, "Context: ? (?/200000)") {
		t.Fatalf("expected unknown context line, got:\n%s", outUnknown)
	}

	repPctOnly := port.InspectReport{
		HostID:    "agy",
		SessionID: "s2",
		State: hud.CanonicalState{
			Context: hud.MetricRatio{
				Limit:       1_048_576,
				HasLimit:    true,
				UsedPct:     45,
				HasPct:      true,
				UsedUnknown: true,
			},
		},
	}
	outPctOnly := tui.FormatInspectPlain(repPctOnly, tr, "en")
	if !strings.Contains(outPctOnly, "Context: 45% (?/1048576)") {
		t.Fatalf("expected pct-only unknown context line, got:\n%s", outPctOnly)
	}
}
