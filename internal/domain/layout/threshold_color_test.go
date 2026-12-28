package layout_test

import (
	"math"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

func assertMetricSegmentColor(t *testing.T, ir layout.LayoutIR, segID, wantPctText string, wantRole layout.ColorRole) {
	t.Helper()

	var found *layout.SegmentNode
	for _, row := range ir.Rows {
		for i := range row.Left {
			if row.Left[i].ID == segID {
				found = &row.Left[i]
				break
			}
		}
		if found != nil {
			break
		}
		for i := range row.Right {
			if row.Right[i].ID == segID {
				found = &row.Right[i]
				break
			}
		}
		if found != nil {
			break
		}
	}
	if found == nil {
		t.Fatalf("segment %q not found in LayoutIR rows=%+v", segID, ir.Rows)
	}

	var filledBars []layout.Span
	var emptyBars []layout.Span
	var pctSpans []layout.Span
	for _, sp := range found.Spans {
		switch sp.Kind {
		case layout.SpanBar:
			if strings.Contains(sp.Text, "█") {
				filledBars = append(filledBars, sp)
			} else if strings.Contains(sp.Text, "░") {
				emptyBars = append(emptyBars, sp)
			} else {
				t.Fatalf("segment %q unexpected bar span %+v", segID, sp)
			}
		case layout.SpanText:
			if strings.HasSuffix(sp.Text, "%") {
				pctSpans = append(pctSpans, sp)
			}
		}
	}

	if len(pctSpans) != 1 {
		t.Fatalf("segment %q expected 1 percentage SpanText, got %d (%+v)", segID, len(pctSpans), found.Spans)
	}
	if pctSpans[0].Text != wantPctText {
		t.Errorf("segment %q displayed pct = %q, want %q", segID, pctSpans[0].Text, wantPctText)
	}
	if pctSpans[0].Role != wantRole {
		t.Errorf("segment %q pct %q role = %q, want %q", segID, pctSpans[0].Text, pctSpans[0].Role, wantRole)
	}

	if wantPctText == "0%" {
		if len(filledBars) != 0 {
			t.Errorf("segment %q at 0%% expected 0 filled SpanBar, got %+v", segID, filledBars)
		}
		if len(emptyBars) != 1 || emptyBars[0].Role != layout.RoleSeparator {
			t.Errorf("segment %q at 0%% expected 1 empty track SpanBar with RoleSeparator, got %+v", segID, emptyBars)
		}
		return
	}

	if len(filledBars) != 1 {
		t.Fatalf("segment %q at %s expected 1 filled SpanBar, got %+v", segID, wantPctText, filledBars)
	}
	if filledBars[0].Role != wantRole {
		t.Errorf("segment %q filled SpanBar role = %q, want %q", segID, filledBars[0].Role, wantRole)
	}
	for _, eb := range emptyBars {
		if eb.Role != layout.RoleSeparator {
			t.Errorf("segment %q empty track SpanBar role = %q, want RoleSeparator", segID, eb.Role)
		}
	}
}

func metricTestProfile(segID string, thresholds config.ThresholdsSpec) config.Profile {
	prof, _ := config.PresetProfile("full")
	prof.Layout.Rows = []config.RowSpec{{Left: []string{segID}}}
	prof.ExplicitWideRows = true
	prof.Thresholds = thresholds
	return prof
}

func TestQuotaThresholdColorMatchesRoundedDisplay(t *testing.T) {
	b := layout.NewBuilder(nil)
	prof := metricTestProfile("quota", config.ThresholdsSpec{})

	cases := []struct {
		name     string
		usedPct  float64
		wantText string
		wantRole layout.ColorRole
	}{
		{name: "89.6_rounds_to_90_critical", usedPct: 89.6, wantText: "90%", wantRole: layout.RoleCritical},
		{name: "89.5_rounds_to_90_critical", usedPct: 89.5, wantText: "90%", wantRole: layout.RoleCritical},
		{name: "90.0_exact_critical", usedPct: 90.0, wantText: "90%", wantRole: layout.RoleCritical},
		{name: "89.4_rounds_to_89_warn", usedPct: 89.4, wantText: "89%", wantRole: layout.RoleWarn},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st := hud.CanonicalState{
				HostID: "agy",
				Quotas: []hud.QuotaBucket{{
					ID:    "5h",
					Ratio: hud.MetricRatio{UsedPct: tc.usedPct, HasPct: true},
				}},
			}
			ir := b.Build(st, prof, 120)
			assertMetricSegmentColor(t, ir, "quota", tc.wantText, tc.wantRole)
		})
	}
}

func TestContextMemoryWarnAndFractionQuotaThresholdAlignment(t *testing.T) {
	b := layout.NewBuilder(nil)

	t.Run("context_warn_and_critical_boundaries", func(t *testing.T) {
		prof := metricTestProfile("context", config.ThresholdsSpec{})
		cases := []struct {
			name     string
			usedPct  float64
			wantText string
			wantRole layout.ColorRole
		}{
			{name: "59.5_rounds_to_60_warn", usedPct: 59.5, wantText: "60%", wantRole: layout.RoleWarn},
			{name: "84.5_rounds_to_85_critical", usedPct: 84.5, wantText: "85%", wantRole: layout.RoleCritical},
			{name: "84.4_rounds_to_84_warn", usedPct: 84.4, wantText: "84%", wantRole: layout.RoleWarn},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				st := hud.CanonicalState{
					HostID:  "claude",
					Context: hud.MetricRatio{UsedPct: tc.usedPct, HasPct: true},
				}
				ir := b.Build(st, prof, 120)
				assertMetricSegmentColor(t, ir, "context", tc.wantText, tc.wantRole)
			})
		}
	})

	t.Run("memory_warn_and_critical_boundaries", func(t *testing.T) {
		prof := metricTestProfile("memory", config.ThresholdsSpec{})
		cases := []struct {
			name     string
			usedPct  float64
			wantText string
			wantRole layout.ColorRole
		}{
			{name: "74.5_rounds_to_75_warn", usedPct: 74.5, wantText: "75%", wantRole: layout.RoleWarn},
			{name: "89.5_rounds_to_90_critical", usedPct: 89.5, wantText: "90%", wantRole: layout.RoleCritical},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				st := hud.CanonicalState{
					HostID: "claude",
					Memory: &hud.MetricRatio{UsedPct: tc.usedPct, HasPct: true},
				}
				ir := b.Build(st, prof, 120)
				assertMetricSegmentColor(t, ir, "memory", tc.wantText, tc.wantRole)
			})
		}
	})

	t.Run("quota_without_HasPct_uses_fraction_ratio", func(t *testing.T) {
		prof := metricTestProfile("quota", config.ThresholdsSpec{})
		st := hud.CanonicalState{
			HostID: "agy",
			Quotas: []hud.QuotaBucket{{
				ID:    "5h",
				Ratio: hud.MetricRatio{Used: 896, Limit: 1000, HasLimit: true, HasPct: false},
			}},
		}
		ir := b.Build(st, prof, 120)
		assertMetricSegmentColor(t, ir, "quota", "90%", layout.RoleCritical)
	})
}

func TestFractionalThresholdsAndInvalidPctClamping(t *testing.T) {
	b := layout.NewBuilder(nil)

	t.Run("fractional_pair_preserves_raw_precision_and_clamps_invalid_pct", func(t *testing.T) {
		prof := metricTestProfile("quota", config.ThresholdsSpec{
			Quota: config.ThresholdPair{Warn: 59.7, Critical: 89.7},
		})
		cases := []struct {
			name     string
			usedPct  float64
			wantText string
			wantRole layout.ColorRole
		}{
			{name: "89.6_stays_warn", usedPct: 89.6, wantText: "90%", wantRole: layout.RoleWarn},
			{name: "89.7_hits_critical", usedPct: 89.7, wantText: "90%", wantRole: layout.RoleCritical},
			{name: "59.6_stays_ok", usedPct: 59.6, wantText: "60%", wantRole: layout.RoleOK},
			{name: "NaN_clamps_to_0_ok", usedPct: math.NaN(), wantText: "0%", wantRole: layout.RoleOK},
			{name: "PosInf_clamps_to_0_ok", usedPct: math.Inf(1), wantText: "0%", wantRole: layout.RoleOK},
			{name: "NegInf_clamps_to_0_ok", usedPct: math.Inf(-1), wantText: "0%", wantRole: layout.RoleOK},
			{name: "negative_clamps_to_0_ok", usedPct: -5, wantText: "0%", wantRole: layout.RoleOK},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				st := hud.CanonicalState{
					HostID: "agy",
					Quotas: []hud.QuotaBucket{{
						ID:    "5h",
						Ratio: hud.MetricRatio{UsedPct: tc.usedPct, HasPct: true},
					}},
				}
				ir := b.Build(st, prof, 120)
				assertMetricSegmentColor(t, ir, "quota", tc.wantText, tc.wantRole)
			})
		}
	})

	t.Run("mixed_fractional_warn_and_integral_critical_stays_monotonic", func(t *testing.T) {
		prof := metricTestProfile("quota", config.ThresholdsSpec{
			Quota: config.ThresholdPair{Warn: 89.6, Critical: 90.0},
		})
		cases := []struct {
			name     string
			usedPct  float64
			wantText string
			wantRole layout.ColorRole
		}{
			{name: "89.5_ok_no_inversion", usedPct: 89.5, wantText: "90%", wantRole: layout.RoleOK},
			{name: "89.6_warn", usedPct: 89.6, wantText: "90%", wantRole: layout.RoleWarn},
			{name: "90.0_critical", usedPct: 90.0, wantText: "90%", wantRole: layout.RoleCritical},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				st := hud.CanonicalState{
					HostID: "agy",
					Quotas: []hud.QuotaBucket{{
						ID:    "5h",
						Ratio: hud.MetricRatio{UsedPct: tc.usedPct, HasPct: true},
					}},
				}
				ir := b.Build(st, prof, 120)
				assertMetricSegmentColor(t, ir, "quota", tc.wantText, tc.wantRole)
			})
		}
	})
}
