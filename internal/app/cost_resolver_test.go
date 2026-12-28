package app_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/config"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/pricing"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubCatalogStore struct {
	cat pricing.Catalog
	ok  bool
}

func (s *stubCatalogStore) Load() (pricing.Catalog, bool)   { return s.cat, s.ok }
func (s *stubCatalogStore) Save(cat pricing.Catalog) error  { s.cat = cat; s.ok = true; return nil }
func (s *stubCatalogStore) IsStale(_ time.Time, _ int) bool { return false }

func i64Ptr(v int64) *int64 { return &v }

func TestCostResolverAntiRetroactiveDecoupledWindowAndPiAncestryRules(t *testing.T) {
	t.Run("anti-retroactive 10-dim lock-in after catalog price change", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		catStore := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"claude-sonnet-4-5": {
						InputPer1M:  2.0,
						OutputPer1M: 10.0,
					},
				},
			},
		}

		resolver := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"
		now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

		// Request 1: 1M input ($2.00) + 100k output ($1.00) = $3.00 locked at old catalog rate!
		st1 := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "sess-lock"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {
					Normal: hud.TokenPricingVector{UncachedInput: 1_000_000, Output: 100_000},
				},
			},
		}
		cand1 := resolver.EvaluateReadOnly(st1, prof, now)
		if !cand1.HasSession || math.Abs(cand1.SessionUSD-3.0) > 1e-6 {
			t.Fatalf("req1 SessionUSD = %v (has=%v), want 3.0", cand1.SessionUSD, cand1.HasSession)
		}
		if _, _, err := resolver.CommitCandidate(cand1, now); err != nil {
			t.Fatalf("commit req1: %v", err)
		}

		// 24h catalog refreshes with DOUBLED prices ($4/1M input, $20/1M output)!
		catStore.cat.Models["claude-sonnet-4-5"] = pricing.ModelPrice{
			InputPer1M:  4.0,
			OutputPer1M: 20.0,
		}

		// Request 2 (normal incremental, same SourceGen=1): +500k input ($2.00 at new rate) + +50k output ($1.00 at new rate) = +$3.00!
		// Total MUST be locked $3.00 + delta $3.00 = $6.00 (NOT retroactively $9.00!).
		st2 := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "sess-lock"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {
					Normal: hud.TokenPricingVector{UncachedInput: 1_500_000, Output: 150_000},
				},
			},
		}
		cand2 := resolver.EvaluateReadOnly(st2, prof, now.Add(time.Minute))
		if math.Abs(cand2.SessionUSD-6.0) > 1e-6 {
			t.Fatalf("req2 SessionUSD = %v, want 6.0 (historical $3.00 must stay locked, NOT retroactively repriced to $9.00!)", cand2.SessionUSD)
		}
	})

	t.Run("decoupled contextWindow override preserves channelMultiplier and recalculates derived UsedPct", func(t *testing.T) {
		dir := t.TempDir()
		catStore := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"gpt-5.4": {
						InputPer1M:    2.0,
						OutputPer1M:   10.0,
						ContextWindow: 1_000_000,
					},
				},
			},
		}
		resolver := app.NewCostResolver(catStore, cache.NewCostStateStore(dir), cache.NewCostLedger(dir))
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Pricing.Overrides = map[string]config.PricingOverrideSpec{
			"gpt-5.4": {ContextWindow: i64Ptr(400_000)}, // ONLY contextWindow, zero price fields!
		}
		prof.Pricing.ChannelMultipliers = map[string]float64{
			"relay": 0.5,
		}
		now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)

		st := &hud.CanonicalState{
			HostID:      "codex",
			GatewayHost: "relay",
			Model:       hud.ModelInfo{ID: "gpt-5.4", Provider: "openai"},
			Workspace:   hud.WorkspaceInfo{SessionID: "sess-win"},
			Context: hud.MetricRatio{
				Used:        100_000,
				Limit:       1_000_000,
				HasLimit:    true,
				UsedPct:     10.0,
				HasPct:      true,
				LimitSource: "host",
				PctSource:   "derived", // NOT "host" -> MUST recalculate against 400k -> 25.0%!
			},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"gpt-5.4": {
					Normal: hud.TokenPricingVector{UncachedInput: 1_000_000, Output: 100_000}, // base $3.00 * 0.5 = $1.50
				},
			},
		}

		res := app.EvaluateTelemetryReadOnly(st, prof, app.TelemetryReadOnlyDeps{CostResolver: resolver}, now)
		if st.Context.Limit != 400_000 || st.Context.LimitSource != "override" {
			t.Fatalf("Context.Limit = %d (src=%q), want 400000 (override)", st.Context.Limit, st.Context.LimitSource)
		}
		if math.Abs(st.Context.UsedPct-25.0) > 1e-6 {
			t.Fatalf("Context.UsedPct = %v, want 25.0 (recalculated against 400k)", st.Context.UsedPct)
		}
		if st.Cost == nil || math.Abs(st.Cost.SessionUSD-1.50) > 1e-6 {
			t.Fatalf("Cost = %+v, want SessionUSD=1.50 (channel multiplier 0.5 MUST still apply when override only sets contextWindow!)", st.Cost)
		}
		if res.CostCandidate.Source != "channel_multiplier" || res.CostCandidate.TrustTier != 4 {
			t.Fatalf("CostCandidate = (src=%q tier=%d), want (channel_multiplier, 4)", res.CostCandidate.Source, res.CostCandidate.TrustTier)
		}
	})

	t.Run("Pi ancestry rules: 64/65/80/1000 advance keeps SourceGen; Rule 3 strictly precedes Rule 4; true fork bumps SourceGen", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		catStore := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"claude-sonnet-4-5": {InputPer1M: 1.0, OutputPer1M: 10.0},
				},
			},
		}
		resolver := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"
		now := time.Date(2026, 12, 14, 11, 0, 0, 0, time.UTC)

		// Initial commit at depth 2 (leaf-2, hash-2): $1.00
		st0 := &hud.CanonicalState{
			HostID:    "pi",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "pi-anc"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_000_000}},
			},
			BranchProof: &hud.PiBranchProof{
				LeafEntryID:        "leaf-2",
				BranchDepth:        2,
				BranchPathHash:     "hash-2",
				BranchScanComplete: true,
			},
		}
		c0 := resolver.EvaluateReadOnly(st0, prof, now)
		if _, _, err := resolver.CommitCandidate(c0, now); err != nil {
			t.Fatal(err)
		}
		if c0.SessionStateRevision != 1 || c0.SessionSourceGen != 1 {
			t.Fatalf("initial Pi rev/gen = (%d, %d), want (1, 1)", c0.SessionStateRevision, c0.SessionSourceGen)
		}

		// Advance through depths 64, 65, 80, 1000 on same branch -> StateRevision increments, SourceGen STAYS 1!
		prevRev := uint64(1)
		prevLeaf := "leaf-2"
		prevDepth := 2
		prevHash := "hash-2"
		for i, depth := range []int{64, 65, 80, 1000} {
			leaf := "leaf-" + string(rune('a'+i))
			hash := "hash-" + string(rune('a'+i))
			stAdv := &hud.CanonicalState{
				HostID:    "pi",
				Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
				Workspace: hud.WorkspaceInfo{SessionID: "pi-anc"},
				ModelUsage: map[string]hud.ModelTokenUsage{
					"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: int64(1_000_000 + (i+1)*500_000)}},
				},
				BranchProof: &hud.PiBranchProof{
					BaseStateRevision:    prevRev,
					BaseLeafEntryID:      prevLeaf,
					LeafEntryID:          leaf,
					BranchDepth:          depth,
					BranchPathHash:       hash,
					BaseLeafFoundAtDepth: prevDepth,
					BaseLeafPrefixHash:   prevHash,
					BranchScanComplete:   true,
				},
			}
			cAdv := resolver.EvaluateReadOnly(stAdv, prof, now.Add(time.Duration(i+1)*time.Second))
			if cAdv.RejectedByAncestry || cAdv.SessionSourceGen != 1 || cAdv.SessionStateRevision != prevRev+1 {
				t.Fatalf("depth=%d advance failed: rejected=%v gen=%d rev=%d (want gen=1 rev=%d)",
					depth, cAdv.RejectedByAncestry, cAdv.SessionSourceGen, cAdv.SessionStateRevision, prevRev+1)
			}
			if _, _, err := resolver.CommitCandidate(cAdv, now.Add(time.Duration(i+1)*time.Second)); err != nil {
				t.Fatal(err)
			}
			prevRev = cAdv.SessionStateRevision
			prevLeaf = leaf
			prevDepth = depth
			prevHash = hash
		}

		// Rule 3 checks (ALL MUST BE REJECTED):
		// 3a. Rollback to old ancestor (targetIsBaseAncestor == true)
		stRollback := &hud.CanonicalState{
			HostID:    "pi",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "pi-anc"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
			},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision:    prevRev,
				BaseLeafEntryID:      prevLeaf,
				LeafEntryID:          "leaf-2",
				BranchDepth:          2,
				BranchPathHash:       "hash-2",
				BaseLeafFoundAtDepth: -1,
				BranchScanComplete:   true,
				TargetIsBaseAncestor: true,
				ReverseScanComplete:  true,
			},
		}
		if c := resolver.EvaluateReadOnly(stRollback, prof, now.Add(10*time.Second)); !c.RejectedByAncestry {
			t.Fatalf("Rule 3a failed: rollback to old ancestor was not rejected!")
		}

		// 3b. Incomplete reverse proof (reverseScanComplete == false)
		stIncompleteRev := *stRollback
		bpInc := *stRollback.BranchProof
		bpInc.TargetIsBaseAncestor = false
		bpInc.ReverseScanComplete = false
		stIncompleteRev.BranchProof = &bpInc
		if c := resolver.EvaluateReadOnly(&stIncompleteRev, prof, now.Add(11*time.Second)); !c.RejectedByAncestry {
			t.Fatalf("Rule 3b failed: incomplete reverse scan was not rejected!")
		}

		// 3c. Stale baseStateRevision < disk.StateRevision
		stStaleRev := *stRollback
		bpStale := *stRollback.BranchProof
		bpStale.BaseStateRevision = prevRev - 1
		bpStale.TargetIsBaseAncestor = false
		bpStale.ReverseScanComplete = true
		stStaleRev.BranchProof = &bpStale
		if c := resolver.EvaluateReadOnly(&stStaleRev, prof, now.Add(12*time.Second)); !c.RejectedByAncestry {
			t.Fatalf("Rule 3c failed: stale baseStateRevision was not rejected!")
		}

		// Rule 4: Authorized true fork -> bumps SourceGen to 2 and recalculates lower cost ($0.50)!
		stFork := &hud.CanonicalState{
			HostID:    "pi",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "pi-anc"},
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 500_000}},
			},
			BranchProof: &hud.PiBranchProof{
				BaseStateRevision:    prevRev,
				BaseLeafEntryID:      prevLeaf,
				LeafEntryID:          "fork-c",
				BranchDepth:          2,
				BranchPathHash:       "hash-fork-c",
				BaseLeafFoundAtDepth: -1,
				BranchScanComplete:   true,
				TargetIsBaseAncestor: false,
				ReverseScanComplete:  true,
			},
		}
		cFork := resolver.EvaluateReadOnly(stFork, prof, now.Add(15*time.Second))
		if cFork.RejectedByAncestry || cFork.SessionSourceGen != 2 || cFork.SessionStateRevision != prevRev+1 {
			t.Fatalf("Rule 4 true fork failed: rejected=%v gen=%d rev=%d", cFork.RejectedByAncestry, cFork.SessionSourceGen, cFork.SessionStateRevision)
		}
		if math.Abs(cFork.SessionUSD-0.50) > 1e-6 {
			t.Fatalf("Rule 4 fork SessionUSD = %v, want 0.50", cFork.SessionUSD)
		}
		todayUSD, _, err := resolver.CommitCandidate(cFork, now.Add(15*time.Second))
		if err != nil {
			t.Fatalf("commit true fork: %v", err)
		}
		if math.Abs(todayUSD-0.50) > 1e-6 {
			t.Fatalf("ledger after true fork adjustment: todayUSD = %v, want 0.50", todayUSD)
		}
	})

	t.Run("causal FIFO Outbox replays [c1, c2] idempotently skipping c1 and recording D1=1.25 D2=0.25", func(t *testing.T) {
		dir := t.TempDir()
		csStore := cache.NewCostStateStore(dir)
		ledger := cache.NewCostLedger(dir)
		catStore := &stubCatalogStore{
			ok: true,
			cat: pricing.Catalog{
				SchemaVersion: 1,
				Source:        "catalog",
				Models: map[string]pricing.ModelPrice{
					"claude-sonnet-4-5": {InputPer1M: 1.0},
				},
			},
		}
		resolver := app.NewCostResolver(catStore, csStore, ledger)
		prof, _ := config.PresetProfile("full")
		prof.Cost.Enabled = boolPtrT02(true)
		prof.Cost.Source = "catalog"

		day1 := time.Date(2026, 12, 13, 23, 55, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 14, 0, 5, 0, 0, time.UTC)

		// Apply c1 ($1.25) to ledger, and simulate crash BEFORE AckOutbox cleared c1 from CostState!
		c1Entry := port.LedgerOutboxEntry{
			CommitID:      "c1",
			PrevCommitID:  "",
			SessionID:     "claude:sess-outbox",
			UTCDay:        "2026-12-13",
			TotalNano:     1_250_000_000,
			TrustTier:     3,
			SourceGen:     1,
			CreatedAtUnix: day1.Unix(),
		}
		if err := csStore.Save(port.CostState{
			SchemaVersion:        1,
			HostID:               "claude",
			SessionID:            "sess-outbox",
			SourceGen:            1,
			LockedUsage:          map[string]hud.ModelTokenUsage{"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_250_000}}},
			AccumulatedNano:      1_250_000_000,
			LastOutboxCommitID:   "c1",
			PendingLedgerCommits: []port.LedgerOutboxEntry{c1Entry},
		}, day1); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := ledger.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:  "c1",
			SessionID: "claude:sess-outbox",
			UTCDay:    "2026-12-13",
			TotalNano: 1_250_000_000,
			TrustTier: 3,
			SourceGen: 1,
		}}, day1); err != nil {
			t.Fatal(err)
		}

		// On Day 2, usage increases to 1.50M ($1.50 total) -> Outbox has [c1, c2]!
		st2 := &hud.CanonicalState{
			HostID:    "claude",
			Model:     hud.ModelInfo{ID: "claude-sonnet-4-5"},
			Workspace: hud.WorkspaceInfo{SessionID: "sess-outbox"},
			SourceGen: 1,
			ModelUsage: map[string]hud.ModelTokenUsage{
				"claude-sonnet-4-5": {Normal: hud.TokenPricingVector{UncachedInput: 1_500_000}},
			},
		}
		cand2 := resolver.EvaluateReadOnly(st2, prof, day2)
		if len(cand2.PendingOutboxToApply) != 2 || cand2.PendingOutboxToApply[0].CommitID != "c1" || cand2.PendingOutboxToApply[1].PrevCommitID != "c1" {
			t.Fatalf("expected causal outbox [c1, c2(prev=c1)], got %+v", cand2.PendingOutboxToApply)
		}
		todayUSD, weekUSD, err := resolver.CommitCandidate(cand2, day2)
		if err != nil {
			t.Fatalf("commit [c1, c2]: %v", err)
		}
		if math.Abs(todayUSD-0.25) > 1e-6 || math.Abs(weekUSD-1.50) > 1e-6 {
			t.Fatalf("after [c1, c2] replay: todayUSD=%v weekUSD=%v, want (0.25, 1.50)", todayUSD, weekUSD)
		}
		// Verify both c1 and c2 were acked & cleared from CostState.
		loaded, ok := csStore.Load("claude", "sess-outbox")
		if !ok || len(loaded.PendingLedgerCommits) != 0 {
			t.Fatalf("expected empty PendingLedgerCommits after ack, got ok=%v pending=%+v", ok, loaded.PendingLedgerCommits)
		}
	})
}

type failingCostStateStore struct {
	port.CostStateStore
	saveErr error
	onSave  func()
}

func (f *failingCostStateStore) Save(state port.CostState, now time.Time) error {
	if f.onSave != nil {
		f.onSave()
	}
	if f.saveErr != nil {
		return f.saveErr
	}
	return f.CostStateStore.Save(state, now)
}

func TestCostResolverCompoundCommitHoldsCacheLeaseAndRecordsInlineSaveAckErrors(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	// 1. Exclusive L2 lock skips entire compound commit without writing disk.
	dir := t.TempDir()
	csStore := cache.NewCostStateStore(dir)
	ledger := cache.NewCostLedger(dir)
	tracker := app.NewPersistenceErrorTracker(16)
	resolver := app.NewCostResolver(&stubCatalogStore{}, csStore, ledger)
	resolver.SetCacheLeaseAcquirer(paths.NewCacheLeaseAcquirer(dir))
	resolver.SetPersistenceErrorRecorder(tracker)

	unlockEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(dir))
	if err != nil || !acq {
		t.Fatalf("acquire exclusive L2: acq=%v err=%v", acq, err)
	}
	cand := app.CostEvalCandidate{
		HostID:       "claude",
		SessionID:    "sess-locked",
		ShouldCommit: true,
		NextCostState: &port.CostState{
			HostID:    "claude",
			SessionID: "sess-locked",
			SourceGen: 1,
		},
		PendingOutboxToApply: []port.LedgerOutboxCommit{{
			CommitID:  "c1",
			SessionID: "claude:sess-locked",
			UTCDay:    "2026-12-15",
			TotalNano: 100_000_000,
			TrustTier: 1,
			SourceGen: 1,
		}},
	}
	if _, _, err := resolver.CommitCandidate(cand, now); err != nil {
		t.Fatalf("locked CommitCandidate should degrade cleanly, got %v", err)
	}
	if _, ok := csStore.Load("claude", "sess-locked"); ok {
		t.Fatalf("CostState was written while L2 exclusive lock was held")
	}
	unlockEx()

	// 2. Compound commit holds a SINGLE outer L2 shared lease across Save (exclusive L2 blocked during Save).
	probeBlocked := false
	wrapCS := &failingCostStateStore{
		CostStateStore: csStore,
		onSave: func() {
			u, got, _ := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(dir))
			if got {
				u()
			}
			probeBlocked = !got
		},
	}
	resolver2 := app.NewCostResolver(&stubCatalogStore{}, wrapCS, ledger)
	resolver2.SetCacheLeaseAcquirer(paths.NewCacheLeaseAcquirer(dir))
	resolver2.SetPersistenceErrorRecorder(tracker)
	if _, _, err := resolver2.CommitCandidate(cand, now); err != nil {
		t.Fatalf("CommitCandidate failed: %v", err)
	}
	if !probeBlocked {
		t.Fatalf("CommitCandidate did not hold outer L2 shared lease during Save")
	}

	// 3. Save error is returned and recorded in PersistenceErrorRecorder.
	wrapCS.saveErr = errors.New("disk write error")
	if _, _, err := resolver2.CommitCandidate(cand, now); err == nil {
		t.Fatalf("expected Save error propagated")
	}
	if !tracker.HasErrors() || !strings.Contains(strings.Join(tracker.SnapshotErrors(), ";"), "disk write error") {
		t.Fatalf("expected Save error recorded, got %v", tracker.SnapshotErrors())
	}

	// 4. AckOutbox on corrupt JSON and non-ENOENT directory returns error (never swallows) and records it.
	sum := sha256.Sum256([]byte("sess-locked"))
	csPath := filepath.Join(dir, "cost-state", "claude-"+hex.EncodeToString(sum[:])[:12]+".json")
	if err := os.WriteFile(csPath, []byte("{corrupt-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := csStore.AckOutbox("claude", "sess-locked", []string{"c1"}, now); err == nil {
		t.Fatalf("AckOutbox must return error on corrupt JSON")
	}
	_ = os.Remove(csPath)
	if err := os.Mkdir(csPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := csStore.AckOutbox("claude", "sess-locked", []string{"c1"}, now); err == nil {
		t.Fatalf("AckOutbox must return error on non-ENOENT read error (directory)")
	}
}
