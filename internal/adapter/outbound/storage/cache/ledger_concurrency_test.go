package cache_test

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
)

func TestCostLedgerHostIsolationCapAndFlush(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 15, 0, 0, 0, time.UTC)

	// Simulate long-lived daemon CostLedger + concurrent short-lived Claude/Agy ledgers sharing same cacheDir.
	daemonLedger := cache.NewCostLedger(dir)
	claudeLedger := cache.NewCostLedger(dir)
	agyLedger := cache.NewCostLedger(dir)

	// First write establishes initial session for pi:s1, then an in-window (5s later) increment that is throttled in memory.
	if _, _, err := daemonLedger.RecordAndSummarize("pi:s1", 1.00, now); err != nil {
		t.Fatalf("pi initial record: %v", err)
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		// Throttled update inside 30s window — must survive via Flush!
		_, _, _ = daemonLedger.RecordAndSummarize("pi:s1", 2.50, now.Add(5*time.Second))
	}()
	go func() {
		defer wg.Done()
		_, _, _ = claudeLedger.RecordAndSummarize("claude:s1", 1.25, now.Add(6*time.Second))
	}()
	go func() {
		defer wg.Done()
		_, _, _ = agyLedger.RecordAndSummarize("agy:s1", 0.75, now.Add(7*time.Second))
	}()
	wg.Wait()

	// Flush daemon ledger to force throttled pi:s1=2.50 to disk cleanly without clobbering claude:s1/agy:s1.
	if err := daemonLedger.Flush(now.Add(8 * time.Second)); err != nil {
		t.Fatalf("daemonLedger.Flush failed: %v", err)
	}

	// Verify disk directly has pi:s1=2.50 (2_500_000_000 nanoUSD) + claude:s1=1.25 + agy:s1=0.75 in daily-cost-v2.json.
	rawBefore, err := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
	if err != nil {
		t.Fatalf("read daily-cost-v2.json after flush: %v", err)
	}
	var docBefore struct {
		SchemaVersion int                         `json:"schemaVersion"`
		Days          map[string]map[string]int64 `json:"days"`
	}
	if err := json.Unmarshal(rawBefore, &docBefore); err != nil {
		t.Fatalf("unmarshal daily-cost-v2.json after flush: %v", err)
	}
	if docBefore.SchemaVersion != 2 {
		t.Fatalf("schemaVersion = %d, want 2", docBefore.SchemaVersion)
	}
	if got := docBefore.Days["2026-12-07"]["pi:s1"]; got != 2_500_000_000 {
		t.Fatalf("disk pi:s1 after Flush = %d nanoUSD, want 2500000000 (throttled increment lost)", got)
	}

	// Verify fresh reader sees all three hosts independently summed: 2.50 + 1.25 + 0.75 = 4.50.
	reader := cache.NewCostLedger(dir)
	today, _, err := reader.RecordAndSummarize("pi:s1", 0, now.Add(10*time.Second))
	if err != nil {
		t.Fatalf("reader RecordAndSummarize: %v", err)
	}
	if math.Abs(today-4.50) > 1e-6 {
		t.Fatalf("todayUSD = %.4f, want 4.5000 (pi=2.50 + claude=1.25 + agy=0.75)", today)
	}

	// Inject 600 distinct session keys in the same day and flush -> verify bounded cardinality (<= 512 + _overflow).
	for i := 0; i < 600; i++ {
		if _, _, err := daemonLedger.RecordAndSummarize(fmt.Sprintf("pi:flood-%03d", i), 0.01, now.Add(40*time.Second)); err != nil {
			t.Fatalf("flood record %d: %v", i, err)
		}
	}
	if err := daemonLedger.Flush(now.Add(45 * time.Second)); err != nil {
		t.Fatalf("Flush after flood failed: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "daily-cost-v2.json"))
	if err != nil {
		t.Fatalf("read daily-cost-v2.json: %v", err)
	}
	var doc struct {
		Days map[string]map[string]int64 `json:"days"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal daily-cost-v2.json: %v", err)
	}
	dayMap := doc.Days["2026-12-07"]
	if len(dayMap) > 513 { // at most 512 individual sessions + "_overflow"
		t.Fatalf("day session key count = %d, exceeds cap 512 (+_overflow)", len(dayMap))
	}
	if dayMap["_overflow"] <= 0 {
		t.Fatalf("expected overflow spend folded into _overflow, got %v", dayMap["_overflow"])
	}
	var diskTotalNano int64
	for _, v := range dayMap {
		diskTotalNano += v
	}
	wantTotalNano := int64(10_500_000_000) // 4.50 + 600*0.01 = 10.50 USD
	if diskTotalNano != wantTotalNano {
		t.Fatalf("diskTotalNano = %d, want %d (overflow must preserve exact total spend)", diskTotalNano, wantTotalNano)
	}
}

func TestCostLedgerOverflowNoDoubleCountOnRepeatReports(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)
	ledger := cache.NewCostLedger(dir)

	// Fill all 512 distinct session slots with $0.01 each ($5.12 total).
	for i := 0; i < 512; i++ {
		if _, _, err := ledger.RecordAndSummarize(fmt.Sprintf("claude:base-%03d", i), 0.01, now); err != nil {
			t.Fatalf("fill slot %d: %v", i, err)
		}
	}

	// Report the SAME 513th overflow session 5 times with cumulative USD: 0.10, 0.25, 0.25, 0.40, 0.40.
	// Only positive deltas should be added -> total overflow MUST be 0.40 (total today = 5.52), NOT 1.40!
	var today float64
	for idx, cum := range []float64{0.10, 0.25, 0.25, 0.40, 0.40} {
		var err error
		today, _, err = ledger.RecordAndSummarize("pi:active-overflow", cum, now.Add(time.Duration(idx+1)*time.Second))
		if err != nil {
			t.Fatalf("overflow report %d: %v", idx, err)
		}
	}
	if err := ledger.Flush(now.Add(10 * time.Second)); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	wantToday := 5.12 + 0.40
	if math.Abs(today-wantToday) > 1e-4 {
		t.Fatalf("todayUSD after repeated cumulative overflow reports = %.4f, want %.4f (double-counted overflow!)", today, wantToday)
	}
}
