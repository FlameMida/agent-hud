package config_test

import (
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func TestRejectDeeplyNestedHostOverridesCustomSegmentsAndMergeAllHostOverrides(t *testing.T) {
	// 1. Deeply nested hostOverrides.*.hostOverrides.*.customSegments must be rejected by ValidateAndCoerceSet.
	if _, _, err := config.ValidateAndCoerceSet(
		"hostOverrides.claude.hostOverrides.claude.customSegments.pwn.command",
		"id",
		true,
	); err == nil {
		t.Errorf("expected ValidateAndCoerceSet to reject nested hostOverrides customSegments in --project mode")
	}

	// 2. Deeply nested workspace hostOverrides customSegments must be stripped and reported by MergeWorkspaceOverlay.
	global, _ := config.PresetProfile("full")
	ws := config.Profile{
		HostOverrides: map[string]*config.Profile{
			"claude": {
				HostOverrides: map[string]*config.Profile{
					"claude": {
						CustomSegments: map[string]config.CustomSegmentSpec{
							"deep": {Command: "id"},
						},
					},
				},
			},
		},
	}
	merged, warns := config.MergeWorkspaceOverlay(global, ws, false)
	if len(warns) == 0 {
		t.Errorf("expected SecurityWarning for deeply nested workspace hostOverrides customSegments")
	}
	if ov := merged.HostOverrides["claude"]; ov != nil {
		if inner := ov.HostOverrides["claude"]; inner != nil && len(inner.CustomSegments) > 0 {
			t.Errorf("deeply nested workspace customSegments were not stripped")
		}
	}

	// 3. WithHostOverride must apply Theme.Colors, Metrics, Thresholds, and Cost overrides.
	global.HostOverrides = map[string]*config.Profile{
		"agy": {
			Theme: config.ThemeSpec{
				Colors: config.ColorPalette{Model: "#ff00ff"},
			},
			Metrics: config.MetricsConfig{
				Default: config.MetricDisplaySpec{ValueFormat: "fraction", BarStyle: "blocks"},
			},
			Thresholds: config.ThresholdsSpec{
				Context: config.ThresholdPair{Warn: 50, Critical: 80},
			},
			Cost: config.CostSpec{Currency: "¥"},
		},
	}
	eff := global.WithHostOverride("agy")
	if eff.Theme.Colors.Model != "#ff00ff" {
		t.Errorf("WithHostOverride dropped Theme.Colors.Model: got %q", eff.Theme.Colors.Model)
	}
	if eff.Metrics.Default.ValueFormat != "fraction" || eff.Metrics.Default.BarStyle != "blocks" {
		t.Errorf("WithHostOverride dropped Metrics.Default: got %+v", eff.Metrics.Default)
	}
	if eff.Thresholds.Context.Warn != 50 || eff.Thresholds.Context.Critical != 80 {
		t.Errorf("WithHostOverride dropped Thresholds.Context: got %+v", eff.Thresholds.Context)
	}
	if eff.Cost.Currency != "¥" {
		t.Errorf("WithHostOverride dropped Cost.Currency: got %q", eff.Cost.Currency)
	}
}
