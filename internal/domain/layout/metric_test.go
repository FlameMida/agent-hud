package layout_test

import (
	"testing"

	"github.com/maverick/agent-hud/internal/domain/config"
	"github.com/maverick/agent-hud/internal/domain/hud"
	"github.com/maverick/agent-hud/internal/domain/layout"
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

	t.Run("both + bar outputs progress bar plus percent and fraction", func(t *testing.T) {
		spec := config.MetricDisplaySpec{
			ValueFormat: "both",
			BarStyle:    "bar",
			BarWidth:    10,
		}
		got := layout.FormatMetric(ctxRatio, spec, false, false).String()
		if got != "█░░░░░░░░░ 10% (100k/1M)" {
			t.Errorf("context both+bar = %q, want %q", got, "█░░░░░░░░░ 10% (100k/1M)")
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
