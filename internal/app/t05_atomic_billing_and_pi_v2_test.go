package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/codex"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type t05StubTokensCollector struct {
	tokens hud.TokenStats
}

func (c *t05StubTokensCollector) Name() string         { return "transcript" }
func (c *t05StubTokensCollector) RequiredBy() []string { return []string{"tokens", "cost"} }
func (c *t05StubTokensCollector) Collect(_ context.Context, state *hud.CanonicalState) error {
	cp := c.tokens
	state.Tokens = &cp
	state.SourceGen = 1
	return nil
}

func testPiModelHash(model string) string {
	sum := sha256.Sum256([]byte(model))
	return hex.EncodeToString(sum[:12])
}

func testPiVecHash(u hud.ModelTokenUsage) string {
	s := fmt.Sprintf("pi-v0-target\x00%d,%d,%d,%d,%d,%d,%d,%d,%d,%d",
		u.Normal.UncachedInput, u.Normal.Output, u.Normal.CacheRead, u.Normal.CacheWrite5m, u.Normal.CacheWrite1h,
		u.LongContext.UncachedInput, u.LongContext.Output, u.LongContext.CacheRead, u.LongContext.CacheWrite5m, u.LongContext.CacheWrite1h)
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:8])
}

func TestT05MergeCollectorResultCoherentTokensIntoCostResolver(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	now := time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	costOn := true
	prof, _ := config.PresetProfile("standard")
	prof.Cost.Enabled = &costOn
	prof.Cost.Source = "catalog"

	catStore := &stubCatalogStore{
		ok: true,
		cat: domainpricing.Catalog{
			SchemaVersion: 1,
			Source:        "catalog",
			Models: map[string]domainpricing.ModelPrice{
				"gpt-5.4": {InputPer1M: 1000.0, OutputPer1M: 0, CacheReadPer1M: 0, CacheWrite5mPer1M: 0, CacheWrite1hPer1M: 0},
			},
		},
	}
	costState := cache.NewCostStateStore(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	resolver := app.NewCostResolver(catStore, costState, ledger)
	tr, _ := i18n.NewEmbedTranslator("")

	// Stub collector returns larger aggregate Tokens (UncachedInput=1000, CacheRead=400, CacheWrite=1000, Input=2400, Total=2400)
	// with NO ModelUsage, merging over Codex stdin Tokens (UncachedInput=100, Input=100, Total=100).
	col := &t05StubTokensCollector{
		tokens: hud.TokenStats{
			UncachedInput:    1000,
			HasUncachedInput: true,
			Input:            2400,
			Output:           0,
			CacheRead:        400,
			CacheWrite:       1000,
			Total:            2400,
		},
	}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"codex": codex.NewNormalizerWithClock(nowFn)},
		staticConfigStore{profile: prof},
		[]port.Collector{col},
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetCostResolver(resolver)
	svc.SetNowFn(nowFn)

	rawStdin := []byte(`{
		"thread": {
			"id": "thr-coh-1",
			"model": {"id": "gpt-5.4", "provider": "openai"},
			"usage": {
				"context": {"used_tokens": 100, "context_window_size": 258400},
				"total": {"total_input_tokens": 100, "other_input_tokens": 100, "output_tokens": 0}
			}
		}
	}`)
	if _, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:        "codex",
		RawStdin:      rawStdin,
		WidthOverride: 140,
		CWD:           tmp,
		Format:        "ansi",
	}); err != nil {
		t.Fatalf("Render failed: %v", err)
	}

	cs, ok := costState.Load("codex", "thr-coh-1")
	if !ok {
		t.Fatal("expected persisted CostState")
	}
	// 1000 uncached * $1000/1M = $1.00 = 1_000_000_000 nanoUSD!
	// If stale UncachedInput=100 lingered -> $0.10; if Input=2400 was double-charged -> $2.40!
	if cs.AccumulatedNano != 1_000_000_000 {
		t.Fatalf("AccumulatedNano = %d, want 1000000000 ($1.00 strictly from winning UncachedInput=1000)", cs.AccumulatedNano)
	}
}

func TestCostResolverAggregateUncachedNoDoubleChargeAndPiV2Transition(t *testing.T) {
	now := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

	newEnv := func(t *testing.T, models map[string]domainpricing.ModelPrice) (string, *app.CostResolver, *cache.CostStateStore, *cache.CostLedger, config.Profile) {
		t.Helper()
		dir := t.TempDir()
		catStore := &stubCatalogStore{
			ok:  true,
			cat: domainpricing.Catalog{SchemaVersion: 1, Source: "catalog", Models: models},
		}
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		res := app.NewCostResolver(catStore, csStore, ledger)
		costOn := true
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = &costOn
		prof.Cost.Source = "catalog"
		return dir, res, csStore, ledger, prof
	}

	// 0. Direct aggregate extractor: cache-only, mixed-cache, and legacy !HasUncachedInput fallback.
	t.Run("aggregate_extractor_cache_only_mixed_and_legacy", func(t *testing.T) {
		_, res, _, _, prof := newEnv(t, map[string]domainpricing.ModelPrice{
			"gpt-5.4": {InputPer1M: 1000.0, OutputPer1M: 0, CacheReadPer1M: 100.0, CacheWrite5mPer1M: 200.0},
		})
		// Cache-only: UncachedInput=0, HasUncachedInput=true, CacheRead=1000, Input=1000 -> strictly $0.10 (NOT $1.10!).
		stCacheOnly := &hud.CanonicalState{
			HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "agg-1"}, Model: hud.ModelInfo{ID: "gpt-5.4"},
			Tokens: &hud.TokenStats{UncachedInput: 0, HasUncachedInput: true, Input: 1000, CacheRead: 1000, Total: 1000},
		}
		c1 := res.EvaluateReadOnly(stCacheOnly, prof, now)
		if c1.SessionNano != 100_000_000 {
			t.Fatalf("cache-only nano = %d, want 100000000 ($0.10)", c1.SessionNano)
		}
		// Mixed-cache: UncachedInput=1000, CacheRead=1000, CacheWrite=1000, Input=3000 -> $1.00 + $0.10 + $0.20 = $1.30.
		stMixed := &hud.CanonicalState{
			HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "agg-2"}, Model: hud.ModelInfo{ID: "gpt-5.4"},
			Tokens: &hud.TokenStats{UncachedInput: 1000, HasUncachedInput: true, Input: 3000, CacheRead: 1000, CacheWrite: 1000, Total: 3000},
		}
		c2 := res.EvaluateReadOnly(stMixed, prof, now)
		if c2.SessionNano != 1_300_000_000 {
			t.Fatalf("mixed-cache nano = %d, want 1300000000 ($1.30)", c2.SessionNano)
		}
		// Legacy snapshot (!HasUncachedInput): falls back to Input=1000 -> $1.00.
		stLegacy := &hud.CanonicalState{
			HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "agg-3"}, Model: hud.ModelInfo{ID: "gpt-5.4"},
			Tokens: &hud.TokenStats{HasUncachedInput: false, Input: 1000, Total: 1000},
		}
		c3 := res.EvaluateReadOnly(stLegacy, prof, now)
		if c3.SessionNano != 1_000_000_000 {
			t.Fatalf("legacy fallback nano = %d, want 1000000000 ($1.00)", c3.SessionNano)
		}
	})

	// Shared pricing for Pi v0->v2 tests: $1000/1M for 5m write, $2000/1M for 1h write, $1000/1M input.
	piPrice := map[string]domainpricing.ModelPrice{
		"claude-sonnet-4-5": {
			InputPer1M: 1000.0, OutputPer1M: 0, CacheReadPer1M: 0,
			CacheWrite5mPer1M: 1000.0, CacheWrite1hPer1M: 2000.0,
		},
	}

	seedV0Disk := func(t *testing.T, res *app.CostResolver, csStore *cache.CostStateStore, ledger *cache.CostLedger, sid string, locked map[string]hud.ModelTokenUsage, accNano, lockedBaseNano int64, hasLockedBase bool, leaf string, depth int) {
		t.Helper()
		st := port.CostState{
			SchemaVersion:              1,
			SanitizationVersion:        1,
			CausalProtocolVersion:      1,
			HostID:                     "pi",
			SessionID:                  sid,
			SourceGen:                  1,
			StateRevision:              1,
			LastLeafEntryID:            leaf,
			LastBranchDepth:            depth,
			LastBranchPathHash:         "hash-" + leaf,
			LockedUsage:                locked,
			HasAuthoritativeModelUsage: true,
			HasLockedBaselineNano:      hasLockedBase,
			LockedBaselineNano:         lockedBaseNano,
			AccumulatedNano:            accNano,
			LastPricingSource:          "catalog",
			LastTrustTier:              2,
			PiUsageAccountingVersion:   0,
		}
		if err := csStore.Save(st, now); err != nil {
			t.Fatal(err)
		}
	}

	// (a) Case A same-leaf zero repricing + writes version checkpoint (PiUsageAccountingVersion=2)
	// (b) Case A first-upgrade branch advance adding +100 5m write
	t.Run("case_A_same_leaf_and_branch_advance", func(t *testing.T) {
		_, res, csStore, ledger, prof := newEnv(t, piPrice)
		oldVec := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1000, CacheWrite1h: 600}}
		v2Vec := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 400, CacheWrite1h: 600}}
		// Locked under v0 at $2.20 (1000*$1 + 600*$2 = 2200M nano = $2.20).
		seedV0Disk(t, res, csStore, ledger, "pi-a1", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldVec}, 2_200_000_000, 2_200_000_000, true, "leaf-1", 1)

		// Same-leaf v2: zero repricing, commits PiUsageAccountingVersion=2!
		stSame := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-a1"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2Vec},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1",
				BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true,
			},
			PiMigration: &hud.PiMigrationEvidence{
				BaseLeafSameAsCurrent: true,
				EntriesByKeyHash: map[string]hud.PiMigrationEntry{
					testPiModelHash("claude-sonnet-4-5"): {LegacyV0: oldVec, HasExplicitLegacyV0: true},
				},
			},
		}
		cand := res.EvaluateReadOnly(stSame, prof, now)
		if !cand.ShouldCommit || cand.SessionNano != 2_200_000_000 || cand.SessionAccountingVersion != 2 {
			t.Fatalf("Case A same-leaf cand = (commit=%v, nano=%d, ver=%d), want (true, 2200000000, 2)", cand.ShouldCommit, cand.SessionNano, cand.SessionAccountingVersion)
		}
		cRes, err := res.CommitCandidateWithResult(cand, now)
		if err != nil || !cRes.CostStatePersisted || cRes.SessionAccountingVersion != 2 {
			t.Fatalf("Case A commit failed: res=%+v err=%v", cRes, err)
		}

		// Branch advance (+100 5m write on first upgrade): locked $2.20 + $0.10 = $2.30!
		seedV0Disk(t, res, csStore, ledger, "pi-a2", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldVec}, 2_200_000_000, 2_200_000_000, true, "leaf-1", 1)
		v2Adv := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 500, CacheWrite1h: 600}}
		stAdv := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-a2"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2Adv},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-2",
				BranchDepth: 2, BranchPathHash: "hash-leaf-2", RecentAncestorIDs: []string{"leaf-1", "leaf-2"},
				BaseLeafFoundAtDepth: 1, BaseLeafPrefixHash: "hash-leaf-1", BranchScanComplete: true,
			},
			PiMigration: &hud.PiMigrationEvidence{
				EntriesByKeyHash: map[string]hud.PiMigrationEntry{
					testPiModelHash("claude-sonnet-4-5"): {V2Base: v2Vec, LegacyV0: oldVec, HasExplicitLegacyV0: true},
				},
			},
		}
		candAdv := res.EvaluateReadOnly(stAdv, prof, now)
		if !candAdv.ShouldCommit || candAdv.SessionNano != 2_300_000_000 || candAdv.SessionAccountingVersion != 2 {
			t.Fatalf("Case A advance cand = (commit=%v, nano=%d, ver=%d), want (true, 2300000000, 2)", candAdv.ShouldCommit, candAdv.SessionNano, candAdv.SessionAccountingVersion)
		}
	})

	// (c) Case A >200k historical reclassification LongContext -> Normal zero double-charge + exact new turn billing
	// (d) Case B zero-inflation partial coverage preserves old O(1)
	t.Run("case_A_long_reclass_and_case_B_zero_inflation", func(t *testing.T) {
		_, res, csStore, ledger, prof := newEnv(t, map[string]domainpricing.ModelPrice{
			"claude-sonnet-4-5": {
				InputPer1M: 1000.0, CacheWrite5mPer1M: 1000.0, CacheWrite1hPer1M: 1000.0,
				LongContextInputPer1M: 2000.0, LongContextCacheWrite5mPer1M: 2000.0, LongContextCacheWrite1hPer1M: 2000.0,
			},
		})
		// Case A reclass: msg1 was LongContext under v0 (prompt=201k -> Long), Normal under v2 (prompt=200k -> Normal).
		oldLong := hud.ModelTokenUsage{LongContext: hud.TokenPricingVector{UncachedInput: 199_000, CacheWrite5m: 1000, CacheWrite1h: 1000}}
		v2Norm := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 199_000, CacheWrite5m: 0, CacheWrite1h: 1000}}
		v2Cur := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 200_000, CacheWrite5m: 0, CacheWrite1h: 1000}} // +1000 Normal input = +$1.00
		seedV0Disk(t, res, csStore, ledger, "pi-reclass", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldLong}, 500_000_000_000, 500_000_000_000, true, "leaf-1", 1)
		stReclass := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-reclass"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2Cur},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-2",
				BranchDepth: 2, BranchPathHash: "hash-leaf-2", RecentAncestorIDs: []string{"leaf-1", "leaf-2"},
				BaseLeafFoundAtDepth: 1, BaseLeafPrefixHash: "hash-leaf-1", BranchScanComplete: true,
			},
			PiMigration: &hud.PiMigrationEvidence{
				EntriesByKeyHash: map[string]hud.PiMigrationEntry{
					testPiModelHash("claude-sonnet-4-5"): {V2Base: v2Norm, LegacyV0: oldLong, HasExplicitLegacyV0: true},
				},
			},
		}
		cReclass := res.EvaluateReadOnly(stReclass, prof, now)
		if !cReclass.ShouldCommit || cReclass.SessionNano != 501_000_000_000 {
			t.Fatalf("Case A Long->Normal reclass nano = %d (commit=%v), want 501000000000 (+$1 only, zero double-charge)", cReclass.SessionNano, cReclass.ShouldCommit)
		}

		// Case B: zero inflation (legacyBase == v2Base) and old <= legacyBase -> O(1) keeps old, bills delta!
		oldPartial := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 1000}}
		baseBoth := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 2500}}
		seedV0Disk(t, res, csStore, ledger, "pi-case-b", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldPartial}, 1_000_000_000, 1_000_000_000, true, "leaf-1", 1)
		stB := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-case-b"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": baseBoth},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1",
				BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true,
			},
			PiMigration: &hud.PiMigrationEvidence{
				BaseLeafSameAsCurrent: true,
				EntriesByKeyHash:      map[string]hud.PiMigrationEntry{}, // omitted v0 == v2
			},
		}
		cB := res.EvaluateReadOnly(stB, prof, now)
		if !cB.ShouldCommit || cB.SessionNano != 2_500_000_000 || cB.NeedAuthoritativeResync {
			t.Fatalf("Case B zero-inflation cand = (commit=%v, nano=%d, resync=%v), want (true, 2500000000, false)", cB.ShouldCommit, cB.SessionNano, cB.NeedAuthoritativeResync)
		}
	})

	// (e1)-(e4) Case C: mixed retained 100 write, History A vs B, Long->Normal differential pricing ($0.199), matched=false / forged PaidV2 / BudgetExceeded fail-closed non-looping deferral
	t.Run("case_C_exact_paid_prefix_mixed_historyAB_differential_and_fail_closed", func(t *testing.T) {
		_, res, csStore, ledger, prof := newEnv(t, piPrice)
		kh := testPiModelHash("claude-sonnet-4-5")

		// (e1) Mixed retained 100 write:
		// paid implicit (cw=1000, cw1h=600) -> old=(1000,600), paidV2=(400,600);
		// unpaid explicit (cw5m=100, cw1h=600) -> legacyBase=(1100,1200), v2Base=(500,1200).
		// Expect exact delta = 100 5m ($0.10) + 600 1h ($1.20) = $1.30 on top of $2.20 = $3.50!
		oldE1 := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1000, CacheWrite1h: 600}}
		legE1 := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1100, CacheWrite1h: 1200}}
		v2E1 := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 500, CacheWrite1h: 1200}}
		paidE1 := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 400, CacheWrite1h: 600}}
		seedV0Disk(t, res, csStore, ledger, "pi-c1", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldE1}, 2_200_000_000, 2_200_000_000, true, "leaf-1", 1)

		// First call without paid prefix -> requests SessionMigrationPrefixTargets with NeedAuthoritativeResync=true!
		stC1Ask := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-c1"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2E1},
			BranchProof:              &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
			PiMigration: &hud.PiMigrationEvidence{
				BaseLeafSameAsCurrent: true,
				EntriesByKeyHash:      map[string]hud.PiMigrationEntry{kh: {LegacyV0: legE1, HasExplicitLegacyV0: true}},
			},
		}
		cAsk := res.EvaluateReadOnly(stC1Ask, prof, now)
		if cAsk.ShouldCommit || !cAsk.NeedAuthoritativeResync || len(cAsk.SessionMigrationPrefixTargets) != 1 || cAsk.SessionMigrationPrefixTargets[kh][3] != 1000 {
			t.Fatalf("Case C first pass should request paid prefix target: %+v", cAsk)
		}

		// Second call WITH matching PaidPrefix -> exact $3.50!
		stC1Reply := *stC1Ask
		stC1Reply.PiMigration = &hud.PiMigrationEvidence{
			BaseLeafSameAsCurrent: true,
			EntriesByKeyHash: map[string]hud.PiMigrationEntry{
				kh: {
					LegacyV0:            legE1,
					HasExplicitLegacyV0: true,
					PaidPrefix:          &hud.PiPaidPrefixResolution{TargetLegacyV0Hash: testPiVecHash(oldE1), Matched: true, PaidV2: paidE1},
				},
			},
		}
		cReply := res.EvaluateReadOnly(&stC1Reply, prof, now)
		if !cReply.ShouldCommit || cReply.SessionNano != 3_500_000_000 || cReply.SessionAccountingVersion != 2 {
			t.Fatalf("Case C (e1) mixed retained 100 write got (commit=%v, nano=%d, ver=%d), want (true, 3500000000, 2)", cReply.ShouldCommit, cReply.SessionNano, cReply.SessionAccountingVersion)
		}

		// (e2) History A vs History B identical triple: old=(1000,600), leg=(2000,1200), v2=(1400,1200).
		// History A paidV2=(400,600) -> +1000 5m ($1.00) + 600 1h ($1.20) = +$2.20 -> $4.40.
		// History B paidV2=(1000,600) -> +400 5m ($0.40) + 600 1h ($1.20) = +$1.60 -> $3.80.
		legAB := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 2000, CacheWrite1h: 1200}}
		v2AB := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1400, CacheWrite1h: 1200}}
		for _, tc := range []struct {
			sid      string
			paidV2   hud.ModelTokenUsage
			wantNano int64
		}{
			{"pi-hist-A", hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 400, CacheWrite1h: 600}}, 4_400_000_000},
			{"pi-hist-B", hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1000, CacheWrite1h: 600}}, 3_800_000_000},
		} {
			seedV0Disk(t, res, csStore, ledger, tc.sid, map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldE1}, 2_200_000_000, 2_200_000_000, true, "leaf-1", 1)
			stH := &hud.CanonicalState{
				HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: tc.sid}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
				PiUsageAccountingVersion: 2,
				ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2AB},
				BranchProof:              &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
				PiMigration: &hud.PiMigrationEvidence{
					BaseLeafSameAsCurrent: true,
					EntriesByKeyHash: map[string]hud.PiMigrationEntry{
						kh: {LegacyV0: legAB, HasExplicitLegacyV0: true, PaidPrefix: &hud.PiPaidPrefixResolution{TargetLegacyV0Hash: testPiVecHash(oldE1), Matched: true, PaidV2: tc.paidV2}},
					},
				},
			}
			cH := res.EvaluateReadOnly(stH, prof, now)
			if !cH.ShouldCommit || cH.SessionNano != tc.wantNano {
				t.Fatalf("%s got (commit=%v, nano=%d), want (true, %d)", tc.sid, cH.ShouldCommit, cH.SessionNano, tc.wantNano)
			}
		}

		// (e3) Paid 250k LongContext + unpaid 199k Long->Normal under Normal $1/M vs Long $2/M -> exact +$0.199 (NOT $0.398)!
		_, resDiff, csDiff, ledDiff, profDiff := newEnv(t, map[string]domainpricing.ModelPrice{
			"claude-sonnet-4-5": {
				InputPer1M: 1.0, CacheWrite5mPer1M: 0, CacheWrite1hPer1M: 0,
				LongContextInputPer1M: 2.0, LongContextCacheWrite5mPer1M: 0, LongContextCacheWrite1hPer1M: 0,
			},
		})
		oldDiff := hud.ModelTokenUsage{LongContext: hud.TokenPricingVector{UncachedInput: 250_000}}
		legDiff := hud.ModelTokenUsage{LongContext: hud.TokenPricingVector{UncachedInput: 449_000, CacheWrite5m: 1000, CacheWrite1h: 1000}}
		v2Diff := hud.ModelTokenUsage{
			Normal:      hud.TokenPricingVector{UncachedInput: 199_000, CacheWrite1h: 1000},
			LongContext: hud.TokenPricingVector{UncachedInput: 250_000},
		}
		seedV0Disk(t, resDiff, csDiff, ledDiff, "pi-e3", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldDiff}, 500_000_000, 500_000_000, true, "leaf-1", 1)
		stE3 := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-e3"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2Diff},
			BranchProof:              &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
			PiMigration: &hud.PiMigrationEvidence{
				BaseLeafSameAsCurrent: true,
				EntriesByKeyHash: map[string]hud.PiMigrationEntry{
					kh: {LegacyV0: legDiff, HasExplicitLegacyV0: true, PaidPrefix: &hud.PiPaidPrefixResolution{TargetLegacyV0Hash: testPiVecHash(oldDiff), Matched: true, PaidV2: oldDiff}},
				},
			},
		}
		cE3 := resDiff.EvaluateReadOnly(stE3, profDiff, now)
		// Base $0.50 (500M nano) + 199k * $1/M ($0.199 = 199M nano) = $0.699 = 699_000_000 nano!
		if !cE3.ShouldCommit || cE3.SessionNano != 699_000_000 {
			t.Fatalf("Case C (e3) Long->Normal differential pricing got (commit=%v, nano=%d), want (true, 699000000)", cE3.ShouldCommit, cE3.SessionNano)
		}

		// (e4) matched=false, forged invariant-violating PaidV2, and BudgetExceeded=true -> ALL fail-closed NON-looping!
		for _, badCase := range []struct {
			name string
			mig  *hud.PiMigrationEvidence
		}{
			{
				name: "matched_false",
				mig: &hud.PiMigrationEvidence{
					BaseLeafSameAsCurrent: true,
					EntriesByKeyHash:      map[string]hud.PiMigrationEntry{kh: {LegacyV0: legE1, HasExplicitLegacyV0: true, PaidPrefix: &hud.PiPaidPrefixResolution{TargetLegacyV0Hash: testPiVecHash(oldE1), Matched: false}}},
				},
			},
			{
				name: "forged_invariant_violation_exceeds_v2Base",
				mig: &hud.PiMigrationEvidence{
					BaseLeafSameAsCurrent: true,
					EntriesByKeyHash:      map[string]hud.PiMigrationEntry{kh: {LegacyV0: legE1, HasExplicitLegacyV0: true, PaidPrefix: &hud.PiPaidPrefixResolution{TargetLegacyV0Hash: testPiVecHash(oldE1), Matched: true, PaidV2: hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 9999, CacheWrite1h: 600}}}}},
				},
			},
			{
				name: "budget_exceeded",
				mig:  &hud.PiMigrationEvidence{Incomplete: true, BudgetExceeded: true},
			},
		} {
			stBad := *stC1Ask
			stBad.PiMigration = badCase.mig
			cBad := res.EvaluateReadOnly(&stBad, prof, now)
			if cBad.ShouldCommit || cBad.NeedAuthoritativeResync || cBad.SessionAccountingVersion >= 2 {
				t.Fatalf("Case C (e4) %s must fail-closed non-looping: commit=%v resync=%v ver=%d", badCase.name, cBad.ShouldCommit, cBad.NeedAuthoritativeResync, cBad.SessionAccountingVersion)
			}
		}
	})

	// (f) Delayed anchor freeze (missing/incomplete authoritative freezes anchor at A until complete retry B accurately bills +100)
	t.Run("delayed_anchor_freeze_then_complete_retry", func(t *testing.T) {
		_, res, csStore, ledger, prof := newEnv(t, piPrice)
		oldVec := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 1000, CacheWrite1h: 600}}
		v2Base := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 400, CacheWrite1h: 600}}
		v2B := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{CacheWrite5m: 500, CacheWrite1h: 600}}
		seedV0Disk(t, res, csStore, ledger, "pi-delay", map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": oldVec}, 2_200_000_000, 2_200_000_000, true, "leaf-A", 1)

		// Incomplete PiMigration at leaf-B -> MUST freeze anchor at leaf-A (rev=1, leaf=leaf-A, ShouldCommit=false, Resync=true).
		stInc := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-delay"}, Model: hud.ModelInfo{ID: "claude-sonnet-4-5"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": v2B},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision: 1, BaseLeafEntryID: "leaf-A", LeafEntryID: "leaf-B",
				BranchDepth: 2, BranchPathHash: "hash-leaf-B", RecentAncestorIDs: []string{"leaf-A", "leaf-B"},
				BaseLeafFoundAtDepth: 1, BaseLeafPrefixHash: "hash-leaf-A", BranchScanComplete: true,
			},
			PiMigration: &hud.PiMigrationEvidence{Incomplete: true},
		}
		cDelay := res.EvaluateReadOnly(stInc, prof, now)
		if cDelay.ShouldCommit || !cDelay.NeedAuthoritativeResync || cDelay.SessionLeafEntryID != "leaf-A" || cDelay.SessionStateRevision != 1 {
			t.Fatalf("delayed anchor freeze failed: %+v", cDelay)
		}

		// Complete retry at leaf-B accurately bills +100 5m ($0.10) -> $2.30!
		stComplete := *stInc
		stComplete.PiMigration = &hud.PiMigrationEvidence{
			EntriesByKeyHash: map[string]hud.PiMigrationEntry{
				testPiModelHash("claude-sonnet-4-5"): {V2Base: v2Base, LegacyV0: oldVec, HasExplicitLegacyV0: true},
			},
		}
		cDone := res.EvaluateReadOnly(&stComplete, prof, now)
		if !cDone.ShouldCommit || cDone.SessionNano != 2_300_000_000 || cDone.SessionLeafEntryID != "leaf-B" || cDone.SessionStateRevision != 2 {
			t.Fatalf("complete retry after freeze failed: %+v", cDone)
		}
	})

	// (g) Legitimate $0 LockedBaselineNano aggregate ($2) -> v2 authoritative (A+B) outputs $2 NOT $4 (direct + active/archived ledger recovery)
	// (h) Evicted CostState recovery from active/archived ledger preserves PiUsageAccountingVersion=2
	t.Run("zero_locked_baseline_no_double_charge_and_evicted_ledger_recovery_preserves_v2", func(t *testing.T) {
		dir, res, csStore, ledger, prof := newEnv(t, map[string]domainpricing.ModelPrice{
			"model-free": {InputPer1M: 0},
			"model-paid": {InputPer1M: 1000.0},
		})
		zeroModel := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 1000}}
		paidModel := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 2000}} // $2.00

		// Step 1: Seed v0 disk with legitimate $0 LockedBaselineNano + $2 aggregate AccumulatedNano.
		seedV0Disk(t, res, csStore, ledger, "pi-zero-base", map[string]hud.ModelTokenUsage{"model-free": zeroModel}, 2_000_000_000, 0, true, "leaf-1", 1)

		stV2 := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-zero-base"}, Model: hud.ModelInfo{ID: "model-paid"},
			PiUsageAccountingVersion: 2,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"model-free": zeroModel,
				"model-paid": paidModel,
			},
			BranchProof: &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
			PiMigration: &hud.PiMigrationEvidence{BaseLeafSameAsCurrent: true},
		}
		c1 := res.EvaluateReadOnly(stV2, prof, now)
		if !c1.ShouldCommit || c1.SessionNano != 2_000_000_000 || c1.SessionAccountingVersion != 2 {
			t.Fatalf("direct $0 baseline v2 transition got (commit=%v, nano=%d, ver=%d), want (true, 2000000000, 2)", c1.ShouldCommit, c1.SessionNano, c1.SessionAccountingVersion)
		}
		if _, err := res.CommitCandidateWithResult(c1, now); err != nil {
			t.Fatal(err)
		}
		_ = ledger.Flush(now)

		// Evict CostState file -> recovery from active ledger watermark MUST preserve PiUsageAccountingVersion==2!
		_ = os.RemoveAll(filepath.Join(dir, "cost-state"))
		wm, found, err := ledger.LookupSessionWatermark("pi:pi-zero-base")
		if err != nil || !found || wm.PiUsageAccountingVersion != 2 {
			t.Fatalf("ledger watermark did not persist PiUsageAccountingVersion=2: found=%v err=%v wm=%+v", found, err, wm)
		}
		// Now send a v2 render WITHOUT pi_migration (client already saw sessionAccountingVersion==2) -> MUST NOT require migration or resync!
		stAfterEvict := *stV2
		stAfterEvict.PiMigration = nil
		cRec := res.EvaluateReadOnly(&stAfterEvict, prof, now)
		if cRec.NeedAuthoritativeResync || cRec.SessionNano != 2_000_000_000 || cRec.SessionAccountingVersion != 2 {
			t.Fatalf("evicted active-ledger recovery lost PiUsageAccountingVersion=2: %+v", cRec)
		}

		// Also move the session into archivedSessionWatermarks in daily-cost-v2.json, evict CostState,
		// and verify archived recovery preserves BOTH $0 LockedBaselineNano (no $2->$4 double charge) and PiUsageAccountingVersion==2!
		ledgerPath := filepath.Join(dir, "daily-cost-v2.json")
		rawLedger, err := os.ReadFile(ledgerPath)
		if err != nil {
			t.Fatalf("read ledger: %v", err)
		}
		var doc map[string]any
		if err := json.Unmarshal(rawLedger, &doc); err != nil {
			t.Fatalf("unmarshal ledger: %v", err)
		}
		sessionsMap, _ := doc["sessions"].(map[string]any)
		sessRec := sessionsMap["pi:pi-zero-base"]
		if sessRec == nil {
			t.Fatalf("expected active session pi:pi-zero-base in ledger")
		}
		delete(sessionsMap, "pi:pi-zero-base")
		doc["archivedSessionWatermarks"] = map[string]any{"pi:pi-zero-base": sessRec}
		updatedLedger, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal archived ledger: %v", err)
		}
		if err := os.WriteFile(ledgerPath, updatedLedger, 0o600); err != nil {
			t.Fatalf("write archived ledger: %v", err)
		}
		_ = os.RemoveAll(filepath.Join(dir, "cost-state"))
		archLedger := cache.NewCostLedger(dir)
		archWM, archFound, archErr := archLedger.LookupSessionWatermark("pi:pi-zero-base")
		if archErr != nil || !archFound || !archWM.Archived || archWM.PiUsageAccountingVersion != 2 || !archWM.HasLockedBaselineNano {
			t.Fatalf("archived watermark mismatch: found=%v err=%v wm=%+v", archFound, archErr, archWM)
		}
		archRes := app.NewCostResolver(&stubCatalogStore{
			ok: true,
			cat: domainpricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]domainpricing.ModelPrice{
					"model-free": {InputPer1M: 0},
					"model-paid": {InputPer1M: 1000.0},
				},
			},
		}, csStore, archLedger)
		cArchRec := archRes.EvaluateReadOnly(&stAfterEvict, prof, now)
		if cArchRec.NeedAuthoritativeResync || cArchRec.SessionNano != 2_000_000_000 || cArchRec.SessionAccountingVersion != 2 {
			t.Fatalf("evicted archived-ledger recovery failed: %+v", cArchRec)
		}

		// (i) Migrated v2 session rejects old v0 client downgrade!
		stOldV0 := *stV2
		stOldV0.PiUsageAccountingVersion = 0
		stOldV0.PiMigration = nil
		cDowngrade := res.EvaluateReadOnly(&stOldV0, prof, now)
		if !cDowngrade.RejectedByAncestry || cDowngrade.ShouldCommit {
			t.Fatalf("migrated v2 session MUST reject old v0 client downgrade: %+v", cDowngrade)
		}
	})

	// (j) Migrated v2 2-model differential pricing ($1.10) encounters cap=0 dropped attribution
	// (ModelUsageIncomplete=true, len(ModelUsage)==0, 200k aggregate input) -> read-only freeze $1.10,
	// ShouldCommit=false, NeedAuthoritativeResync=false, zero Outbox writes; recovery stays strictly $1.10 (NOT $2.00)!
	t.Run("migrated_v2_cap0_dropped_attribution_freezes_and_recovers_at_exact_1_10", func(t *testing.T) {
		_, res, csStore, ledger, prof := newEnv(t, map[string]domainpricing.ModelPrice{
			"cheap":     {InputPer1M: 1.0},
			"expensive": {InputPer1M: 10.0},
		})
		cheapUse := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 100_000}}     // $0.10
		expensiveUse := hud.ModelTokenUsage{Normal: hud.TokenPricingVector{UncachedInput: 100_000}} // $1.00

		// Establish migrated v2 session at $1.10.
		stInit := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-cap0"}, Model: hud.ModelInfo{ID: "expensive"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"cheap": cheapUse, "expensive": expensiveUse},
			BranchProof:              &hud.PiBranchProof{LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
		}
		cInit := res.EvaluateReadOnly(stInit, prof, now)
		if _, err := res.CommitCandidateWithResult(cInit, now); err != nil {
			t.Fatal(err)
		}
		if cInit.SessionNano != 1_100_000_000 {
			t.Fatalf("init nano = %d, want 1100000000 ($1.10)", cInit.SessionNano)
		}

		// Oversized session_name forces cap=0 dropped model_usage while retaining 200k aggregate input!
		stCap0 := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-cap0"}, Model: hud.ModelInfo{ID: "expensive"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               nil,
			ModelUsageIncomplete:     true,
			Tokens:                   &hud.TokenStats{UncachedInput: 200_000, HasUncachedInput: true, Input: 200_000, Total: 200_000},
			BranchProof:              &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
		}
		cCap0 := res.EvaluateReadOnly(stCap0, prof, now)
		if cCap0.ShouldCommit || cCap0.NeedAuthoritativeResync || len(cCap0.PendingOutboxToApply) != 0 {
			t.Fatalf("cap=0 MUST freeze read-only with zero resync/outbox: commit=%v resync=%v outbox=%d", cCap0.ShouldCommit, cCap0.NeedAuthoritativeResync, len(cCap0.PendingOutboxToApply))
		}
		if !cCap0.HasSession || cCap0.SessionNano != 1_100_000_000 {
			t.Fatalf("cap=0 MUST display existing $1.10, got HasSession=%v nano=%d", cCap0.HasSession, cCap0.SessionNano)
		}

		// Full model_usage restored (zero new usage) -> session & ledger strictly stay $1.10 (NEVER $2.00)!
		stRecover := &hud.CanonicalState{
			HostID: "pi", Workspace: hud.WorkspaceInfo{SessionID: "pi-cap0"}, Model: hud.ModelInfo{ID: "expensive"},
			PiUsageAccountingVersion: 2,
			ModelUsage:               map[string]hud.ModelTokenUsage{"cheap": cheapUse, "expensive": expensiveUse},
			BranchProof:              &hud.PiBranchProof{BaseStateRevision: 1, BaseLeafEntryID: "leaf-1", LeafEntryID: "leaf-1", BranchDepth: 1, BranchPathHash: "hash-leaf-1", BranchScanComplete: true},
		}
		cRec := res.EvaluateReadOnly(stRecover, prof, now)
		if cRec.SessionNano != 1_100_000_000 {
			t.Fatalf("recovery after cap=0 inflated to %d, want 1100000000 ($1.10)", cRec.SessionNano)
		}
		diskAfter, _ := csStore.Load("pi", "pi-cap0")
		if diskAfter.AccumulatedNano != 1_100_000_000 {
			t.Fatalf("disk AccumulatedNano corrupted to %d", diskAfter.AccumulatedNano)
		}
		todayUSD, _, _ := ledger.Summarize(now)
		if todayUSD < 1.099 || todayUSD > 1.101 {
			t.Fatalf("ledger TodayUSD = %.4f, want 1.10", todayUSD)
		}
	})
}
