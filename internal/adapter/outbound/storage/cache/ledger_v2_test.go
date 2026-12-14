package cache_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

type stubPolicyVerifier struct {
	mu     sync.RWMutex
	hashes map[string]string
}

func (s *stubPolicyVerifier) Set(domain, hash string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hashes == nil {
		s.hashes = make(map[string]string)
	}
	s.hashes[domain] = hash
}

func (s *stubPolicyVerifier) VerifyCurrentFileHash(domain string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h, ok := s.hashes[domain]
	return h, ok
}

func TestLedgerV2FixedPointEliminatesFloatCentDriftAndArchivedCrossSessionCommutes(t *testing.T) {
	t.Run("Case1_SingleSessionYesterday10To6To10WithOverflowAndPrunedYesterday", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			todayOther  int64 // nanoUSD in today's _overflow
			pruneYest   bool
		}{
			{"overflow_0", 0, false},
			{"overflow_1", 1_000_000_000, false},
			{"overflow_4", 4_000_000_000, false},
			{"yesterday_pruned_overflow_4", 4_000_000_000, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				dir := t.TempDir()
				ledger := cache.NewCostLedger(dir)
				yest := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
				today := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
				if tc.pruneYest {
					yest = time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC) // > 14d before 12-14
				}

				// X records $10 on yest.
				_, _, err := ledger.RecordSessionCost(port.LedgerOutboxCommit{
					SessionID: "X", UTCDay: yest.Format("2006-01-02"), TotalNano: 10_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
				}, yest)
				if err != nil {
					t.Fatal(err)
				}
				if tc.todayOther > 0 {
					// Seed other session spend on today.
					_, _, err = ledger.RecordSessionCost(port.LedgerOutboxCommit{
						SessionID: "OTHER", UTCDay: today.Format("2006-01-02"), TotalNano: tc.todayOther, TrustTier: 3, SourceGen: 1, ForceFlush: true,
					}, today)
					if err != nil {
						t.Fatal(err)
					}
				}

				// X downward corrects $10 -> $6 on today (SourceGen=2).
				todayAfterDown, weekAfterDown, err := ledger.RecordSessionCost(port.LedgerOutboxCommit{
					SessionID: "X", UTCDay: today.Format("2006-01-02"), TotalNano: 6_000_000_000, TrustTier: 3, SourceGen: 2, ForceFlush: true,
				}, today)
				if err != nil {
					t.Fatal(err)
				}
				wantTodayDown := float64(tc.todayOther) / 1e9
				if math.Abs(todayAfterDown-wantTodayDown) > 1e-9 {
					t.Fatalf("after $10->$6 today=%v, want %v", todayAfterDown, wantTodayDown)
				}
				if !tc.pruneYest {
					wantWeekDown := wantTodayDown + 6.0
					if math.Abs(weekAfterDown-wantWeekDown) > 1e-9 {
						t.Fatalf("after $10->$6 week=%v, want %v", weekAfterDown, wantWeekDown)
					}
				}

				// X grows back $6 -> $10 on today.
				todayAfterUp, weekAfterUp, err := ledger.RecordSessionCost(port.LedgerOutboxCommit{
					SessionID: "X", UTCDay: today.Format("2006-01-02"), TotalNano: 10_000_000_000, TrustTier: 3, SourceGen: 2, ForceFlush: true,
				}, today)
				if err != nil {
					t.Fatal(err)
				}
				wantTodayUp := wantTodayDown + 4.0
				if math.Abs(todayAfterUp-wantTodayUp) > 1e-9 {
					t.Fatalf("after $6->$10 today=%v, want %v", todayAfterUp, wantTodayUp)
				}
				if !tc.pruneYest {
					wantWeekUp := wantTodayDown + 10.0
					if math.Abs(weekAfterUp-wantWeekUp) > 1e-9 {
						t.Fatalf("after $6->$10 week=%v, want %v", weekAfterUp, wantWeekUp)
					}
				}
			})
		}
	})

	t.Run("Case2_TwoArchivedSessionsBothOrdersExactConservation", func(t *testing.T) {
		// Fixed 2026-12-14: archived X (12-07=$10) and Y (12-07=$1).
		// X corrects $10->$6; Y grows $1->$5. Both orders (X->Y and Y->X) MUST yield:
		// 12-07=$7, 12-14=$4, Today=$4, Week=$4, Net=$11.
		today := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

		runOrder := func(firstX bool) (todayUSD, weekUSD float64, day07, day14 int64) {
			dir := t.TempDir()
			seed := map[string]any{
				"schemaVersion": 2,
				"lastWriteUnix": today.Unix() - 100,
				"days": map[string]map[string]int64{
					"2026-12-07": {"_overflow": 11_000_000_000},
				},
				"archivedSessionWatermarks": map[string]any{
					"X": map[string]any{
						"totalNano":        10_000_000_000,
						"updatedAtUnix":    today.Unix() - 86400*7,
						"retainedDaysNano": map[string]int64{"2026-12-07": 10_000_000_000},
					},
					"Y": map[string]any{
						"totalNano":        1_000_000_000,
						"updatedAtUnix":    today.Unix() - 86400*7,
						"retainedDaysNano": map[string]int64{"2026-12-07": 1_000_000_000},
					},
				},
			}
			b, _ := json.Marshal(seed)
			if err := os.WriteFile(filepath.Join(dir, "daily-cost-v2.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}

			l := cache.NewCostLedger(dir)
			opX := port.LedgerOutboxCommit{
				SessionID: "X", UTCDay: "2026-12-14", TotalNano: 6_000_000_000, TrustTier: 4, SourceGen: 2, ForceFlush: true,
			}
			opY := port.LedgerOutboxCommit{
				SessionID: "Y", UTCDay: "2026-12-14", TotalNano: 5_000_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
			}
			if firstX {
				_, _, _ = l.RecordSessionCost(opX, today)
				todayUSD, weekUSD, _ = l.RecordSessionCost(opY, today)
			} else {
				_, _, _ = l.RecordSessionCost(opY, today)
				todayUSD, weekUSD, _ = l.RecordSessionCost(opX, today)
			}

			raw, err := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Days map[string]map[string]int64 `json:"days"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			day07 = doc.Days["2026-12-07"]["_overflow"]
			day14 = doc.Days["2026-12-14"]["_overflow"]
			return
		}

		tXY, wXY, d07XY, d14XY := runOrder(true)
		tYX, wYX, d07YX, d14YX := runOrder(false)
		if d07XY != 7_000_000_000 || d14XY != 4_000_000_000 || math.Abs(tXY-4.0) > 1e-9 || math.Abs(wXY-4.0) > 1e-9 {
			t.Fatalf("X->Y mismatch: d07=%d d14=%d today=%v week=%v", d07XY, d14XY, tXY, wXY)
		}
		if d07YX != d07XY || d14YX != d14XY || tYX != tXY || wYX != wXY {
			t.Fatalf("Y->X diverged from X->Y: (%d,%d,%v,%v) vs (%d,%d,%v,%v)", d07YX, d14YX, tYX, wYX, d07XY, d14XY, tXY, wXY)
		}
	})

	t.Run("Case3_FixedPointEliminates150_0005FloatCentDrift", func(t *testing.T) {
		today := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

		runOrder := func(firstX bool) (todayNano int64, todayUSD float64, formatted string) {
			dir := t.TempDir()
			seed := map[string]any{
				"schemaVersion": 2,
				"lastWriteUnix": today.Unix() - 100,
				"days": map[string]map[string]int64{
					"2026-12-14": {"_overflow": 1_500_000_000},
					"2026-12-07": {"_overflow": 5_000_000},
				},
				"archivedSessionWatermarks": map[string]any{
					"X": map[string]any{
						"totalNano":        1_500_000_000,
						"updatedAtUnix":    today.Unix() - 100,
						"retainedDaysNano": map[string]int64{"2026-12-14": 1_500_000_000},
					},
					"Y": map[string]any{
						"totalNano":        5_000_000,
						"updatedAtUnix":    today.Unix() - 86400*7,
						"retainedDaysNano": map[string]int64{"2026-12-07": 5_000_000},
					},
				},
			}
			b, _ := json.Marshal(seed)
			if err := os.WriteFile(filepath.Join(dir, "daily-cost-v2.json"), b, 0o600); err != nil {
				t.Fatal(err)
			}

			l := cache.NewCostLedger(dir)
			opX := port.LedgerOutboxCommit{
				SessionID: "X", UTCDay: "2026-12-14", TotalNano: 500_000_000, TrustTier: 4, SourceGen: 2, ForceFlush: true,
			}
			opY := port.LedgerOutboxCommit{
				SessionID: "Y", UTCDay: "2026-12-14", TotalNano: 10_000_000, TrustTier: 3, SourceGen: 1, ForceFlush: true,
			}
			if firstX {
				_, _, _ = l.RecordSessionCost(opX, today)
				todayUSD, _, _ = l.RecordSessionCost(opY, today)
			} else {
				_, _, _ = l.RecordSessionCost(opY, today)
				todayUSD, _, _ = l.RecordSessionCost(opX, today)
			}

			raw, err := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
			if err != nil {
				t.Fatal(err)
			}
			var doc struct {
				Days map[string]map[string]int64 `json:"days"`
			}
			if err := json.Unmarshal(raw, &doc); err != nil {
				t.Fatal(err)
			}
			todayNano = doc.Days["2026-12-14"]["_overflow"]
			formatted = cache.FormatNanoUSD(todayNano)
			return
		}

		nXY, uXY, fXY := runOrder(true)
		nYX, uYX, fYX := runOrder(false)
		if nXY != 505_000_000 || nYX != 505_000_000 {
			t.Fatalf("expected exact 505_000_000 nanoUSD in both orders, got X->Y=%d Y->X=%d", nXY, nYX)
		}
		if fXY != "$0.51" || fYX != "$0.51" {
			t.Fatalf("expected \"$0.51\" in both orders, got X->Y=%q Y->X=%q", fXY, fYX)
		}
		if uXY != uYX {
			t.Fatalf("float summaries diverged: %v vs %v", uXY, uYX)
		}
	})

	t.Run("Case4_Archive16385EvictionLegacyV1ImportAndFutureSchemaGuard", func(t *testing.T) {
		today := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

		// Legacy v1 import preserves _overflow and individual sessions.
		dirV1 := t.TempDir()
		v1Bytes := []byte(`{"lastWriteUnix":1797200000,"days":{"2026-12-14":{"claude:s1":1.25,"_overflow":2.50}}}`)
		if err := os.WriteFile(filepath.Join(dirV1, "daily-cost.json"), v1Bytes, 0o600); err != nil {
			t.Fatal(err)
		}
		lv1 := cache.NewCostLedger(dirV1)
		tV1, wV1, _ := lv1.Summarize(today)
		if math.Abs(tV1-3.75) > 1e-9 || math.Abs(wV1-3.75) > 1e-9 {
			t.Fatalf("v1 import mismatch: today=%v week=%v, want 3.75", tV1, wV1)
		}

		// Future schemaVersion > 2 refuses overwrite.
		dirFuture := t.TempDir()
		futureBytes := []byte(`{"schemaVersion":99,"lastWriteUnix":1797200000,"days":{}}`)
		if err := os.WriteFile(filepath.Join(dirFuture, "daily-cost-v2.json"), futureBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		lf := cache.NewCostLedger(dirFuture)
		if _, _, err := lf.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "s1", UTCDay: "2026-12-14", TotalNano: 1_000_000_000, ForceFlush: true,
		}, today); err == nil {
			t.Fatalf("expected error refusing to overwrite schemaVersion=99")
		}
		afterFuture, _ := os.ReadFile(filepath.Join(dirFuture, "daily-cost-v2.json"))
		if string(afterFuture) != string(futureBytes) {
			t.Fatalf("future schemaVersion=99 file was overwritten!")
		}

		// 16385 archived watermarks cap evicts oldest UpdatedAtUnix.
		dirCap := t.TempDir()
		watermarks := make(map[string]any, 16385)
		for i := 0; i < 16385; i++ {
			watermarks[fmt.Sprintf("arch-%05d", i)] = map[string]any{
				"totalNano":     100_000_000,
				"updatedAtUnix": int64(1000 + i),
			}
		}
		seedCap, _ := json.Marshal(map[string]any{
			"schemaVersion":             2,
			"lastWriteUnix":             today.Unix() - 10,
			"days":                      map[string]map[string]int64{"2026-12-14": {"_overflow": 100_000_000}},
			"archivedSessionWatermarks": watermarks,
		})
		if err := os.WriteFile(filepath.Join(dirCap, "daily-cost-v2.json"), seedCap, 0o600); err != nil {
			t.Fatal(err)
		}
		lcap := cache.NewCostLedger(dirCap)
		if _, _, err := lcap.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "trigger-cap", UTCDay: "2026-12-14", TotalNano: 100_000_000, ForceFlush: true,
		}, today); err != nil {
			t.Fatal(err)
		}
		rawCap, _ := os.ReadFile(filepath.Join(dirCap, "daily-cost-v2.json"))
		var capDoc struct {
			Archived map[string]any `json:"archivedSessionWatermarks"`
		}
		_ = json.Unmarshal(rawCap, &capDoc)
		if len(capDoc.Archived) > 16384 {
			t.Fatalf("archivedSessionWatermarks exceeded 16384: got %d", len(capDoc.Archived))
		}
		if _, stillHasOldest := capDoc.Archived["arch-00000"]; stillHasOldest {
			t.Fatalf("oldest archived watermark arch-00000 was not evicted")
		}
	})
}

func TestLedgerV2PureDiskConfigSeqLockFreeFlushAndOutboxPrefixIdempotency(t *testing.T) {
	today := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	t.Run("PureDiskConfigSeqAndBoundChannelHostPreventStaleP1AndEnvPingPong", func(t *testing.T) {
		dir := t.TempDir()
		verifier := &stubPolicyVerifier{}
		verifier.Set("ws:/proj", "hash-v1-override4")

		p1 := cache.NewCostLedger(dir)
		p1.SetPolicyVerifier(verifier)
		p2 := cache.NewCostLedger(dir)
		p2.SetPolicyVerifier(verifier)

		// P1 writes $10.00 under override(4) hash-v1 and channel relay-a.
		t1, _, err := p1.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "claude:s1", UTCDay: "2026-12-14", TotalNano: 10_000_000_000,
			TrustTier: 4, SourceGen: 1, ConfigDomainKey: "ws:/proj", ConfigFileHash: "hash-v1-override4",
			BoundChannelHost: "relay-a.example.com", ForceFlush: true,
		}, today)
		if err != nil || math.Abs(t1-10.0) > 1e-9 {
			t.Fatalf("P1 initial: t=%v err=%v", t1, err)
		}

		// User removes override(4) -> disk hash changes to hash-v2-catalog3 (even in the exact same second!).
		verifier.Set("ws:/proj", "hash-v2-catalog3")

		// P2 observes hash-v2 (TrustTier=3 < 4!) -> global NextConfigSeq increments and authorizes $10 -> $6 downward correction!
		t2, _, err := p2.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "claude:s1", UTCDay: "2026-12-14", TotalNano: 6_000_000_000,
			TrustTier: 3, SourceGen: 1, ConfigDomainKey: "ws:/proj", ConfigFileHash: "hash-v2-catalog3",
			BoundChannelHost: "relay-a.example.com", ForceFlush: true,
		}, today)
		if err != nil || math.Abs(t2-6.0) > 1e-9 {
			t.Fatalf("P2 undo-override downward correction failed: t=%v err=%v, want 6.0", t2, err)
		}

		// Stale P1 tries to flush/record its old hash-v1 $10.00 -> MUST be blocked by lock-held hash re-verification!
		t3, _, err := p1.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "claude:s1", UTCDay: "2026-12-14", TotalNano: 10_000_000_000,
			TrustTier: 4, SourceGen: 1, ConfigDomainKey: "ws:/proj", ConfigFileHash: "hash-v1-override4",
			BoundChannelHost: "relay-a.example.com", ForceFlush: true,
		}, today)
		if err != nil || math.Abs(t3-6.0) > 1e-9 {
			t.Fatalf("stale P1 overwrote newer disk config! t=%v err=%v, want 6.0", t3, err)
		}

		// Process with different ANTHROPIC_BASE_URL (relay-b) tries to downward-correct bound relay-a session -> zero ping-pong!
		t4, _, err := p2.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "claude:s1", UTCDay: "2026-12-14", TotalNano: 3_000_000_000,
			TrustTier: 4, SourceGen: 1, ConfigDomainKey: "ws:/proj", ConfigFileHash: "hash-v2-catalog3",
			BoundChannelHost: "relay-b.example.com", ForceFlush: true,
		}, today)
		if err != nil || math.Abs(t4-6.0) > 1e-9 {
			t.Fatalf("foreign BoundChannelHost caused ping-pong: t=%v err=%v, want 6.0", t4, err)
		}
	})

	t.Run("LockFreeFlushPreservesConcurrentV2AndKeepsDirty", func(t *testing.T) {
		dir := t.TempDir()
		l := cache.NewCostLedger(dir)
		l.SetInMemoryHotPath(true)

		// Write V1 ($1.00).
		_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{
			SessionID: "s-race", UTCDay: "2026-12-14", TotalNano: 1_000_000_000, TrustTier: 3, SourceGen: 1,
		}, today)

		// Hook into FlushWithContext right after snapshotting V1 & releasing l.mu to inject V2 ($2.50) concurrently!
		l.SetTestBeforeDiskWriteHook(func() {
			_, _, _ = l.RecordSessionCost(port.LedgerOutboxCommit{
				SessionID: "s-race", UTCDay: "2026-12-14", TotalNano: 2_500_000_000, TrustTier: 3, SourceGen: 1,
			}, today)
		})

		if err := l.FlushWithContext(context.Background(), today); err != nil {
			t.Fatalf("FlushWithContext V1: %v", err)
		}
		l.SetTestBeforeDiskWriteHook(nil)

		// In-memory state MUST preserve V2 ($2.50), NOT be clobbered by V1 ($1.00)!
		memToday, _, _ := l.Summarize(today)
		if math.Abs(memToday-2.50) > 1e-9 {
			t.Fatalf("V1 flush clobbered concurrent V2! memToday=%v, want 2.50", memToday)
		}
		if !l.IsDirty() {
			t.Fatalf("expected dirty==true after concurrent V2 during V1 flush")
		}

		// Second flush persists V2 cleanly and clears dirty.
		if err := l.FlushWithContext(context.Background(), today); err != nil {
			t.Fatalf("FlushWithContext V2: %v", err)
		}
		if l.IsDirty() {
			t.Fatalf("expected dirty==false after V2 flushed")
		}
		freshToday, _, _ := cache.NewCostLedger(dir).Summarize(today)
		if math.Abs(freshToday-2.50) > 1e-9 {
			t.Fatalf("disk after V2 flush = %v, want 2.50", freshToday)
		}
	})

	t.Run("ApplyOutboxBatchPrefixIdempotencyAndShortProcessCriticalFlushAndPreviewParity", func(t *testing.T) {
		dir := t.TempDir()
		l := cache.NewCostLedger(dir)

		c1 := port.LedgerOutboxCommit{
			CommitID: "c1", SessionID: "s-outbox", UTCDay: "2026-12-13", TotalNano: 1_250_000_000, TrustTier: 3, SourceGen: 1,
		}
		c2 := port.LedgerOutboxCommit{
			CommitID: "c2", PrevCommitID: "c1", SessionID: "s-outbox", UTCDay: "2026-12-14", TotalNano: 1_500_000_000, TrustTier: 3, SourceGen: 1,
		}

		// First apply c1 only (simulate crash before outbox ack).
		acked1, _, _, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{c1}, today)
		if err != nil || len(acked1) != 1 || acked1[0] != "c1" {
			t.Fatalf("apply c1: acked=%v err=%v", acked1, err)
		}

		// Replay [c1, c2] -> idempotently skips c1, applies c2 -> D1=$1.25, D2=$0.25!
		acked2, todayUSD, weekUSD, err := l.ApplyOutboxBatch([]port.LedgerOutboxCommit{c1, c2}, today)
		if err != nil || len(acked2) != 2 || acked2[0] != "c1" || acked2[1] != "c2" {
			t.Fatalf("replay [c1,c2]: acked=%v err=%v", acked2, err)
		}
		if math.Abs(todayUSD-0.25) > 1e-9 || math.Abs(weekUSD-1.50) > 1e-9 {
			t.Fatalf("after replay [c1,c2]: today=%v week=%v, want (0.25, 1.50)", todayUSD, weekUSD)
		}

		// Short-process mode: critical high-trust downward correction 5s later bypasses 30s throttle and persists immediately!
		prevCommit := port.LedgerOutboxCommit{
			SessionID: "s-outbox", UTCDay: "2026-12-14", TotalNano: 1_000_000_000, TrustTier: 4, SourceGen: 2,
		}
		// PreviewSessionCost matches exact committed outcome with zero disk changes!
		beforeDisk, _ := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
		prevToday, prevWeek := l.PreviewSessionCost(prevCommit, today.Add(5*time.Second))
		afterPreviewDisk, _ := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
		if string(beforeDisk) != string(afterPreviewDisk) {
			t.Fatalf("PreviewSessionCost mutated disk!")
		}

		realToday, realWeek, err := l.RecordSessionCost(prevCommit, today.Add(5*time.Second))
		if err != nil {
			t.Fatalf("critical correction 5s later: %v", err)
		}
		if math.Abs(prevToday-realToday) > 1e-9 || math.Abs(prevWeek-realWeek) > 1e-9 {
			t.Fatalf("PreviewSessionCost (%v, %v) != RecordSessionCost (%v, %v)", prevToday, prevWeek, realToday, realWeek)
		}
		// Fresh reader from disk sees the corrected 5s value immediately (not blocked by 30s throttle)!
		diskToday, diskWeek, _ := cache.NewCostLedger(dir).Summarize(today.Add(5 * time.Second))
		if math.Abs(diskToday-realToday) > 1e-9 || math.Abs(diskWeek-realWeek) > 1e-9 {
			t.Fatalf("short-process critical correction did not flush immediately: disk=(%v,%v) want=(%v,%v)", diskToday, diskWeek, realToday, realWeek)
		}
	})
}
