package layout_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func TestContextMetricOrthogonalFormatsAndMissingDenominatorFallback(t *testing.T) {
	ctxRatio := hud.MetricRatio{
		Used:     100_000,
		Limit:    1_000_000,
		HasLimit: true,
		UsedPct:  10,
		HasPct:   true,
	}
	quotaRatio := hud.MetricRatio{
		UsedPct:  40,
		HasPct:   true,
		HasLimit: false,
	}

	t.Run("fraction + blocks on context and missing-denominator fallback on quota", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "fraction",
			BarStyle:    "blocks",
			BarWidth:    10,
		}
		gotCtx := layout.FormatMetric(ctxRatio, spec, false, false).String()
		if gotCtx != "▰▱▱▱▱▱▱▱▱▱ 100k/1M" {
			t.Errorf("context fraction+blocks = %q, want %q", gotCtx, "▰▱▱▱▱▱▱▱▱▱ 100k/1M")
		}

		gotQuota := layout.FormatMetric(quotaRatio, spec, false, false).String()
		if gotQuota != "▰▰▰▰▱▱▱▱▱▱ 40%" {
			t.Errorf("quota missing denominator fallback = %q, want %q", gotQuota, "▰▰▰▰▱▱▱▱▱▱ 40%")
		}
	})

	t.Run("fraction + none outputs plain fraction without bar", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "fraction",
			BarStyle:    "none",
			BarWidth:    10,
		}
		got := layout.FormatMetric(ctxRatio, spec, false, false).String()
		if got != "100k/1M" {
			t.Errorf("context fraction+none = %q, want %q", got, "100k/1M")
		}
	})

	t.Run("both + bar outputs two-tone solid block progress bar plus percent and fraction", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "both",
			BarStyle:    "bar",
			BarWidth:    10,
		}
		node := layout.FormatMetric(ctxRatio, spec, false, false)
		got := node.String()
		if got != "█░░░░░░░░░ 10% 100k/1M" {
			t.Errorf("context both+bar = %q, want %q", got, "█░░░░░░░░░ 10% 100k/1M")
		}
		spans := node.ApplyRole(layout.RoleOK)
		if len(spans) < 2 || spans[0].Kind != layout.SpanBar || spans[1].Kind != layout.SpanBar {
			t.Fatalf("expected two adjacent SpanBar spans (filled + empty), got %+v", spans)
		}
		if spans[0].Text != "█" || spans[0].Role != layout.RoleOK {
			t.Errorf("filled bar span = %+v, want text='█' role=RoleOK", spans[0])
		}
		if spans[1].Text != "░░░░░░░░░" || spans[1].Role != layout.RoleSeparator {
			t.Errorf("empty bar span = %+v, want 9 muted shade cells with RoleSeparator", spans[1])
		}
	})

	t.Run("squares style outputs two-tone solid square cells", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "percent",
			BarStyle:    "squares",
			BarWidth:    10,
		}
		node := layout.FormatMetric(quotaRatio, spec, false, false)
		if got := node.String(); got != "■■■■■■■■■■ 40%" {
			t.Errorf("quota percent+squares = %q, want %q", got, "■■■■■■■■■■ 40%")
		}
		spans := node.ApplyRole(layout.RoleWarn)
		if len(spans) < 2 || spans[0].Text != "■■■■" || spans[0].Role != layout.RoleWarn || spans[1].Text != "■■■■■■" || spans[1].Role != layout.RoleSeparator {
			t.Errorf("unexpected two-tone squares spans: %+v", spans)
		}
	})

	t.Run("asciiIcons degrades bar characters to hash and hyphen", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "fraction",
			BarStyle:    "blocks",
			BarWidth:    10,
		}
		got := layout.FormatMetric(ctxRatio, spec, false, true)
		if got.BarText != "#---------" {
			t.Errorf("ascii bar = %q, want %q", got.BarText, "#---------")
		}
	})
}

func TestContextMetricUsedUnknownAndPctOnlyFormats(t *testing.T) {
	unknownWithLimit := hud.MetricRatio{
		Used:        0,
		Limit:       200_000,
		HasLimit:    true,
		HasPct:      false,
		UsedUnknown: true,
	}
	unknownNoLimit := hud.MetricRatio{
		UsedUnknown: true,
	}
	pctOnlyUnknownUsed := hud.MetricRatio{
		Used:        0,
		Limit:       1_048_576,
		HasLimit:    true,
		UsedPct:     45,
		HasPct:      true,
		UsedUnknown: true,
	}
	explicitZero := hud.MetricRatio{
		Used:        0,
		Limit:       200_000,
		HasLimit:    true,
		UsedPct:     0,
		HasPct:      true,
		UsedUnknown: false,
	}

	barBoth := config.MetricDisplaySpec{ValueFormat: "both", BarStyle: "bar", BarWidth: 10, NarrowBarWidth: 5}
	barFrac := config.MetricDisplaySpec{ValueFormat: "fraction", BarStyle: "bar", BarWidth: 10}
	barPct := config.MetricDisplaySpec{ValueFormat: "percent", BarStyle: "bar", BarWidth: 10}

	if got := layout.FormatMetric(unknownWithLimit, barBoth, false, false).String(); got != "░░░░░░░░░░ ? ?/200k" {
		t.Errorf("unknown both wide = %q, want %q", got, "░░░░░░░░░░ ? ?/200k")
	}
	if got := layout.FormatMetric(unknownWithLimit, barBoth, true, false).String(); got != "░░░░░ ?" {
		t.Errorf("unknown both narrow = %q, want %q", got, "░░░░░ ?")
	}
	if got := layout.FormatMetric(unknownWithLimit, barFrac, false, false).String(); got != "░░░░░░░░░░ ?/200k" {
		t.Errorf("unknown fraction = %q, want %q", got, "░░░░░░░░░░ ?/200k")
	}
	if got := layout.FormatMetric(unknownWithLimit, barPct, false, false).String(); got != "░░░░░░░░░░ ?" {
		t.Errorf("unknown percent = %q, want %q", got, "░░░░░░░░░░ ?")
	}
	if got := layout.FormatMetric(unknownNoLimit, barBoth, false, false).String(); got != "░░░░░░░░░░ ?" {
		t.Errorf("unknown no-limit both = %q, want %q", got, "░░░░░░░░░░ ?")
	}
	if got := layout.FormatMetric(pctOnlyUnknownUsed, barBoth, false, false).String(); got != "█████░░░░░ 45%" {
		t.Errorf("pct-only unknown used (both) = %q, want %q", got, "█████░░░░░ 45%")
	}
	if got := layout.FormatMetric(pctOnlyUnknownUsed, barFrac, false, false).String(); got != "█████░░░░░ 45%" {
		t.Errorf("pct-only unknown used (fraction) = %q, want %q", got, "█████░░░░░ 45%")
	}
	if got := layout.FormatMetric(explicitZero, barBoth, false, false).String(); got != "░░░░░░░░░░ 0% 0/200k" {
		t.Errorf("explicit zero (both) = %q, want %q", got, "░░░░░░░░░░ 0% 0/200k")
	}
}

func TestFormatCompactCountBinaryMAndEstimatedIR(t *testing.T) {
	// 1. Exact binary-power capacities 1 MiB and 2 MiB format as 1M / 2M while decimal values stay intact.
	for _, tc := range []struct {
		in   int64
		want string
	}{
		{1_048_576, "1M"},
		{2_097_152, "2M"},
		{2_100_000, "2.1M"},
		{512_000, "512k"},
		{61_400, "61.4k"},
	} {
		if got := layout.FormatCompactCount(tc.in); got != tc.want {
			t.Errorf("FormatCompactCount(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 2. Estimated MetricRatio prefixes "~" on both percent and numerator, never on unknownState.
	est := hud.MetricRatio{
		Used:      61_400,
		Limit:     512_000,
		HasLimit:  true,
		UsedPct:   12.0,
		HasPct:    true,
		Estimated: true,
	}
	barBoth := config.MetricDisplaySpec{ValueFormat: "both", BarStyle: "bar", BarWidth: 8, NarrowBarWidth: 5}
	if got := layout.FormatMetric(est, barBoth, false, false).String(); got != "█░░░░░░░ ~12% ~61.4k/512k" {
		t.Errorf("estimated both wide = %q, want %q", got, "█░░░░░░░ ~12% ~61.4k/512k")
	}
	if got := layout.FormatMetric(est, barBoth, true, false).String(); got != "█░░░░ ~12%" {
		t.Errorf("estimated both omitExtra = %q, want %q", got, "█░░░░ ~12%")
	}
	unknownEst := hud.MetricRatio{UsedUnknown: true, Estimated: true}
	if got := layout.FormatMetric(unknownEst, barBoth, false, false).String(); got != "░░░░░░░░ ?" {
		t.Errorf("unknown estimated should not prefix tilde: got %q, want %q", got, "░░░░░░░░ ?")
	}

	// 3. Pure-domain Builder.Build LayoutIR across wide (120), ordinary narrow (80), and tiny (64).
	b := layout.NewBuilder(nil)
	prof, err := config.PresetProfile("minimal")
	if err != nil {
		t.Fatalf("PresetProfile(minimal): %v", err)
	}
	baseState := hud.CanonicalState{
		HostID:  "agy",
		Model:   hud.ModelInfo{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon"},
		Context: est,
		Workspace: hud.WorkspaceInfo{
			CWD:         "/workspace/demo",
			ProjectName: "demo",
		},
	}

	extractCtxText := func(ir layout.LayoutIR) string {
		for _, r := range ir.Rows {
			for _, seg := range append(append([]layout.SegmentNode(nil), r.Left...), r.Right...) {
				if seg.ID == "context" {
					var sb string
					for _, sp := range seg.Spans {
						sb += sp.Text
					}
					return sb
				}
			}
		}
		return ""
	}

	// Wide 120 cols: keeps ~12% ~61.4k/512k.
	stWide := baseState
	stWide.WidthBudget = 120
	irWide := b.Build(stWide, prof, 120)
	ctxWide := extractCtxText(irWide)
	if ctxWide != "ctx █░░░░░░░ ~12% ~61.4k/512k" {
		t.Errorf("wide 120 ctx = %q, want %q", ctxWide, "ctx █░░░░░░░ ~12% ~61.4k/512k")
	}

	// Ordinary narrow 80 cols with ample space: preserves fraction ~12% ~61.4k/512k!
	stNarrow := baseState
	stNarrow.WidthBudget = 80
	irNarrow := b.Build(stNarrow, prof, 80)
	ctxNarrow := extractCtxText(irNarrow)
	if ctxNarrow != "ctx █░░░░ ~12% ~61.4k/512k" {
		t.Errorf("narrow 80 ctx = %q, want %q", ctxNarrow, "ctx █░░░░ ~12% ~61.4k/512k")
	}

	// Tiny 64 cols: strips fraction to ~12%.
	stTiny := baseState
	stTiny.WidthBudget = 64
	irTiny := b.Build(stTiny, prof, 64)
	ctxTiny := extractCtxText(irTiny)
	if ctxTiny != "ctx ░░░░ ~12%" && ctxTiny != "ctx █░░░ ~12%" && ctxTiny != "ctx ~12%" {
		t.Errorf("tiny 64 ctx = %q, want stripped ~12%% without fraction", ctxTiny)
	}
}
