package agy_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
)

func TestAgyNormalizeFullOfficialSchemaAndEmailHash(t *testing.T) {
	raw := []byte(`{
		"email": "  Dev@Example.com ",
		"plan_tier": "pro",
		"conversation_title": "Fix v2 HUD",
		"artifact_count": 2,
		"task_count": 3,
		"tool_confirmation_pending": true,
		"pending_input_count": 2,
		"sandbox": {"enabled": true},
		"vim": {"mode": "INSERT"},
		"model": {
			"id": "magpie/google/models/gemini-4-neon",
			"display_name": "Gemini 4 Neon"
		},
		"context": {},
		"context_window": {
			"context_window_size": 1000000,
			"total_input_tokens": 50000,
			"total_output_tokens": 12000,
			"remaining_percentage": 60.0,
			"current_usage": {
				"input_tokens": 10000,
				"output_tokens": 2000,
				"cache_read_input_tokens": 30000,
				"cache_creation_input_tokens": 5000
			}
		},
		"subagents": [
			{"name": "a1", "role": "Explorer", "status": "running"},
			{"name": "a2", "role": "x", "status": "unknown"},
			{"name": "a3", "role": "Planner", "status": "completed"}
		],
		"cost": {
			"total_usd": 0.42,
			"estimated": true
		},
		"quota": {
			"credits": {"remaining_amount": 42},
			"disabled_b": {"remaining_fraction": 0.5, "disabled": true}
		}
	}`)

	n := agy.NewNormalizer()
	st, err := n.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}

	wantHashSum := sha256.Sum256([]byte("dev@example.com"))
	wantHash := hex.EncodeToString(wantHashSum[:])
	if st.Session == nil || st.Session.AccountEmailHash != wantHash {
		t.Fatalf("AccountEmailHash = %+v, want %q", st.Session, wantHash)
	}
	if st.Session.PlanTier != "pro" || st.Session.Title != "Fix v2 HUD" {
		t.Errorf("Session meta mismatch: %+v", st.Session)
	}

	// task_count MUST map to Tasks.Background (never Tasks.Total)
	if st.Tasks == nil || st.Tasks.Background != 3 || st.Tasks.Total != 0 || st.Tasks.ArtifactCount != 2 {
		t.Fatalf("Tasks = %+v, want Background=3 Total=0 ArtifactCount=2", st.Tasks)
	}
	if st.Cost == nil || !st.Cost.HasSession || st.Cost.SessionUSD != 0.42 || !st.Cost.Estimated {
		t.Fatalf("Cost = %+v, want SessionUSD=0.42 Estimated=true", st.Cost)
	}
	if st.Env == nil || !st.Env.SandboxKnown || !st.Env.SandboxOn {
		t.Fatalf("Env = %+v, want SandboxKnown=true SandboxOn=true", st.Env)
	}
	if st.Status.VimMode != "I" || st.Status.State != "confirm" {
		t.Fatalf("Status = %+v, want State=confirm VimMode=I", st.Status)
	}

	// Context merged field-by-field from context_window despite non-nil empty context:{}.
	// With real current_usage (10000+30000+5000=45000) and context_window_size=1_000_000,
	// UsedPct is derived as 4.5% instead of trusting Agy's compaction-ceiling remaining_percentage.
	if !st.Context.HasLimit || st.Context.Limit != 1_000_000 || st.Context.Used != 45_000 ||
		!st.Context.HasPct || st.Context.UsedPct != 4.5 || st.Context.PctSource != "derived" {
		t.Fatalf("Context = %+v, want Used=45000 Limit=1000000 UsedPct=4.5 PctSource=derived", st.Context)
	}
	if st.Tokens == nil || st.Tokens.UncachedInput != 50000 || !st.Tokens.HasUncachedInput ||
		st.Tokens.Input != 85000 || st.Tokens.Output != 12000 || st.Tokens.Total != 97000 ||
		st.Tokens.CacheRatio == nil || !st.Tokens.CacheRatio.HasPct {
		t.Fatalf("Tokens = %+v, want coherent UncachedInput=50000 Input=85000 Output=12000 Total=97000 and CacheRatio", st.Tokens)
	}

	// Subagents: running=1 (Explorer), completed=1 (Planner), unknown ignored -> Total=2
	if st.Agents == nil || st.Agents.Running != 1 || st.Agents.Total != 2 || len(st.Agents.Roles) != 1 || st.Agents.Roles[0] != "Explorer" {
		t.Fatalf("Agents = %+v, want Running=1 Total=2 Roles=[Explorer]", st.Agents)
	}

	// Quota: credits remaining_amount preserved, disabled_b ignored
	if len(st.Quotas) != 1 || st.Quotas[0].ID != "credits" || st.Quotas[0].Ratio.LeftText != "42" {
		t.Fatalf("Quotas = %+v, want single credits bucket with LeftText=42", st.Quotas)
	}

	// Email-only payload must still initialize SessionMeta with AccountEmailHash.
	stEmailOnly, err := n.Normalize([]byte(`{"email":"solo@example.com"}`), nil)
	if err != nil {
		t.Fatalf("email-only Normalize: %v", err)
	}
	if stEmailOnly.Session == nil || stEmailOnly.Session.AccountEmailHash == "" {
		t.Fatalf("email-only payload did not initialize Session.AccountEmailHash: %+v", stEmailOnly.Session)
	}
}

func TestAgyNormalizeBillingModeStage1Signals(t *testing.T) {
	n := agy.NewNormalizer()

	// 1. Strong API signal (route_tag=byom) overrides native quota and clears state.Quotas.
	stBYOM, err := n.Normalize([]byte(`{
		"model": {"id": "gemini-4-neon", "route_tag": "byom"},
		"plan_tier": "pro",
		"quota": {"gemini-5h": {"remaining_fraction": 0.8}}
	}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stBYOM.BillingMode != "api" || len(stBYOM.Quotas) != 0 {
		t.Fatalf("BYOM with native quota: BillingMode=%q Quotas=%+v, want api and empty Quotas", stBYOM.BillingMode, stBYOM.Quotas)
	}

	// 2. Explicit empty quota:{} -> "api".
	stEmptyQuota, err := n.Normalize([]byte(`{"model":{"id":"gemini-4-neon"},"quota":{}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stEmptyQuota.BillingMode != "api" {
		t.Fatalf("explicit empty quota:{} BillingMode=%q, want api", stEmptyQuota.BillingMode)
	}

	// 3. plan_tier:"pro" with no API conflict -> "subscription".
	stSub, err := n.Normalize([]byte(`{"model":{"id":"gemini-4-neon"},"plan_tier":"pro"}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stSub.BillingMode != "subscription" {
		t.Fatalf("plan_tier pro BillingMode=%q, want subscription", stSub.BillingMode)
	}

	// 4. Zero billing/quota signals -> "" (unknown).
	stUnknown, err := n.Normalize([]byte(`{"model":{"id":"gemini-4-neon"}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if stUnknown.BillingMode != "" {
		t.Fatalf("zero signals BillingMode=%q, want empty", stUnknown.BillingMode)
	}
}

func TestAgyNormalizeDoesNotFabricateUsedFromPercentage(t *testing.T) {
	n := agy.NewNormalizer()

	// Real Agy stdin: context_window_size=1048576 + used_percentage=45.0 WITHOUT used_tokens/current_usage.
	// MUST NOT fabricate Used=471859 from 45% * 1048576! Must set Used=0, UsedUnknown=true so transcript can backfill.
	stPctOnly, err := n.Normalize([]byte(`{
		"model": {"display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": {
			"context_window_size": 1048576,
			"used_percentage": 45.0
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize pct-only failed: %v", err)
	}
	if stPctOnly.Context.Used != 0 || !stPctOnly.Context.UsedUnknown {
		t.Fatalf("Agy pct-only MUST NOT fabricate Used: got Used=%d UsedUnknown=%v", stPctOnly.Context.Used, stPctOnly.Context.UsedUnknown)
	}
	if stPctOnly.Context.Limit != 1_048_576 || !stPctOnly.Context.HasLimit || stPctOnly.Context.LimitSource != "host" {
		t.Fatalf("Agy pct-only limit mismatch: %+v", stPctOnly.Context)
	}
	if !stPctOnly.Context.HasPct || stPctOnly.Context.UsedPct != 45.0 || stPctOnly.Context.PctSource != "host" {
		t.Fatalf("Agy pct-only pct mismatch: %+v", stPctOnly.Context)
	}

	// Explicit used_tokens=0 -> known zero (UsedUnknown=false, UsedPct=0, HasPct=true).
	stZero, err := n.Normalize([]byte(`{"context":{"used_tokens":0,"max_tokens":1048576}}`), nil)
	if err != nil {
		t.Fatalf("Normalize explicit zero failed: %v", err)
	}
	if stZero.Context.Used != 0 || stZero.Context.UsedUnknown || !stZero.Context.HasPct || stZero.Context.UsedPct != 0 {
		t.Fatalf("Agy explicit zero mismatch: %+v", stZero.Context)
	}

	// Only max_tokens (no used_tokens, no percentage) -> UsedUnknown=true, HasPct=false.
	stLimitOnly, err := n.Normalize([]byte(`{"context":{"max_tokens":1048576}}`), nil)
	if err != nil {
		t.Fatalf("Normalize limit-only failed: %v", err)
	}
	if !stLimitOnly.Context.UsedUnknown || stLimitOnly.Context.HasPct || stLimitOnly.Context.Limit != 1_048_576 {
		t.Fatalf("Agy limit-only mismatch: %+v", stLimitOnly.Context)
	}
}

func TestAgyNormalizeDerivesPctWhenUsedAndLimitPresent(t *testing.T) {
	n := agy.NewNormalizer()

	// 1. Official Agy payload after first turn: current_usage + context_window_size + compaction-ceiling used_percentage.
	// MUST derive 289400 / 1048576 = 27.6% (PctSource="derived"), overriding host compaction 61.0%.
	stLive, err := n.Normalize([]byte(`{
		"model": {"id": "Gemini 4 Neon (XHigh)", "display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": {
			"context_window_size": 1048576,
			"used_percentage": 61.0,
			"remaining_percentage": 39.0,
			"current_usage": {
				"input_tokens": 5400,
				"output_tokens": 800,
				"cache_creation_input_tokens": 0,
				"cache_read_input_tokens": 284000
			}
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize live failed: %v", err)
	}
	if stLive.Context.Used != 289_400 || stLive.Context.Limit != 1_048_576 || stLive.Context.UsedUnknown ||
		!stLive.Context.HasPct || stLive.Context.UsedPct != 27.6 || stLive.Context.PctSource != "derived" {
		t.Fatalf("Agy live current_usage context mismatch: %+v, want Used=289400 Limit=1048576 UsedPct=27.6 PctSource=derived", stLive.Context)
	}

	// 2. Explicit used_tokens + max_tokens + mismatched used_percentage -> derive from used_tokens / max_tokens.
	stUsedTok, err := n.Normalize([]byte(`{
		"context": {"used_tokens": 200000, "max_tokens": 1000000, "used_percentage": 45.0}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize used_tokens failed: %v", err)
	}
	if stUsedTok.Context.Used != 200_000 || stUsedTok.Context.Limit != 1_000_000 ||
		!stUsedTok.Context.HasPct || stUsedTok.Context.UsedPct != 20.0 || stUsedTok.Context.PctSource != "derived" {
		t.Fatalf("Agy used_tokens context mismatch: %+v, want UsedPct=20.0 PctSource=derived", stUsedTok.Context)
	}

	// 3. current_usage + used_percentage with context_window_size=0 -> keep fallback 61.0% but leave PctSource=""
	// so downstream limit resolution recalculates against the resolved window.
	stZeroLim, err := n.Normalize([]byte(`{
		"context_window": {
			"context_window_size": 0,
			"used_percentage": 61.0,
			"current_usage": {"input_tokens": 5400, "cache_read_input_tokens": 284000}
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize zero-limit failed: %v", err)
	}
	if stZeroLim.Context.Used != 289_400 || stZeroLim.Context.Limit != 0 || stZeroLim.Context.UsedUnknown ||
		!stZeroLim.Context.HasPct || stZeroLim.Context.UsedPct != 61.0 || stZeroLim.Context.PctSource != "" {
		t.Fatalf("Agy zero-limit context mismatch: %+v, want Used=289400 Limit=0 UsedPct=61.0 PctSource=\"\"", stZeroLim.Context)
	}

	// 4. Empty context:{} + context_window with remaining_percentage ONLY (no current_usage/used_tokens)
	// -> preserves host 40.0% fallback with UsedUnknown=true and PctSource="host".
	stRemOnly, err := n.Normalize([]byte(`{
		"context": {},
		"context_window": {
			"context_window_size": 1000000,
			"remaining_percentage": 60.0
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize remaining-only failed: %v", err)
	}
	if !stRemOnly.Context.HasLimit || stRemOnly.Context.Limit != 1_000_000 || !stRemOnly.Context.UsedUnknown ||
		!stRemOnly.Context.HasPct || stRemOnly.Context.UsedPct != 40.0 || stRemOnly.Context.PctSource != "host" {
		t.Fatalf("Agy remaining-only context mismatch: %+v, want Limit=1000000 UsedPct=40.0 UsedUnknown=true PctSource=host", stRemOnly.Context)
	}

	// 5. Agy cold-start / unhydrated provisional context_window_size=512000 -> tagged LimitSource="provisional"
	// so downstream CostResolver / fallback can resolve the real model window (e.g. 1M) immediately.
	stProv, err := n.Normalize([]byte(`{
		"model": {"id": "Gemini 4 Neon (XHigh)", "display_name": "Gemini 4 Neon (XHigh)"},
		"context_window": {
			"context_window_size": 512000,
			"used_percentage": 50.0,
			"current_usage": {"input_tokens": 2034, "cache_read_input_tokens": 250000}
		}
	}`), nil)
	if err != nil {
		t.Fatalf("Normalize provisional 512k failed: %v", err)
	}
	if stProv.Context.Limit != 512_000 || stProv.Context.LimitSource != "provisional" ||
		stProv.Context.Used != 252_034 || stProv.Context.PctSource != "derived" {
		t.Fatalf("Agy provisional 512k context mismatch: %+v, want Limit=512000 LimitSource=provisional Used=252034 PctSource=derived", stProv.Context)
	}
}
