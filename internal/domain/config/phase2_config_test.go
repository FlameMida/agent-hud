package config_test

import (
	"math"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/port"
)

func pBool(v bool) *bool           { return &v }
func pInt(v int) *int              { return &v }
func pInt64(v int64) *int64        { return &v }
func pFloat64(v float64) *float64  { return &v }

func TestWorkspaceCorruptKeepsGlobalDisplayButForcesOfflineAndMonotonicTightening(t *testing.T) {
	t.Run("workspace corrupt forces fail-closed offline while keeping global display", func(t *testing.T) {
		global := config.Profile{
			Preset: "compact",
			Behavior: config.BehaviorSpec{
				Offline: pBool(false),
			},
			Pricing: config.PricingSpec{
				AutoRefresh: pBool(true),
			},
			Quota: config.QuotaSpec{
				AgyAutoSync: pBool(true),
			},
		}
		pol := config.ResolveEffectiveNetworkPolicy(global, config.Profile{}, "claude", nil, false, port.ErrWorkspaceConfigInvalid)
		if !pol.Offline || pol.PricingAutoRefresh || pol.AgyAutoSync {
			t.Fatalf("expected fail-closed offline on ErrWorkspaceConfigInvalid, got %+v", pol)
		}
	})

	t.Run("workspace root and hostOverrides.claude cannot relax global offline or disabled refreshes", func(t *testing.T) {
		global := config.Profile{
			Preset: "full",
			Behavior: config.BehaviorSpec{
				Offline: pBool(true),
			},
			Pricing: config.PricingSpec{
				AutoRefresh: pBool(false),
			},
			Quota: config.QuotaSpec{
				AgyAutoSync: pBool(false),
			},
		}
		ws := config.Profile{
			Behavior: config.BehaviorSpec{
				Offline: pBool(false),
			},
			Pricing: config.PricingSpec{
				AutoRefresh: pBool(true),
			},
			Quota: config.QuotaSpec{
				AgyAutoSync: pBool(true),
			},
			HostOverrides: map[string]*config.Profile{
				"claude": {
					Behavior: config.BehaviorSpec{Offline: pBool(false)},
					Pricing:  config.PricingSpec{AutoRefresh: pBool(true)},
					Quota:    config.QuotaSpec{AgyAutoSync: pBool(true)},
				},
			},
		}

		merged, warnings := config.MergeWorkspaceOverlay(global, ws, false)
		if !merged.OfflineEnabled() {
			t.Fatalf("workspace root relaxed global offline")
		}
		if merged.PricingAutoRefreshEnabled() {
			t.Fatalf("workspace root relaxed global pricing.autoRefresh")
		}
		if merged.AgyAutoSyncEnabled() {
			t.Fatalf("workspace root relaxed global quota.agyAutoSync")
		}
		claudeEff := merged.WithHostOverride("claude")
		if !claudeEff.OfflineEnabled() || claudeEff.PricingAutoRefreshEnabled() || claudeEff.AgyAutoSyncEnabled() {
			t.Fatalf("workspace hostOverrides.claude relaxed global network restrictions: %+v", claudeEff)
		}

		wantWarnKeys := []string{
			"behavior.offline",
			"pricing.autoRefresh",
			"quota.agyAutoSync",
			"hostOverrides.claude.behavior.offline",
			"hostOverrides.claude.pricing.autoRefresh",
			"hostOverrides.claude.quota.agyAutoSync",
		}
		gotKeys := make(map[string]bool, len(warnings))
		for _, w := range warnings {
			gotKeys[w.BlockedKey] = true
		}
		for _, wk := range wantWarnKeys {
			if !gotKeys[wk] {
				t.Errorf("missing SecurityWarning for %q; got warnings=%+v", wk, warnings)
			}
		}

		// ResolveEffectiveNetworkPolicy must also enforce monotonic tightening even on raw inputs.
		pol := config.ResolveEffectiveNetworkPolicy(global, ws, "claude", nil, false, nil)
		if !pol.Offline || pol.PricingAutoRefresh || pol.AgyAutoSync {
			t.Fatalf("ResolveEffectiveNetworkPolicy allowed workspace relaxation: %+v", pol)
		}
	})

	t.Run("ValidateProfile enforces bounds on pricing, multipliers, quota, and cost.source", func(t *testing.T) {
		valid := config.Profile{
			Cost:     config.CostSpec{Source: "catalog"},
			Behavior: config.BehaviorSpec{Offline: pBool(false)},
			Pricing: config.PricingSpec{
				AutoRefresh:  pBool(true),
				RefreshHours: pInt(24),
				Overrides: map[string]config.PricingOverrideSpec{
					"gpt-5.4": {
						Input:         pFloat64(0), // explicit free 0 is valid!
						Output:        pFloat64(10.0),
						ContextWindow: pInt64(400_000),
					},
				},
				ChannelMultipliers: map[string]float64{
					"free-relay": 0.0,
					"relay":      0.5,
				},
			},
			Quota: config.QuotaSpec{
				AgyAutoSync:        pBool(true),
				AgySyncCooldownSec: pInt(90),
			},
		}
		if err := config.ValidateProfile(valid, false); err != nil {
			t.Fatalf("expected valid profile, got error: %v", err)
		}

		badCases := []struct {
			name string
			p    config.Profile
		}{
			{"negative input price", config.Profile{Pricing: config.PricingSpec{Overrides: map[string]config.PricingOverrideSpec{"m": {Input: pFloat64(-0.1)}}}}},
			{"input > 10000", config.Profile{Pricing: config.PricingSpec{Overrides: map[string]config.PricingOverrideSpec{"m": {Input: pFloat64(10001)}}}}},
			{"NaN input", config.Profile{Pricing: config.PricingSpec{Overrides: map[string]config.PricingOverrideSpec{"m": {Input: pFloat64(math.NaN())}}}}},
			{"contextWindow < 1024", config.Profile{Pricing: config.PricingSpec{Overrides: map[string]config.PricingOverrideSpec{"m": {ContextWindow: pInt64(1023)}}}}},
			{"contextWindow > 100000000", config.Profile{Pricing: config.PricingSpec{Overrides: map[string]config.PricingOverrideSpec{"m": {ContextWindow: pInt64(100_000_001)}}}}},
			{"multiplier < 0", config.Profile{Pricing: config.PricingSpec{ChannelMultipliers: map[string]float64{"r": -0.1}}}},
			{"multiplier > 100", config.Profile{Pricing: config.PricingSpec{ChannelMultipliers: map[string]float64{"r": 100.1}}}},
			{"cooldown < 60", config.Profile{Quota: config.QuotaSpec{AgySyncCooldownSec: pInt(59)}}},
			{"cooldown > 120", config.Profile{Quota: config.QuotaSpec{AgySyncCooldownSec: pInt(121)}}},
			{"refreshHours < 1", config.Profile{Pricing: config.PricingSpec{RefreshHours: pInt(0)}}},
			{"refreshHours > 168", config.Profile{Pricing: config.PricingSpec{RefreshHours: pInt(169)}}},
			{"invalid cost.source", config.Profile{Cost: config.CostSpec{Source: "invalid"}}},
		}
		for _, tc := range badCases {
			if err := config.ValidateProfile(tc.p, false); err == nil {
				t.Errorf("%s: expected validation error, got nil", tc.name)
			}
		}
	})

	t.Run("ParseConfigPath dual syntax and Clone/WithHostOverride/Diff lossless explicit 0", func(t *testing.T) {
		parts, err := config.ParseConfigPath("/pricing/overrides/anthropic~1claude-opus-4-6/input")
		if err != nil {
			t.Fatalf("ParseConfigPath RFC 6901 failed: %v", err)
		}
		want := []string{"pricing", "overrides", "anthropic/claude-opus-4-6", "input"}
		if strings.Join(parts, "|") != strings.Join(want, "|") {
			t.Fatalf("RFC 6901 parts = %v, want %v", parts, want)
		}

		dotParts, err := config.ParseConfigPath("pricing.overrides.gpt-5.4.contextWindow")
		if err != nil {
			t.Fatalf("ParseConfigPath dot path failed: %v", err)
		}
		wantDot := []string{"pricing", "overrides", "gpt-5.4", "contextWindow"}
		if strings.Join(dotParts, "|") != strings.Join(wantDot, "|") {
			t.Fatalf("dot parts = %v, want %v", dotParts, wantDot)
		}

		// DiffProfile preserves explicit 0 free override and channelMultiplier 0.
		base := config.Profile{}
		draft := config.Profile{
			Cost:     config.CostSpec{Source: "catalog"},
			Behavior: config.BehaviorSpec{Offline: pBool(true)},
			Pricing: config.PricingSpec{
				AutoRefresh:  pBool(false),
				RefreshHours: pInt(12),
				Overrides: map[string]config.PricingOverrideSpec{
					"anthropic/claude-opus-4-6": {
						Input:         pFloat64(0),
						ContextWindow: pInt64(1_000_000),
					},
				},
				ChannelMultipliers: map[string]float64{"free": 0.0},
			},
			Quota: config.QuotaSpec{
				AgyAutoSync:        pBool(false),
				AgySyncCooldownSec: pInt(60),
			},
		}

		cloned := config.CloneProfile(draft)
		*cloned.Pricing.Overrides["anthropic/claude-opus-4-6"].Input = 9.9
		if *draft.Pricing.Overrides["anthropic/claude-opus-4-6"].Input != 0 {
			t.Fatalf("CloneProfile aliased PricingOverrideSpec pointer")
		}

		ops := config.DiffProfile(base, draft)
		opMap := make(map[string]config.PatchOp, len(ops))
		for _, op := range ops {
			opMap[op.Pointer] = op
		}
		if op, ok := opMap["/pricing/overrides/anthropic~1claude-opus-4-6/input"]; !ok || op.Remove || op.Value != float64(0) {
			t.Fatalf("explicit 0 input lost in DiffProfile: %+v", opMap)
		}
		if op, ok := opMap["/pricing/channelMultipliers/free"]; !ok || op.Remove || op.Value != float64(0) {
			t.Fatalf("explicit 0 channelMultiplier lost in DiffProfile: %+v", opMap)
		}
		if op, ok := opMap["/quota/agySyncCooldownSec"]; !ok || op.Remove || op.Value != 60 {
			t.Fatalf("quota.agySyncCooldownSec missing in DiffProfile: %+v", opMap)
		}

		// WithHostOverride overlays new fields cleanly.
		parent := config.Profile{
			HostOverrides: map[string]*config.Profile{
				"codex": &draft,
			},
		}
		eff := parent.WithHostOverride("codex")
		if eff.Cost.Source != "catalog" || !eff.OfflineEnabled() || eff.Quota.AgySyncCooldownSec == nil || *eff.Quota.AgySyncCooldownSec != 60 {
			t.Fatalf("WithHostOverride dropped phase2 fields: %+v", eff)
		}
	})
}
