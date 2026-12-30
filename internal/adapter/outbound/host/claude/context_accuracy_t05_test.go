package claude_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/claude"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestClaudeT05SettingsIndependentOfStdinEffortAutoCompactAndEnvOverrides(t *testing.T) {
	norm := claude.NewNormalizer()
	var _ port.DisklessNormalizer = norm

	tmpDir := t.TempDir()
	settingsPath := filepath.Join(tmpDir, "settings.json")

	t.Run("settings_autoCompactWindow_read_even_with_stdin_effort_and_modelSettings_auto_clears_top", func(t *testing.T) {
		cfgJSON := `{
			"autoCompactWindow": 500000,
			"modelSettings": {
				"claude-sonnet-5": { "autoCompactWindow": "auto" },
				"claude-opus-4-7": { "autoCompactWindow": 600000 }
			}
		}`
		if err := os.WriteFile(settingsPath, []byte(cfgJSON), 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"CLAUDE_CONFIG_DIR": tmpDir}

		// 1. Stdin has effort="high", model matches opus-4-7 -> MUST still read settings.json modelSettings=600000.
		rawOpus := []byte(`{
			"version": "2.1.354",
			"model": {"id": "claude-opus-4-7[1m]", "effort": "high"},
			"context_window": {
				"context_window_size": 1000000,
				"used_percentage": 50.0,
				"current_usage": {"input_tokens": 300000}
			}
		}`)
		stOpus, err := norm.Normalize(rawOpus, env)
		if err != nil {
			t.Fatalf("Normalize opus: %v", err)
		}
		if stOpus.Model.Effort != "high" || stOpus.Model.EffortSource != "stdin" {
			t.Fatalf("expected stdin effort=high, got %+v", stOpus.Model)
		}
		if stOpus.HostContextHints == nil {
			t.Fatal("expected non-nil HostContextHints")
		}
		if stOpus.HostContextHints.ClaudeSettingsWindow != 600_000 {
			t.Fatalf("ClaudeSettingsWindow = %d, want 600000 (read independently of stdin effort)", stOpus.HostContextHints.ClaudeSettingsWindow)
		}
		if stOpus.HostContextHints.ClaudeVersion != "2.1.354" {
			t.Fatalf("ClaudeVersion = %q, want 2.1.354", stOpus.HostContextHints.ClaudeVersion)
		}
		if !stOpus.HostContextHints.ClaudeIsOfficialAPI {
			t.Fatalf("ClaudeIsOfficialAPI = false, want true")
		}
		if !stOpus.Context.HasHostUsed || !stOpus.Context.HasHostUsedPct || stOpus.Context.HostUsedPct != 50.0 {
			t.Fatalf("raw host context flags mismatch: %+v", stOpus.Context)
		}

		// 2. modelSettings["claude-sonnet-5"].autoCompactWindow="auto" clears top-level 500000!
		rawSonnet := []byte(`{
			"version": "2.1.334",
			"model": {"id": "claude-sonnet-5[1m]", "effort": "high"},
			"context_window": {
				"context_window_size": 1000000,
				"used_percentage": 80.0,
				"current_usage": {"input_tokens": 320000}
			}
		}`)
		stSonnet, err := norm.Normalize(rawSonnet, env)
		if err != nil {
			t.Fatalf("Normalize sonnet: %v", err)
		}
		if stSonnet.HostContextHints == nil || stSonnet.HostContextHints.ClaudeSettingsWindow != 0 {
			t.Fatalf("modelSettings 'auto' must clear top-level 500000, got %+v", stSonnet.HostContextHints)
		}
		if stSonnet.HostContextHints.ClaudeVersion != "2.1.334" {
			t.Fatalf("ClaudeVersion = %q, want 2.1.334", stSonnet.HostContextHints.ClaudeVersion)
		}

		// 3. Another model without modelSettings override inherits top-level 500000.
		rawOther := []byte(`{
			"version": "2.1.333",
			"model": {"id": "claude-haiku-5-5"},
			"context_window": {"context_window_size": 1000000, "current_usage": {"input_tokens": 100000}}
		}`)
		stOther, err := norm.Normalize(rawOther, env)
		if err != nil {
			t.Fatalf("Normalize other: %v", err)
		}
		if stOther.HostContextHints == nil || stOther.HostContextHints.ClaudeSettingsWindow != 500_000 {
			t.Fatalf("expected top-level 500000 fallback, got %+v", stOther.HostContextHints)
		}
		if stOther.HostContextHints.ClaudeVersion != "2.1.333" {
			t.Fatalf("ClaudeVersion = %q, want 2.1.333", stOther.HostContextHints.ClaudeVersion)
		}

		// 4. NormalizeDiskless must NOT read settings.json.
		stDiskless, err := norm.NormalizeDiskless(rawOpus, env)
		if err != nil {
			t.Fatalf("NormalizeDiskless: %v", err)
		}
		if stDiskless.HostContextHints != nil && stDiskless.HostContextHints.ClaudeSettingsWindow != 0 {
			t.Fatalf("NormalizeDiskless must skip settings.json, got %+v", stDiskless.HostContextHints)
		}
	})

	t.Run("autoCompactEnabled_false_tri_state_and_no_back_calculation", func(t *testing.T) {
		if err := os.WriteFile(settingsPath, []byte(`{"autoCompactEnabled": false}`), 0o600); err != nil {
			t.Fatal(err)
		}
		env := map[string]string{"CLAUDE_CONFIG_DIR": tmpDir}

		// Measured
		stMeas, _ := norm.Normalize([]byte(`{
			"model": {"id": "claude-sonnet-5"},
			"context_window": {"context_window_size": 200000, "used_percentage": 50, "current_usage": {"input_tokens": 100000}}
		}`), env)
		if stMeas.HostContextHints == nil || !stMeas.HostContextHints.AutoCompactDisabled {
			t.Fatalf("measured autoCompactEnabled=false not captured: %+v", stMeas.HostContextHints)
		}

		// Pct-only (current_usage=null, used_percentage=50) -> MUST NOT back-calculate Used!
		stPctOnly, _ := norm.Normalize([]byte(`{
			"model": {"id": "claude-sonnet-5"},
			"context_window": {"context_window_size": 200000, "used_percentage": 50, "current_usage": null}
		}`), env)
		if stPctOnly.HostContextHints == nil || !stPctOnly.HostContextHints.AutoCompactDisabled {
			t.Fatalf("pct-only autoCompactEnabled=false not captured: %+v", stPctOnly.HostContextHints)
		}
		if stPctOnly.Context.Used != 0 || stPctOnly.Context.HasHostUsed || !stPctOnly.Context.UsedUnknown {
			t.Fatalf("pct-only must NOT back-calc Used: %+v", stPctOnly.Context)
		}
		if !stPctOnly.Context.HasHostUsedPct || stPctOnly.Context.HostUsedPct != 50.0 || !stPctOnly.Context.HasPct || stPctOnly.Context.UsedPct != 50.0 {
			t.Fatalf("pct-only must preserve raw 50%%: %+v", stPctOnly.Context)
		}

		// Both-null
		stBothNull, _ := norm.Normalize([]byte(`{
			"model": {"id": "claude-sonnet-5"},
			"context_window": {"context_window_size": 200000, "used_percentage": null, "current_usage": null}
		}`), env)
		if stBothNull.HostContextHints == nil || !stBothNull.HostContextHints.AutoCompactDisabled {
			t.Fatalf("both-null autoCompactEnabled=false not captured: %+v", stBothNull.HostContextHints)
		}
		if !stBothNull.Context.UsedUnknown || stBothNull.Context.HasHostUsed || stBothNull.Context.HasHostUsedPct || stBothNull.Context.HasPct {
			t.Fatalf("both-null mismatch: %+v", stBothNull.Context)
		}
	})

	t.Run("env_window_clamping_pct_override_bounds_3p_gateway_and_all_zero_current_usage", func(t *testing.T) {
		rawBase := []byte(`{
			"model": {"id": "claude-sonnet-5"},
			"context_window": {
				"context_window_size": 1000000,
				"total_input_tokens": 10000,
				"total_output_tokens": 500,
				"current_usage": {"input_tokens": 0, "output_tokens": 0, "cache_creation_input_tokens": 0, "cache_read_input_tokens": 0}
			}
		}`)

		// All-zero current_usage treated identically to null -> UsedUnknown=true, HasHostUsed=false.
		stZeroCU, err := norm.Normalize(rawBase, map[string]string{
			"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "80k",
			"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "1",
		})
		if err != nil {
			t.Fatal(err)
		}
		if stZeroCU.Context.HasHostUsed || !stZeroCU.Context.UsedUnknown || stZeroCU.Context.HasPct {
			t.Fatalf("all-zero current_usage must be treated as null: %+v", stZeroCU.Context)
		}
		if stZeroCU.HostContextHints == nil || stZeroCU.HostContextHints.ClaudeEnvWindow != 100_000 {
			t.Fatalf("80k must clamp to 100000, got %+v", stZeroCU.HostContextHints)
		}
		if stZeroCU.HostContextHints.ClaudePctOverride != 1 {
			t.Fatalf("pct override=1 got %d", stZeroCU.HostContextHints.ClaudePctOverride)
		}
		if stZeroCU.HostContextHints.ClaudeVersion != "" {
			t.Fatalf("missing version should be empty, got %q", stZeroCU.HostContextHints.ClaudeVersion)
		}

		// 0.6M -> 600000; pct override boundaries 0, 100, 101; 3P gateway -> ClaudeIsOfficialAPI=false.
		st06M, _ := norm.Normalize([]byte(`{"model":{"id":"claude-sonnet-5"}}`), map[string]string{
			"CLAUDE_CODE_AUTO_COMPACT_WINDOW": "0.6M",
			"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": "100",
			"ANTHROPIC_BASE_URL":              "https://gw.example.com/v1",
		})
		if st06M.HostContextHints == nil || st06M.HostContextHints.ClaudeEnvWindow != 600_000 || st06M.HostContextHints.ClaudePctOverride != 100 || st06M.HostContextHints.ClaudeIsOfficialAPI {
			t.Fatalf("0.6M / 100 / 3P gateway mismatch: %+v", st06M.HostContextHints)
		}

		for _, badPct := range []string{"0", "101", "-5", "abc"} {
			stBad, _ := norm.Normalize([]byte(`{"model":{"id":"claude-sonnet-5"}}`), map[string]string{
				"CLAUDE_AUTOCOMPACT_PCT_OVERRIDE": badPct,
			})
			if stBad.HostContextHints != nil && stBad.HostContextHints.ClaudePctOverride != 0 {
				t.Fatalf("bad pct override %q produced %d, want 0", badPct, stBad.HostContextHints.ClaudePctOverride)
			}
		}

		// Gateway prefix in model ID -> ClaudeIsOfficialAPI=false.
		stGwModel, _ := norm.Normalize([]byte(`{"model":{"id":"openrouter/claude-sonnet-5"}}`), nil)
		if stGwModel.HostContextHints != nil && stGwModel.HostContextHints.ClaudeIsOfficialAPI {
			t.Fatalf("gateway model ID must set ClaudeIsOfficialAPI=false: %+v", stGwModel.HostContextHints)
		}

		// Coherent TokenStats with write-only cache (CacheRead==0, CacheWrite>0).
		stCW, _ := norm.Normalize([]byte(`{
			"model": {"id": "claude-sonnet-5"},
			"context_window": {
				"context_window_size": 200000,
				"total_input_tokens": 1000,
				"total_output_tokens": 200,
				"current_usage": {"input_tokens": 1000, "output_tokens": 200, "cache_creation_input_tokens": 500, "cache_read_input_tokens": 0}
			}
		}`), nil)
		if stCW.Tokens == nil || !stCW.Tokens.HasUncachedInput || stCW.Tokens.UncachedInput != 1000 ||
			stCW.Tokens.CacheWrite != 500 || stCW.Tokens.Input != 1500 || stCW.Tokens.Total != 1700 {
			t.Fatalf("coherent write-only cache TokenStats mismatch: %+v", stCW.Tokens)
		}
	})
}

func TestClaudeAutoCompactLookupDoesNotMergeFastSuffixModel(t *testing.T) {
	norm := claude.NewNormalizer()
	tmpDir := t.TempDir()
	cfgJSON := `{
		"modelSettings": {
			"custom-model": { "autoCompactWindow": 350000 }
		}
	}`
	if err := os.WriteFile(filepath.Join(tmpDir, "settings.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{"CLAUDE_CONFIG_DIR": tmpDir}

	stExact, err := norm.Normalize([]byte(`{"model":{"id":"custom-model"},"context_window":{"context_window_size":1000000}}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if stExact.HostContextHints == nil || stExact.HostContextHints.ClaudeSettingsWindow != 350_000 {
		t.Fatalf("exact custom-model expected 350000, got %+v", stExact.HostContextHints)
	}

	stFast, err := norm.Normalize([]byte(`{"model":{"id":"custom-model-fast"},"context_window":{"context_window_size":1000000}}`), env)
	if err != nil {
		t.Fatal(err)
	}
	if stFast.HostContextHints != nil && stFast.HostContextHints.ClaudeSettingsWindow != 0 {
		t.Fatalf("custom-model-fast must NOT match modelSettings[custom-model], got %+v", stFast.HostContextHints)
	}
}
