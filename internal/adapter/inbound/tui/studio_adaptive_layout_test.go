package tui_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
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

// extractBoxPanels extracts bordered preview boxes from a plain Studio view.
// Each panel is returned as its slice of inner lines (excluding top/bottom border).
func extractBoxPanels(plain string) [][]string {
	lines := strings.Split(plain, "\n")
	var panels [][]string
	var cur []string
	inBox := false
	var closePrefix string
	for _, ln := range lines {
		tr := strings.TrimSpace(ln)
		if !inBox {
			if strings.HasPrefix(tr, "╭") && strings.HasSuffix(tr, "╮") {
				inBox = true
				closePrefix = "╰"
				cur = nil
				continue
			}
			if strings.HasPrefix(tr, "┌") && strings.HasSuffix(tr, "┐") {
				inBox = true
				closePrefix = "└"
				cur = nil
				continue
			}
			continue
		}
		if strings.HasPrefix(tr, closePrefix) {
			panels = append(panels, cur)
			inBox = false
			cur = nil
			continue
		}
		if strings.HasPrefix(tr, "│") && strings.HasSuffix(tr, "│") {
			inner := strings.TrimSuffix(strings.TrimPrefix(tr, "│"), "│")
			cur = append(cur, inner)
		}
	}
	return panels
}

func TestStudioBuiltInModulesQuotaMutexAndSeparatorPresets(t *testing.T) {
	// 1. BuiltInModules includes sandbox, quota:primary, quota:secondary.
	for _, want := range []string{"sandbox", "quota:primary", "quota:secondary"} {
		if !slices.Contains(tui.BuiltInModules, want) {
			t.Errorf("BuiltInModules missing %q: %v", want, tui.BuiltInModules)
		}
	}
	// 2. SeparatorPresets puts double-space "  " first.
	if len(tui.SeparatorPresets) == 0 || tui.SeparatorPresets[0] != "  " {
		t.Errorf("SeparatorPresets[0] = %q, want \"  \" (all=%v)", tui.SeparatorPresets[0], tui.SeparatorPresets)
	}

	// 3. Quota vs quota:primary/quota:secondary mutual exclusion.
	deps, _, cwd := setupStudioDeps(t, `{"preset": "full", "locale": "en"}`)
	m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}, ReducedMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(pressRune('2'))

	// Default full preset places quota:primary and quota:secondary -> legacy "quota" MUST be rejected!
	if _, _, placed := m.ModulePlacement("quota"); !placed {
		t.Errorf("ModulePlacement(\"quota\") = false while quota:primary/quota:secondary are placed, want true (mutex)")
	}
	if m.TryAddPaletteModule("quota") {
		t.Fatalf("TryAddPaletteModule(\"quota\") must reject mixing with quota:primary/quota:secondary")
	}

	// Load explicit single-quota row -> quota:primary and quota:secondary MUST be rejected!
	depsLegacy, _, cwdLegacy := setupStudioDeps(t, `{"layout":{"rows":[{"left":["model"],"right":["quota"]}]}}`)
	mLeg, err := tui.NewStudioModel(depsLegacy, tui.StudioOptions{CWD: cwdLegacy, Env: map[string]string{}, ReducedMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	mLeg.Update(pressRune('2'))
	for _, splitID := range []string{"quota:primary", "quota:secondary"} {
		if _, _, placed := mLeg.ModulePlacement(splitID); !placed {
			t.Errorf("ModulePlacement(%q) = false while legacy quota is placed, want true (mutex)", splitID)
		}
		if mLeg.TryAddPaletteModule(splitID) {
			t.Fatalf("TryAddPaletteModule(%q) must reject mixing with legacy quota", splitID)
		}
	}
}

func TestStudioSparseNarrowEditingInvalidMovesAndPresetReset(t *testing.T) {
	t.Run("viewing_narrow_and_invalid_boundary_moves_do_not_materialize_rows", func(t *testing.T) {
		deps, _, cwd := setupStudioDeps(t, `{"preset": "full", "locale": "en"}`)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}, ReducedMotion: true})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(pressRune('2'))

		// Boundary invalid moves on wide: row 0 move up ('K'), chip 0 reorder left ('[').
		m.Update(pressRune('K'))
		m.Update(pressRune('['))
		if d := m.Draft(); len(d.Layout.Rows) != 0 || d.ExplicitWideRows {
			t.Fatalf("invalid wide boundary moves materialized rows: rows=%v explicitWide=%v", d.Layout.Rows, d.ExplicitWideRows)
		}

		// Switch to narrow ('m') and attempt boundary moves ('K' on row 0, '[' on chip 0).
		m.Update(pressRune('m'))
		m.Update(pressRune('K'))
		m.Update(pressRune('['))
		if d := m.Draft(); len(d.Layout.Narrow.Rows) != 0 || d.ExplicitNarrowRows {
			t.Fatalf("viewing narrow + invalid boundary moves materialized narrow rows: rows=%v explicitNarrow=%v", d.Layout.Narrow.Rows, d.ExplicitNarrowRows)
		}

		// Single-row preset ('zen'): '-' delete row on 1-row matrix must NOT materialize rows.
		depsZen, _, cwdZen := setupStudioDeps(t, `{"preset": "zen", "locale": "en"}`)
		mZen, err := tui.NewStudioModel(depsZen, tui.StudioOptions{CWD: cwdZen, Env: map[string]string{}, ReducedMotion: true})
		if err != nil {
			t.Fatal(err)
		}
		mZen.Update(pressRune('2'))
		mZen.Update(pressRune('-'))
		if d := mZen.Draft(); len(d.Layout.Rows) != 0 || d.ExplicitWideRows {
			t.Fatalf("delete on 1-row zen matrix materialized rows: rows=%v explicitWide=%v", d.Layout.Rows, d.ExplicitWideRows)
		}
	})

	t.Run("legacy_wide_only_config_narrow_edit_inherits_custom_project_and_persists", func(t *testing.T) {
		legacyJSONC := `{
  "locale": "en",
  "layout": {
    "rows": [
      {"left": ["model", "custom:project"]}
    ]
  },
  "customSegments": {
    "project": {"command": "echo core", "label": ""}
  }
}`
		deps, cfgPath, cwd := setupStudioDeps(t, legacyJSONC)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}, ReducedMotion: true})
		if err != nil {
			t.Fatal(err)
		}
		m.Update(pressRune('2'))
		// Switch to narrow rows editor.
		m.Update(pressRune('m'))
		// Invalid boundary move must NOT materialize narrow rows yet.
		m.Update(pressRune('['))
		if len(m.Draft().Layout.Narrow.Rows) != 0 {
			t.Fatalf("invalid move materialized narrow rows prematurely: %+v", m.Draft().Layout.Narrow.Rows)
		}
		// First legal edit: add "context" from palette to narrow row.
		if !m.TryAddPaletteModule("context") {
			t.Fatal("expected TryAddPaletteModule(\"context\") to succeed on narrow row")
		}
		d := m.Draft()
		if !d.ExplicitNarrowRows || len(d.Layout.Narrow.Rows) == 0 {
			t.Fatalf("expected explicit narrow rows after legal edit, got %+v", d.Layout.Narrow)
		}
		if !slices.Contains(d.Layout.Narrow.Rows[0].Left, "custom:project") {
			t.Fatalf("narrow edit lost inherited custom:project from legacy layout.rows: %+v", d.Layout.Narrow.Rows)
		}

		// Save to disk via Ctrl+S, reload from real jsonc.Store, verify Narrow.Rows contains custom:project,
		// and preview at 80 cols with StateOverride{Custom: {"project": "core"}}!
		m.Update(pressCtrl('s'))
		store := jsonc.NewStore(filepath.Dir(cfgPath))
		reloaded, _, err := store.LoadEffective(cwd, "")
		if err != nil {
			t.Fatalf("LoadEffective after save: %v", err)
		}
		if !reloaded.ExplicitNarrowRows || len(reloaded.Layout.Narrow.Rows) == 0 ||
			!slices.Contains(reloaded.Layout.Narrow.Rows[0].Left, "custom:project") {
			t.Fatalf("reloaded Narrow.Rows missing custom:project: explicit=%v rows=%+v", reloaded.ExplicitNarrowRows, reloaded.Layout.Narrow.Rows)
		}
		out, err := deps.Preview.Preview(context.Background(), port.PreviewRequest{
			HostID: "claude",
			Width:  80,
			CWD:    cwd,
			StateOverride: &hud.CanonicalState{
				HostID:  "claude",
				Model:   hud.ModelInfo{DisplayName: "Opus 4.6"},
				Context: hud.MetricRatio{UsedPct: 40, HasPct: true},
				Custom:  map[string]string{"project": "core"},
			},
		})
		if err != nil {
			t.Fatalf("Preview 80 cols: %v", err)
		}
		plain := layout.SanitizeText(string(out))
		if !strings.Contains(plain, "core") {
			t.Errorf("80-col preview missing inherited custom:project value 'core': %q", plain)
		}
	})

	t.Run("section1_and_section6_preset_switch_clears_explicit_rows_hideSegments_and_flags", func(t *testing.T) {
		initCfg := `{
  "preset": "full",
  "locale": "en",
  "layout": {
    "rows": [{"left": ["model"]}],
    "narrow": {"rows": [{"left": ["model"]}], "hideSegments": ["git"]}
  },
  "hostOverrides": {
    "pi": {
      "preset": "full",
      "layout": {
        "rows": [{"left": ["model"]}],
        "narrow": {"rows": [{"left": ["model"]}], "hideSegments": ["cache"]}
      }
    }
  }
}`
		deps, _, cwd := setupStudioDeps(t, initCfg)
		m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}, ReducedMotion: true})
		if err != nil {
			t.Fatal(err)
		}

		// Section 1: switch base preset full -> compact.
		m.Update(pressRune('1'))
		m.Update(pressCode(tea.KeyRight))
		d := m.Draft()
		if d.Preset != "compact" || len(d.Layout.Rows) != 0 || len(d.Layout.Narrow.Rows) != 0 ||
			d.Layout.Narrow.HideSegments != nil || d.ExplicitWideRows || d.ExplicitNarrowRows || d.ExplicitHideSegments {
			t.Fatalf("Section 1 preset switch did not clear explicit rows/hide/flags: %+v", d.Layout)
		}

		// Section 6: select pi host layer (0=base, 1=claude, 2=agy, 3=pi), switch preset full -> compact.
		m.Update(pressRune('6'))
		m.Update(pressCode(tea.KeyRight)) // claude
		m.Update(pressCode(tea.KeyRight)) // agy
		m.Update(pressCode(tea.KeyRight)) // pi
		m.Update(pressCode(tea.KeyDown))  // fieldIdx 1 = host preset override
		m.Update(pressCode(tea.KeyRight)) // full -> compact
		piOv := m.Draft().HostOverrides["pi"]
		if piOv == nil || piOv.Preset != "compact" || len(piOv.Layout.Rows) != 0 || len(piOv.Layout.Narrow.Rows) != 0 ||
			piOv.Layout.Narrow.HideSegments != nil || piOv.ExplicitWideRows || piOv.ExplicitNarrowRows || piOv.ExplicitHideSegments {
			t.Fatalf("Section 6 preset switch did not clear host explicit rows/hide/flags: %+v", piOv)
		}
	})
}

func TestPreviewDockNoSecondaryRightClipAcrossWidths(t *testing.T) {
	deps, _, cwd := setupStudioDeps(t, `{"preset": "full", "locale": "en"}`)
	m, err := tui.NewStudioModel(deps, tui.StudioOptions{
		CWD:           cwd,
		Env:           map[string]string{},
		ReducedMotion: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Switch preview host to "agy" (claude -> agy with one 'h').
	m.Update(pressRune('h'))
	if got := m.PreviewState().Host(); got != "agy" {
		t.Fatalf("expected preview host=agy, got %q", got)
	}

	// 1a. Normal single-panel viewports (80x32, 90x32): auto-switch to single-panel Tab mode,
	//     BOTH Wide Tab (5 rows) and Narrow Tab (5 rows) match Preview(effReqW) with zero secondary clip!
	for _, tc := range []struct {
		w, h            int
		effWideW        int
		effNarrowW      int
		wantWideTitle   string
		wantNarrowTitle string
		wantAvgEn       bool
	}{
		{80, 32, 76, 76, "Wide 76 (120)", "Narrow 76 (80)", false},
		{90, 32, 86, 80, "Wide 86 (120)", "Narrow 80", true},
	} {
		t.Run("normal_single_"+string(rune('0'+tc.w/10)), func(t *testing.T) {
			m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			// Ensure CompactTab == 0 (Wide)
			for m.PreviewState().CompactTab != 0 {
				m.Update(pressRune('t'))
			}
			vWide := plainView(m)
			assertViewportInvariants(t, "Studio-SingleWide", m, tc.w, tc.h, "[1-7]")
			if !strings.Contains(vWide, tc.wantWideTitle) {
				t.Errorf("%dx%d Wide tab missing tightened title %q:\n%s", tc.w, tc.h, tc.wantWideTitle, vWide)
			}
			panelsWide := extractBoxPanels(vWide)
			if len(panelsWide) == 0 || len(panelsWide[0]) != 5 {
				t.Fatalf("%dx%d Wide tab expected 5 Agy rows in preview box, got %d panels (first=%v)\n%s", tc.w, tc.h, len(panelsWide), panelsWide, vWide)
			}
			wideText := strings.Join(panelsWide[0], "\n")
			wantNeedles := []string{"Gemini 3 Pro", "420k/1M", "1h47m", "sandbox ON", "mcp:codegraph", "⚡ 92"}
			if tc.wantAvgEn {
				wantNeedles = append(wantNeedles, "avg 78")
			}
			for _, want := range wantNeedles {
				if !strings.Contains(wideText, want) {
					t.Errorf("%dx%d Wide tab clipped %q:\n%s", tc.w, tc.h, want, wideText)
				}
			}
			// Verify exact zero secondary horizontal clip against PreviewService at effWideW.
			refWide, _ := deps.Preview.Preview(context.Background(), port.PreviewRequest{HostID: "agy", Width: tc.effWideW, CWD: cwd})
			for i, rawRefLn := range strings.Split(strings.TrimSuffix(string(refWide), "\n"), "\n") {
				refLn := layout.SanitizeText(rawRefLn)
				if strings.TrimSpace(panelsWide[0][i]) != strings.TrimSpace(refLn) {
					t.Errorf("%dx%d Wide row %d drifted from Preview(width=%d):\ngot:  %q\nwant: %q", tc.w, tc.h, i, tc.effWideW, panelsWide[0][i], refLn)
				}
			}

			// Switch to CompactTab == 1 (Narrow)
			m.Update(pressRune('t'))
			vNarrow := plainView(m)
			assertViewportInvariants(t, "Studio-SingleNarrow", m, tc.w, tc.h, "[1-7]")
			if !strings.Contains(vNarrow, tc.wantNarrowTitle) {
				t.Errorf("%dx%d Narrow tab missing title %q:\n%s", tc.w, tc.h, tc.wantNarrowTitle, vNarrow)
			}
			panelsNarrow := extractBoxPanels(vNarrow)
			if len(panelsNarrow) == 0 || len(panelsNarrow[0]) != 5 {
				t.Fatalf("%dx%d Narrow tab expected 5 Agy rows, got %v\n%s", tc.w, tc.h, panelsNarrow, vNarrow)
			}
			narrowText := strings.Join(panelsNarrow[0], "\n")
			for _, want := range wantNeedles {
				if !strings.Contains(narrowText, want) {
					t.Errorf("%dx%d Narrow tab clipped %q:\n%s", tc.w, tc.h, want, narrowText)
				}
			}
			// Reset back to Tab 0 for next test case.
			for m.PreviewState().CompactTab != 0 {
				m.Update(pressRune('t'))
			}
		})
	}

	// 1b. Normal dual-panel viewports (120x36, 124x36): Wide panel ALL 4 rows + Narrow panel ALL 5 rows!
	for _, tc := range []struct {
		w, h          int
		wantWideTitle string
	}{
		{120, 36, "Wide 116 (120)"},
		{124, 36, "Wide 120"},
	} {
		t.Run("normal_dual_"+string(rune('0'+tc.w/100)), func(t *testing.T) {
			m.Update(tea.WindowSizeMsg{Width: tc.w, Height: tc.h})
			v := plainView(m)
			assertViewportInvariants(t, "Studio-Dual", m, tc.w, tc.h, "[1-7]")
			if !strings.Contains(v, tc.wantWideTitle) || !strings.Contains(v, "Narrow 80") {
				t.Errorf("%dx%d missing dual titles (%q / Narrow 80):\n%s", tc.w, tc.h, tc.wantWideTitle, v)
			}
			panels := extractBoxPanels(v)
			if len(panels) < 2 {
				t.Fatalf("%dx%d expected 2 dual preview panels, got %d:\n%s", tc.w, tc.h, len(panels), v)
			}
			if len(panels[0]) != 4 {
				t.Errorf("%dx%d Wide panel expected 4 Agy rows, got %d:\n%s", tc.w, tc.h, len(panels[0]), strings.Join(panels[0], "\n"))
			}
			if len(panels[1]) != 5 {
				t.Errorf("%dx%d Narrow panel expected 5 Agy rows, got %d:\n%s", tc.w, tc.h, len(panels[1]), strings.Join(panels[1], "\n"))
			}
			for idx, panel := range panels[:2] {
				txt := strings.Join(panel, "\n")
				for _, want := range []string{"Gemini 3 Pro", "420k/1M", "1h47m", "4d", "5d", "avg 78", "sandbox ON", "mcp:codegraph"} {
					if !strings.Contains(txt, want) {
						t.Errorf("%dx%d panel[%d] clipped %q:\n%s", tc.w, tc.h, idx, want, txt)
					}
				}
			}
		})
	}

	// 2. Restricted single-panel height (80x20, maxContentLines==3): HeightBudget triggers domain
	//    vertical budget keeping R1(identity), R2(metrics), and R5(bottom: mcp/sandbox/speed)!
	//    Also verify zh-CN 80x20 & 80x32 retain full "avg 78" alongside 沙箱 ON!
	t.Run("restricted_80x20_height_budget_protects_bottom_row", func(t *testing.T) {
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
		v := plainView(m)
		assertViewportInvariants(t, "Studio-80x20", m, 80, 20, "[1-7]")
		panels := extractBoxPanels(v)
		if len(panels) == 0 {
			t.Fatalf("80x20 expected preview panel, got view:\n%s", v)
		}
		boxLines := panels[0]
		if len(boxLines) != 3 {
			t.Fatalf("80x20 expected 3 vertical-budgeted preview lines, got %d:\n%s", len(boxLines), strings.Join(boxLines, "\n"))
		}
		boxText := strings.Join(boxLines, "\n")
		for _, want := range []string{"Gemini 3 Pro", "420k/1M", "mcp:codegraph", "sandbox ON", "⚡ 92"} {
			if !strings.Contains(boxText, want) {
				t.Errorf("80x20 vertical-budgeted preview missing protected %q:\n%s", want, boxText)
			}
		}

		// zh-CN 80x32 & 80x20 keep full "avg 78" at effReqW=76!
		depsZh, _, cwdZh := setupStudioDeps(t, `{"preset": "full", "locale": "zh-CN"}`)
		mZh, err := tui.NewStudioModel(depsZh, tui.StudioOptions{CWD: cwdZh, Env: map[string]string{}, ReducedMotion: true})
		if err != nil {
			t.Fatal(err)
		}
		mZh.Update(pressRune('h')) // agy
		for _, sz := range [][2]int{{80, 32}, {80, 20}} {
			mZh.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
			vZh := plainView(mZh)
			assertViewportInvariants(t, "Studio-zhCN", mZh, sz[0], sz[1], "[1-7]")
			pZh := extractBoxPanels(vZh)
			if len(pZh) == 0 {
				t.Fatalf("zh-CN %dx%d missing preview panel", sz[0], sz[1])
			}
			txtZh := strings.Join(pZh[0], "\n")
			for _, want := range []string{"Gemini 3 Pro", "420k/1M", "mcp:codegraph", "沙箱 ON", "avg 78"} {
				if !strings.Contains(txtZh, want) {
					t.Errorf("zh-CN %dx%d missing %q:\n%s", sz[0], sz[1], want, txtZh)
				}
			}
		}
	})

	// 3. Tiny viewport (16x10): independent physical bounds + no crash + closed ANSI/OSC-8.
	t.Run("tiny_16x10_safe_bounds", func(t *testing.T) {
		m.Update(tea.WindowSizeMsg{Width: 16, Height: 10})
		assertViewportInvariants(t, "Studio-Tiny-16x10", m, 16, 10, "[1-7]")
	})
}

func TestStudioSection5CostEnabledTriStateAndLivePreview(t *testing.T) {
	deps, _, cwd := setupStudioDeps(t, `{"preset": "full", "locale": "en"}`)
	m, err := tui.NewStudioModel(deps, tui.StudioOptions{CWD: cwd, Env: map[string]string{}, ReducedMotion: true})
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 124, Height: 36})

	// Default cost.enabled is nil (effective false) -> live preview MUST NOT show $0.48.
	if strings.Contains(plainView(m), "$0.48") {
		t.Fatalf("default cost.enabled=false preview should hide $0.48")
	}

	// Switch to Section 5 and navigate to cost.enabled (field 6, right after 6 threshold fields 0..5).
	m.Update(pressRune('5'))
	for i := 0; i < 6; i++ {
		m.Update(pressCode(tea.KeyDown))
	}
	v5 := plainView(m)
	if !strings.Contains(v5, "cost.enabled") {
		t.Fatalf("Section 5 missing cost.enabled field:\n%s", v5)
	}

	// Cycle right: nil (inherit) -> true -> live preview MUST immediately show $0.48!
	m.Update(pressCode(tea.KeyRight))
	if d := m.Draft(); d.Cost.Enabled == nil || !*d.Cost.Enabled {
		t.Fatalf("expected cost.enabled=true after 1st Right, got %v", d.Cost.Enabled)
	}
	if !strings.Contains(plainView(m), "$0.48") {
		t.Fatalf("live preview did not show $0.48 when cost.enabled=true:\n%s", plainView(m))
	}

	// Cycle right: true -> false -> live preview MUST hide $0.48!
	m.Update(pressCode(tea.KeyRight))
	if d := m.Draft(); d.Cost.Enabled == nil || *d.Cost.Enabled {
		t.Fatalf("expected cost.enabled=false after 2nd Right, got %v", d.Cost.Enabled)
	}
	if strings.Contains(plainView(m), "$0.48") {
		t.Fatalf("live preview still showed $0.48 when cost.enabled=false")
	}

	// Backspace/u resets explicit false -> nil (inherit).
	m.Update(pressRune('u'))
	if d := m.Draft(); d.Cost.Enabled != nil {
		t.Fatalf("expected cost.enabled=nil after 'u' inherit reset, got %v", *d.Cost.Enabled)
	}
}

func TestMotionFourHostSemanticConsistency(t *testing.T) {
	anim := tui.LoadAnimator{Enabled: true, ReducedMotion: false, Step: 15}

	// 1. Agy: 4 quota buckets (Gemini + 3P), sandbox ON, named MCP, SpeedInfo, full workspace path.
	stAgy := anim.BuildStateOverride("agy", 120)
	if stAgy == nil {
		t.Fatal("expected non-nil Agy dynamic state")
	}
	if len(stAgy.Quotas) != 4 {
		t.Errorf("Agy dynamic quotas len = %d, want 4", len(stAgy.Quotas))
	}
	if stAgy.Env == nil || !stAgy.Env.SandboxKnown || !stAgy.Env.SandboxOn {
		t.Errorf("Agy dynamic env expected SandboxKnown && SandboxOn, got %+v", stAgy.Env)
	}
	if stAgy.MCP == nil || len(stAgy.MCP.UsedServers) == 0 {
		t.Errorf("Agy dynamic MCP expected named UsedServers, got %+v", stAgy.MCP)
	}
	if stAgy.Speed == nil || stAgy.Speed.CurrentTokSec <= 0 {
		t.Errorf("Agy dynamic expected full SpeedInfo, got %+v", stAgy.Speed)
	}
	if stAgy.Workspace.ProjectDir == "" || stAgy.Workspace.HomeDir == "" {
		t.Errorf("Agy dynamic expected full ProjectDir + HomeDir for ~/workspace/agent-hud, got %+v", stAgy.Workspace)
	}

	// 2. Claude & Pi: NO sandbox, named MCP, full SpeedInfo, silent status (no CycleMode/VimMode).
	for _, host := range []string{"claude", "pi"} {
		st := anim.BuildStateOverride(host, 120)
		if st == nil {
			t.Fatalf("%s dynamic state nil", host)
		}
		if st.Env != nil && st.Env.SandboxKnown {
			t.Errorf("%s dynamic state must not report SandboxKnown=true", host)
		}
		if st.MCP == nil || len(st.MCP.UsedServers) == 0 {
			t.Errorf("%s dynamic MCP missing named UsedServers: %+v", host, st.MCP)
		}
		if st.Speed == nil || st.Speed.CurrentTokSec <= 0 {
			t.Errorf("%s dynamic missing SpeedInfo: %+v", host, st.Speed)
		}
		if st.Status.CycleMode != "" || st.Status.VimMode != "" {
			t.Errorf("%s dynamic status should stay silent (no CycleMode/VimMode), got %+v", host, st.Status)
		}
	}

	// 3. Codex: sandbox known, host version 0.174.0, retains real tool + named MCP example.
	stCodex := anim.BuildStateOverride("codex", 120)
	if stCodex == nil || stCodex.Env == nil || !stCodex.Env.SandboxKnown {
		t.Errorf("Codex dynamic expected SandboxKnown, got %+v", stCodex)
	}
	if stCodex.Session == nil || stCodex.Session.HostVersion != "0.174.0" {
		t.Errorf("Codex dynamic expected HostVersion 0.174.0, got %+v", stCodex.Session)
	}
	if len(stCodex.Tools) == 0 || stCodex.MCP == nil || len(stCodex.MCP.UsedServers) == 0 {
		t.Errorf("Codex dynamic expected real tool + named MCP example, tools=%+v mcp=%+v", stCodex.Tools, stCodex.MCP)
	}
}

func TestWizardCostEnabledAndPreservesExistingGlobalLayout(t *testing.T) {
	tmp := t.TempDir()
	cfgDir := filepath.Join(tmp, "cfg")
	cwd := filepath.Join(tmp, "ws")
	_ = os.MkdirAll(cfgDir, 0o700)
	_ = os.MkdirAll(cwd, 0o700)

	existingRows := []config.RowSpec{{Left: []string{"model", "custom:team"}}}
	origCfg := `{
  "preset": "full",
  "locale": "en",
  "layout": {
    "rows": [{"left": ["model", "custom:team"]}]
  }
}`
	if err := os.WriteFile(filepath.Join(cfgDir, "config.jsonc"), []byte(origCfg), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgStore := jsonc.NewStore(cfgDir)
	tr, _ := i18n.NewEmbedTranslator("")
	prevSvc := app.NewPreviewService(cfgStore, layout.NewBuilder(tr), ansi.NewEmitter(), tr)
	cfgSvc := app.NewConfigService(cfgStore)

	m := tui.NewWizardModel(tui.Deps{
		Config:     cfgSvc,
		Preview:    prevSvc,
		Doctor:     stubDoctor{report: port.DoctorReport{}},
		Wire:       &spyWire{},
		Translator: tr,
	}, tui.WizardOptions{CWD: cwd, Locale: "en", Env: map[string]string{}, ReducedMotion: true})

	// Step 4 view must expose cost.enabled switch/guidance!
	pumpWizardCmd(m, m.Init())
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	// Advance Steps 1..3 (5 fields: locale, hudLocale, preset, valueFormat, barStyle) + icons -> Step 4 currency field.
	for i := 0; i < 6; i++ {
		_, cmd := m.Update(pressCode(tea.KeyEnter))
		pumpWizardCmd(m, cmd)
	}
	vStep4 := plainView(m)
	if !strings.Contains(vStep4, "cost.enabled") {
		t.Errorf("Wizard Step 4 missing cost.enabled control/prompt:\n%s", vStep4)
	}
	// Toggle cost.enabled live with 'c' on Step 4 -> persists true without clobbering existing global layout!
	_, cCmd := m.Update(pressRune('c'))
	pumpWizardCmd(m, cCmd)

	// Saving from Wizard MUST preserve existing explicit global layout.rows AND save cost.enabled=true!
	m.SubmitStep5ForTest()
	reloaded, _, err := cfgStore.LoadEffective(cwd, "")
	if err != nil {
		t.Fatalf("LoadEffective after wizard save: %v", err)
	}
	if !reflect.DeepEqual(reloaded.Layout.Rows, existingRows) {
		t.Fatalf("Wizard clobbered existing global layout.rows: got %+v, want %+v", reloaded.Layout.Rows, existingRows)
	}
	if !reloaded.CostEnabled() {
		t.Fatalf("Wizard Step 4 'c' toggle did not persist cost.enabled=true")
	}
	_ = uniseg.StringWidth("")
}
