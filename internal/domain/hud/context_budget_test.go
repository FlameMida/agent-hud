package hud_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func i64ptr(v int64) *int64 { return &v }

func TestParseAgyAutoCompactOverrideExactBigIntAndRejectOutOfRange(t *testing.T) {
	const nominal int64 = 1_048_576

	valid := []struct {
		raw  string
		want int64
	}{
		{"75.5%", 791_674},
		{"0.5m", 500_000},
		{"0.5M", 500_000},
		{" 800K ", 800_000},
		{" 800k ", 800_000},
		{"700000", 700_000},
		{"100%", 1_048_576},
		{"1048576", 1_048_576},
	}
	for _, tc := range valid {
		got, label, ok := hud.ParseAgyAutoCompactOverride(tc.raw, nominal)
		if !ok || got != tc.want || label == "" {
			t.Errorf("ParseAgyAutoCompactOverride(%q, %d) = (%d, %q, %v), want (%d, non-empty, true)", tc.raw, nominal, got, label, ok, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"105%",
		"100.1%",
		"2000000",
		"0%",
		"0",
		"0k",
		"0m",
		"-50%",
		"-1000",
		"+50%",
		"80%\n",
		"80%\r",
		"\t80%",
		"80%\x00",
		"abc",
		"1e5",
		"700000.5",
		"1.2.3%",
		strings.Repeat("9", 33),
	}
	for _, raw := range invalid {
		if got, _, ok := hud.ParseAgyAutoCompactOverride(raw, nominal); ok {
			t.Errorf("ParseAgyAutoCompactOverride(%q, %d) succeeded with %d, want reject", raw, nominal, got)
		}
	}
	if _, _, ok := hud.ParseAgyAutoCompactOverride("50%", 0); ok {
		t.Errorf("ParseAgyAutoCompactOverride(50%%, 0) succeeded, want reject when nominal==0")
	}
}

func TestReconcileContextBudgetUnifiedPrecedenceAllFourHosts(t *testing.T) {
	t.Run("ResolvePhysicalContextWindow_AgyProvisional512kGuard", func(t *testing.T) {
		// Provisional 512k MUST NOT be shrunk by coarse 200k builtin even when usedTokens=100k < 200k.
		lim, src := hud.ResolvePhysicalContextWindow(0, 0, 512_000, "provisional", false, "claude-opus-4-6", 0, 100_000, false)
		if lim != 512_000 || src != "provisional" {
			t.Fatalf("provisional 512k shrunk by builtin: got (%d, %q), want (512000, provisional)", lim, src)
		}
		// Larger builtin (1M Gemini) IS allowed to replace provisional 512k.
		lim, src = hud.ResolvePhysicalContextWindow(0, 0, 512_000, "provisional", false, "gemini-2.5-pro", 0, 100_000, false)
		if lim != 1_000_000 || src != "builtin" {
			t.Fatalf("larger builtin over provisional: got (%d, %q), want (1000000, builtin)", lim, src)
		}
		// Exact catalog 200k replaces provisional 512k when used=100k <= 200k, but is rejected when used=250k > 200k.
		lim, src = hud.ResolvePhysicalContextWindow(0, 0, 512_000, "provisional", false, "claude-opus-4-6", 200_000, 100_000, false)
		if lim != 200_000 || src != "catalog" {
			t.Fatalf("exact catalog over provisional (used=100k): got (%d, %q), want (200000, catalog)", lim, src)
		}
		lim, src = hud.ResolvePhysicalContextWindow(0, 0, 512_000, "provisional", false, "claude-opus-4-6", 200_000, 250_000, false)
		if lim != 512_000 || src != "provisional" {
			t.Fatalf("exact catalog below usedTokens should be rejected: got (%d, %q), want (512000, provisional)", lim, src)
		}
		// Explicit override always wins.
		lim, src = hud.ResolvePhysicalContextWindow(256_000, 0, 512_000, "provisional", false, "claude-opus-4-6", 200_000, 100_000, false)
		if lim != 256_000 || src != "override" {
			t.Fatalf("override over provisional: got (%d, %q), want (256000, override)", lim, src)
		}
		// Codex configuredPhysicalLimit beats host_usable.
		lim, src = hud.ResolvePhysicalContextWindow(0, 400_000, 380_000, "host_usable", true, "gpt-5.4", 0, 100_000, false)
		if lim != 400_000 || src != "host" {
			t.Fatalf("codex config window over host_usable: got (%d, %q), want (400000, host)", lim, src)
		}
	})

	t.Run("Agy_AllModesOverrideOrchestratorSwitchOutAndCompaction", func(t *testing.T) {
		// No DB, no override, pct-only degradation (must NOT substitute 1M physical window).
		m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "agy",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "gemini-4-neon",
			Current:             hud.MetricRatio{Used: 289_400, HasHostUsed: true, HostUsedPct: 61, HasHostUsedPct: true},
			PhysicalLimit:       1_048_576,
			PhysicalLimitSource: "host",
			AgyLocalDbEnabled:   false,
		})
		if d.ReconcileState != "stdin_pct_only" || !m.HasPct || m.UsedPct != 61 || m.HasLimit || m.Limit != 0 || !m.UsedUnknown || d.ObservedUsed != 289_400 || d.PhysicalLimit != 1_048_576 {
			t.Fatalf("Agy no-DB pct-only = (m=%+v, d=%+v)", m, d)
		}

		// Explicit pricing override works in autoCompact without DB.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "agy",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "gemini-4-neon",
			Current:             hud.MetricRatio{Used: 128_000, HasHostUsed: true, HostUsedPct: 61, HasHostUsedPct: true},
			PhysicalLimit:       256_000,
			PhysicalLimitSource: "override",
			AgyLocalDbEnabled:   false,
		})
		if d.ReconcileState != "override" || m.Limit != 256_000 || m.UsedPct != 50 || d.EffectiveLimitSource != "override" {
			t.Fatalf("Agy override = (m=%+v, d=%+v)", m, d)
		}

		// Authoritative Orchestrator DB picks min(planner, executor) and max(ctxUsed, providerInput).
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "agy",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "Orchestrator (Neon)",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true, HostUsedPct: 47, HasHostUsedPct: true},
			PhysicalLimit:       1_048_576,
			PhysicalLimitSource: "host",
			AgyLocalDbEnabled:   true,
			AgyDB: &hud.AgyDBTelemetry{
				Available:           true,
				UsableGenCount:      2,
				CtxUsed:             200_000,
				ProviderInputTokens: 225_000,
				CtxMax:              480_000,
				IsOrchestrator:      true,
				PlannerLimit:        512_000,
				ExecutorLimit:       480_000,
				ActiveRole:          "executor",
				LastModelFamily:     "orchestrator",
			},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 480_000 || m.Used != 225_000 || d.EffectiveLimitSource != "agy_db_orchestrator" || d.Orchestrator == nil {
			t.Fatalf("Agy Orchestrator DB = (m=%+v, d=%+v)", m, d)
		}

		// Switch out from Orchestrator to ordinary claude-opus -> degrade stdin_pct_only.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "agy",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "claude-opus",
			Current:             hud.MetricRatio{Used: 50_000, HasHostUsed: true, HostUsedPct: 22, HasHostUsedPct: true},
			PhysicalLimit:       1_000_000,
			PhysicalLimitSource: "host",
			AgyLocalDbEnabled:   true,
			AgyDB: &hud.AgyDBTelemetry{
				Available:       true,
				UsableGenCount:  2,
				CtxUsed:         200_000,
				CtxMax:          480_000,
				IsOrchestrator:  true,
				PlannerLimit:    512_000,
				ExecutorLimit:   480_000,
				LastModelFamily: "orchestrator",
			},
		})
		if d.ReconcileState != "stdin_pct_only" || !m.HasPct || m.UsedPct != 22 || m.HasLimit || !m.UsedUnknown {
			t.Fatalf("Agy switch out of Orchestrator = (m=%+v, d=%+v)", m, d)
		}
		if d.Evidence == nil || d.Evidence.Hints == nil || !d.Evidence.Hints.AgyDBModelSwitched {
			t.Fatalf("expected AgyDBModelSwitched=true in Evidence.Hints, got %+v", d.Evidence)
		}
	})

	t.Run("Claude_Native400kEligibilityVersionsAmbiguityResumedAndDisabledTriState", func(t *testing.T) {
		// Documented positive models across missing version, exact 2.1.334, and 2.1.354.
		for _, model := range []string{"claude-sonnet-5", "claude-opus-4-7", "claude-haiku-5-5", "claude-fable-5"} {
			for _, ver := range []string{"", "2.1.334", "2.1.354"} {
				if !hud.IsClaudeNative400kEligibleModel(model, ver) {
					t.Errorf("IsClaudeNative400kEligibleModel(%q, %q) = false, want true", model, ver)
				}
				// 320k / 80% -> 400k authoritative.
				m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
					HostID:              "claude",
					BudgetMode:          "autoCompact",
					ActiveModelID:       model,
					Current:             hud.MetricRatio{Used: 320_000, HasHostUsed: true, HostUsedPct: 80, HasHostUsedPct: true},
					PhysicalLimit:       1_000_000,
					PhysicalLimitSource: "host",
					Hints:               &hud.HostContextHints{ClaudeIsOfficialAPI: true, ClaudeVersion: ver},
				})
				if d.ReconcileState != "authoritative" || m.Limit != 400_000 || d.EffectiveLimitSource != "claude_default" || d.CompactTriggerTokens != 367_000 || !d.CompactTriggerEstimated {
					t.Fatalf("Claude 400k (%s, %s) = (m=%+v, d=%+v)", model, ver, m, d)
				}
				// 8k / 1% -> low-pct dual-hit ambiguity -> stdin_pct_only.
				m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
					HostID:              "claude",
					BudgetMode:          "autoCompact",
					ActiveModelID:       model,
					Current:             hud.MetricRatio{Used: 8_000, HasHostUsed: true, HostUsedPct: 1, HasHostUsedPct: true},
					PhysicalLimit:       1_000_000,
					PhysicalLimitSource: "host",
					Hints:               &hud.HostContextHints{ClaudeIsOfficialAPI: true, ClaudeVersion: ver},
				})
				if d.ReconcileState != "stdin_pct_only" || !m.HasPct || m.UsedPct != 1 || m.HasLimit || d.EffectiveLimit != 0 || d.ObservedUsed != 8_000 {
					t.Fatalf("Claude 8k/1%% ambiguity (%s, %s) = (m=%+v, d=%+v)", model, ver, m, d)
				}
			}
		}

		// Explicitly excluded 4.6 models keep 1M host even at 8k/1%.
		for _, model := range []string{"claude-opus-4-6[1m]", "claude-sonnet-4-6[1m]"} {
			if hud.IsClaudeNative400kEligibleModel(model, "2.1.354") {
				t.Errorf("IsClaudeNative400kEligibleModel(%q, 2.1.354) = true, want false", model)
			}
			m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
				HostID:              "claude",
				BudgetMode:          "autoCompact",
				ActiveModelID:       model,
				Current:             hud.MetricRatio{Used: 8_000, HasHostUsed: true, HostUsedPct: 1, HasHostUsedPct: true},
				PhysicalLimit:       1_000_000,
				PhysicalLimitSource: "host",
				Hints:               &hud.HostContextHints{ClaudeIsOfficialAPI: true, ClaudeVersion: "2.1.354"},
			})
			if d.ReconcileState != "authoritative" || m.Limit != 1_000_000 || d.EffectiveLimitSource != "host" {
				t.Fatalf("Claude 4.6 8k/1%% (%s) = (m=%+v, d=%+v)", model, m, d)
			}
		}

		// Version 2.1.333 (< 2.1.334) keeps 1M host.
		if hud.IsClaudeNative400kEligibleModel("claude-sonnet-5", "2.1.333") {
			t.Fatalf("IsClaudeNative400kEligibleModel(claude-sonnet-5, 2.1.333) = true, want false")
		}
		m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "claude",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "claude-sonnet-5",
			Current:             hud.MetricRatio{Used: 8_000, HasHostUsed: true, HostUsedPct: 1, HasHostUsedPct: true},
			PhysicalLimit:       1_000_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{ClaudeIsOfficialAPI: true, ClaudeVersion: "2.1.333"},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 1_000_000 || d.EffectiveLimitSource != "host" {
			t.Fatalf("Claude <2.1.334 = (m=%+v, d=%+v)", m, d)
		}

		// 3P gateway, unknown custom-1m-model, resumed >400k (450k/45%), and 1M exception (320k/32%) all resolve 1M host.
		for _, tc := range []struct {
			name     string
			model    string
			official bool
			used     int64
			pct      float64
			pctOver  int
			wantTrig int64
		}{
			{"3p_gateway", "claude-sonnet-5", false, 320_000, 32, 0, 967_000},
			{"custom_model", "custom-1m-model", true, 8_000, 1, 0, 967_000},
			{"resumed_over_400k", "claude-sonnet-5", true, 450_000, 45, 0, 967_000},
			{"scheduled_1m_exception", "claude-sonnet-5", true, 320_000, 32, 0, 967_000},
			{"pct_override_50", "claude-sonnet-5", true, 320_000, 32, 50, 500_000},
		} {
			m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
				HostID:              "claude",
				BudgetMode:          "autoCompact",
				ActiveModelID:       tc.model,
				Current:             hud.MetricRatio{Used: tc.used, HasHostUsed: true, HostUsedPct: tc.pct, HasHostUsedPct: true},
				PhysicalLimit:       1_000_000,
				PhysicalLimitSource: "host",
				Hints:               &hud.HostContextHints{ClaudeIsOfficialAPI: tc.official, ClaudeVersion: "2.1.354", ClaudePctOverride: tc.pctOver},
			})
			if d.ReconcileState != "authoritative" || m.Limit != 1_000_000 || d.EffectiveLimitSource != "host" || d.CompactTriggerTokens != tc.wantTrig || !d.CompactTriggerEstimated {
				t.Fatalf("Claude %s = (m=%+v, d=%+v), want limit=1M trig=%d", tc.name, m, d, tc.wantTrig)
			}
		}

		// Claude disabled autoCompact tri-state (autoCompact + AutoCompactDisabled=true + PhysicalLimit=200k).
		// (1) Measured used=100k, hostPct=50 -> physical_mode.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "claude",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "claude-sonnet-4-6",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true, HostUsedPct: 50, HasHostUsedPct: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{AutoCompactDisabled: true},
		})
		if d.ReconcileState != "physical_mode" || m.Limit != 200_000 || m.UsedPct != 50 || d.EffectiveLimit != 200_000 || d.EffectiveLimitSource != "disabled" || !d.AutoCompactDisabled {
			t.Fatalf("Claude disabled measured = (m=%+v, d=%+v)", m, d)
		}
		// (2) current_usage=null, hostPct=50 -> stdin_pct_only preserving disabled diagnostics.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "claude",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "claude-sonnet-4-6",
			Current:             hud.MetricRatio{UsedUnknown: true, HostUsedPct: 50, HasHostUsedPct: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{AutoCompactDisabled: true},
		})
		if d.ReconcileState != "stdin_pct_only" || !m.HasPct || m.UsedPct != 50 || m.HasLimit || m.Limit != 0 || !m.UsedUnknown || d.EffectiveLimit != 200_000 || d.EffectiveLimitSource != "disabled" || !d.AutoCompactDisabled {
			t.Fatalf("Claude disabled pct-only = (m=%+v, d=%+v)", m, d)
		}
		// (3) current_usage=null, hostPct=null -> degraded preserving disabled diagnostics + Limit=200k.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "claude",
			BudgetMode:          "autoCompact",
			ActiveModelID:       "claude-sonnet-4-6",
			Current:             hud.MetricRatio{UsedUnknown: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{AutoCompactDisabled: true},
		})
		if d.ReconcileState != "degraded" || m.HasPct || !m.UsedUnknown || !m.HasLimit || m.Limit != 200_000 || d.EffectiveLimit != 200_000 || d.EffectiveLimitSource != "disabled" || !d.AutoCompactDisabled {
			t.Fatalf("Claude disabled dual-missing = (m=%+v, d=%+v)", m, d)
		}
	})

	t.Run("Pi_CompactionPriorityInvalidOversizedAndFinalMissingNumeratorRule", func(t *testing.T) {
		// Enabled=false with valid settings + measured tokens -> physical_mode + disabled.
		m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{AutoCompactDisabled: true},
		})
		if d.ReconcileState != "physical_mode" || m.Limit != 200_000 || d.EffectiveLimitSource != "disabled" || !d.AutoCompactDisabled {
			t.Fatalf("Pi disabled measured = (m=%+v, d=%+v)", m, d)
		}

		// Enabled=true without explicit reserve -> inherits 16384 -> 183,616.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{PiHasExplicitReserve: false},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 183_616 || d.EffectiveLimitSource != "pi_default" {
			t.Fatalf("Pi default reserve = (m=%+v, d=%+v)", m, d)
		}

		// Explicit reserve=0 -> 200,000 pi_settings.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{PiHasExplicitReserve: true, PiReserveTokens: i64ptr(0)},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 200_000 || d.EffectiveLimitSource != "pi_settings" {
			t.Fatalf("Pi reserve=0 = (m=%+v, d=%+v)", m, d)
		}

		// Oversized reserve 250k >= 200k -> display_fallback + pi_oversized_reserve + EffectiveLimit=0.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{PiHasExplicitReserve: true, PiReserveTokens: i64ptr(250_000)},
		})
		if d.ReconcileState != "display_fallback" || m.Limit != 200_000 || !m.HasPct || m.UsedPct != 50 || d.EffectiveLimit != 0 || d.EffectiveLimitSource != "pi_oversized_reserve" {
			t.Fatalf("Pi oversized reserve measured = (m=%+v, d=%+v)", m, d)
		}

		// Invalid settings + enabled=false (without pricing override) -> display_fallback + pi_invalid_settings (NOT disabled!).
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 100_000, HasHostUsed: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
			Hints:               &hud.HostContextHints{PiInvalidCompactionSetting: true, AutoCompactDisabled: true},
		})
		if d.ReconcileState != "display_fallback" || m.Limit != 200_000 || d.EffectiveLimit != 0 || d.EffectiveLimitSource != "pi_invalid_settings" || d.AutoCompactDisabled {
			t.Fatalf("Pi invalid + disabled = (m=%+v, d=%+v)", m, d)
		}

		// Invalid settings + explicit pricing override -> override wins!
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 128_000, HasHostUsed: true},
			PhysicalLimit:       256_000,
			PhysicalLimitSource: "override",
			Hints:               &hud.HostContextHints{PiInvalidCompactionSetting: true},
		})
		if d.ReconcileState != "override" || m.Limit != 256_000 || m.UsedPct != 50 || d.EffectiveLimitSource != "override" {
			t.Fatalf("Pi invalid + pricing override = (m=%+v, d=%+v)", m, d)
		}

		// Post-compaction missing numerator {tokens:null, percent:null} across valid denominators:
		// disabled, explicit override 256k, physical mode, and default compaction 183.6k -> degraded, UsedUnknown=true, HasPct=false, preserving diagnostics & Limit.
		validMissingCases := []struct {
			name         string
			mode         string
			physLimit    int64
			physSrc      string
			hints        *hud.HostContextHints
			wantEffLimit int64
			wantEffSrc   string
			wantDisabled bool
		}{
			{"disabled", "autoCompact", 200_000, "host", &hud.HostContextHints{AutoCompactDisabled: true}, 200_000, "disabled", true},
			{"override", "autoCompact", 256_000, "override", &hud.HostContextHints{}, 256_000, "override", false},
			{"physical", "physical", 200_000, "host", &hud.HostContextHints{}, 200_000, "host", false},
			{"default_compaction", "autoCompact", 200_000, "host", &hud.HostContextHints{}, 183_616, "pi_default", false},
		}
		for _, tc := range validMissingCases {
			m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
				HostID:              "pi",
				BudgetMode:          tc.mode,
				Current:             hud.MetricRatio{UsedUnknown: true},
				PhysicalLimit:       tc.physLimit,
				PhysicalLimitSource: tc.physSrc,
				Hints:               tc.hints,
			})
			if d.ReconcileState != "degraded" || !m.UsedUnknown || m.HasPct || !m.HasLimit || m.Limit != tc.wantEffLimit || d.EffectiveLimit != tc.wantEffLimit || d.EffectiveLimitSource != tc.wantEffSrc || d.AutoCompactDisabled != tc.wantDisabled {
				t.Fatalf("Pi post-compaction dual-missing (%s) = (m=%+v, d=%+v)", tc.name, m, d)
			}
		}

		// Control: explicit measured tokens=0, percent=0 -> 0% authoritative.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "pi",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 0, HasHostUsed: true, UsedUnknown: false, HostUsedPct: 0, HasHostUsedPct: true},
			PhysicalLimit:       200_000,
			PhysicalLimitSource: "host",
		})
		if d.ReconcileState != "authoritative" || !m.HasPct || m.UsedPct != 0 || m.UsedUnknown || m.Limit != 183_616 {
			t.Fatalf("Pi explicit measured zero = (m=%+v, d=%+v)", m, d)
		}

		// Paired cross-fixtures for non-authoritative fallbacks (pi_invalid_settings & pi_oversized_reserve):
		// (a) dual-missing {tokens:null, percent:null} -> display_fallback, Limit=200k, EffectiveLimit=0, HasPct=false, UsedUnknown=true.
		// (b) missing-numerator with pct {tokens:null, percent:50} in autoCompact -> stdin_pct_only, Limit=0, EffectiveLimit=0, HasPct=true, UsedPct=50.
		for _, tc := range []struct {
			name    string
			hints   *hud.HostContextHints
			wantSrc string
		}{
			{"invalid", &hud.HostContextHints{PiInvalidCompactionSetting: true}, "pi_invalid_settings"},
			{"oversized", &hud.HostContextHints{PiHasExplicitReserve: true, PiReserveTokens: i64ptr(250_000)}, "pi_oversized_reserve"},
		} {
			mDual, dDual := hud.ReconcileContextBudget(hud.ContextReconcileInput{
				HostID:              "pi",
				BudgetMode:          "autoCompact",
				Current:             hud.MetricRatio{UsedUnknown: true},
				PhysicalLimit:       200_000,
				PhysicalLimitSource: "host",
				Hints:               tc.hints,
			})
			if dDual.ReconcileState != "display_fallback" || mDual.Limit != 200_000 || !mDual.HasLimit || dDual.EffectiveLimit != 0 || dDual.EffectiveLimitSource != tc.wantSrc || mDual.HasPct || !mDual.UsedUnknown {
				t.Fatalf("Pi %s dual-missing = (m=%+v, d=%+v)", tc.name, mDual, dDual)
			}

			mPct, dPct := hud.ReconcileContextBudget(hud.ContextReconcileInput{
				HostID:              "pi",
				BudgetMode:          "autoCompact",
				Current:             hud.MetricRatio{UsedUnknown: true, HostUsedPct: 50, HasHostUsedPct: true},
				PhysicalLimit:       200_000,
				PhysicalLimitSource: "host",
				Hints:               tc.hints,
			})
			if dPct.ReconcileState != "stdin_pct_only" || mPct.Limit != 0 || mPct.HasLimit || dPct.EffectiveLimit != 0 || dPct.EffectiveLimitSource != tc.wantSrc || !mPct.HasPct || mPct.UsedPct != 50 || !mPct.UsedUnknown {
				t.Fatalf("Pi %s pct-only = (m=%+v, d=%+v)", tc.name, mPct, dPct)
			}
		}
	})

	t.Run("Codex_PhysicalHostUsableBuiltinUnknownAndEstimatedInPhysicalMode", func(t *testing.T) {
		// host_usable 258.4k must NOT be multiplied by 90% again.
		m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "codex",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 64_600, HasHostUsed: true},
			PhysicalLimit:       258_400,
			PhysicalLimitSource: "host_usable",
			Hints:               &hud.HostContextHints{CodexWindowIsUsable: true},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 258_400 || m.UsedPct != 25 || d.EffectiveLimitSource != "host_usable" {
			t.Fatalf("Codex host_usable = (m=%+v, d=%+v)", m, d)
		}

		// builtin 400k shares isCodexRawPhysicalSource -> 90% = 360k without config, and clamps 380k -> 360k with config.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "codex",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 90_000, HasHostUsed: true},
			PhysicalLimit:       400_000,
			PhysicalLimitSource: "builtin",
		})
		if d.ReconcileState != "authoritative" || m.Limit != 360_000 || d.EffectiveLimitSource != "codex_default" {
			t.Fatalf("Codex builtin default = (m=%+v, d=%+v)", m, d)
		}
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "codex",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 90_000, HasHostUsed: true},
			PhysicalLimit:       400_000,
			PhysicalLimitSource: "builtin",
			Hints:               &hud.HostContextHints{CodexAutoCompactLimit: 380_000},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 360_000 || d.EffectiveLimitSource != "codex_config" {
			t.Fatalf("Codex builtin clamped compact limit = (m=%+v, d=%+v)", m, d)
		}

		// Unknown window (PhysicalLimit=0): uses compact limit when set, else degrades honestly.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "codex",
			BudgetMode:          "autoCompact",
			Current:             hud.MetricRatio{Used: 50_000, HasHostUsed: true},
			PhysicalLimit:       0,
			PhysicalLimitSource: "",
			Hints:               &hud.HostContextHints{CodexAutoCompactLimit: 250_000},
		})
		if d.ReconcileState != "authoritative" || m.Limit != 250_000 || m.UsedPct != 20 || d.EffectiveLimitSource != "codex_config" {
			t.Fatalf("Codex unknown window with compact limit = (m=%+v, d=%+v)", m, d)
		}
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:        "codex",
			BudgetMode:    "autoCompact",
			Current:       hud.MetricRatio{Used: 50_000, HasHostUsed: true, HostUsedPct: 40, HasHostUsedPct: true},
			PhysicalLimit: 0,
		})
		if d.ReconcileState != "stdin_pct_only" || !m.HasPct || m.UsedPct != 40 || d.EffectiveLimitSource != "unknown" {
			t.Fatalf("Codex unknown window without compact limit = (m=%+v, d=%+v)", m, d)
		}

		// Physical mode preserves Estimated=true (~) on compacted Codex numerator.
		m, d = hud.ReconcileContextBudget(hud.ContextReconcileInput{
			HostID:              "codex",
			BudgetMode:          "physical",
			Current:             hud.MetricRatio{Used: 42_000, HasHostUsed: true, Estimated: true},
			PhysicalLimit:       400_000,
			PhysicalLimitSource: "host",
		})
		if d.ReconcileState != "physical_mode" || m.Limit != 400_000 || m.Used != 42_000 || !m.Estimated {
			t.Fatalf("Codex physical mode must preserve Estimated=true: (m=%+v, d=%+v)", m, d)
		}
	})

	t.Run("InternalFieldsHaveJSONDashTag", func(t *testing.T) {
		st := hud.CanonicalState{
			HostID:                    "codex",
			Context:                   hud.MetricRatio{Used: 100, Limit: 1000, HasLimit: true, HostUsedPct: 12.5, HasHostUsedPct: true, HasHostUsed: true, Estimated: true},
			HostContextHints:          &hud.HostContextHints{ClaudeEnvWindow: 400_000},
			AgyDB:                     &hud.AgyDBTelemetry{Available: true, CtxMax: 512_000},
			RolloutContextUsed:        42_000,
			RolloutContextLimit:       400_000,
			RolloutContextEstimated:   true,
			RolloutContextModel:       "gpt-5.4",
			RolloutContextCompactions: 1,
			RolloutContextOffset:      1024,
			RolloutPrefixFullSHA256:   "deadbeef",
			HasRolloutContext:         true,
			PiUsageAccountingVersion:  2,
			PiMigration:               &hud.PiMigrationEvidence{BaseLeafSameAsCurrent: true},
		}
		raw, err := json.Marshal(st)
		if err != nil {
			t.Fatalf("json.Marshal CanonicalState: %v", err)
		}
		s := string(raw)
		for _, forbidden := range []string{
			"HostUsedPct", "hostUsedPct", "HasHostUsed", "hasHostUsed",
			"HostContextHints", "hostContextHints",
			"AgyDB", "agyDb",
			"RolloutContext", "rolloutContext", "RolloutPrefixFullSHA256",
			"PiUsageAccountingVersion", "PiMigration",
		} {
			if strings.Contains(s, forbidden) {
				t.Fatalf("internal field %q leaked into CanonicalState JSON: %s", forbidden, s)
			}
		}
		if !strings.Contains(s, `"estimated":true`) {
			t.Fatalf("MetricRatio.Estimated missing from JSON: %s", s)
		}
	})
}

func TestAgyTieredModelMatchSuffixNormalizationAndClone(t *testing.T) {
	t.Run("CanonicalAgyModelFamily_and_SharedCanonicalUnchanged", func(t *testing.T) {
		cases := []struct {
			in   string
			want string
		}{
			{"gemini-4-neon-xhigh", "gemini-4-neon"},
			{"model-20261229-xhigh", "model"},
			{"model-xhigh-20261229", "model"},
			{"claude-sonnet-4-5", "claude-sonnet-4-5"},
			{"gemini-2.5-flash", "gemini-2-5-flash"},
			{"custom-fast", "custom-fast"},
			{"custom-none", "custom-none"},
			{"redacted-model-0123456789ab", ""},
			{"redacted-model-0123456789ab/gemini-2.5-pro", ""},
			{"ext-model-0123456789ab/gemini-2.5-pro", ""},
			{"Gemini Neon (XHigh)", "gemini-neon"},
		}
		for _, tc := range cases {
			if got := hud.CanonicalAgyModelFamily(tc.in); got != tc.want {
				t.Errorf("CanonicalAgyModelFamily(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
		if hud.CanonicalModelFamily("custom-model-fast") == hud.CanonicalModelFamily("custom-model") {
			t.Fatalf("shared CanonicalModelFamily must not strip -fast suffix")
		}
		if !hud.IsRedactedOrEscapedModelID("redacted-model-0123456789ab/gemini-2.5-pro") ||
			!hud.IsRedactedOrEscapedModelID("EXT-MODEL-0123456789ab/gemini-2.5-pro") ||
			hud.IsRedactedOrEscapedModelID("gemini-4-neon-xhigh") {
			t.Fatalf("IsRedactedOrEscapedModelID classification mismatch")
		}
	})

	t.Run("CloneAgyDBTelemetry_DeepCopiesTriStatePreEvaluatedSwitched", func(t *testing.T) {
		tVal := true
		fVal := false
		for _, tc := range []struct {
			name string
			ptr  *bool
		}{
			{"nil", nil},
			{"true", &tVal},
			{"false", &fVal},
		} {
			orig := &hud.AgyDBTelemetry{
				Available:               true,
				LastResponseModelFamily: "gemini-4-neon",
				LastModelRedacted:       tc.name == "true",
				PreEvaluatedSwitched:    tc.ptr,
			}
			cp := hud.CloneAgyDBTelemetry(orig)
			if tc.ptr == nil {
				if cp.PreEvaluatedSwitched != nil {
					t.Fatalf("nil PreEvaluatedSwitched cloned as non-nil")
				}
				continue
			}
			if cp.PreEvaluatedSwitched == nil || *cp.PreEvaluatedSwitched != *tc.ptr {
				t.Fatalf("%s PreEvaluatedSwitched clone mismatch: got %v", tc.name, cp.PreEvaluatedSwitched)
			}
			if cp.PreEvaluatedSwitched == orig.PreEvaluatedSwitched {
				t.Fatalf("%s PreEvaluatedSwitched shares pointer with original", tc.name)
			}
			*cp.PreEvaluatedSwitched = !*cp.PreEvaluatedSwitched
			if *orig.PreEvaluatedSwitched != *tc.ptr {
				t.Fatalf("%s mutating clone mutated original PreEvaluatedSwitched", tc.name)
			}
		}
	})

	t.Run("PositiveFourVariants", func(t *testing.T) {
		variants := []struct {
			name        string
			activeID    string
			activeDisp  string
			dbRespFam   string
			dbModelFam  string
			wantModelID string
		}{
			{"id_xhigh_vs_resp_family", "gemini-4-neon-xhigh", "Gemini Neon (XHigh)", "gemini-4-neon", "gemini-neon", "gemini-4-neon-xhigh"},
			{"id_xhigh_vs_display_family_fallback", "gemini-4-neon-xhigh", "Gemini Neon (XHigh)", "", "gemini-neon", "gemini-4-neon-xhigh"},
			{"date_and_xhigh_stripped", "model-20261229-xhigh", "Model (XHigh)", "model", "model", "model-20261229-xhigh"},
			{"missing_active_id_matches_display", "", "Gemini Neon (XHigh)", "gemini-4-neon", "gemini-neon", ""},
		}
		for _, tc := range variants {
			t.Run(tc.name, func(t *testing.T) {
				m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
					HostID:              "agy",
					BudgetMode:          "autoCompact",
					ActiveModelID:       tc.activeID,
					ActiveModelDisplay:  tc.activeDisp,
					Current:             hud.MetricRatio{UsedUnknown: true, HostUsedPct: 93.8, HasHostUsedPct: true},
					PhysicalLimit:       1_048_576,
					PhysicalLimitSource: "host",
					AgyLocalDbEnabled:   true,
					AgyDB: &hud.AgyDBTelemetry{
						Available:               true,
						UsableGenCount:          1,
						CtxUsed:                 479_601,
						CtxMax:                  512_000,
						LastModelName:           "Gemini Neon (XHigh)",
						LastModelFamily:         tc.dbModelFam,
						LastResponseModelFamily: tc.dbRespFam,
					},
				})
				if d.Evidence == nil || d.Evidence.Hints == nil || d.Evidence.Hints.AgyDBModelSwitched {
					t.Fatalf("%s: expected AgyDBModelSwitched=false, diag=%+v", tc.name, d)
				}
				if d.ReconcileState != "authoritative" || !m.HasLimit || m.Limit != 512_000 || m.Used != 479_601 {
					t.Fatalf("%s: got (m=%+v, d=%+v), want authoritative 479601/512000", tc.name, m, d)
				}
				if d.Evidence.ModelID != tc.wantModelID {
					t.Fatalf("%s: Evidence.ModelID = %q, want %q", tc.name, d.Evidence.ModelID, tc.wantModelID)
				}
			})
		}
	})

	t.Run("NegativeStrongMachineIDConflict_8ScenarioMatrix", func(t *testing.T) {
		conflictDB := &hud.AgyDBTelemetry{
			Available:               true,
			UsableGenCount:          1,
			CtxUsed:                 479_601,
			CtxMax:                  512_000,
			LastModelName:           "Gemini Neon (XHigh)",
			LastModelFamily:         "gemini-neon",
			LastResponseModelFamily: "gemini-4-neon",
		}
		cases := []struct {
			name        string
			mode        string
			current     hud.MetricRatio
			physLim     int64
			physSrc     string
			hints       *hud.HostContextHints
			wantState   string
			wantEffSrc  string
			wantHasLim  bool
			wantLim     int64
			wantHasPct  bool
		}{
			{
				name:       "1_autoCompact_no_override_pct_only",
				mode:       "autoCompact",
				current:    hud.MetricRatio{UsedUnknown: true, HostUsedPct: 61, HasHostUsedPct: true},
				physLim:    1_048_576,
				physSrc:    "host",
				wantState:  "stdin_pct_only",
				wantEffSrc: "unknown",
				wantHasLim: false,
				wantLim:    0,
				wantHasPct: true,
			},
			{
				name:       "2_autoCompact_no_override_no_pct",
				mode:       "autoCompact",
				current:    hud.MetricRatio{UsedUnknown: true},
				physLim:    1_048_576,
				physSrc:    "host",
				wantState:  "degraded",
				wantEffSrc: "unknown",
				wantHasLim: false,
				wantLim:    0,
				wantHasPct: false,
			},
			{
				name:       "3_autoCompact_pricing_override_with_host_used",
				mode:       "autoCompact",
				current:    hud.MetricRatio{Used: 120_000, HasHostUsed: true, UsedUnknown: false},
				physLim:    300_000,
				physSrc:    "override",
				wantState:  "override",
				wantEffSrc: "override",
				wantHasLim: true,
				wantLim:    300_000,
				wantHasPct: true,
			},
			{
				name:       "4_autoCompact_pricing_override_no_used_pct_only",
				mode:       "autoCompact",
				current:    hud.MetricRatio{UsedUnknown: true, HostUsedPct: 30, HasHostUsedPct: true},
				physLim:    300_000,
				physSrc:    "override",
				wantState:  "stdin_pct_only",
				wantEffSrc: "override",
				wantHasLim: false,
				wantLim:    0,
				wantHasPct: true,
			},
			{
				name:       "5_autoCompact_agy_override_with_host_used",
				mode:       "autoCompact",
				current:    hud.MetricRatio{Used: 120_000, HasHostUsed: true, UsedUnknown: false},
				physLim:    1_048_576,
				physSrc:    "host",
				hints:      &hud.HostContextHints{AgyOverrideRaw: "400000"},
				wantState:  "authoritative",
				wantEffSrc: "agy_override",
				wantHasLim: true,
				wantLim:    400_000,
				wantHasPct: true,
			},
			{
				name:       "6_autoCompact_agy_override_no_used_pct_only",
				mode:       "autoCompact",
				current:    hud.MetricRatio{UsedUnknown: true, HostUsedPct: 30, HasHostUsedPct: true},
				physLim:    1_048_576,
				physSrc:    "host",
				hints:      &hud.HostContextHints{AgyOverrideRaw: "400000"},
				wantState:  "stdin_pct_only",
				wantEffSrc: "agy_override",
				wantHasLim: false,
				wantLim:    0,
				wantHasPct: true,
			},
			{
				name:       "7_physical_with_host_used",
				mode:       "physical",
				current:    hud.MetricRatio{Used: 200_000, HasHostUsed: true, UsedUnknown: false},
				physLim:    1_048_576,
				physSrc:    "host",
				wantState:  "physical_mode",
				wantEffSrc: "host",
				wantHasLim: true,
				wantLim:    1_048_576,
				wantHasPct: true,
			},
			{
				name:       "8_physical_no_used",
				mode:       "physical",
				current:    hud.MetricRatio{UsedUnknown: true, HostUsedPct: 30, HasHostUsedPct: true},
				physLim:    1_048_576,
				physSrc:    "host",
				wantState:  "degraded",
				wantEffSrc: "host",
				wantHasLim: true,
				wantLim:    1_048_576,
				wantHasPct: false,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				m, d := hud.ReconcileContextBudget(hud.ContextReconcileInput{
					HostID:              "agy",
					BudgetMode:          tc.mode,
					ActiveModelID:       "gemini-5-neon-xhigh",
					ActiveModelDisplay:  "Gemini Neon (XHigh)",
					Current:             tc.current,
					PhysicalLimit:       tc.physLim,
					PhysicalLimitSource: tc.physSrc,
					AgyLocalDbEnabled:   true,
					Hints:               tc.hints,
					AgyDB:               hud.CloneAgyDBTelemetry(conflictDB),
				})
				if d.Evidence == nil || d.Evidence.Hints == nil || !d.Evidence.Hints.AgyDBModelSwitched {
					t.Fatalf("%s: expected AgyDBModelSwitched=true, diag=%+v", tc.name, d)
				}
				if d.ReconcileState != tc.wantState || d.EffectiveLimitSource != tc.wantEffSrc ||
					m.HasLimit != tc.wantHasLim || m.Limit != tc.wantLim || m.HasPct != tc.wantHasPct {
					t.Fatalf("%s: got (m=%+v, d=%+v), want state=%q effSrc=%q hasLim=%v lim=%d hasPct=%v",
						tc.name, m, d, tc.wantState, tc.wantEffSrc, tc.wantHasLim, tc.wantLim, tc.wantHasPct)
				}
			})
		}
	})

	t.Run("NegativeRedactedAtVStaleDisplayOrchestratorAndIsAgyModelCompatible", func(t *testing.T) {
		// Redacted @v version conflict -> fail-closed switched=true
		if !hud.EvaluateAgyDBModelSwitched(
			"redacted-model-0123456789ab/gemini-2.5-pro",
			"Gemini 2.5 Pro",
			&hud.AgyDBTelemetry{Available: true, UsableGenCount: 1, LastResponseModelFamily: "gemini-2-5-pro", LastModelFamily: "gemini-2-5-pro"},
		) {
			t.Fatalf("redacted active ID with /tail must fail-closed to switched=true")
		}
		if !hud.EvaluateAgyDBModelSwitched(
			"gemini-2.5-pro",
			"Gemini 2.5 Pro",
			&hud.AgyDBTelemetry{Available: true, UsableGenCount: 1, LastModelRedacted: true},
		) {
			t.Fatalf("LastModelRedacted=true must fail-closed to switched=true")
		}
		// Ordinary stale display cross-family conflict (active ID claude-opus-4-6 + stale display Gemini Neon vs DB gemini-neon)
		if !hud.EvaluateAgyDBModelSwitched(
			"claude-opus-4-6",
			"Gemini Neon (XHigh)",
			&hud.AgyDBTelemetry{Available: true, UsableGenCount: 1, LastModelFamily: "gemini-neon"},
		) {
			t.Fatalf("stale display cross-family must be rejected as switched=true")
		}
		// DB stale display cross-family conflict (active display Gemini Neon vs DB resp claude-opus-4-6 + stale display Gemini Neon)
		if !hud.EvaluateAgyDBModelSwitched(
			"",
			"Gemini Neon (XHigh)",
			&hud.AgyDBTelemetry{Available: true, UsableGenCount: 1, LastResponseModelFamily: "claude-opus-4-6", LastModelFamily: "gemini-neon"},
		) {
			t.Fatalf("DB stale display cross-family must be rejected as switched=true")
		}
		// Orchestrator stale display conflict: active ID claude-opus-4-6 with stale display Orchestrator -> switched=true
		if !hud.EvaluateAgyDBModelSwitched(
			"claude-opus-4-6",
			"Orchestrator (Neon)",
			&hud.AgyDBTelemetry{Available: true, UsableGenCount: 1, IsOrchestrator: true, LastModelFamily: "orchestrator"},
		) {
			t.Fatalf("Orchestrator with switched active machine ID must fail-closed")
		}

		// IsAgyModelCompatible 5-category adjudication table
		compatCases := []struct {
			name   string
			actID  string
			actDis string
			cand   string
			want   bool
		}{
			{"1_empty_candidate_fail_closed", "gemini-4-neon", "Gemini Neon", "", false},
			{"2_redacted_candidate_fail_closed", "gemini-2.5-pro", "Gemini 2.5 Pro", "redacted-model-0123456789ab/gemini-2.5-pro", false},
			{"2_redacted_active_fail_closed", "ext-model-0123456789ab/gemini-2.5-pro", "Gemini 2.5 Pro", "gemini-2.5-pro", false},
			{"3_tier1_exact_match", "gemini-4-neon-xhigh", "Claude Opus", "gemini-4-neon", true},
			{"3_tier1_mismatch_ignores_stale_display", "gemini-5-neon-xhigh", "Gemini Neon (XHigh)", "gemini-4-neon", false},
			{"4_tier2_display_fallback_exact", "", "Gemini 4 Neon (XHigh)", "gemini-4-neon-xhigh", true},
			{"4_tier2_display_fallback_omitted_digit", "", "Gemini Neon (XHigh)", "gemini-4-neon", true},
			{"4_tier2_display_fallback_cross_family_reject", "", "Gemini Neon (XHigh)", "claude-opus-4-6", false},
			{"4_tier2_display_fallback_single_word_reject", "", "Gemini", "gemini-4", false},
			{"5_both_active_empty_fail_closed", "", "", "gemini-4-neon", false},
		}
		for _, tc := range compatCases {
			if got := hud.IsAgyModelCompatible(tc.actID, tc.actDis, tc.cand); got != tc.want {
				t.Errorf("IsAgyModelCompatible(%q, %q, %q) [%s] = %v, want %v", tc.actID, tc.actDis, tc.cand, tc.name, got, tc.want)
			}
		}

		// TranscriptConflictsWithAgyDB
		if !hud.TranscriptConflictsWithAgyDB("", "gemini-4-neon", "gemini-5-neon", false) {
			t.Fatalf("expected conflict for missing active ID with v4 transcript vs v5 DB")
		}
		if hud.TranscriptConflictsWithAgyDB("", "gemini-4-neon", "gemini-4-neon", false) {
			t.Fatalf("same strong family should not conflict")
		}
		if !hud.TranscriptConflictsWithAgyDB("", "gemini-4-neon", "", true) {
			t.Fatalf("dbRedacted=true must conflict")
		}
		if hud.TranscriptConflictsWithAgyDB("gemini-4-neon", "gemini-4-neon", "gemini-5-neon", false) {
			t.Fatalf("non-empty activeID handled by Tier 1, not missing-ID cross-source helper")
		}
	})
}
