package cache_test

import (
	"context"
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-6
}

func TestCostLedgerSessionDeltaAndQuotaSnapshotFallback(t *testing.T) {
	dir := t.TempDir()
	ledger := cache.NewCostLedger(dir)
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

	// 1. Same session increasing cumulative USD must NOT double-count historical values.
	today, week, err := ledger.RecordAndSummarize("sess-1", 0.20, now)
	if err != nil {
		t.Fatalf("RecordAndSummarize 1: %v", err)
	}
	if !almostEqual(today, 0.20) || !almostEqual(week, 0.20) {
		t.Fatalf("first report got (today=%.2f, week=%.2f), want (0.20, 0.20)", today, week)
	}

	today, week, err = ledger.RecordAndSummarize("sess-1", 0.55, now.Add(5*time.Second))
	if err != nil {
		t.Fatalf("RecordAndSummarize 2: %v", err)
	}
	if !almostEqual(today, 0.55) || !almostEqual(week, 0.55) {
		t.Fatalf("second report for same session got (today=%.2f, week=%.2f), want (0.55, 0.55)", today, week)
	}

	// 2. Distinct session must add cleanly to todayUSD and weekUSD.
	today, week, err = ledger.RecordAndSummarize("sess-2", 0.45, now.Add(10*time.Second))
	if err != nil {
		t.Fatalf("RecordAndSummarize 3: %v", err)
	}
	if !almostEqual(today, 1.00) || !almostEqual(week, 1.00) {
		t.Fatalf("two sessions got (today=%.2f, week=%.2f), want (1.00, 1.00)", today, week)
	}

	// 3. QuotaSnapshotStore returns fresh snapshot within 5 minutes and ignores expired (>5m).
	qs := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)
	wantQuotas := []hud.QuotaBucket{
		{ID: "5h", Label: "5h", Ratio: hud.MetricRatio{UsedPct: 64, HasPct: true}},
	}
	if err := qs.Save("claude", wantQuotas, now); err != nil {
		t.Fatalf("Save quota snapshot: %v", err)
	}

	gotFresh, ok := qs.LoadFresh("claude", now.Add(4*time.Minute))
	if !ok || len(gotFresh) != 1 || gotFresh[0].Ratio.UsedPct != 64 {
		t.Fatalf("expected fresh quota snapshot at +4m, got ok=%v quotas=%+v", ok, gotFresh)
	}

	gotExpired, ok := qs.LoadFresh("claude", now.Add(6*time.Minute))
	if ok || len(gotExpired) != 0 {
		t.Fatalf("expected expired quota snapshot at +6m to be ignored, got ok=%v quotas=%+v", ok, gotExpired)
	}
}

func TestStartPeriodicFlushBoundedIdempotentZeroWaitAndTimeout(t *testing.T) {
	dir := t.TempDir()
	ledger := cache.NewCostLedger(dir)
	ledger.SetInMemoryHotPath(true)

	entered := make(chan struct{})
	release := make(chan struct{})
	var enterOnce sync.Once
	ledger.SetTestBeforeDiskWriteHook(func() {
		enterOnce.Do(func() { close(entered) })
		<-release
	})

	if _, _, err := ledger.RecordAndSummarize("sess-bounded", 1.25, time.Now()); err != nil {
		t.Fatalf("RecordAndSummarize: %v", err)
	}

	stop := ledger.StartPeriodicFlushBounded(context.Background(), 10*time.Millisecond)
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("periodic flush did not enter testBeforeDiskWriteHook")
	}

	// 1. Bounded wait times out cleanly with ErrPeriodicFlushStopTimeout.
	start := time.Now()
	err1 := stop(50 * time.Millisecond)
	elapsed1 := time.Since(start)
	if !errors.Is(err1, cache.ErrPeriodicFlushStopTimeout) {
		t.Fatalf("stop(50ms) = %v, want ErrPeriodicFlushStopTimeout", err1)
	}
	if elapsed1 < 30*time.Millisecond || elapsed1 > 500*time.Millisecond {
		t.Fatalf("stop(50ms) elapsed = %v, want ~50ms", elapsed1)
	}

	// 2. Zero timeout performs non-blocking immediate check.
	startZero := time.Now()
	errZero := stop(0)
	if !errors.Is(errZero, cache.ErrPeriodicFlushStopTimeout) {
		t.Fatalf("stop(0) = %v, want ErrPeriodicFlushStopTimeout", errZero)
	}
	if d := time.Since(startZero); d > 50*time.Millisecond {
		t.Fatalf("stop(0) blocked for %v, want non-blocking", d)
	}

	// 3. After releasing hook, subsequent idempotent calls return nil promptly.
	close(release)
	if err2 := stop(500 * time.Millisecond); err2 != nil {
		t.Fatalf("stop after release = %v, want nil", err2)
	}
	if err3 := stop(0); err3 != nil {
		t.Fatalf("idempotent stop(0) after completion = %v, want nil", err3)
	}
}
