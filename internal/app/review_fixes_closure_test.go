package app_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/emitter/ansi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/agy"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/pi"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/i18n"
	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/jsonc"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubAppPolicyVerifier struct {
	hash  string
	valid bool
}

func (s *stubAppPolicyVerifier) VerifyCurrentFileHash(string) (string, bool) {
	return s.hash, s.valid
}

func saveTestCatalog(t *testing.T, store *pricingadapter.CatalogStore, now time.Time, models map[string]pricing.ModelPrice) {
	t.Helper()
	full := make(map[string]pricing.ModelPrice, len(models)+10)
	for i := 0; i < 10; i++ {
		full["seed-model-"+string(rune('a'+i))] = pricing.ModelPrice{InputPer1M: 1.0, OutputPer1M: 2.0}
	}
	for k, v := range models {
		full[k] = v
	}
	if err := store.Save(pricing.Catalog{
		SchemaVersion: 1,
		UpdatedAtUnix: now.Unix(),
		Models:        full,
	}); err != nil {
		t.Fatalf("saveTestCatalog failed: %v", err)
	}
}

func TestCostResolver_SixFieldBaselineCAS_AckOutboxAndLeafConflict(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	t.Run("cross_second_AckOutbox_must_not_trigger_false_Pi_CAS_conflict", func(t *testing.T) {
		cacheDir := t.TempDir()
		csStore := cache.NewCostStateStore(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		saveTestCatalog(t, catStore, now, map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: 3.0, OutputPer1M: 15.0},
		})
		res := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)

		// Seed initial rev=1 leaf="e1" with a pending outbox entry (simulate unacked outbox).
		st1 := &hud.CanonicalState{
			HostID: "pi",
			Workspace: hud.WorkspaceInfo{
				SessionID: "sess-ack-cas",
			},
			Model: hud.ModelInfo{ID: "claude-sonnet-4-5", Provider: "anthropic"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
			BranchProof: &hud.PiBranchProof{
				LeafEntryID:         "e1",
				BranchDepth:         1,
				BranchPathHash:      "h1",
				BranchScanComplete:  true,
				ReverseScanComplete: true,
			},
		}
		cand1 := res.EvaluateReadOnly(st1, prof, now)
		if cand1.NextCostState == nil || len(cand1.NextCostState.PendingLedgerCommits) == 0 {
			t.Fatalf("expected initial outbox commit, got %+v", cand1)
		}
		// Persist CostState with PendingLedgerCommits STILL pending (before AckOutbox).
		if err := csStore.Save(*cand1.NextCostState, now); err != nil {
			t.Fatal(err)
		}
		pendingID := cand1.NextCostState.PendingLedgerCommits[0].CommitID

		// Evaluate Turn 2 (e1 -> e2) against the disk state captured at T=now.
		st2 := &hud.CanonicalState{
			HostID:    "pi",
			Workspace: hud.WorkspaceInfo{SessionID: "sess-ack-cas"},
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5", Provider: "anthropic"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
			},
			BranchProof: &hud.PiBranchProof{
				LeafEntryID:         "e2",
				BranchDepth:         2,
				BranchPathHash:      "h2",
				BaseStateRevision:   1,
				BaseLeafEntryID:     "e1",
				RecentAncestorIDs:   []string{"e1", "e2"},
				BranchScanComplete:  true,
				ReverseScanComplete: true,
			},
		}
		cand2 := res.EvaluateReadOnly(st2, prof, now.Add(time.Second))

		// Before CommitCandidate runs, a background AckOutbox completes at T+2s (bumping UpdatedAtUnix only!).
		if err := csStore.AckOutbox("pi", "sess-ack-cas", []string{pendingID}, now.Add(2*time.Second)); err != nil {
			t.Fatal(err)
		}

		cRes, err := res.CommitCandidateWithResult(cand2, now.Add(2*time.Second))
		if err != nil {
			t.Fatalf("CommitCandidateWithResult error: %v", err)
		}
		if cRes.CommitConflict || !cRes.CostStatePersisted {
			t.Fatalf("cross-second AckOutbox must NOT cause false CAS conflict: got %+v", cRes)
		}
	})

	t.Run("same_second_LastLeafEntryID_only_change_must_trigger_CAS_conflict", func(t *testing.T) {
		cacheDir := t.TempDir()
		csStore := cache.NewCostStateStore(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		saveTestCatalog(t, catStore, now, map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: 3.0, OutputPer1M: 15.0},
		})
		res := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)

		seed := port.CostState{
			SchemaVersion:              1,
			SanitizationVersion:        1,
			CausalProtocolVersion:      1,
			HostID:                     "pi",
			SessionID:                  "sess-leaf-cas",
			SourceGen:                  1,
			StateRevision:              1,
			LastLeafEntryID:            "e1",
			LastBranchDepth:            1,
			LastBranchPathHash:         "h1",
			HasAuthoritativeModelUsage: true,
			HasLockedBaselineNano:      true,
			LockedUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
			LockedBaselineNano: 3_000_000_000,
			AccumulatedNano:    3_000_000_000,
			LastPricingSource:  "catalog",
			LastTrustTier:      2,
			LastOutboxCommitID: "c1",
		}
		if err := csStore.Save(seed, now); err != nil {
			t.Fatal(err)
		}

		// Evaluate candidate at T=now expecting LastLeafEntryID == "e1".
		st2 := &hud.CanonicalState{
			HostID:    "pi",
			Workspace: hud.WorkspaceInfo{SessionID: "sess-leaf-cas"},
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5", Provider: "anthropic"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
			},
			BranchProof: &hud.PiBranchProof{
				LeafEntryID:         "e2",
				BranchDepth:         2,
				BranchPathHash:      "h2",
				BaseStateRevision:   1,
				BaseLeafEntryID:     "e1",
				RecentAncestorIDs:   []string{"e1", "e2"},
				BranchScanComplete:  true,
				ReverseScanComplete: true,
			},
		}
		cand2 := res.EvaluateReadOnly(st2, prof, now)

		// Concurrent writer in the SAME second changes ONLY LastLeafEntryID ("e1" -> "e1-other").
		mutated := seed
		mutated.LastLeafEntryID = "e1-other"
		if err := csStore.Save(mutated, now); err != nil {
			t.Fatal(err)
		}

		cRes, err := res.CommitCandidateWithResult(cand2, now)
		if err != nil {
			t.Fatalf("CommitCandidateWithResult error: %v", err)
		}
		if !cRes.CommitConflict || cRes.CostStatePersisted {
			t.Fatalf("same-second LastLeafEntryID change MUST trigger CAS conflict, got %+v", cRes)
		}
		if cRes.SessionLeafEntryID != "e1-other" {
			t.Fatalf("conflict result must expose disk leaf e1-other, got %q", cRes.SessionLeafEntryID)
		}
	})
}

func TestRenderService_PiAuthoritativeAnchorOnDeferSkipEmptyConflictAndFailure(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.jsonc")
	if err := os.WriteFile(cfgPath, []byte(`{"cost":{"enabled":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(tmp, "cache")
	csStore := cache.NewCostStateStore(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	catStore := pricingadapter.NewCatalogStore(cacheDir)
	saveTestCatalog(t, catStore, now, map[string]pricing.ModelPrice{
		"claude-sonnet-4-5": {InputPer1M: 3.0, OutputPer1M: 15.0},
	})
	resolver := app.NewCostResolver(catStore, csStore, ledger)
	cfgStore := jsonc.NewStore(cfgPath)
	tr, _ := i18n.NewEmbedTranslator("")

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"pi": pi.NewNormalizer()},
		cfgStore,
		nil,
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNowFn(func() time.Time { return now })
	svc.SetCostResolver(resolver)

	mkPiStdin := func(sessionID, leaf string, depth int, baseRev uint64, baseLeaf string, ancestors []string, inTok int64) []byte {
		payload := map[string]any{
			"session_id": sessionID,
			"cwd":        tmp,
			"model":      map[string]any{"id": "claude-sonnet-4-5", "provider": "anthropic", "display_name": "Sonnet 4.5"},
			"model_usage": map[string]any{
				"claude-sonnet-4-5": map[string]any{
					"normal": map[string]any{"uncachedInput": inTok},
				},
			},
			"branch_proof": map[string]any{
				"leafEntryId":         leaf,
				"branchDepth":         depth,
				"branchPathHash":      "hash-" + leaf,
				"baseStateRevision":   baseRev,
				"baseLeafEntryId":     baseLeaf,
				"recentAncestorIds":   ancestors,
				"branchScanComplete":  true,
				"reverseScanComplete": true,
			},
		}
		b, _ := json.Marshal(payload)
		return b
	}

	// 1. Seed persisted Turn 1 (rev=1, gen=1, leaf="e1").
	res1, err := svc.RenderWithMeta(context.Background(), port.RenderRequest{
		HostID:     "pi",
		RawStdin:   mkPiStdin("sess-anchor", "e1", 1, 0, "", []string{"e1"}, 1_000_000),
		CWD:        tmp,
		ConfigPath: cfgPath,
	})
	if err != nil {
		t.Fatalf("seed render failed: %v", err)
	}
	if res1.SessionStateRevision != 1 || res1.SessionLeafEntryID != "e1" {
		t.Fatalf("seed anchor = (rev=%d, leaf=%q), want (1, e1)", res1.SessionStateRevision, res1.SessionLeafEntryID)
	}

	req2 := port.RenderRequest{
		HostID:     "pi",
		RawStdin:   mkPiStdin("sess-anchor", "e2", 2, 1, "e1", []string{"e1", "e2"}, 2_000_000),
		CWD:        tmp,
		ConfigPath: cfgPath,
	}

	// 2. PrepareRender (deferCommit=true) BEFORE Commit: MUST publish disk anchor (1, 1, "e1"), NOT (1, 1, "e2")!
	prep, err := svc.PrepareRender(context.Background(), req2)
	if err != nil {
		t.Fatalf("PrepareRender failed: %v", err)
	}
	if prep.SessionStateRevision != 1 || prep.SessionSourceGen != 1 || prep.SessionLeafEntryID != "e1" {
		t.Fatalf("PrepareRender published unpersisted/mixed anchor: rev=%d gen=%d leaf=%q, want (1, 1, e1)",
			prep.SessionStateRevision, prep.SessionSourceGen, prep.SessionLeafEntryID)
	}

	// 3. ReadOnly (skipWrites=true): MUST publish disk anchor (1, 1, "e1"), NOT unpersisted (2, 1, "e2")!
	roReq := req2
	roReq.ReadOnly = true
	roRes, err := svc.RenderWithMeta(context.Background(), roReq)
	if err != nil {
		t.Fatalf("ReadOnly render failed: %v", err)
	}
	if roRes.SessionStateRevision != 1 || roRes.SessionSourceGen != 1 || roRes.SessionLeafEntryID != "e1" {
		t.Fatalf("ReadOnly render published unpersisted anchor: rev=%d gen=%d leaf=%q, want (1, 1, e1)",
			roRes.SessionStateRevision, roRes.SessionSourceGen, roRes.SessionLeafEntryID)
	}

	// 4. Non-conflict persistence failure (stale policy verifier mismatch) with HasDisk=true:
	//    MUST retain baseline anchor (1, 1, "e1"), NOT wipe pubLeafID to ""!
	staleVer := &stubAppPolicyVerifier{hash: "DIFFERENT-HASH", valid: true}
	resolver.SetPolicyVerifier(staleVer)
	failRes, err := svc.RenderWithMeta(context.Background(), req2)
	if err != nil {
		t.Fatalf("stale-policy render failed: %v", err)
	}
	if failRes.SessionStateRevision != 1 || failRes.SessionSourceGen != 1 || failRes.SessionLeafEntryID != "e1" {
		t.Fatalf("non-conflict persistence failure must publish baseline anchor (1,1,e1), got (%d,%d,%q)",
			failRes.SessionStateRevision, failRes.SessionSourceGen, failRes.SessionLeafEntryID)
	}
	resolver.SetPolicyVerifier(nil)

	// 5. Pi CAS conflict with EMPTY latest (file deleted concurrently between EvaluateReadOnly and SaveIfBaselineMatches):
	//    MUST publish (0, 0, "") + CommitConflict=true, NEVER unpersisted (2, 1, "e2")!
	prof, _ := config.PresetProfile("full")
	prof.Cost.Enabled = boolPtrT02(true)
	stConflict := &hud.CanonicalState{
		HostID:    "pi",
		Workspace: hud.WorkspaceInfo{SessionID: "sess-anchor"},
		Model:     hud.ModelInfo{ID: "claude-sonnet-4-5", Provider: "anthropic"},
		ModelUsage: map[string]hud.ModelTokenUsage{
			"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
		},
		BranchProof: &hud.PiBranchProof{
			LeafEntryID:         "e2",
			BranchDepth:         2,
			BranchPathHash:      "hash-e2",
			BaseStateRevision:   1,
			BaseLeafEntryID:     "e1",
			RecentAncestorIDs:   []string{"e1", "e2"},
			BranchScanComplete:  true,
			ReverseScanComplete: true,
		},
	}
	candConflict := resolver.EvaluateReadOnly(stConflict, prof, now)
	// Delete all files in cost-state subdir so SaveIfBaselineMatches returns (saved=false, conflict=true, latest={}).
	entries, _ := os.ReadDir(filepath.Join(cacheDir, "cost-state"))
	for _, e := range entries {
		_ = os.Remove(filepath.Join(cacheDir, "cost-state", e.Name()))
	}
	cRes, err := resolver.CommitCandidateWithResult(candConflict, now)
	if err != nil {
		t.Fatalf("CommitCandidateWithResult error: %v", err)
	}
	if !cRes.CommitConflict || cRes.CostStatePersisted {
		t.Fatalf("expected conflict after concurrent delete, got %+v", cRes)
	}
	if cRes.SessionStateRevision != 0 || cRes.SessionSourceGen != 0 || cRes.SessionLeafEntryID != "" {
		t.Fatalf("Pi conflict with empty latest leaked unpersisted candidate anchor: rev=%d gen=%d leaf=%q, want (0,0,'')",
			cRes.SessionStateRevision, cRes.SessionSourceGen, cRes.SessionLeafEntryID)
	}
}

func TestCostResolver_ZeroPriceTurn2CheckpointAndLegacyBrokenChain(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	t.Run("zero_price_turn2_locks_usage_preventing_retroactive_billing_on_price_bump", func(t *testing.T) {
		cacheDir := t.TempDir()
		csStore := cache.NewCostStateStore(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		saveTestCatalog(t, catStore, now, map[string]pricing.ModelPrice{
			"free-model": {InputPer1M: 0.0, OutputPer1M: 0.0},
		})
		res := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)

		// Turn 1: 1M input tokens at $0/1M.
		st1 := &hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{SessionID: "sess-free"},
			Model:     hud.ModelInfo{ID: "free-model"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"free-model": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		c1 := res.EvaluateReadOnly(st1, prof, now)
		if _, err := res.CommitCandidateWithResult(c1, now); err != nil {
			t.Fatal(err)
		}

		// Turn 2: 2M input tokens STILL at $0/1M -> SessionNano stays 0, MUST still checkpoint LockedUsage=2M!
		st2 := &hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{SessionID: "sess-free"},
			Model:     hud.ModelInfo{ID: "free-model"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"free-model": {Normal: hud.TokenPricingVector{UncachedInput: 2_000_000}},
			},
		}
		c2 := res.EvaluateReadOnly(st2, prof, now.Add(time.Second))
		if !c2.ShouldCommit {
			t.Fatalf("Turn 2 growth of $0 model LockedUsage MUST mark ShouldCommit=true, got %+v", c2)
		}
		if _, err := res.CommitCandidateWithResult(c2, now.Add(time.Second)); err != nil {
			t.Fatal(err)
		}

		// Catalog refreshes free-model from $0/1M -> $10/1M.
		saveTestCatalog(t, catStore, now.Add(2*time.Second), map[string]pricing.ModelPrice{
			"free-model": {InputPer1M: 10.0, OutputPer1M: 0.0},
		})

		// Turn 3: same 2M tokens -> incremental lock-in MUST NOT retroactively bill Turn 2's 1M tokens ($10)!
		c3 := res.EvaluateReadOnly(st2, prof, now.Add(3*time.Second))
		if c3.SessionNano != 0 {
			t.Fatalf("Turn 2 $0 tokens were retroactively billed after catalog refresh: SessionNano=%d, want 0", c3.SessionNano)
		}
	})

	t.Run("legacy_v0_without_watermark_reanchors_broken_internal_outbox_chain", func(t *testing.T) {
		cacheDir := t.TempDir()
		csStore := cache.NewCostStateStore(cacheDir)
		ledger := cache.NewCostLedger(cacheDir)
		catStore := pricingadapter.NewCatalogStore(cacheDir)
		saveTestCatalog(t, catStore, now, map[string]pricing.ModelPrice{
			"claude-sonnet-4-5": {InputPer1M: 3.0},
		})
		res := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)

		// Pre-upgrade v0 CostState (CausalProtocolVersion=0) with NO ledger watermark,
		// valid head PrevCommitID=="" but BROKEN internal link on entry #2!
		legacy := port.CostState{
			SchemaVersion:         1,
			CausalProtocolVersion: 0,
			HostID:                "claude",
			SessionID:             "sess-broken-v0",
			SourceGen:             1,
			AccumulatedNano:       1_000_000_000,
			LastOutboxCommitID:    "c2",
			PendingLedgerCommits: []port.LedgerOutboxEntry{
				{CommitID: "c1", PrevCommitID: "", SessionID: "claude:sess-broken-v0", UTCDay: "2026-12-20", TotalNano: 500_000_000},
				{CommitID: "c2", PrevCommitID: "bogus-prev", SessionID: "claude:sess-broken-v0", UTCDay: "2026-12-20", TotalNano: 1_000_000_000},
			},
		}
		if err := csStore.Save(legacy, now); err != nil {
			t.Fatal(err)
		}

		st := &hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{SessionID: "sess-broken-v0"},
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
		}
		cand := res.EvaluateReadOnly(st, prof, now.Add(time.Second))
		if cand.NextCostState == nil {
			t.Fatal("expected NextCostState")
		}
		for _, e := range cand.NextCostState.PendingLedgerCommits {
			if e.PrevCommitID == "bogus-prev" {
				t.Fatalf("legacy v0 !hasWM migration preserved broken internal chain: %+v", cand.NextCostState.PendingLedgerCommits)
			}
		}
		if _, err := res.CommitCandidateWithResult(cand, now.Add(time.Second)); err != nil {
			t.Fatalf("commit after reanchor failed: %v", err)
		}
		after, ok := csStore.Load("claude", "sess-broken-v0")
		if !ok || len(after.PendingLedgerCommits) != 0 {
			t.Fatalf("expected broken v0 queue reanchored and fully drained/acked, got ok=%v pending=%+v", ok, after.PendingLedgerCommits)
		}
	})
}

func TestRenderService_RenderFallbackSanitizesModelAndRouteTag(t *testing.T) {
	tr, _ := i18n.NewEmbedTranslator("")
	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		nil,
		nil,
		nil,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)

	rawStdin := []byte(`{
		"session_id": "sess-fb",
		"model": {
			"id": "redacted-model-000000000000",
			"display_name": "alice:SecretPass99@10.0.0.8",
			"route_tag": "https://bob:TopSecret88@proxy.local/v1"
		},
		"context_window": {"used_tokens": 10000, "context_window_size": 100000}
	}`)
	out, err := svc.RenderFallback(port.RenderRequest{
		HostID:        "agy",
		RawStdin:      rawStdin,
		WidthOverride: 120,
	})
	if err != nil {
		t.Fatalf("RenderFallback failed: %v", err)
	}
	plain := string(out)
	for _, secret := range []string{"SecretPass99", "TopSecret88", "alice", "bob", "10.0.0.8"} {
		if strings.Contains(plain, secret) {
			t.Fatalf("RenderFallback leaked sensitive token %q in output:\n%s", secret, plain)
		}
	}
}

func TestRenderService_BoundedConfigReloadRecomputesNetPolicy(t *testing.T) {
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	tmp := t.TempDir()
	cfgPath := filepath.Join(tmp, "config.jsonc")
	// Initial config: online + pricing autoRefresh enabled.
	if err := os.WriteFile(cfgPath, []byte(`{"behavior":{"offline":false},"pricing":{"autoRefresh":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cacheDir := filepath.Join(tmp, "cache")
	catStore := pricingadapter.NewCatalogStore(cacheDir) // empty -> IsStale == true
	csStore := cache.NewCostStateStore(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	resolver := app.NewCostResolver(catStore, csStore, ledger)
	cfgStore := jsonc.NewStore(cfgPath)
	tr, _ := i18n.NewEmbedTranslator("")
	syncSpy := &spySyncTriggerT02{}

	svc := app.NewRenderService(
		map[string]port.HostNormalizer{"agy": agy.NewNormalizer()},
		cfgStore,
		nil,
		ledger,
		nil,
		layout.NewBuilder(tr),
		ansi.NewEmitter(),
		tr,
	)
	svc.SetNowFn(func() time.Time { return now })
	svc.SetCostResolver(resolver)
	svc.SetSyncTrigger(syncSpy)

	// Flip config to offline=true during collection so Step 5.5 bounded reload fires!
	svc.SetTestAfterCollectHook(func() {
		_ = os.WriteFile(cfgPath, []byte(`{"behavior":{"offline":true},"pricing":{"autoRefresh":true}}`), 0o600)
	})

	_, err := svc.Render(context.Background(), port.RenderRequest{
		HostID:              "agy",
		RawStdin:            []byte(`{"session_id":"sess-offline","model":{"id":"gemini-3-pro"}}`),
		CWD:                 tmp,
		ConfigPath:          cfgPath,
		IsCLIExplicitConfig: true,
	})
	if err != nil {
		t.Fatalf("Render failed: %v", err)
	}
	if got := syncSpy.countTarget("pricing"); got != 0 {
		t.Fatalf("bounded config reload flipped offline=true, expected 0 background pricing sync triggers, got %d", got)
	}
}
