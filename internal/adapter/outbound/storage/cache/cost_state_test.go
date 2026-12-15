package cache_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestCostStateOutboxChainAndPruneProtectsNonEmptyOutbox(t *testing.T) {
	dir := t.TempDir()
	store := cache.NewCostStateStore(dir)
	now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)

	st := port.CostState{
		HostID:           "claude",
		SessionID:        "sess-1",
		SourceGen:        2,
		StateRevision:    5,
		BoundChannelHost: "relay.example.com",
		LockedUsage: map[string]hud.ModelTokenUsage{
			"claude-opus-4-6": {
				Normal: hud.TokenPricingVector{
					UncachedInput: 1000, Output: 500, CacheRead: 2000, CacheWrite5m: 300, CacheWrite1h: 100,
				},
				LongContext: hud.TokenPricingVector{
					UncachedInput: 250000, Output: 4000, CacheRead: 10000, CacheWrite5m: 500, CacheWrite1h: 200,
				},
			},
		},
		AccumulatedNano: 1_250_000_000,
	}
	if err := store.Save(st, now); err != nil {
		t.Fatalf("Save: %v", err)
	}

	// Append 2 causal outbox entries.
	if err := store.AppendOutbox("claude", "sess-1", port.LedgerOutboxEntry{
		CommitID:  "c1",
		SessionID: "claude:sess-1",
		UTCDay:    "2026-12-13",
		TotalNano: 1_250_000_000,
		TrustTier: 4,
		SourceGen: 2,
	}, now); err != nil {
		t.Fatalf("AppendOutbox c1: %v", err)
	}
	if err := store.AppendOutbox("claude", "sess-1", port.LedgerOutboxEntry{
		CommitID:  "c2",
		SessionID: "claude:sess-1",
		UTCDay:    "2026-12-14",
		TotalNano: 1_500_000_000,
		TrustTier: 4,
		SourceGen: 2,
	}, now.Add(time.Second)); err != nil {
		t.Fatalf("AppendOutbox c2: %v", err)
	}

	loaded, ok := store.Load("claude", "sess-1")
	if !ok {
		t.Fatalf("Load failed")
	}
	if loaded.SourceGen != 2 || loaded.BoundChannelHost != "relay.example.com" {
		t.Fatalf("unexpected metadata: %+v", loaded)
	}
	if loaded.LockedUsage["claude-opus-4-6"].LongContext.UncachedInput != 250000 {
		t.Fatalf("10-dim dual bucket not preserved: %+v", loaded.LockedUsage)
	}
	if len(loaded.PendingLedgerCommits) != 2 ||
		loaded.PendingLedgerCommits[0].CommitID != "c1" ||
		loaded.PendingLedgerCommits[1].CommitID != "c2" ||
		loaded.PendingLedgerCommits[1].PrevCommitID != "c1" {
		t.Fatalf("causal outbox chain mismatch: %+v", loaded.PendingLedgerCommits)
	}

	// Ack prefix c1 -> only c2 remains.
	if err := store.AckOutbox("claude", "sess-1", []string{"c1"}, now.Add(2*time.Second)); err != nil {
		t.Fatalf("AckOutbox: %v", err)
	}
	loaded2, ok := store.Load("claude", "sess-1")
	if !ok || len(loaded2.PendingLedgerCommits) != 1 || loaded2.PendingLedgerCommits[0].CommitID != "c2" {
		t.Fatalf("after AckOutbox(c1): %+v", loaded2.PendingLedgerCommits)
	}

	// Write 260 sessions: oldest 3 have non-empty PendingLedgerCommits (even aged > 14d).
	// Prune MUST protect those 3 non-empty Outbox files and cap evictable files.
	dirPrune := t.TempDir()
	pStore := cache.NewCostStateStore(dirPrune)
	baseTime := now.Add(-20 * 24 * time.Hour)
	for i := 0; i < 260; i++ {
		sid := fmt.Sprintf("sess-%03d", i)
		ts := baseTime.Add(time.Duration(i) * time.Hour)
		if i >= 3 {
			ts = now.Add(-time.Duration(260-i) * time.Minute)
		}
		cs := port.CostState{
			HostID:    "claude",
			SessionID: sid,
			SourceGen: 1,
		}
		if i < 3 {
			cs.PendingLedgerCommits = []port.LedgerOutboxEntry{
				{CommitID: fmt.Sprintf("pending-%d", i), SessionID: "claude:" + sid, UTCDay: "2026-12-14", TotalNano: 500_000_000},
			}
		}
		if err := pStore.Save(cs, ts); err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}

	if err := pStore.Prune(now); err != nil {
		t.Fatalf("Prune: %v", err)
	}
	for i := 0; i < 3; i++ {
		sid := fmt.Sprintf("sess-%03d", i)
		got, ok := pStore.Load("claude", sid)
		if !ok || len(got.PendingLedgerCommits) != 1 {
			t.Fatalf("Prune evicted protected non-empty outbox session %s!", sid)
		}
	}
	entries, err := os.ReadDir(filepath.Join(dirPrune, "cost-state"))
	if err != nil {
		t.Fatal(err)
	}
	jsonCount := 0
	for _, e := range entries {
		if filepath.Ext(e.Name()) == ".json" {
			jsonCount++
		}
	}
	if jsonCount > 256 {
		t.Fatalf("expected <= 256 cost-state files after Prune, got %d", jsonCount)
	}
}
