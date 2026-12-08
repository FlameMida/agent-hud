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

func TestSessionSnapshotDedupeCap20AndPrune24h(t *testing.T) {
	cacheDir := t.TempDir()
	// Seed sibling cache files to verify SessionSnapshotStore never touches them.
	ledgerPath := filepath.Join(cacheDir, "daily-cost.json")
	bucketFile := filepath.Join(cacheDir, "buckets", "git", "keep.json")
	if err := os.MkdirAll(filepath.Dir(bucketFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ledgerPath, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bucketFile, []byte(`{"keep":true}`), 0o600); err != nil {
		t.Fatal(err)
	}

	baseTime := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	// Inject a clock pinned near baseTime so LoadLatest's 24h retention window never depends on
	// the real wall-clock date (the fixed baseTime would otherwise expire a day after authoring).
	current := baseTime
	store := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return current })

	// 1. Save initial snapshot and verify 5s dedupe skips write when content hash unchanged.
	snap1 := port.SessionSnapshot{
		HostID:    "claude",
		SessionID: "sess-1",
		CWD:       "/repo",
		State: hud.CanonicalState{
			HostID: "claude",
			Model:  hud.ModelInfo{DisplayName: "Opus 4.6"},
		},
	}
	if err := store.SaveIfChanged(snap1, baseTime); err != nil {
		t.Fatalf("SaveIfChanged initial failed: %v", err)
	}
	loaded1, ok := store.LoadLatest("claude", "sess-1")
	if !ok {
		t.Fatalf("expected LoadLatest to find sess-1")
	}
	if loaded1.CapturedAtUnix != baseTime.Unix() {
		t.Fatalf("unexpected CapturedAtUnix: got %d want %d", loaded1.CapturedAtUnix, baseTime.Unix())
	}

	// Same content within 2s (<5s) -> skipped, CapturedAtUnix remains baseTime.
	if err := store.SaveIfChanged(snap1, baseTime.Add(2*time.Second)); err != nil {
		t.Fatalf("SaveIfChanged within 5s failed: %v", err)
	}
	loadedAfterDedupe, ok := store.LoadLatest("claude", "sess-1")
	if !ok || loadedAfterDedupe.CapturedAtUnix != baseTime.Unix() {
		t.Fatalf("expected 5s dedupe to skip disk write; got CapturedAtUnix=%d want=%d", loadedAfterDedupe.CapturedAtUnix, baseTime.Unix())
	}

	// Same content after 6s (>=5s) -> updates timestamp.
	if err := store.SaveIfChanged(snap1, baseTime.Add(6*time.Second)); err != nil {
		t.Fatalf("SaveIfChanged after 6s failed: %v", err)
	}
	loadedAfter6s, ok := store.LoadLatest("claude", "sess-1")
	if !ok || loadedAfter6s.CapturedAtUnix != baseTime.Add(6*time.Second).Unix() {
		t.Fatalf("expected refresh after 6s; got CapturedAtUnix=%d", loadedAfter6s.CapturedAtUnix)
	}

	// 2. Save an old (>24h) snapshot and 25 newer snapshots -> verify cap=20 and 24h pruning.
	oldSnap := port.SessionSnapshot{
		HostID:    "agy",
		SessionID: "ancient",
		State:     hud.CanonicalState{HostID: "agy"},
	}
	if err := store.SaveIfChanged(oldSnap, baseTime.Add(-25*time.Hour)); err != nil {
		t.Fatal(err)
	}
	now := baseTime.Add(1 * time.Minute)
	for i := 1; i <= 25; i++ {
		ts := now.Add(time.Duration(i) * time.Second)
		s := port.SessionSnapshot{
			HostID:    "codex",
			SessionID: fmt.Sprintf("sess-%02d", i),
			State:     hud.CanonicalState{HostID: "codex", DurationSec: int64(i)},
		}
		if err := store.SaveIfChanged(s, ts); err != nil {
			t.Fatalf("save %d failed: %v", i, err)
		}
	}

	// Advance the injected clock to the newest snapshot so LoadLatest's retention window is evaluated
	// relative to the test's own timeline rather than the real date.
	current = now.Add(30 * time.Second)
	list := store.List(now.Add(30 * time.Second))
	if len(list) != 20 {
		t.Fatalf("expected snapshot list capped at 20, got %d", len(list))
	}
	if list[0].SessionID != "sess-25" {
		t.Fatalf("expected newest snapshot sess-25 first, got %q", list[0].SessionID)
	}
	if _, ok := store.LoadLatest("agy", "ancient"); ok {
		t.Fatalf("expected >24h snapshot to be pruned")
	}

	// Verify sibling cache files remain completely untouched.
	if _, err := os.Stat(ledgerPath); err != nil {
		t.Fatalf("daily-cost.json should be untouched: %v", err)
	}
	if _, err := os.Stat(bucketFile); err != nil {
		t.Fatalf("buckets/git/keep.json should be untouched: %v", err)
	}
}
