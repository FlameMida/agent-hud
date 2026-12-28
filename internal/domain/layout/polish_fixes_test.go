package layout_test

import (
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

type zhStubTranslator struct{}

func (zhStubTranslator) ResolveLocale(requested string, _ map[string]string) string {
	if requested == "" || requested == "auto" {
		return "zh-CN"
	}
	return requested
}

func (z zhStubTranslator) Text(locale, key string, _ map[string]any) string {
	if locale != "zh-CN" {
		return key
	}
	switch key {
	case "hud.state.working":
		return "运行中"
	case "hud.ctx":
		return "上下文"
	case "hud.q5h":
		return "5小时"
	case "hud.q7d":
		return "7天"
	default:
		return key
	}
}

func (z zhStubTranslator) HUD(locale, hudLocale, key string, data map[string]any) string {
	eff := locale
	if hudLocale != "" && hudLocale != "inherit" {
		eff = hudLocale
	}
	return z.Text(eff, key, data)
}

func TestLayoutPolishAgyQuotaGroupingNoDupEffortNarrow80AndMutedColor(t *testing.T) {
	b := layout.NewBuilder(zhStubTranslator{})

	t.Run("no duplicate effort suffix when DisplayName already contains effort", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		st := hud.CanonicalState{
			HostID: "agy",
			Model:  hud.ModelInfo{DisplayName: "Gemini 4 Neon (XHigh)", Effort: "xhigh"},
		}
		ir := b.Build(st, prof, 120)
		plain := strings.Join(renderPlainRows(ir, 120), "\n")
		if strings.Contains(plain, "(XHigh) (xhigh)") {
			t.Fatalf("duplicate effort suffix should be suppressed, got: %q", plain)
		}
		if !strings.Contains(plain, "Gemini 4 Neon (XHigh)") {
			t.Fatalf("expected model display name preserved, got: %q", plain)
		}
	})

	t.Run("Agy Gemini 5h+weekly grouped together and 3P 5h+weekly grouped together", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		prof.Metrics.Modules = map[string]config.MetricDisplaySpec{
			"quota": {BarStyle: "blocks"},
		}
		st := hud.CanonicalState{
			HostID: "agy",
			Quotas: []hud.QuotaBucket{
				{ID: "gemini-5h", Label: "gemini-5h", Ratio: hud.MetricRatio{UsedPct: 8, HasPct: true}, ResetText: "4h41m"},
				{ID: "gemini-weekly", Label: "gemini-weekly", Ratio: hud.MetricRatio{UsedPct: 62, HasPct: true}, ResetText: "4d"},
				{ID: "3p-5h", Label: "3p-5h", Ratio: hud.MetricRatio{UsedPct: 0, HasPct: true}},
				{ID: "3p-weekly", Label: "3p-weekly", Ratio: hud.MetricRatio{UsedPct: 0, HasPct: true}},
			},
		}
		ir := b.Build(st, prof, 120)
		rows := renderPlainRows(ir, 120)
		if len(rows) < 2 {
			t.Fatalf("expected 2 rows (Row 1 + Row 2 quotas), got %v", rows)
		}
		quotaRow := rows[1]
		gIdx := strings.Index(quotaRow, "Gemini")
		pIdx := strings.Index(quotaRow, "3P")
		if gIdx < 0 || pIdx < 0 || gIdx >= pIdx {
			t.Fatalf("expected Gemini group before 3P group, got: %q", quotaRow)
		}
		// Between Gemini and 3P should be both 8% (5h) and 62% (weekly) joined by "/", separated from 3P by double-space theme separator.
		gemPart := quotaRow[gIdx:pIdx]
		if !strings.Contains(gemPart, "8%") || !strings.Contains(gemPart, "62%") || !strings.Contains(gemPart, " / ") || !strings.HasSuffix(gemPart, "  ") {
			t.Fatalf("expected Gemini 5h (8%%) / Gemini weekly (62%%) before separator '  ', got: %q", quotaRow)
		}
		tpPart := quotaRow[pIdx:]
		if !strings.Contains(tpPart, "5小时") || !strings.Contains(tpPart, "7天") || !strings.Contains(tpPart, " / ") {
			t.Fatalf("expected 3P 5小时 / 7天 grouped with '/', got: %q", tpPart)
		}
		if gotW := layout.MeasureVisibleWidth(quotaRow); gotW > 120 {
			t.Fatalf("expected grouped 4-bucket Agy quota row <= 120 cols, got %d: %q", gotW, quotaRow)
		}
	})

	t.Run("Claude/Pi/Codex 5h and 7d quotas are separated by /", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "en"
		st := hud.CanonicalState{
			HostID: "claude",
			Quotas: []hud.QuotaBucket{
				{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 28, HasPct: true}, ResetText: "3h12m"},
				{ID: "7d", Label: "7d", Ratio: hud.MetricRatio{UsedPct: 21, HasPct: true}, ResetText: "4d"},
			},
		}
		ir := b.Build(st, prof, 120)
		rows := renderPlainRows(ir, 120)
		if len(rows) < 2 {
			t.Fatalf("expected 2 rows, got %v", rows)
		}
		if !strings.Contains(rows[1], "(3h12m) / 7d ") {
			t.Fatalf("expected ' / ' between 5h and 7d quotas, got: %q", rows[1])
		}
	})

	t.Run("zh-CN full preset Narrow 80 Row 1 fits on a single right-aligned line without stacking", func(t *testing.T) {
		prof, _ := config.PresetProfile("full")
		prof.Locale = "zh-CN"
		st := hud.CanonicalState{
			HostID: "claude",
			Status: hud.AgentStatus{State: "working"},
			Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
			Context: hud.MetricRatio{
				Used: 100_000, Limit: 1_000_000, HasLimit: true, UsedPct: 10, HasPct: true,
			},
			Workspace:   hud.WorkspaceInfo{ProjectName: "agent-hud"},
			Git:         &hud.GitInfo{Branch: "feat/hexagonal-ddd", Dirty: true},
			DurationSec: 840,
			Cost:        &hud.CostInfo{SessionUSD: 0.48, HasSession: true},
		}
		ir := b.Build(st, prof, 80)
		lines := renderPlainRows(ir, 80)
		if len(lines) != 2 {
			t.Fatalf("expected Narrow 80 zh-CN full preset to use 2 narrow rows (identity + path/git/ctx), got %d lines:\n%s", len(lines), strings.Join(lines, "\n"))
		}
		if !strings.Contains(lines[0], "14m") || !strings.Contains(lines[0], "$0.48") {
			t.Fatalf("expected Row 1 to keep right-aligned 14m and $0.48 on single line, got: %q", lines[0])
		}
		for i, ln := range lines {
			if w := layout.MeasureVisibleWidth(ln); w > 80 {
				t.Fatalf("line %d exceeded 80 cols (w=%d): %q", i, w, ln)
			}
		}
	})

	t.Run("DefaultTheme Muted color is legible neutral gray rather than dim bright_black", func(t *testing.T) {
		def := config.DefaultTheme()
		if def.Colors.Muted == "bright_black" || def.Colors.Muted == "" {
			t.Fatalf("expected legible default Muted color (e.g. 248) instead of dim %q", def.Colors.Muted)
		}
	})
}

func TestRenderModelFallbackThinkingIgnoresOff(t *testing.T) {
	b := layout.NewBuilder(zhStubTranslator{})
	prof, _ := config.PresetProfile("full")

	// Pi thinking="off" with empty Effort must NOT render "(off)".
	stOff := hud.CanonicalState{
		HostID: "pi",
		Model:  hud.ModelInfo{DisplayName: "Sonnet 4", Effort: "", Thinking: "off"},
	}
	plainOff := strings.Join(renderPlainRows(b.Build(stOff, prof, 120), 120), "\n")
	if strings.Contains(strings.ToLower(plainOff), "(off)") {
		t.Fatalf("thinking=off must not render (off), got: %q", plainOff)
	}

	// Pi thinking="high" with empty Effort must fall back and render "(high)".
	stHigh := hud.CanonicalState{
		HostID: "pi",
		Model:  hud.ModelInfo{DisplayName: "Sonnet 4", Effort: "", Thinking: "high"},
	}
	plainHigh := strings.Join(renderPlainRows(b.Build(stHigh, prof, 120), 120), "\n")
	if !strings.Contains(plainHigh, "Sonnet 4 (high)") {
		t.Fatalf("thinking=high should render 'Sonnet 4 (high)', got: %q", plainHigh)
	}
}
