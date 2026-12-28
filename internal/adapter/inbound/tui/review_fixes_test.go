package tui_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/rivo/uniseg"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/tui"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestReviewFixesStudioViewportModalsRowMoveHostLayerAndCustomCRUD(t *testing.T) {
	t.Run("viewport bounds AltScreen height and ConflictModal fits on screen without clipping", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"zh-CN\"\n}\n"
		deps, cfgPath, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})

		// Section 2 (Layout Composer) previously produced ~70 lines exceeding 38-row AltScreen.
		m.Update(pressRune('2'))
		vSec2 := plainView(m)
		sec2Lines := strings.Split(vSec2, "\n")
		if len(sec2Lines) > 38 {
			t.Fatalf("expected Section 2 View height <= 38 rows in AltScreen, got %d lines", len(sec2Lines))
		}
		// Verify no line overflows width 120.
		for i, ln := range sec2Lines {
			if w := uniseg.StringWidth(ln); w > 120 {
				t.Fatalf("Section 2 line %d width %d exceeds 120: %q", i, w, ln)
			}
		}

		// Trigger conflict modal and verify modal fits cleanly inside <= 38 rows.
		m.Update(pressRune('1'))
		m.Update(pressCode(tea.KeyRight)) // dirty preset
		_ = os.WriteFile(cfgPath, []byte("{\n  \"preset\": \"zen\"\n}\n"), 0o600)
		m.Update(pressCtrl('s'))
		if m.ActiveModal() != "conflict" {
			t.Fatalf("expected conflict modal")
		}
		vModal := plainView(m)
		modalLines := strings.Split(vModal, "\n")
		if len(modalLines) > 38 {
			t.Fatalf("expected ConflictModal View height <= 38 rows, got %d lines", len(modalLines))
		}
		if !strings.Contains(vModal, "[R]") || !strings.Contains(vModal, "[F]") {
			t.Fatalf("expected conflict modal options visible within viewport, got:\n%s", vModal)
		}
	})

	t.Run("Section 2 row move up/down with J and K", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"\n}\n"
		deps, _, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
		m.Update(pressRune('2'))

		fullPreset, err := config.PresetProfile("full")
		if err != nil {
			t.Fatal(err)
		}
		origRow0 := fullPreset.Layout.Rows[0]
		origRow1 := fullPreset.Layout.Rows[1]

		// Move Row 1 down ('J') -> Row 0 and Row 1 swap cleanly.
		m.Update(pressRune('J'))
		rows := m.Draft().Layout.Rows
		if len(rows) < 2 || !reflect.DeepEqual(rows[0], origRow1) || !reflect.DeepEqual(rows[1], origRow0) {
			t.Fatalf("expected 'J' to swap Row 0 and Row 1, got rows=%+v (orig0=%+v orig1=%+v)", rows, origRow0, origRow1)
		}
		// Move back up ('K') -> original order restored.
		m.Update(pressRune('K'))
		rows = m.Draft().Layout.Rows
		if len(rows) < 2 || !reflect.DeepEqual(rows[0], origRow0) || !reflect.DeepEqual(rows[1], origRow1) {
			t.Fatalf("expected 'K' to restore original order, got rows=%+v", rows)
		}
	})

	t.Run("Section 6 host override layer edits Sections 1-5 directly into hostOverrides.<host>", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"en\"\n}\n"
		deps, _, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
		m.Update(pressRune('6'))
		// Default host layer is "base" (index 0); press Right to switch editing layer to "claude".
		m.Update(pressCode(tea.KeyRight))
		// Switch to Section 4 (Theme) and change icons (fieldIdx=1 below theme.name) -> writes into hostOverrides.claude.theme.icons, NOT global theme.icons!
		m.Update(pressRune('4'))
		m.Update(pressCode(tea.KeyDown))  // fieldIdx 0 (theme.name) -> 1 (theme.icons)
		m.Update(pressCode(tea.KeyRight)) // unicode -> nerd
		d := m.Draft()
		if d.Theme.Icons != "" {
			t.Fatalf("expected global theme.icons untouched when editing claude host layer, got %q", d.Theme.Icons)
		}
		if d.HostOverrides["claude"] == nil || d.HostOverrides["claude"].Theme.Icons != "nerd" {
			t.Fatalf("expected hostOverrides.claude.theme.icons=nerd, got %+v", d.HostOverrides)
		}
	})

	t.Run("Section 7 customSegments edits label, timeoutMs, cacheTTLMs and prunes layout on delete", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n  \"layout\": {\"rows\": [{\"left\": [\"status\", \"custom:k8s\"]}]},\n  \"customSegments\": {\"k8s\": {\"command\": \"echo prod\", \"label\": \"k8s\", \"timeoutMs\": 500, \"cacheTTLMs\": 5000}}\n}\n"
		deps, _, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
		m.Update(pressRune('7'))

		// Cycle selected custom segment field to timeoutMs and edit via Enter + textinput, or adjust.
		// Sub-fields of selected custom segment: 0=command, 1=label, 2=timeoutMs, 3=cacheTTLMs.
		m.Update(pressCode(tea.KeyRight)) // label
		m.Update(pressCode(tea.KeyRight)) // timeoutMs
		m.Update(pressCode(tea.KeyEnter))
		for _, r := range "1200" {
			// Replace via Ctrl+A or clear — actually backspace existing "500" first
			_ = r
		}
		m.Update(pressCode(tea.KeyBackspace))
		m.Update(pressCode(tea.KeyBackspace))
		m.Update(pressCode(tea.KeyBackspace))
		for _, r := range "1200" {
			m.Update(pressRune(r))
		}
		m.Update(pressCode(tea.KeyEnter))
		if got := m.Draft().CustomSegments["k8s"].TimeoutMs; got != 1200 {
			t.Fatalf("expected customSegments.k8s.timeoutMs=1200, got %d", got)
		}

		// Delete k8s segment with 'x' -> MUST also remove "custom:k8s" from layout.rows!
		m.Update(pressRune('x'))
		if _, exists := m.Draft().CustomSegments["k8s"]; exists {
			t.Fatalf("expected k8s custom segment deleted")
		}
		for _, r := range m.Draft().Layout.Rows {
			for _, id := range append(append([]string{}, r.Left...), r.Right...) {
				if id == "custom:k8s" {
					t.Fatalf("expected custom:k8s pruned from layout.rows on segment delete, got %+v", m.Draft().Layout.Rows)
				}
			}
		}
	})

	t.Run("project mode validates merged global thresholds and warn stops at 1", func(t *testing.T) {
		// Global sets context.critical = 70.
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"en\",\n  \"thresholds\": {\"context\": {\"critical\": 70}}\n}\n"
		deps, _, cwd := setupStudioDeps(t, orig)
		// Workspace sets context.warn = 80 (which violates merged global critical=70!).
		wsPath := filepath.Join(cwd, ".agent-hud.jsonc")
		if err := os.WriteFile(wsPath, []byte("{\n  \"thresholds\": {\"context\": {\"warn\": 80}}\n}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Project: true, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})

		// Ctrl+S MUST reject saving because merged warn (80) > global critical (70).
		m.Update(pressCtrl('s'))
		v := plainView(m)
		if !strings.Contains(strings.ToLower(v), "warn") {
			t.Fatalf("expected merged threshold validation error on Ctrl+S in --project mode, got:\n%s", v)
		}

		// Decrementing warn all the way down MUST clamp at 1 (never 0 which reverts to 60%).
		m.Update(pressRune('5'))
		for i := 0; i < 25; i++ {
			m.Update(pressCode(tea.KeyLeft))
		}
		if got := m.Draft().Thresholds.Context.Warn; got < 1 {
			t.Fatalf("expected warn clamped >= 1 so it never snaps back to default 60, got %.1f", got)
		}
	})

	t.Run("all 7 sections stay within AltScreen height and width bounds with distinct Section 5 zh-CN labels", func(t *testing.T) {
		orig := "{\n  \"preset\": \"full\",\n  \"locale\": \"zh-CN\"\n}\n"
		deps, _, cwd := setupStudioDeps(t, orig)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}})
		if err != nil {
			t.Fatal(err)
		}
		for _, sz := range [][2]int{{120, 38}, {80, 36}, {120, 26}} {
			m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			for sec := '1'; sec <= '7'; sec++ {
				m.Update(pressRune(sec))
				v := plainView(m)
				lines := strings.Split(v, "\n")
				if len(lines) > sz[1] {
					t.Fatalf("size %dx%d sec %c: View height %d exceeds %d", sz[0], sz[1], sec, len(lines), sz[1])
				}
				for i, ln := range lines {
					if w := uniseg.StringWidth(ln); w > sz[0] {
						t.Fatalf("size %dx%d sec %c line %d: width %d exceeds %d: %q", sz[0], sz[1], sec, i, w, sz[0], ln)
					}
				}
			}
		}
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 38})
		m.Update(pressRune('5'))
		v5 := plainView(m)
		if !strings.Contains(v5, "上下文警告阈值") || !strings.Contains(v5, "上下文危急阈值") {
			t.Fatalf("expected distinct localized Warn and Critical labels in Section 5, got:\n%s", v5)
		}
	})
}

type failingSaveConfig struct {
	port.ConfigUseCase
}

func (f failingSaveConfig) SaveDraft(_ string, _ bool, _, _ config.Profile, _ string, _ bool) (string, error) {
	return "", errors.New("disk full")
}

func pumpWizardCmd(m tea.Model, cmd tea.Cmd) {
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0 && steps < 32; steps++ {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		msg := c()
		if msg == nil {
			continue
		}
		if _, isQuit := msg.(tea.QuitMsg); isQuit {
			continue
		}
		if batch, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, batch...)
			continue
		}
		_, next := m.Update(msg)
		if next != nil {
			queue = append(queue, next)
		}
	}
}

func TestReviewFixesWizardErrorsAndForeignEscReturn(t *testing.T) {
	tmp := t.TempDir()
	cfgStore := jsonc.NewStore(filepath.Join(tmp, "cfg"))
	tr, _ := i18n.NewEmbedTranslator("")
	prevSvc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)

	t.Run("save error does not silently quit with nil error", func(t *testing.T) {
		m := tui.NewWizardModel(tui.Deps{
			Config:     failingSaveConfig{ConfigUseCase: app.NewConfigService(cfgStore)},
			Preview:    prevSvc,
			Doctor:     stubDoctor{report: port.DoctorReport{Hosts: []port.HostCheck{{Host: "claude", Detected: true}}}},
			Wire:       &spyWire{},
			Translator: tr,
		}, tui.WizardOptions{CWD: tmp, Locale: "zh-CN", Env: map[string]string{}})

		cmd := m.SubmitStep5ForTest()
		if cmd != nil {
			if _, isQuit := cmd().(tea.QuitMsg); isQuit {
				t.Fatalf("expected save error NOT to quit immediately without showing error")
			}
		}
		if !strings.Contains(plainView(m), "disk full") {
			t.Fatalf("expected error message 'disk full' displayed in wizard view, got:\n%s", plainView(m))
		}
	})

	t.Run("Esc on foreign confirmation returns cleanly to Step 5 without infinite confirm loop", func(t *testing.T) {
		m := tui.NewWizardModel(tui.Deps{
			Config:  app.NewConfigService(cfgStore),
			Preview: prevSvc,
			Doctor: stubDoctor{report: port.DoctorReport{Hosts: []port.HostCheck{
				{Host: "claude", Detected: true},
				{Host: "agy", Detected: true, ForeignOwner: true},
			}}},
			Wire:       &spyWire{},
			Translator: tr,
		}, tui.WizardOptions{CWD: tmp, Locale: "zh-CN", ReducedMotion: true, Env: map[string]string{}})
		pumpWizardCmd(m, m.Init())
		m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})

		// Advance Steps 1..4 (7 fields: locale, hudLocale, preset, valueFormat, barStyle, icons, currency) to reach Step 5.
		for i := 0; i < 7; i++ {
			_, cmd := m.Update(pressCode(tea.KeyEnter))
			pumpWizardCmd(m, cmd)
		}
		// On Step 5 (claude=0, agy=1): move down to agy, toggle it with Space, then press Enter to submit.
		_, c1 := m.Update(pressCode(tea.KeyDown))
		pumpWizardCmd(m, c1)
		_, c2 := m.Update(pressCode(tea.KeySpace))
		pumpWizardCmd(m, c2)
		_, c3 := m.Update(pressCode(tea.KeyEnter))
		pumpWizardCmd(m, c3)
		if !m.ForeignConfirmOpen() {
			t.Fatalf("expected foreign confirmation modal open after completing Step 5 form (selected=%v view=%s)", m.SelectedHosts(), plainView(m))
		}
		// Press Esc -> closes modal and restores Step 5 form (non-empty and NOT re-opening modal on next key!).
		_, escCmd := m.Update(pressCode(tea.KeyEscape))
		pumpWizardCmd(m, escCmd)
		if m.ForeignConfirmOpen() {
			t.Fatalf("expected Esc to close foreign confirm modal")
		}
		// Send a navigation key -> MUST NOT re-open foreign confirmation modal!
		_, downCmd := m.Update(pressCode(tea.KeyDown))
		pumpWizardCmd(m, downCmd)
		if m.ForeignConfirmOpen() {
			t.Fatalf("Esc on foreign confirm trapped user in infinite re-confirm loop!")
		}
		v := plainView(m)
		if !strings.Contains(v, "agy") {
			t.Fatalf("expected Step 5 host list visible after Esc, got:\n%s", v)
		}
	})
}

func TestReviewFixesInspectPollGenLocaleFallbackQuotaAndResetText(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")

	stub := &stubInspectUseCase{
		sessions: []port.SessionSummary{{HostID: "claude", SessionID: "s1", AgeSec: 2}},
		reports: map[string]port.InspectReport{
			"claude:s1": {
				HostID:      "claude",
				SessionID:   "s1",
				CostEnabled: true,
				AgeSec:      2,
				State: hud.CanonicalState{
					HostID: "claude",
					Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
					Quotas: []hud.QuotaBucket{{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 72, HasPct: true}, ResetText: "1h30m"}},
					Cost:   &hud.CostInfo{SessionUSD: 0.64, HasSession: true},
				},
				Ledger: port.CostLedgerSummary{TodayUSD: 3.10, WeekUSD: 12.40, SessionCount: 2},
			},
		},
	}

	m := tui.NewInspectModel(tui.Deps{Inspect: stub, Translator: tr}, tui.InspectOptions{
		CWD:    "/repo",
		Locale: "zh-CN",
		Env:    map[string]string{"LANG": "en_US.UTF-8"},
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.Update(pressRune('5')) // Quota/Cost/Env filter

	v := plainView(m)
	if !strings.Contains(v, "会话详情检查器") {
		t.Fatalf("expected InspectOptions.Locale=zh-CN to override LANG=en_US, got:\n%s", v)
	}
	if !strings.Contains(v, "1h30m") || !strings.Contains(v, "72%") {
		t.Fatalf("expected fallback to State.Quotas with ResetText 1h30m, got:\n%s", v)
	}
	if !strings.Contains(v, "0.64") {
		t.Fatalf("expected SessionUSD $0.64 rendered in Quota/Cost card, got:\n%s", v)
	}

	// Verify toggling 'p' off and on increments poll generation so stale tick is ignored.
	gen1 := m.PollGen()
	m.Update(pressRune('p')) // pause
	m.Update(pressRune('p')) // resume
	gen2 := m.PollGen()
	if gen2 <= gen1 {
		t.Fatalf("expected PollGen to advance across pause/resume to prevent timer doubling: %d -> %d", gen1, gen2)
	}
}
