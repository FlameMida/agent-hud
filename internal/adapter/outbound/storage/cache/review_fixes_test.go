package cache_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestCostLedgerStaleLockUnremovableDoesNotHang(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("chmod 0500 read-only dir test requires non-root POSIX")
	}

	dir := t.TempDir()
	lockPath := filepath.Join(dir, "daily-cost-v2.json.lock")
	if err := os.WriteFile(lockPath, []byte("stale"), 0o600); err != nil {
		t.Fatalf("write stale lock: %v", err)
	}
	oldTime := time.Now().Add(-10 * time.Second)
	if err := os.Chtimes(lockPath, oldTime, oldTime); err != nil {
		t.Fatalf("chtimes stale lock: %v", err)
	}
	// Make directory read-only so os.Remove(lockPath) fails with EACCES.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod dir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	ledger := cache.NewCostLedger(dir)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _, _ = ledger.RecordAndSummarize("sess-1", 0.50, time.Now())
	}()

	select {
	case <-done:
	case <-time.After(1 * time.Second):
		t.Fatalf("CostLedger hung on unremovable stale lock (infinite loop bug)")
	}
}

func TestFileCachePrunePreservesCostLedgerAndQuotaSnapshot(t *testing.T) {
	dir := t.TempDir()
	fc := cache.NewFileCache(dir)
	ledger := cache.NewCostLedger(dir)
	qs := cache.NewQuotaSnapshotStore(dir, 5*time.Minute)

	now := time.Now().UTC()
	if _, _, err := ledger.RecordAndSummarize("sess-keep", 1.25, now); err != nil {
		t.Fatalf("RecordAndSummarize: %v", err)
	}
	if err := qs.Save("claude", []hud.QuotaBucket{{ID: "5h", Ratio: hud.MetricRatio{UsedPct: 30, HasPct: true}}}, now); err != nil {
		t.Fatalf("Save quota: %v", err)
	}
	if err := fc.WriteAtomic("git", "repo-a", []byte(`{"ok":true}`)); err != nil {
		t.Fatalf("WriteAtomic: %v", err)
	}

	// Age daily-cost-v2.json, quota-snapshot-v2-claude.json, and the git cache file to 10 days old (> 7d prune cutoff).
	tenDaysAgo := now.Add(-10 * 24 * time.Hour)
	ledgerPath := filepath.Join(dir, "daily-cost-v2.json")
	quotaPath := filepath.Join(dir, "quota-snapshot-v2-claude.json")
	if err := os.Chtimes(ledgerPath, tenDaysAgo, tenDaysAgo); err != nil {
		t.Fatalf("chtimes ledger: %v", err)
	}
	if err := os.Chtimes(quotaPath, tenDaysAgo, tenDaysAgo); err != nil {
		t.Fatalf("chtimes quota v2: %v", err)
	}
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(p) != ".last-prune" {
			_ = os.Chtimes(p, tenDaysAgo, tenDaysAgo)
		}
		return nil
	})

	if err := fc.PruneOlderThan(7 * 24 * time.Hour); err != nil {
		t.Fatalf("PruneOlderThan: %v", err)
	}

	if _, err := os.Stat(ledgerPath); err != nil {
		t.Fatalf("PruneOlderThan deleted daily-cost-v2.json: %v", err)
	}
	if _, err := os.Stat(quotaPath); err != nil {
		t.Fatalf("PruneOlderThan deleted quota-snapshot-v2-claude.json: %v", err)
	}
	if _, _, hit := fc.Read("git", "repo-a"); hit {
		t.Errorf("expected 10-day-old git cache entry to be pruned")
	}
}
