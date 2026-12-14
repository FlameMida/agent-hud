package cache_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestLedgerV2ReviewFixes_PrevCommitIDStrictAndOutboxConfigChangeAndConcurrentFlush(t *testing.T) {
	t.Run("H2_NonExistentSessionRejectsCommitWithNonEmptyPrevCommitID", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		l := cache.NewCostLedger(dir)

		// Day 2 commit claiming PrevCommitID="c1" when session has NEVER been recorded (c1 missing) MUST be rejected!
		acked, todayUSD, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:     "c2",
			PrevCommitID: "c1",
			SessionID:    "claude:never-recorded",
			UTCDay:       "2026-12-14",
			TotalNano:    cache.USDToNano(2.50),
			TrustTier:    3,
			SourceGen:    1,
		}}, now)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(acked) != 0 {
			t.Fatalf("expected unapplied orphan PrevCommitID commit to be rejected (acked=0), got acked=%v", acked)
		}
		if todayUSD != 0 {
			t.Fatalf("orphan PrevCommitID commit must not charge Day 2, got todayUSD=%.4f", todayUSD)
		}
	})

	t.Run("H3A_ZeroDeltaTrustTierOutboxPersistsLastAppliedCommitID", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		l1 := cache.NewCostLedger(dir)

		// Commit c1 ($1.00, tier 1).
		acked1, _, _, err := l1.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:  "c1",
			SessionID: "claude:s-zero-delta",
			UTCDay:    "2026-12-14",
			TotalNano: cache.USDToNano(1.00),
			TrustTier: 1,
			SourceGen: 1,
		}}, now)
		if err != nil || len(acked1) != 1 {
			t.Fatalf("c1 failed: acked=%v err=%v", acked1, err)
		}

		// Commit c2 ($1.00 same amount, tier 3 -> zero delta, TrustTier bump).
		acked2, _, _, err := l1.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:     "c2",
			PrevCommitID: "c1",
			SessionID:    "claude:s-zero-delta",
			UTCDay:       "2026-12-14",
			TotalNano:    cache.USDToNano(1.00),
			TrustTier:    3,
			SourceGen:    1,
		}}, now)
		if err != nil || len(acked2) != 1 || acked2[0] != "c2" {
			t.Fatalf("c2 failed: acked=%v err=%v", acked2, err)
		}

		// Fresh restart after c2 was acked -> c3(PrevCommitID="c2", $1.50) MUST succeed without deadlock!
		l2 := cache.NewCostLedger(dir)
		acked3, todayUSD, _, err := l2.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:     "c3",
			PrevCommitID: "c2",
			SessionID:    "claude:s-zero-delta",
			UTCDay:       "2026-12-14",
			TotalNano:    cache.USDToNano(1.50),
			TrustTier:    3,
			SourceGen:    1,
		}}, now)
		if err != nil || len(acked3) != 1 || acked3[0] != "c3" {
			t.Fatalf("c3 after restart deadlocked on unpersisted c2 LastAppliedCommitID: acked=%v err=%v", acked3, err)
		}
		if math.Abs(todayUSD-1.50) > 1e-6 {
			t.Fatalf("expected todayUSD=1.50, got %.6f", todayUSD)
		}
	})

	t.Run("H3B_PendingOutboxSurvivesConfigChangeWithoutDeadlockOrDayMisattribution", func(t *testing.T) {
		dir := t.TempDir()
		day1 := time.Date(2026, 12, 13, 23, 50, 0, 0, time.UTC)
		day2 := time.Date(2026, 12, 14, 0, 10, 0, 0, time.UTC)

		verifier := &stubPolicyVerifier{}
		verifier.Set("ws:/repo", "hash-H1")

		l1 := cache.NewCostLedger(dir)
		l1.SetPolicyVerifier(verifier)

		// Day 1 c0 ($1.00) committed under hash-H1.
		acked0, _, _, err := l1.ApplyOutboxBatch([]port.LedgerOutboxCommit{{
			CommitID:        "c0",
			SessionID:       "claude:s-cfg-change",
			UTCDay:          "2026-12-13",
			TotalNano:       cache.USDToNano(1.00),
			TrustTier:       2,
			SourceGen:       1,
			ConfigDomainKey: "ws:/repo",
			ConfigFileHash:  "hash-H1",
		}}, day1)
		if err != nil || len(acked0) != 1 {
			t.Fatalf("c0 failed: acked=%v err=%v", acked0, err)
		}

		// User edits config on Day 2 (hash-H1 -> hash-H2) while Day 1 c1 ($2.00 under H1) was still pending in Outbox!
		verifier.Set("ws:/repo", "hash-H2")

		// Day 2 replays causal Outbox batch [c1(H1, Day1, $2.00), c2(H2, Day2, $2.50)].
		l2 := cache.NewCostLedger(dir)
		l2.SetPolicyVerifier(verifier)
		ackedBatch, todayUSD, weekUSD, err := l2.ApplyOutboxBatch([]port.LedgerOutboxCommit{
			{
				CommitID:        "c1",
				PrevCommitID:    "c0",
				SessionID:       "claude:s-cfg-change",
				UTCDay:          "2026-12-13",
				TotalNano:       cache.USDToNano(2.00),
				TrustTier:       2,
				SourceGen:       1,
				ConfigDomainKey: "ws:/repo",
				ConfigFileHash:  "hash-H1",
			},
			{
				CommitID:        "c2",
				PrevCommitID:    "c1",
				SessionID:       "claude:s-cfg-change",
				UTCDay:          "2026-12-14",
				TotalNano:       cache.USDToNano(2.50),
				TrustTier:       4,
				SourceGen:       1,
				ConfigDomainKey: "ws:/repo",
				ConfigFileHash:  "hash-H2",
				ForceFlush:      true,
			},
		}, day2)
		if err != nil {
			t.Fatalf("replay batch err: %v", err)
		}
		if len(ackedBatch) != 2 || ackedBatch[0] != "c1" || ackedBatch[1] != "c2" {
			t.Fatalf("expected both [c1, c2] acked without deadlock, got %v", ackedBatch)
		}
		// Day 1 has $2.00 ($1.00 + $1.00), Day 2 has $0.50 -> Today=$0.50, Week=$2.50!
		if math.Abs(todayUSD-0.50) > 1e-6 || math.Abs(weekUSD-2.50) > 1e-6 {
			t.Fatalf("expected Today=$0.50 Week=$2.50 (no Day 1 misattribution), got Today=%.4f Week=%.4f", todayUSD, weekUSD)
		}
	})

	t.Run("H4_ConcurrentFlushWithContextDoesNotTruncateConcurrentWrites", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		l := cache.NewCostLedger(dir)
		l.SetInMemoryHotPath(true)

		// Record C1, C2 then trigger overlapping flushes while writing C3, C4 concurrently!
		_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{SessionID: "claude:c1", UTCDay: "2026-12-14", TotalNano: cache.USDToNano(1.00)}, now)
		_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{SessionID: "claude:c2", UTCDay: "2026-12-14", TotalNano: cache.USDToNano(1.00)}, now)

		hookStarted := make(chan struct{}, 2)
		releaseHook := make(chan struct{})
		var hookOnce sync.Once
		l.SetTestBeforeDiskWriteHook(func() {
			hookOnce.Do(func() {
				hookStarted <- struct{}{}
				<-releaseHook
			})
		})

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.FlushWithContext(context.Background(), now)
		}()
		<-hookStarted

		// Write C3 while F1 is mid-flush, then start F2 concurrently!
		_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{SessionID: "claude:c3", UTCDay: "2026-12-14", TotalNano: cache.USDToNano(1.00)}, now)
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = l.FlushWithContext(context.Background(), now)
		}()
		time.Sleep(15 * time.Millisecond)

		// Write C4 while F1 & F2 are both in flight, then release F1!
		_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{SessionID: "claude:c4", UTCDay: "2026-12-14", TotalNano: cache.USDToNano(1.00)}, now)
		close(releaseHook)
		wg.Wait()

		// Final flush must persist all 4 sessions ($4.00 total) — C4 MUST NOT be truncated!
		if err := l.FlushWithContext(context.Background(), now); err != nil {
			t.Fatalf("final flush: %v", err)
		}
		fresh := cache.NewCostLedger(dir)
		todayUSD, _, count := fresh.Summarize(now)
		if math.Abs(todayUSD-4.00) > 1e-6 || count != 4 {
			t.Fatalf("concurrent FlushWithContext lost writes: got today=%.4f count=%d, want 4.00/4", todayUSD, count)
		}
	})
}
