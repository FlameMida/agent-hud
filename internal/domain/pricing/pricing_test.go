package pricing_test

import (
	"math"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/pricing"
)

func floatPtr(v float64) *float64 { return &v }
func int64Ptr(v int64) *int64     { return &v }

func TestLookupPriceFourTierAndDecoupledContextWindow(t *testing.T) {
	cat := &pricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: 1700000000,
		Source:        "litellm+openrouter",
		Models: map[string]pricing.ModelPrice{
			"gpt-5.4": {
				InputPer1M:        2.5,
				OutputPer1M:       10.0,
				CacheReadPer1M:    0.625,
				CacheWrite5mPer1M: 3.125,
				CacheWrite1hPer1M: 5.0,
				ContextWindow:     272_000,
			},
			"claude-sonnet-4-5": {
				InputPer1M:        3.0,
				OutputPer1M:       15.0,
				CacheReadPer1M:    0.3,
				CacheWrite5mPer1M: 3.75,
				CacheWrite1hPer1M: 6.0,
				ContextWindow:     200_000,
			},
		},
	}

	t.Run("contextWindow-only override does NOT elevate pricing to TrustTier=4 and preserves channelMultiplier", func(t *testing.T) {
		overrides := map[string]pricing.PriceOverride{
			"gpt-5.4": {ContextWindow: int64Ptr(400_000)},
		}

		// Without channel multiplier: stays at catalog tier (TrustTier=3, NOT 4).
		directRes := pricing.LookupPrice(pricing.LookupRequest{
			ModelID:   "gpt-5.4",
			Overrides: overrides,
			Catalog:   cat,
		})
		if directRes.TrustTier != 3 || directRes.Source != "catalog" {
			t.Fatalf("contextWindow-only override elevated pricing: got tier=%d source=%q, want tier=3 source=catalog", directRes.TrustTier, directRes.Source)
		}
		if math.Abs(directRes.Price.InputPer1M-2.5) > 1e-9 {
			t.Fatalf("unexpected input price: %v", directRes.Price.InputPer1M)
		}

		// With channelMultipliers["relay"] = 0.5: window is 400000 (override), cost continues to multiply by 0.5!
		win, winSrc := pricing.ResolveContextWindow("gpt-5.4", *overrides["gpt-5.4"].ContextWindow, 200_000, cat)
		if win != 400_000 || winSrc != "override" {
			t.Fatalf("ResolveContextWindow = (%d, %q), want (400000, override)", win, winSrc)
		}

		relayRes := pricing.LookupPrice(pricing.LookupRequest{
			ModelID:            "gpt-5.4",
			GatewayHost:        "relay",
			Overrides:          overrides,
			ChannelMultipliers: map[string]float64{"relay": 0.5},
			Catalog:            cat,
		})
		if relayRes.Source != "channel_multiplier" || math.Abs(relayRes.Multiplier-0.5) > 1e-9 {
			t.Fatalf("expected channel_multiplier 0.5, got %+v", relayRes)
		}
		if math.Abs(relayRes.Price.InputPer1M-1.25) > 1e-9 || math.Abs(relayRes.Price.OutputPer1M-5.0) > 1e-9 {
			t.Fatalf("multiplier not applied cleanly: %+v", relayRes.Price)
		}
	})

	t.Run("single price field input=0 overrides only input, inherits rest, skips multiplier, TrustTier=4", func(t *testing.T) {
		overrides := map[string]pricing.PriceOverride{
			"gpt-5.4": {Input: floatPtr(0)},
		}
		res := pricing.LookupPrice(pricing.LookupRequest{
			ModelID:            "gpt-5.4",
			GatewayHost:        "relay",
			Overrides:          overrides,
			ChannelMultipliers: map[string]float64{"relay": 0.5},
			Catalog:            cat,
		})
		if res.TrustTier != 4 || res.Source != "override" || res.Multiplier != 1.0 {
			t.Fatalf("expected override tier=4 mult=1.0, got %+v", res)
		}
		if res.Price.InputPer1M != 0 {
			t.Fatalf("expected InputPer1M=0, got %v", res.Price.InputPer1M)
		}
		if math.Abs(res.Price.OutputPer1M-10.0) > 1e-9 || math.Abs(res.Price.CacheReadPer1M-0.625) > 1e-9 {
			t.Fatalf("unset fields should inherit unscaled catalog price: %+v", res.Price)
		}
	})

	t.Run("gateway prefix stripping applies only during lookup", func(t *testing.T) {
		res := pricing.LookupPrice(pricing.LookupRequest{
			ModelID: "openrouter/anthropic/claude-sonnet-4-5",
			Catalog: cat,
		})
		if !res.Found || res.Source != "catalog" || math.Abs(res.Price.InputPer1M-3.0) > 1e-9 {
			t.Fatalf("gateway stripped lookup failed: %+v", res)
		}
	})

	t.Run("context window priority override > host > model_tag > catalog > builtin > unknown", func(t *testing.T) {
		if w, src := pricing.ResolveContextWindow("claude-sonnet-4-5[1m]", 512_000, 300_000, cat); w != 512_000 || src != "override" {
			t.Fatalf("override branch: got (%d, %q)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("claude-sonnet-4-5[1m]", 0, 300_000, cat); w != 300_000 || src != "host" {
			t.Fatalf("host branch: got (%d, %q)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("claude-sonnet-4-5[1m]", 0, 0, cat); w != 1_000_000 || src != "model_tag" {
			t.Fatalf("model_tag branch: got (%d, %q)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("openrouter/openai/gpt-5.4", 0, 0, cat); w != 272_000 || src != "catalog" {
			t.Fatalf("catalog branch: got (%d, %q)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("gemini-2.5-pro", 0, 0, cat); w != 1_000_000 || src != "builtin" {
			t.Fatalf("builtin branch: got (%d, %q)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("completely-unknown-private-model-xyz", 0, 0, cat); w != 0 || src != "" {
			t.Fatalf("unknown branch: got (%d, %q)", w, src)
		}
	})

	t.Run("display-name model IDs with spaces normalize to hyphenated catalog slugs", func(t *testing.T) {
		agyCat := &pricing.Catalog{
			Models: map[string]pricing.ModelPrice{
				"gemini-4-neon":     {InputPer1M: 3.0, OutputPer1M: 15.0, ContextWindow: 1_048_576},
				"claude-sonnet-5.5": {InputPer1M: 3.0, OutputPer1M: 15.0, ContextWindow: 1_000_000},
			},
		}
		if w, src := pricing.ResolveContextWindow("Gemini 4 Neon (XHigh)", 0, 0, agyCat); w != 1_048_576 || src != "catalog" {
			t.Fatalf("Gemini 4 Neon (XHigh): got (%d, %q), want (1048576, catalog)", w, src)
		}
		if w, src := pricing.ResolveContextWindow("Claude Sonnet 5.5 (thinking)", 0, 0, agyCat); w != 1_000_000 || src != "catalog" {
			t.Fatalf("Claude Sonnet 5.5 (thinking): got (%d, %q), want (1000000, catalog)", w, src)
		}
	})

	t.Run("builtin catalog has non-empty static models", func(t *testing.T) {
		b := pricing.BuiltinCatalog()
		if len(b.Models) < 10 {
			t.Fatalf("expected >= 10 builtin models, got %d", len(b.Models))
		}
	})
}
