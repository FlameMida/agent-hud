package cache_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestAllDirectCacheWritersAndPrunersRespectExclusiveLifecycleCacheFlockAndProtectFlockFiles(t *testing.T) {
	cacheDir := t.TempDir()
	now := time.Now().UTC()

	// Seed an aged 64-hex json under buckets/git AND an aged nested lifecycle-data.flock AND user file.
	gitBucket := filepath.Join(cacheDir, "buckets", "git")
	if err := os.MkdirAll(filepath.Join(gitBucket, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("old-key"))
	oldHex := filepath.Join(gitBucket, hex.EncodeToString(sum[:])+".json")
	nestedFlock := filepath.Join(cacheDir, "buckets", "lifecycle-data.flock")
	nestedSubFlock := filepath.Join(gitBucket, "nested", "lifecycle-data.flock")
	userFile := filepath.Join(gitBucket, "notes.txt")
	extraBucketFile := filepath.Join(cacheDir, "buckets", "custom-user", hex.EncodeToString(sum[:])+".json")
	_ = os.MkdirAll(filepath.Dir(extraBucketFile), 0o700)
	oldTime := now.Add(-30 * 24 * time.Hour)
	for _, p := range []string{oldHex, nestedFlock, nestedSubFlock, userFile, extraBucketFile} {
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		_ = os.Chtimes(p, oldTime, oldTime)
	}

	// Acquire exclusive L2 lifecycle-cache.flock.
	unlockEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
	if err != nil || !acq {
		t.Fatalf("acquire exclusive L2: acq=%v err=%v", acq, err)
	}

	fc := cache.NewFileCache(cacheDir)
	if err := fc.WriteAtomic("git", "new-key", []byte(`{"a":1}`)); err != nil {
		t.Fatalf("FileCache.WriteAtomic under L2 EX: %v", err)
	}
	if _, _, ok := fc.Read("git", "new-key"); ok {
		t.Fatalf("FileCache.WriteAtomic wrote while L2 EX held")
	}
	if err := fc.PruneOlderThan(time.Hour); err != nil {
		t.Fatalf("FileCache.PruneOlderThan under L2 EX: %v", err)
	}
	if _, err := os.Stat(oldHex); err != nil {
		t.Fatalf("FileCache.PruneOlderThan pruned while L2 EX held")
	}

	hs := cache.NewHookEventStore(cacheDir)
	_ = hs.Apply(port.HookEvent{HostID: "claude", SessionID: "s1", Event: "pre-tool", ToolName: "bash", TimestampUnixMs: now.UnixMilli()}, now)
	if _, ok := hs.LoadFresh("claude", "s1", now); ok {
		t.Fatalf("HookEventStore.Apply wrote while L2 EX held")
	}
	_, _ = hs.CommitMatchedInvocations("agy", "s2", []port.InvocationMatchCandidate{{InvocationNum: 0, OutputTokens: 10, EffectiveGenMs: 100}}, 0, now)
	if _, ok := hs.LoadFresh("agy", "s2", now); ok {
		t.Fatalf("HookEventStore.CommitMatchedInvocations wrote while L2 EX held")
	}

	cs := cache.NewCostStateStore(cacheDir)
	_ = cs.Save(port.CostState{HostID: "claude", SessionID: "c1", SourceGen: 1}, now)
	if _, ok := cs.Load("claude", "c1"); ok {
		t.Fatalf("CostStateStore.Save wrote while L2 EX held")
	}
	_ = cs.AppendOutbox("claude", "c2", port.LedgerOutboxEntry{CommitID: "id1", SessionID: "c2", UTCDay: "2026-12-15", TotalNano: 1}, now)
	if _, ok := cs.Load("claude", "c2"); ok {
		t.Fatalf("CostStateStore.AppendOutbox wrote while L2 EX held")
	}

	// Pre-seed old cost-state file to ensure Prune & AckOutbox skip under L2 EX.
	csDir := filepath.Join(cacheDir, "cost-state")
	_ = os.MkdirAll(csDir, 0o700)
	s3Sum := sha256.Sum256([]byte("c3"))
	s3Path := filepath.Join(csDir, "claude-"+hex.EncodeToString(s3Sum[:])[:12]+".json")
	_ = os.WriteFile(s3Path, []byte(`{"schemaVersion":1,"hostId":"claude","sessionId":"c3","updatedAtUnix":1,"pendingLedgerCommits":[{"commitId":"id3"}]}`), 0o600)
	_ = os.Chtimes(s3Path, oldTime, oldTime)
	s4Path := filepath.Join(csDir, "claude-000000000000.json")
	_ = os.WriteFile(s4Path, []byte(`{"schemaVersion":1,"hostId":"claude","sessionId":"c4","updatedAtUnix":1}`), 0o600)
	_ = cs.AckOutbox("claude", "c3", []string{"id3"}, now)
	if raw, _ := os.ReadFile(s3Path); !strings.Contains(string(raw), "id3") {
		t.Fatalf("CostStateStore.AckOutbox mutated while L2 EX held")
	}
	_ = cs.Prune(now)
	if _, err := os.Stat(s4Path); err != nil {
		t.Fatalf("CostStateStore.Prune deleted while L2 EX held")
	}

	ledger := cache.NewCostLedger(cacheDir)
	_, _, _ = ledger.RecordAndSummarize("claude:s1", 1.25, now)
	_, _, _, _ = ledger.ApplyOutboxBatch([]port.LedgerOutboxCommit{{CommitID: "lc1", SessionID: "claude:s1", UTCDay: now.Format("2006-01-02"), TotalNano: 100, TrustTier: 1, SourceGen: 1, ForceFlush: true}}, now)
	_ = ledger.Flush(now)
	if _, err := os.Stat(filepath.Join(cacheDir, "daily-cost-v2.json")); err == nil {
		t.Fatalf("CostLedger flushed while L2 EX held")
	}

	ss := cache.NewSessionSnapshotStore(cacheDir)
	_ = ss.SaveIfChanged(port.SessionSnapshot{HostID: "claude", SessionID: "ss1", CWD: "/tmp/work"}, now)
	if _, err := os.Stat(filepath.Join(cacheDir, "sessions", ".hmac.key")); err == nil {
		t.Fatalf("SessionSnapshotStore created .hmac.key while L2 EX held")
	}
	if _, ok := ss.LoadLatest("claude", "ss1"); ok {
		t.Fatalf("SessionSnapshotStore wrote while L2 EX held")
	}

	qs := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)
	_, _ = qs.SaveArbitrated("claude", []hud.QuotaObservation{{BucketID: "session", SourceKind: hud.QuotaSourceExplicit, ObservedAtUnix: now.Unix(), SavedAtUnix: now.Unix(), UsedPct: 10, HasPct: true}}, now)
	if _, err := os.Stat(filepath.Join(cacheDir, "quota-snapshot-v2-claude.json")); err == nil {
		t.Fatalf("QuotaSnapshotStore wrote while L2 EX held")
	}

	// Release L2 EX: writers resume, and PruneOlderThan removes ONLY 64-hex JSON directly under the 5 managed buckets.
	unlockEx()
	if err := fc.WriteAtomic("git", "new-key", []byte(`{"a":1}`)); err != nil {
		t.Fatalf("WriteAtomic after unlock: %v", err)
	}
	if _, _, ok := fc.Read("git", "new-key"); !ok {
		t.Fatalf("WriteAtomic failed to persist after unlock")
	}
	if err := fc.PruneOlderThan(time.Hour); err != nil {
		t.Fatalf("PruneOlderThan after unlock: %v", err)
	}
	if _, err := os.Stat(oldHex); !os.IsNotExist(err) {
		t.Fatalf("expected old 64-hex JSON under buckets/git pruned, err=%v", err)
	}
	for _, keep := range []string{nestedFlock, nestedSubFlock, userFile, extraBucketFile} {
		if _, err := os.Stat(keep); err != nil {
			t.Fatalf("PruneOlderThan wrongly removed protected file %s: %v", keep, err)
		}
	}
	if err := ledger.Flush(now); err != nil {
		t.Fatalf("ledger.Flush after unlock: %v", err)
	}
	if _, err := os.Stat(filepath.Join(cacheDir, "daily-cost-v2.json")); err != nil {
		t.Fatalf("ledger did not persist after unlock: %v", err)
	}
}

func TestPlan4ReviewLedgerApplyOutboxBatchDoesNotAckWhenL2SkippedFlush(t *testing.T) {
	cacheDir := t.TempDir()
	unlockEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
	if err != nil || !acq {
		t.Fatalf("lock L2 EX: %v %v", acq, err)
	}
	defer unlockEx()

	ledger := cache.NewCostLedger(cacheDir)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	acked, _, _, err := ledger.ApplyOutboxBatch([]port.LedgerOutboxCommit{
		{
			CommitID:   "c1",
			SessionID:  "s1",
			UTCDay:     "2026-12-15",
			TotalNano:  1_000_000,
			TrustTier:  2,
			ForceFlush: true,
		},
	}, now)
	if err != nil {
		t.Fatalf("ApplyOutboxBatch err=%v", err)
	}
	if len(acked) != 0 {
		t.Fatalf("ApplyOutboxBatch prematurely acked %v while L2 EX skipped flush", acked)
	}
}
