package uitree_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/uitree"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestDualEmittersEstimatedContextZeroOverflow(t *testing.T) {
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}
	b := layout.NewBuilder(tr)
	ansiEm := ansi.NewEmitter()
	treeEm := uitree.NewEmitter()

	estCtx := hud.MetricRatio{
		Used:      61_400,
		Limit:     512_000,
		HasLimit:  true,
		UsedPct:   12.0,
		HasPct:    true,
		Estimated: true,
	}

	makeState := func(width int, crowded bool) hud.CanonicalState {
		st := hud.CanonicalState{
			HostID:      "codex",
			WidthBudget: width,
			Status:      hud.AgentStatus{State: "working"},
			Model:       hud.ModelInfo{ID: "gpt-5.4", DisplayName: "GPT-5.4", Effort: "high"},
			Context:     estCtx,
			Workspace: hud.WorkspaceInfo{
				CWD:         "/Users/dev/workspace/agent-hud",
				ProjectName: "agent-hud",
			},
			Git: &hud.GitInfo{Branch: "main", Modified: 2},
			Quotas: []hud.QuotaBucket{
				{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 35, HasPct: true}, ResetText: "2h"},
			},
			DurationSec: 185,
			Session:     &hud.SessionMeta{HostVersion: "0.174.0"},
		}
		if crowded {
			// Crowded 80-col row to force L4 stripDetails.
			st.Model.DisplayName = "GPT-5.4-Long-Model-Name"
			st.Workspace.ProjectName = "very-long-workspace-project-name"
			st.Git.Branch = "feature/very-long-branch-name-that-forces-l4"
			st.Tokens = &hud.TokenStats{Total: 150_000, Input: 120_000, Output: 30_000, CacheRead: 90_000, CacheRatio: &hud.MetricRatio{UsedPct: 75, HasPct: true}}
			st.Speed = &hud.SpeedInfo{CurrentTokSec: 125.4}
		}
		return st
	}

	presets := []string{"full", "compact", "minimal", "zen"}
	viewports := []struct {
		name      string
		width     int
		crowded   bool
		wantTilde bool
		wantFrac  bool
	}{
		{"wide_120", 120, false, true, true},
		{"narrow_80_ample", 80, false, true, true},
		{"l4_strip_details_80", 80, true, true, false},
		{"tiny_64", 64, false, true, false},
	}

	for _, presetName := range presets {
		prof, err := config.PresetProfile(presetName)
		if err != nil {
			t.Fatalf("PresetProfile(%s): %v", presetName, err)
		}
		theme := prof.EffectiveTheme()

		for _, vp := range viewports {
			t.Run(presetName+"_"+vp.name, func(t *testing.T) {
				st := makeState(vp.width, vp.crowded)
				ir := b.Build(st, prof, vp.width)

				// 1. ANSI emitter checks: zero overflow, zero trailing spaces, expected ~12% / fraction semantics.
				ansiBytes, err := ansiEm.Emit(ir, theme, vp.width)
				if err != nil {
					t.Fatalf("ansi.Emit failed: %v", err)
				}
				ansiText := strings.TrimSuffix(string(ansiBytes), "\n")
				ansiLines := strings.Split(ansiText, "\n")
				if len(ansiLines) == 0 {
					t.Fatalf("ansi.Emit produced empty output")
				}
				var ansiJoined strings.Builder
				for i, ln := range ansiLines {
					plain := layout.SanitizeText(ln)
					if strings.HasSuffix(plain, " ") {
						t.Errorf("ANSI line %d has trailing space: %q", i, plain)
					}
					if w := layout.MeasureVisibleWidth(plain); w > vp.width {
						t.Errorf("ANSI line %d overflows width %d (got %d): %q", i, vp.width, w, plain)
					}
					ansiJoined.WriteString(plain)
					ansiJoined.WriteByte('\n')
				}
				allANSI := ansiJoined.String()
				if vp.wantTilde && !strings.Contains(allANSI, "~12%") {
					t.Errorf("ANSI missing ~12%% in output:\n%s", allANSI)
				}
				if vp.name == "wide_120" || (vp.name == "narrow_80_ample" && (presetName == "minimal" || presetName == "zen")) {
					if !strings.Contains(allANSI, "~61.4k/512k") {
						t.Errorf("ANSI missing ~61.4k/512k fraction for %s/%s:\n%s", presetName, vp.name, allANSI)
					}
				}
				if vp.name == "tiny_64" && strings.Contains(allANSI, "~61.4k/512k") {
					t.Errorf("ANSI tiny 64 must strip fraction, got:\n%s", allANSI)
				}

				// 2. Codex UiTree emitter checks: valid protocol JSON, zero overflow per row, matching ~12%.
				treeBytes, err := treeEm.Emit(ir, theme, vp.width)
				if err != nil {
					t.Fatalf("uitree.Emit failed: %v", err)
				}
				assertOnlyProtocolKeys(t, treeBytes)
				assertNoOrphanSeparatorsInTree(t, treeBytes)

				var root map[string]any
				if err := json.Unmarshal(treeBytes, &root); err != nil {
					t.Fatalf("invalid UiTree JSON: %v", err)
				}
				treeFlat := flattenUiTreeNodeText(root)
				if vp.wantTilde && !strings.Contains(treeFlat, "~12%") {
					t.Errorf("UiTree missing ~12%% in output: %q", treeFlat)
				}
				if vp.name == "tiny_64" && strings.Contains(treeFlat, "~61.4k/512k") {
					t.Errorf("UiTree tiny 64 must strip fraction: %q", treeFlat)
				}
				// Verify every rendered UiTree row fits within viewport width.
				var checkRows func(node map[string]any)
				checkRows = func(node map[string]any) {
					typ, _ := node["type"].(string)
					if typ == "row" {
						// Check top-level visual rows only (exclude nested compact inline rows already measured inside parent).
						w := measureUiTreeRowWidth(node)
						if w > vp.width {
							t.Errorf("UiTree row width %d > viewport %d: %q", w, vp.width, flattenUiTreeNodeText(node))
						}
						return
					}
					if kids, ok := node["children"].([]any); ok {
						for _, k := range kids {
							if km, ok := k.(map[string]any); ok {
								checkRows(km)
							}
						}
					}
				}
				checkRows(root)
			})
		}
	}
}

func measureUiTreeRowWidth(node map[string]any) int {
	typ, _ := node["type"].(string)
	switch typ {
	case "text":
		return layout.MeasureVisibleWidth(flattenUiTreeNodeText(node))
	case "row":
		gap := 0
		if props, ok := node["props"].(map[string]any); ok {
			if g, ok := props["gap"].(float64); ok && g > 0 {
				gap = int(g)
			}
		}
		kids, _ := node["children"].([]any)
		total := 0
		count := 0
		for _, k := range kids {
			km, ok := k.(map[string]any)
			if !ok {
				continue
			}
			w := measureUiTreeRowWidth(km)
			if w == 0 {
				continue
			}
			if count > 0 {
				total += gap
			}
			total += w
			count++
		}
		return total
	default:
		return 0
	}
}
