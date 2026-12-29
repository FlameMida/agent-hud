package ansi_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestAdaptiveANSICompactGroupsZeroTrailingSpaceAndExplicitSep(t *testing.T) {
	em := ansi.NewEmitter()
	tr, err := i18n.NewEmbedTranslator("")
	if err != nil {
		t.Fatalf("NewEmbedTranslator: %v", err)
	}
	b := layout.NewBuilder(tr)

	t.Run("empty_theme_fallback_is_double_space_and_explicit_sep_wins", func(t *testing.T) {
		ir := layout.LayoutIR{
			HostWidth:    80,
			ContentWidth: 80,
			Rows: []layout.RowNode{{
				Left: []layout.SegmentNode{
					{ID: "model", Spans: []layout.Span{{Kind: layout.SpanText, Text: "Opus 4.6", Role: layout.RoleModel}}},
					{ID: "project", Spans: []layout.Span{{Kind: layout.SpanText, Text: "~/repo", Role: layout.RoleProject}}},
				},
			}},
		}
		out, err := em.Emit(ir, config.ThemeSpec{}, 80)
		if err != nil {
			t.Fatalf("Emit empty theme: %v", err)
		}
		got := layout.SanitizeText(strings.TrimSuffix(string(out), "\n"))
		if got != "Opus 4.6  ~/repo" {
			t.Errorf("empty theme fallback = %q, want %q", got, "Opus 4.6  ~/repo")
		}

		// Explicit theme separator takes priority over default "  ".
		expTheme := config.DefaultTheme()
		expTheme.Separator = " │ "
		outExp, err := em.Emit(ir, expTheme, 80)
		if err != nil {
			t.Fatalf("Emit explicit theme sep: %v", err)
		}
		gotExp := layout.SanitizeText(strings.TrimSuffix(string(outExp), "\n"))
		if gotExp != "Opus 4.6 │ ~/repo" {
			t.Errorf("explicit theme separator = %q, want %q", gotExp, "Opus 4.6 │ ~/repo")
		}
	})

	t.Run("compact_group_dot_separator_and_hidden_segments_zero_dangling", func(t *testing.T) {
		ir := layout.LayoutIR{
			HostWidth:    100,
			ContentWidth: 100,
			Separator:    "  ",
			AlignMode:    "flow",
			Rows: []layout.RowNode{{
				Left: []layout.SegmentNode{
					{ID: "tools", CompactGroup: "activity", Spans: []layout.Span{{Kind: layout.SpanText, Text: "tools×4", Role: layout.RoleMuted}}},
					// Empty middle segment must NOT produce dangling dot.
					{ID: "agents", CompactGroup: "activity", Spans: nil},
					{ID: "tasks", CompactGroup: "activity", Spans: []layout.Span{{Kind: layout.SpanText, Text: "tasks 2/3", Role: layout.RoleMuted}}},
				},
				Right: []layout.SegmentNode{
					{ID: "quota:secondary", CompactGroup: "activity", Spans: []layout.Span{{Kind: layout.SpanText, Text: "3P 5h 12%", Role: layout.RoleOK}}},
				},
			}},
		}
		// Unicode: intra-group " · ", flow boundary uses main sep "  ".
		outUni, err := em.Emit(ir, config.DefaultTheme(), 100)
		if err != nil {
			t.Fatalf("Emit unicode compact group: %v", err)
		}
		plainUni := layout.SanitizeText(strings.TrimSuffix(string(outUni), "\n"))
		wantUni := "tools×4 · tasks 2/3  3P 5h 12%"
		if plainUni != wantUni {
			t.Errorf("unicode compact group = %q, want %q", plainUni, wantUni)
		}

		// ASCII: intra-group " . ", flow boundary uses main sep " | ".
		irASCII := ir
		irASCII.Separator = " | "
		thASCII := config.DefaultTheme()
		thASCII.Icons = "ascii"
		outASCII, err := em.Emit(irASCII, thASCII, 100)
		if err != nil {
			t.Fatalf("Emit ascii compact group: %v", err)
		}
		plainASCII := layout.SanitizeText(strings.TrimSuffix(string(outASCII), "\n"))
		wantASCII := "tools×4 . tasks 2/3 | 3P 5h 12%"
		if plainASCII != wantASCII {
			t.Errorf("ascii compact group = %q, want %q", plainASCII, wantASCII)
		}

		// Leading hidden segment must not emit leading dot.
		irLeadEmpty := layout.LayoutIR{
			HostWidth:    80,
			ContentWidth: 80,
			Separator:    "  ",
			Rows: []layout.RowNode{{
				Left: []layout.SegmentNode{
					{ID: "tools", CompactGroup: "activity", Spans: nil},
					{ID: "tasks", CompactGroup: "activity", Spans: []layout.Span{{Kind: layout.SpanText, Text: "tasks 1/2", Role: layout.RoleMuted}}},
				},
			}},
		}
		outLead, err := em.Emit(irLeadEmpty, config.DefaultTheme(), 80)
		if err != nil {
			t.Fatalf("Emit leading hidden: %v", err)
		}
		plainLead := layout.SanitizeText(strings.TrimSuffix(string(outLead), "\n"))
		if plainLead != "tasks 1/2" {
			t.Errorf("leading hidden segment emitted dangling dot: %q", plainLead)
		}
	})

	t.Run("agy_4bucket_and_missing_last_bucket_zero_trailing_spaces_and_single_line", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"

		for _, missingLast := range []bool{false, true} {
			quotas := []hud.QuotaBucket{
				{ID: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetInSec: 6420},
				{ID: "gemini-7d", Ratio: hud.MetricRatio{UsedPct: 75, HasPct: true}, ResetInSec: 4 * 86400},
				{ID: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 12, HasPct: true}, ResetInSec: 11700},
			}
			if !missingLast {
				quotas = append(quotas, hud.QuotaBucket{
					ID: "3p-7d", Ratio: hud.MetricRatio{UsedPct: 24, HasPct: true}, ResetInSec: 5 * 86400,
				})
			}
			st := hud.CanonicalState{
				HostID:      "agy",
				Status:      hud.AgentStatus{State: "working"},
				Model:       hud.ModelInfo{DisplayName: "Gemini 3.1 Pro"},
				Context:     hud.MetricRatio{Used: 420_000, Limit: 1_000_000, HasLimit: true, UsedPct: 42, HasPct: true},
				Workspace:   hud.WorkspaceInfo{HomeDir: "/Users/maverick", ProjectDir: "/Users/maverick/workspace/agent-hud"},
				Git:         &hud.GitInfo{Branch: "feat/layout-v3", Dirty: true, Staged: 2, Modified: 3, Ahead: 1},
				DurationSec: 840,
				Tokens: &hud.TokenStats{
					Total: 142500, Input: 118000, Output: 24500,
					CacheRatio: &hud.MetricRatio{UsedPct: 88, HasPct: true},
				},
				Quotas: quotas,
				Tools: []hud.ToolChip{
					{ID: "t1", Name: "read_file", Target: "builder.go", Running: true, DurationMs: 400},
					{ID: "t2", Name: "mcp__codegraph__find", Running: true, IsMCP: true},
				},
				Activity: &hud.ActivitySummary{ToolsCompleted: 6},
				Agents:   &hud.AgentCounts{Running: 2, Total: 3},
				Tasks:    &hud.TaskCounts{Done: 3, Total: 5},
				MCP:      &hud.MCPInfo{UsedServers: []string{"codegraph"}, ServerCount: 1},
				Env:      &hud.EnvInfo{SandboxKnown: true, SandboxOn: true, RuleFiles: 2, HookCount: 1},
				Speed:    &hud.SpeedInfo{CurrentTokSec: 92, SessionAvgTokSec: 78, SampleCount: 4},
			}

			for _, width := range []int{120, 80} {
				ir := b.Build(st, prof, width)
				out, err := em.Emit(ir, prof.EffectiveTheme(), width)
				if err != nil {
					t.Fatalf("Emit agy width=%d missingLast=%v: %v", width, missingLast, err)
				}
				lines := splitLinesNoTrailingNewline(out)
				wantRows := 4
				if width == 80 {
					wantRows = 5
				}
				if len(lines) != wantRows {
					t.Fatalf("agy width=%d missingLast=%v lines=%d, want %d: %q", width, missingLast, len(lines), wantRows, lines)
				}
				joined := ""
				for i, line := range lines {
					plainLine := layout.SanitizeText(line)
					if strings.HasSuffix(plainLine, " ") {
						t.Errorf("agy width=%d missingLast=%v row %d has trailing space: %q", width, missingLast, i, plainLine)
					}
					if w := layout.MeasureVisibleWidth(plainLine); w == 0 || w > width {
						t.Errorf("agy width=%d missingLast=%v row %d width=%d out of 1..%d: %q", width, missingLast, i, w, width, plainLine)
					}
					assertSGRClosed(t, line)
					joined += plainLine + "\n"
				}
				if !strings.Contains(joined, " · ") {
					t.Errorf("agy width=%d missingLast=%v expected compact group separator ' · ' in ANSI output:\n%s", width, missingLast, joined)
				}
			}
		}
	})

	t.Run("custom_trailing_space_path_preserved", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Layout.Rows = []config.RowSpec{{Left: []string{"project"}}}
		prof.ExplicitWideRows = true
		prof.Layout.PaddingLeft = intPtr(0)
		prof.Layout.PaddingRight = intPtr(0)
		prof.Layout.Path = config.PathSpec{Style: "full", MaxLength: intPtr(60)}
		st := hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{ProjectDir: "/tmp/legal-space "},
		}
		ir := b.Build(st, prof, 80)
		out, err := em.Emit(ir, prof.EffectiveTheme(), 80)
		if err != nil {
			t.Fatalf("Emit trailing-space path: %v", err)
		}
		plainLine := layout.SanitizeText(strings.TrimSuffix(string(out), "\n"))
		if plainLine != "/tmp/legal-space " {
			t.Errorf("legal trailing space in path was stripped: got %q, want %q", plainLine, "/tmp/legal-space ")
		}
	})
}
