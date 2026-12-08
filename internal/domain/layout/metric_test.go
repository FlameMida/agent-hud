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
		if got != "█░░░░░░░░░ 10% (100k/1M)" {
			t.Errorf("context both+bar = %q, want %q", got, "█░░░░░░░░░ 10% (100k/1M)")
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
