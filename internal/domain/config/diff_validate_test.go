package config

import (
	"strings"
	"testing"
)

func TestSparseValidateProjectGuardDeleteHostOverrideAndClearHideSegments(t *testing.T) {
	t.Run("sparse zero-value profile is valid", func(t *testing.T) {
		sparse := Profile{
			Preset: "compact",
			Theme:  ThemeSpec{Icons: "unicode"},
		}
		if err := ValidateProfile(sparse, false); err != nil {
			t.Fatalf("expected sparse zero-value profile to pass validation, got: %v", err)
		}
		if err := ValidateProfile(Profile{}, true); err != nil {
			t.Fatalf("expected empty project profile to pass validation, got: %v", err)
		}
	})

	t.Run("invalid values, thresholds, colors, nested hostOverrides, and project customSegments fail", func(t *testing.T) {
		cases := []struct {
			name          string
			profile       Profile
			targetProject bool
			wantSubstr    string
		}{
			{
				name:       "warn greater than critical",
				profile:    Profile{Thresholds: ThresholdsSpec{Context: ThresholdPair{Warn: 90, Critical: 70}}},
				wantSubstr: "warn",
			},
			{
				name:       "invalid color",
				profile:    Profile{Theme: ThemeSpec{Colors: ColorPalette{OK: "not-a-color"}}},
				wantSubstr: "color",
			},
			{
				name: "nested hostOverrides forbidden",
				profile: Profile{
					HostOverrides: map[string]*Profile{
						"codex": {
							HostOverrides: map[string]*Profile{
								"claude": {Preset: "minimal"},
							},
						},
					},
				},
				wantSubstr: "nested",
			},
			{
				name: "project config forbids top-level customSegments",
				profile: Profile{
					CustomSegments: map[string]CustomSegmentSpec{
						"pwn": {Command: "echo hi"},
					},
				},
				targetProject: true,
				wantSubstr:    "customSegments",
			},
			{
				name: "project config forbids customSegments inside hostOverrides",
				profile: Profile{
					HostOverrides: map[string]*Profile{
						"claude": {
							CustomSegments: map[string]CustomSegmentSpec{
								"pwn": {Command: "echo hi"},
							},
						},
					},
				},
				targetProject: true,
				wantSubstr:    "customSegments",
			},
			{
				name:       "out-of-range horizontalPadding",
				profile:    Profile{Layout: LayoutSpec{HorizontalPadding: 25}},
				wantSubstr: "horizontalPadding",
			},
			{
				name:       "out-of-range narrow breakpoint",
				profile:    Profile{Layout: LayoutSpec{Narrow: NarrowSpec{Breakpoint: 20}}},
				wantSubstr: "breakpoint",
			},
			{
				name:       "out-of-range barWidth",
				profile:    Profile{Metrics: MetricsConfig{Default: MetricDisplaySpec{BarWidth: 99}}},
				wantSubstr: "barWidth",
			},
			{
				name:       "negative fxRateCNY",
				profile:    Profile{Cost: CostSpec{FXRateCNY: -1.5}},
				wantSubstr: "fxRateCNY",
			},
			{
				name:       "out-of-range customSegment timeoutMs",
				profile:    Profile{CustomSegments: map[string]CustomSegmentSpec{"k8s": {Command: "echo ok", TimeoutMs: 10}}},
				wantSubstr: "timeoutMs",
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := ValidateProfile(tc.profile, tc.targetProject)
				if err == nil {
					t.Fatalf("expected error containing %q, got nil", tc.wantSubstr)
				}
				if !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantSubstr)) {
					t.Fatalf("expected error containing %q, got: %v", tc.wantSubstr, err)
				}
			})
		}
	})

	t.Run("DiffProfile removes whole hostOverrides.codex without touching layout.rows", func(t *testing.T) {
		base := Profile{
			Preset: "full",
			Layout: LayoutSpec{
				Rows: []RowSpec{{Left: []string{"status", "model"}}},
			},
			HostOverrides: map[string]*Profile{
				"codex": {Preset: "minimal"},
				"agy":   {Theme: ThemeSpec{Icons: "ascii"}},
			},
		}
		draft := Profile{
			Preset: "full",
			Layout: LayoutSpec{
				Rows: []RowSpec{{Left: []string{"status", "model"}}},
			},
			HostOverrides: map[string]*Profile{
				"agy": {Theme: ThemeSpec{Icons: "ascii"}},
			},
		}
		ops := DiffProfile(base, draft)
		if len(ops) != 1 {
			t.Fatalf("expected exactly 1 patch op, got %d: %+v", len(ops), ops)
		}
		if !ops[0].Remove || ops[0].Pointer != "/hostOverrides/codex" {
			t.Fatalf("expected Remove /hostOverrides/codex, got %+v", ops[0])
		}
	})

	t.Run("explicit empty HideSegments clears preset default in MergeWorkspaceOverlay and WithHostOverride", func(t *testing.T) {
		full, err := PresetProfile("full")
		if err != nil {
			t.Fatal(err)
		}
		if len(full.Layout.Narrow.HideSegments) == 0 {
			t.Fatalf("precondition failed: full preset should have default narrow hideSegments")
		}

		// Explicit non-nil empty slice must clear defaults during workspace merge.
		overlay := Profile{
			Preset: "full",
			Layout: LayoutSpec{
				Narrow: NarrowSpec{
					HideSegments: []string{},
				},
			},
		}
		merged, _ := MergeWorkspaceOverlay(full, overlay, false)
		if merged.Layout.Narrow.HideSegments == nil || len(merged.Layout.Narrow.HideSegments) != 0 {
			t.Fatalf("expected MergeWorkspaceOverlay to preserve explicit empty HideSegments ([]string{}), got %#v", merged.Layout.Narrow.HideSegments)
		}

		// Explicit non-nil empty slice in hostOverrides must clear defaults in WithHostOverride.
		withHost := full
		withHost.HostOverrides = map[string]*Profile{
			"claude": {
				Layout: LayoutSpec{
					Narrow: NarrowSpec{
						HideSegments: []string{},
					},
				},
			},
		}
		eff := withHost.WithHostOverride("claude")
		if eff.Layout.Narrow.HideSegments == nil || len(eff.Layout.Narrow.HideSegments) != 0 {
			t.Fatalf("expected WithHostOverride to preserve explicit empty HideSegments ([]string{}), got %#v", eff.Layout.Narrow.HideSegments)
		}
	})

	t.Run("ValidateUnsetPath allows $schema and container keys hostOverrides.<h> and metrics.modules.<m>", func(t *testing.T) {
		for _, path := range []string{"$schema", "hostOverrides.codex", "metrics.modules.quota"} {
			if _, err := ValidateUnsetPath(path, false); err != nil {
				t.Fatalf("expected ValidateUnsetPath(%q) to succeed, got %v", path, err)
			}
		}
	})
}
