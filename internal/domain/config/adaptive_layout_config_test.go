package config_test

import (
	"reflect"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
)

func boolP(v bool) *bool { return &v }

func TestExplicitRowsCompatMatrixAndSecondaryMergeProvenance(t *testing.T) {
	base, err := config.PresetProfile("full")
	if err != nil {
		t.Fatalf("PresetProfile(full): %v", err)
	}
	if !base.ProvenanceResolved || base.ExplicitWideRows || base.ExplicitNarrowRows || base.ExplicitHideSegments {
		t.Fatalf("PresetProfile(full) provenance = resolved:%v wide:%v narrow:%v hide:%v, want true/false/false/false",
			base.ProvenanceResolved, base.ExplicitWideRows, base.ExplicitNarrowRows, base.ExplicitHideSegments)
	}

	customWide := []config.RowSpec{{Left: []string{"model", "context", "custom:project"}}}
	customNarrow := []config.RowSpec{{Left: []string{"model", "custom:narrow"}}}

	t.Run("1_unconfigured_uses_builtin_wide_and_narrow", func(t *testing.T) {
		eff := config.ApplyGlobalProfile(base, config.Profile{})
		if !eff.ProvenanceResolved || eff.ExplicitWideRows || eff.ExplicitNarrowRows {
			t.Fatalf("unconfigured provenance = resolved:%v wide:%v narrow:%v", eff.ProvenanceResolved, eff.ExplicitWideRows, eff.ExplicitNarrowRows)
		}
		wideRows := eff.EffectiveRows("claude", 120)
		narrowRows := eff.EffectiveRows("claude", 80)
		if len(wideRows) != 4 {
			t.Fatalf("builtin full wide rows = %d, want 4 (%+v)", len(wideRows), wideRows)
		}
		if len(narrowRows) != 5 {
			t.Fatalf("builtin full narrow rows = %d, want 5 (%+v)", len(narrowRows), narrowRows)
		}
	})

	t.Run("2_only_explicit_wide_rows_inherited_in_narrow", func(t *testing.T) {
		eff := config.ApplyGlobalProfile(base, config.Profile{
			Layout: config.LayoutSpec{Rows: customWide},
		})
		if !eff.ProvenanceResolved || !eff.ExplicitWideRows || eff.ExplicitNarrowRows {
			t.Fatalf("only-wide provenance = resolved:%v wide:%v narrow:%v, want true/true/false",
				eff.ProvenanceResolved, eff.ExplicitWideRows, eff.ExplicitNarrowRows)
		}
		if got := eff.EffectiveRows("claude", 120); !reflect.DeepEqual(got, customWide) {
			t.Fatalf("wide rows = %+v, want %+v", got, customWide)
		}
		if got := eff.EffectiveRows("claude", 80); !reflect.DeepEqual(got, customWide) {
			t.Fatalf("narrow rows overwritten by builtin Narrow.Rows: got %+v, want inherited %+v", got, customWide)
		}
	})

	t.Run("3_only_explicit_narrow_rows_keeps_builtin_wide", func(t *testing.T) {
		eff := config.ApplyGlobalProfile(base, config.Profile{
			Layout: config.LayoutSpec{Narrow: config.NarrowSpec{Rows: customNarrow}},
		})
		if !eff.ProvenanceResolved || eff.ExplicitWideRows || !eff.ExplicitNarrowRows {
			t.Fatalf("only-narrow provenance = resolved:%v wide:%v narrow:%v, want true/false/true",
				eff.ProvenanceResolved, eff.ExplicitWideRows, eff.ExplicitNarrowRows)
		}
		if got := eff.EffectiveRows("claude", 120); !reflect.DeepEqual(got, base.Layout.Rows) {
			t.Fatalf("wide rows = %+v, want builtin %+v", got, base.Layout.Rows)
		}
		if got := eff.EffectiveRows("claude", 80); !reflect.DeepEqual(got, customNarrow) {
			t.Fatalf("narrow rows = %+v, want %+v", got, customNarrow)
		}
	})

	t.Run("4_both_explicit_wide_and_narrow", func(t *testing.T) {
		eff := config.ApplyGlobalProfile(base, config.Profile{
			Layout: config.LayoutSpec{
				Rows:   customWide,
				Narrow: config.NarrowSpec{Rows: customNarrow},
			},
		})
		if !eff.ExplicitWideRows || !eff.ExplicitNarrowRows {
			t.Fatalf("both explicit flags = wide:%v narrow:%v, want true/true", eff.ExplicitWideRows, eff.ExplicitNarrowRows)
		}
		if got := eff.EffectiveRows("claude", 120); !reflect.DeepEqual(got, customWide) {
			t.Fatalf("wide rows = %+v, want %+v", got, customWide)
		}
		if got := eff.EffectiveRows("claude", 80); !reflect.DeepEqual(got, customNarrow) {
			t.Fatalf("narrow rows = %+v, want %+v", got, customNarrow)
		}
	})

	t.Run("5_hostOverride_preset_switches_both_wide_and_narrow_and_resets_explicit", func(t *testing.T) {
		zenBase, err := config.PresetProfile("zen")
		if err != nil {
			t.Fatal(err)
		}
		eff := config.ApplyGlobalProfile(base, config.Profile{
			Layout: config.LayoutSpec{
				Rows: customWide,
			},
			HostOverrides: map[string]*config.Profile{
				"pi": {Preset: "zen"},
			},
		})
		piProf := config.ResolveForHost(eff, "pi")
		if piProf.Preset != "zen" {
			t.Fatalf("pi preset = %q, want zen", piProf.Preset)
		}
		if piProf.ExplicitWideRows || piProf.ExplicitNarrowRows || piProf.ExplicitHideSegments {
			t.Fatalf("hostOverrides.pi.preset=zen must reset explicit flags, got wide:%v narrow:%v hide:%v",
				piProf.ExplicitWideRows, piProf.ExplicitNarrowRows, piProf.ExplicitHideSegments)
		}
		if got := piProf.EffectiveRows("pi", 120); !reflect.DeepEqual(got, zenBase.Layout.Rows) {
			t.Fatalf("pi wide rows = %+v, want zen %+v", got, zenBase.Layout.Rows)
		}
		if got := piProf.EffectiveRows("pi", 80); !reflect.DeepEqual(got, zenBase.Layout.Narrow.Rows) {
			t.Fatalf("pi narrow rows = %+v, want zen %+v", got, zenBase.Layout.Narrow.Rows)
		}
	})

	t.Run("6_secondary_merge_of_resolved_profile_preserves_provenance_and_preset_reset", func(t *testing.T) {
		resolvedFull := config.ApplyGlobalProfile(base, config.Profile{Locale: "zh-CN"})
		cloned := config.CloneProfile(resolvedFull)
		if !cloned.ProvenanceResolved || cloned.ExplicitWideRows || cloned.ExplicitNarrowRows {
			t.Fatalf("CloneProfile corrupted provenance: %+v", cloned)
		}
		reMerged, warns := config.MergeWorkspaceOverlay(base, cloned, false)
		if len(warns) != 0 {
			t.Fatalf("unexpected warnings: %+v", warns)
		}
		if !reMerged.ProvenanceResolved || reMerged.ExplicitWideRows || reMerged.ExplicitNarrowRows || reMerged.ExplicitHideSegments {
			t.Fatalf("secondary MergeWorkspaceOverlay polluted builtin preset as explicit: resolved:%v wide:%v narrow:%v hide:%v",
				reMerged.ProvenanceResolved, reMerged.ExplicitWideRows, reMerged.ExplicitNarrowRows, reMerged.ExplicitHideSegments)
		}

		// Secondary merge of resolved explicit profile keeps ExplicitWideRows=true.
		resolvedExplicit := config.ApplyGlobalProfile(base, config.Profile{
			Layout: config.LayoutSpec{Rows: customWide},
		})
		reMergedExplicit, _ := config.MergeWorkspaceOverlay(base, resolvedExplicit, false)
		if !reMergedExplicit.ProvenanceResolved || !reMergedExplicit.ExplicitWideRows || reMergedExplicit.ExplicitNarrowRows {
			t.Fatalf("secondary merge lost ExplicitWideRows: resolved:%v wide:%v narrow:%v",
				reMergedExplicit.ProvenanceResolved, reMergedExplicit.ExplicitWideRows, reMergedExplicit.ExplicitNarrowRows)
		}

		// Overlaying sparse preset="zen" on top of explicit rows resets all three Explicit* flags.
		afterZen, _ := config.MergeWorkspaceOverlay(resolvedExplicit, config.Profile{Preset: "zen"}, false)
		if afterZen.Preset != "zen" || afterZen.ExplicitWideRows || afterZen.ExplicitNarrowRows || afterZen.ExplicitHideSegments {
			t.Fatalf("sparse preset=zen overlay failed to reset explicit flags: preset=%q wide:%v narrow:%v hide:%v",
				afterZen.Preset, afterZen.ExplicitWideRows, afterZen.ExplicitNarrowRows, afterZen.ExplicitHideSegments)
		}
	})
}

func TestNarrowDefaultMarginsMinGapAndExplicitOverride(t *testing.T) {
	prof, err := config.PresetProfile("full")
	if err != nil {
		t.Fatal(err)
	}

	// Default wide (>=110): pad 2/2, minGap 4.
	if l, r := prof.EffectivePaddingForWidth(120); l != 2 || r != 2 {
		t.Fatalf("EffectivePaddingForWidth(120) = (%d,%d), want (2,2)", l, r)
	}
	if l, r := prof.EffectivePaddingForWidth(110); l != 2 || r != 2 {
		t.Fatalf("EffectivePaddingForWidth(110) = (%d,%d), want (2,2)", l, r)
	}
	if g := prof.EffectiveMinGapForWidth(120); g != 4 {
		t.Fatalf("EffectiveMinGapForWidth(120) = %d, want 4", g)
	}
	if g := prof.EffectiveMinGapForWidth(110); g != 4 {
		t.Fatalf("EffectiveMinGapForWidth(110) = %d, want 4", g)
	}

	// Default narrow (<110): pad 1/1, minGap 2.
	if l, r := prof.EffectivePaddingForWidth(109); l != 1 || r != 1 {
		t.Fatalf("EffectivePaddingForWidth(109) = (%d,%d), want (1,1)", l, r)
	}
	if l, r := prof.EffectivePaddingForWidth(80); l != 1 || r != 1 {
		t.Fatalf("EffectivePaddingForWidth(80) = (%d,%d), want (1,1)", l, r)
	}
	if g := prof.EffectiveMinGapForWidth(109); g != 2 {
		t.Fatalf("EffectiveMinGapForWidth(109) = %d, want 2", g)
	}
	if g := prof.EffectiveMinGapForWidth(80); g != 2 {
		t.Fatalf("EffectiveMinGapForWidth(80) = %d, want 2", g)
	}

	// Legacy HorizontalPadding=0 falls back to default; >0 overrides both widths.
	zeroLegacy := config.CloneProfile(prof)
	zeroLegacy.Layout.HorizontalPadding = 0
	if l, r := zeroLegacy.EffectivePaddingForWidth(80); l != 1 || r != 1 {
		t.Fatalf("HorizontalPadding=0 @ 80 = (%d,%d), want default (1,1)", l, r)
	}
	legacy4 := config.CloneProfile(prof)
	legacy4.Layout.HorizontalPadding = 4
	if l, r := legacy4.EffectivePaddingForWidth(80); l != 4 || r != 4 {
		t.Fatalf("HorizontalPadding=4 @ 80 = (%d,%d), want (4,4)", l, r)
	}

	// Explicit PaddingLeft=3, PaddingRight=3, MinGap=5 override narrow & wide defaults.
	exp := config.CloneProfile(prof)
	exp.Layout.PaddingLeft = pInt(3)
	exp.Layout.PaddingRight = pInt(3)
	exp.Layout.MinGap = pInt(5)
	for _, w := range []int{80, 120} {
		if l, r := exp.EffectivePaddingForWidth(w); l != 3 || r != 3 {
			t.Fatalf("explicit pad @ %d = (%d,%d), want (3,3)", w, l, r)
		}
		if g := exp.EffectiveMinGapForWidth(w); g != 5 {
			t.Fatalf("explicit minGap @ %d = %d, want 5", w, g)
		}
	}

	// Explicit 0 padding honored.
	zeroExp := config.CloneProfile(prof)
	zeroExp.Layout.PaddingLeft = pInt(0)
	zeroExp.Layout.PaddingRight = pInt(0)
	if l, r := zeroExp.EffectivePaddingForWidth(80); l != 0 || r != 0 {
		t.Fatalf("explicit 0/0 pad @ 80 = (%d,%d), want (0,0)", l, r)
	}
}

func TestActiveSegmentCapabilitiesUnionAndHideAlias(t *testing.T) {
	// 1. quota:primary / quota:secondary map to "quota"; sandbox maps to "environment".
	caps1 := config.ActiveSegmentCapabilities([]config.RowSpec{{Right: []string{"quota:primary"}}})
	if _, ok := caps1["quota"]; !ok {
		t.Fatalf("quota:primary must map to capability 'quota', got %+v", caps1)
	}
	if _, ok := caps1["quota:primary"]; !ok {
		t.Fatalf("quota:primary must retain original slot ID, got %+v", caps1)
	}
	caps2 := config.ActiveSegmentCapabilities([]config.RowSpec{{Right: []string{"quota:secondary", "sandbox"}}})
	if _, ok := caps2["quota"]; !ok {
		t.Fatalf("quota:secondary must map to capability 'quota', got %+v", caps2)
	}
	if _, ok := caps2["environment"]; !ok {
		t.Fatalf("sandbox must map to capability 'environment', got %+v", caps2)
	}

	// 2. Built-in compact preset returns full state-branch capability union at narrow 80 cols.
	compactProf, err := config.PresetProfile("compact")
	if err != nil {
		t.Fatal(err)
	}
	compactCaps := config.ActiveSegmentCapabilitiesForProfile(compactProf, "claude", 80)
	for _, want := range []string{"speed", "mcp", "tokens", "quota", "quota:primary", "quota:secondary", "cache", "tools", "agents", "tasks", "sandbox", "environment"} {
		if _, ok := compactCaps[want]; !ok {
			t.Errorf("compact narrow capability union missing %q (got %+v)", want, compactCaps)
		}
	}

	// 3. Built-in minimal preset separates duration display from unconditional transcript trigger set.
	minProf, err := config.PresetProfile("minimal")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []int{80, 120} {
		minCaps := config.ActiveSegmentCapabilitiesForProfile(minProf, "claude", w)
		for _, want := range []string{"status", "model", "context", "project", "git", "quota", "quota:primary", "cost"} {
			if _, ok := minCaps[want]; !ok {
				t.Errorf("minimal width=%d missing expected capability %q", w, want)
			}
		}
		for _, forbid := range []string{"duration", "speed", "tokens", "tools", "mcp"} {
			if _, ok := minCaps[forbid]; ok {
				t.Errorf("minimal width=%d must NOT include transcript trigger %q in capability set", w, forbid)
			}
		}
	}
	// Explicit custom rows with duration DO include "duration".
	customDur := config.ApplyGlobalProfile(minProf, config.Profile{
		Layout: config.LayoutSpec{
			Rows: []config.RowSpec{{Left: []string{"model", "duration"}}},
		},
	})
	durCaps := config.ActiveSegmentCapabilitiesForProfile(customDur, "claude", 80)
	if _, ok := durCaps["duration"]; !ok {
		t.Fatalf("explicit custom rows with duration must include 'duration', got %+v", durCaps)
	}

	// 4. ExpandHiddenSegments(["quota"]) hides quota, quota:primary, quota:secondary and removes them from capabilities.
	expanded := config.ExpandHiddenSegments([]string{"quota"})
	for _, k := range []string{"quota", "quota:primary", "quota:secondary"} {
		if _, ok := expanded[k]; !ok {
			t.Fatalf("ExpandHiddenSegments([quota]) missing %q", k)
		}
	}
	fullProf, _ := config.PresetProfile("full")
	hideQuota := config.ApplyGlobalProfile(fullProf, config.Profile{
		Layout: config.LayoutSpec{
			Narrow: config.NarrowSpec{HideSegments: []string{"quota"}},
		},
	})
	hqCaps := config.ActiveSegmentCapabilitiesForProfile(hideQuota, "agy", 80)
	for _, k := range []string{"quota", "quota:primary", "quota:secondary"} {
		if _, ok := hqCaps[k]; ok {
			t.Errorf("hideSegments:[quota] at 80 cols must remove %q from capabilities, got %+v", k, hqCaps)
		}
	}
	for _, r := range hideQuota.EffectiveRows("agy", 80) {
		for _, id := range append(append([]string{}, r.Left...), r.Right...) {
			if id == "quota" || id == "quota:primary" || id == "quota:secondary" {
				t.Errorf("hideSegments:[quota] leaked %q in EffectiveRows", id)
			}
		}
	}

	// 5. Explicit empty hideSegments: []string{} clears inherited hidden segments.
	clearHide, _ := config.MergeWorkspaceOverlay(fullProf, config.Profile{
		Layout: config.LayoutSpec{Narrow: config.NarrowSpec{HideSegments: []string{}}},
	}, false)
	if !clearHide.ExplicitHideSegments || clearHide.Layout.Narrow.HideSegments == nil || len(clearHide.Layout.Narrow.HideSegments) != 0 {
		t.Fatalf("explicit empty hideSegments failed: explicit=%v slice=%#v", clearHide.ExplicitHideSegments, clearHide.Layout.Narrow.HideSegments)
	}
}

func TestCostEnabledTriStateValidationAndDiff(t *testing.T) {
	full, err := config.PresetProfile("full")
	if err != nil {
		t.Fatal(err)
	}
	if full.CostEnabled() {
		t.Fatalf("default PresetProfile(full).CostEnabled() = true, want false")
	}
	if (config.Profile{}).CostEnabled() {
		t.Fatalf("zero Profile{}.CostEnabled() = true, want false")
	}

	// ValidateAndCoerceSet & ValidateUnsetPath
	for _, tc := range []struct {
		key  string
		raw  string
		ptr  string
		want bool
	}{
		{"cost.enabled", "true", "/cost/enabled", true},
		{"cost.enabled", "false", "/cost/enabled", false},
		{"hostOverrides.pi.cost.enabled", "false", "/hostOverrides/pi/cost/enabled", false},
	} {
		ptr, val, err := config.ValidateAndCoerceSet(tc.key, tc.raw, false)
		if err != nil {
			t.Fatalf("ValidateAndCoerceSet(%q, %q) err: %v", tc.key, tc.raw, err)
		}
		if ptr != tc.ptr || val != tc.want {
			t.Fatalf("ValidateAndCoerceSet(%q, %q) = (%q, %#v), want (%q, %v)", tc.key, tc.raw, ptr, val, tc.ptr, tc.want)
		}
		uptr, err := config.ValidateUnsetPath(tc.key, false)
		if err != nil || uptr != tc.ptr {
			t.Fatalf("ValidateUnsetPath(%q) = (%q, %v), want (%q, nil)", tc.key, uptr, err, tc.ptr)
		}
	}
	if _, _, err := config.ValidateAndCoerceSet("cost.enabled", "maybe", false); err == nil {
		t.Fatalf("ValidateAndCoerceSet(cost.enabled, maybe) succeeded, want error")
	}

	// DiffProfile and isEmptyProfile preserve explicit false (including inside hostOverrides).
	draft := config.Profile{
		Cost: config.CostSpec{Enabled: boolP(false)},
		HostOverrides: map[string]*config.Profile{
			"pi": {Cost: config.CostSpec{Enabled: boolP(false)}},
		},
	}
	ops := config.DiffProfile(config.Profile{}, draft)
	wantOps := map[string]bool{
		"/cost/enabled":                  false,
		"/hostOverrides/pi/cost/enabled": false,
	}
	for ptr, wantVal := range wantOps {
		found := false
		for _, op := range ops {
			if op.Pointer == ptr && !op.Remove && op.Value == wantVal {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("DiffProfile missing explicit false Set %s=%v in %+v", ptr, wantVal, ops)
		}
	}

	// Merge & ResolveForHost propagation: global true + hostOverrides.pi false -> false for pi, true for claude.
	eff := config.ApplyGlobalProfile(full, config.Profile{
		Cost: config.CostSpec{Enabled: boolP(true)},
		HostOverrides: map[string]*config.Profile{
			"pi": {Cost: config.CostSpec{Enabled: boolP(false)}},
		},
	})
	if !config.ResolveForHost(eff, "claude").CostEnabled() {
		t.Fatalf("claude should inherit global cost.enabled=true")
	}
	if config.ResolveForHost(eff, "pi").CostEnabled() {
		t.Fatalf("pi hostOverride cost.enabled=false must override global true")
	}

	// CloneProfile isolates Cost.Enabled pointer.
	cloned := config.CloneProfile(eff)
	*cloned.Cost.Enabled = false
	if !eff.CostEnabled() {
		t.Fatalf("CloneProfile did not deep-copy Cost.Enabled")
	}
}

func TestMaterial3DefaultsAndExplicitOverrides(t *testing.T) {
	spec := config.DefaultMetricDisplaySpec()
	if spec.BarWidth != 8 || spec.NarrowBarWidth != 5 || spec.BarStyle != "bar" || spec.ValueFormat != "both" {
		t.Fatalf("DefaultMetricDisplaySpec() = %+v, want BarWidth=8 NarrowBarWidth=5 BarStyle=bar ValueFormat=both", spec)
	}
	if config.DefaultPathStyle != "full" || config.DefaultPathMaxLength != 32 {
		t.Fatalf("DefaultPath = (%q, %d), want (full, 32)", config.DefaultPathStyle, config.DefaultPathMaxLength)
	}
	if got := (config.Profile{}).EffectivePathStyle(); got != "full" {
		t.Fatalf("EffectivePathStyle() = %q, want full", got)
	}
	if got := (config.Profile{}).EffectivePathMaxLength(); got != 32 {
		t.Fatalf("EffectivePathMaxLength() = %d, want 32", got)
	}
	if got := (config.Profile{}).NarrowBreakpoint(); got != 110 {
		t.Fatalf("NarrowBreakpoint() = %d, want 110", got)
	}

	for _, name := range config.ThemeNames() {
		th, ok := config.ThemePreset(name)
		if !ok {
			t.Fatalf("ThemePreset(%q) missing", name)
		}
		if th.Separator != "  " {
			t.Errorf("ThemePreset(%q).Separator = %q, want double space %q", name, th.Separator, "  ")
		}
	}

	// ASCII keeps " | "; explicit separator wins.
	asciiProf := config.Profile{Theme: config.ThemeSpec{Icons: "ascii"}}
	if sep := asciiProf.EffectiveTheme().Separator; sep != " | " {
		t.Fatalf("ASCII EffectiveTheme().Separator = %q, want %q", sep, " | ")
	}
	expSep := config.Profile{Theme: config.ThemeSpec{Icons: "ascii", Separator: " │ "}}
	if sep := expSep.EffectiveTheme().Separator; sep != " │ " {
		t.Fatalf("explicit separator under ASCII = %q, want %q", sep, " │ ")
	}

	// Default full wide/narrow rows omit session and include sandbox + quota:primary + quota:secondary.
	full, err := config.PresetProfile("full")
	if err != nil {
		t.Fatal(err)
	}
	if full.Layout.Narrow.Breakpoint != 110 {
		t.Fatalf("full.Layout.Narrow.Breakpoint = %d, want 110", full.Layout.Narrow.Breakpoint)
	}
	checkRows := func(label string, rows []config.RowSpec) {
		seen := make(map[string]bool)
		for _, r := range rows {
			for _, id := range append(append([]string{}, r.Left...), r.Right...) {
				seen[id] = true
			}
		}
		if seen["session"] {
			t.Errorf("%s must omit default 'session' segment", label)
		}
		for _, want := range []string{"sandbox", "quota:primary", "quota:secondary"} {
			if !seen[want] {
				t.Errorf("%s missing %q (seen=%+v)", label, want, seen)
			}
		}
	}
	checkRows("full wide", full.Layout.Rows)
	checkRows("full narrow", full.Layout.Narrow.Rows)
}
