package cache_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	store := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return baseTime })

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

type delayedSnapshotStore struct {
	inner     port.SessionSnapshotStore
	mu        sync.Mutex
	delayOnce map[string]time.Duration
}

func (d *delayedSnapshotStore) SaveIfChanged(snap port.SessionSnapshot, now time.Time) error {
	d.mu.Lock()
	delay := d.delayOnce[snap.State.Model.DisplayName]
	delete(d.delayOnce, snap.State.Model.DisplayName)
	d.mu.Unlock()
	if delay > 0 {
		time.Sleep(delay)
	}
	return d.inner.SaveIfChanged(snap, now)
}

func (d *delayedSnapshotStore) LoadLatest(hostFilter, sessionID string) (port.SessionSnapshot, bool) {
	return d.inner.LoadLatest(hostFilter, sessionID)
}

func (d *delayedSnapshotStore) List(now time.Time) []port.SessionSnapshot {
	return d.inner.List(now)
}

func TestAsyncSessionSnapshotSingleWriterOrderingAndPhysicalCap20(t *testing.T) {
	cacheDir := t.TempDir()
	baseTime := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	now := baseTime
	clock := func() time.Time { return now }

	diskStore := cache.NewSessionSnapshotStoreWithClock(cacheDir, clock)
	slowInner := &delayedSnapshotStore{
		inner:     diskStore,
		delayOnce: map[string]time.Duration{"Frame-1": 60 * time.Millisecond},
	}
	asyncStore := cache.NewAsyncSessionSnapshotStore(slowInner, clock)

	// 1. Submit Frame-1 (slow), then Frame-2 and Frame-3 rapidly for the same session.
	//    Single-writer coalescing + monotonic Seq MUST ensure Frame-3 is final and Frame-1 never overwrites it.
	seq1 := asyncStore.NextSeq()
	seq2 := asyncStore.NextSeq()
	seq3 := asyncStore.NextSeq()

	makeSnap := func(sid, model string, ts time.Time) port.SessionSnapshot {
		return port.SessionSnapshot{
			HostID:         "codex",
			SessionID:      sid,
			CapturedAtUnix: ts.Unix(),
			State: hud.CanonicalState{
				HostID: "codex",
				Model:  hud.ModelInfo{DisplayName: model},
			},
		}
	}

	if err := asyncStore.SaveWithSeq(seq1, makeSnap("s-order", "Frame-1", baseTime), baseTime); err != nil {
		t.Fatalf("SaveWithSeq(seq1) failed: %v", err)
	}
	if err := asyncStore.SaveWithSeq(seq3, makeSnap("s-order", "Frame-3", baseTime.Add(2*time.Second)), baseTime.Add(2*time.Second)); err != nil {
		t.Fatalf("SaveWithSeq(seq3) failed: %v", err)
	}
	// Late arrival of older seq2 MUST be rejected and never overwrite seq3.
	if err := asyncStore.SaveWithSeq(seq2, makeSnap("s-order", "Frame-2-STALE", baseTime.Add(1*time.Second)), baseTime.Add(1*time.Second)); err != nil {
		t.Fatalf("SaveWithSeq(seq2) returned unexpected error: %v", err)
	}

	flushCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := asyncStore.FlushContext(flushCtx); err != nil {
		t.Fatalf("FlushContext failed: %v", err)
	}

	got, ok := asyncStore.LoadLatest("codex", "s-order")
	if !ok {
		t.Fatalf("expected s-order snapshot after FlushContext")
	}
	if got.State.Model.DisplayName != "Frame-3" {
		t.Fatalf("final persisted frame = %q, want Frame-3 (older seq must not overwrite newer)", got.State.Model.DisplayName)
	}

	// 2. Adding 21+ distinct sessions MUST immediately prune physical files on disk to <= 20.
	for i := 1; i <= 22; i++ {
		ts := baseTime.Add(time.Duration(10+i) * time.Second)
		if err := asyncStore.SaveIfChanged(makeSnap(fmt.Sprintf("cap-%02d", i), fmt.Sprintf("Model-%02d", i), ts), ts); err != nil {
			t.Fatalf("SaveIfChanged cap-%02d failed: %v", i, err)
		}
	}
	flushCtx2, cancel2 := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel2()
	if err := asyncStore.FlushContext(flushCtx2); err != nil {
		t.Fatalf("FlushContext 2 failed: %v", err)
	}

	entries, err := os.ReadDir(filepath.Join(cacheDir, "sessions"))
	if err != nil {
		t.Fatalf("ReadDir sessions: %v", err)
	}
	jsonCount := 0
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			jsonCount++
		}
	}
	if jsonCount > 20 {
		t.Fatalf("physical session snapshot files = %d, want <= 20 immediately after adding 21st+ session", jsonCount)
	}
}

func TestSessionSnapshotFullRedactionHMACVerifyAnd5sDedupe(t *testing.T) {
	cacheDir := t.TempDir()
	baseTime := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	store := cache.NewSessionSnapshotStoreWithClock(cacheDir, func() time.Time { return baseTime })
	asyncStore := cache.NewAsyncSessionSnapshotStore(store, func() time.Time { return baseTime })

	var verifier port.SnapshotCWDVerifier = store
	var asyncVerifier port.SnapshotCWDVerifier = asyncStore

	snapA := port.SessionSnapshot{
		HostID:    "claude",
		SessionID: "sess-sec",
		CWD:       "/tmp/a@example.com/repo",
		State: hud.CanonicalState{
			HostID: "claude",
			Workspace: hud.WorkspaceInfo{
				CWD:            "/tmp/a@example.com/repo",
				ProjectDir:     "/tmp/a@example.com/repo",
				ProjectName:    "a@example.com",
				TranscriptPath: "/Users/dev@example.com/session.jsonl",
			},
			Custom: map[string]string{
				"d":                   "/tmp/a@example.com/repo",
				"tag_a@example.com":   "sk-secret987654321",
				"z_extra":             "safe-val",
			},
		},
	}
	if err := store.SaveIfChanged(snapA, baseTime); err != nil {
		t.Fatalf("SaveIfChanged snapA: %v", err)
	}

	// Read raw persisted snapshot bytes and assert zero plaintext secrets/emails.
	entries, err := os.ReadDir(filepath.Join(cacheDir, "sessions"))
	if err != nil {
		t.Fatalf("ReadDir sessions: %v", err)
	}
	checkedJSON := 0
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(cacheDir, "sessions", ent.Name()))
		if rErr != nil {
			t.Fatal(rErr)
		}
		text := string(raw)
		for _, secret := range []string{"a@example.com", "dev@example.com", "sk-secret987654321"} {
			if strings.Contains(text, secret) {
				t.Fatalf("persisted snapshot leaked plaintext %q:\n%s", secret, text)
			}
		}
		checkedJSON++
	}
	if checkedJSON != 1 {
		t.Fatalf("expected 1 persisted snapshot json file, got %d", checkedJSON)
	}

	loadedA, ok := store.LoadLatest("claude", "sess-sec")
	if !ok {
		t.Fatal("expected LoadLatest to return sess-sec")
	}
	if !loadedA.CWDWasRedacted || !loadedA.TranscriptPathRedacted || loadedA.CWDDigest == "" {
		t.Fatalf("expected redaction flags and CWDDigest set, got %+v", loadedA)
	}
	if !verifier.VerifyCWDDigest("/tmp/a@example.com/repo", loadedA.CWDDigest) {
		t.Fatal("VerifyCWDDigest should accept original directory /tmp/a@example.com/repo")
	}
	if !asyncVerifier.VerifyCWDDigest("/tmp/a@example.com/repo", loadedA.CWDDigest) {
		t.Fatal("AsyncSessionSnapshotStore.VerifyCWDDigest should delegate and accept original directory")
	}
	if verifier.VerifyCWDDigest("/tmp/b@example.com/repo", loadedA.CWDDigest) {
		t.Fatal("VerifyCWDDigest must reject different directory /tmp/b@example.com/repo")
	}
	if verifier.VerifyCWDDigest("/tmp/***/repo", loadedA.CWDDigest) {
		t.Fatal("VerifyCWDDigest must reject redacted display path")
	}

	// Switch same session within 2s (<5s) to /tmp/b@example.com/repo (same redacted display "/tmp/***/repo", different HMAC CWDDigest!).
	snapB := snapA
	snapB.CWD = "/tmp/b@example.com/repo"
	snapB.State.Workspace.CWD = "/tmp/b@example.com/repo"
	snapB.State.Workspace.ProjectDir = "/tmp/b@example.com/repo"
	snapB.State.Workspace.ProjectName = "b@example.com"
	snapB.State.Custom = map[string]string{
		"z_extra":           "safe-val",
		"d":                 "/tmp/b@example.com/repo",
		"tag_b@example.com": "sk-secret987654321",
	}
	tPlus2 := baseTime.Add(2 * time.Second)
	if err := store.SaveIfChanged(snapB, tPlus2); err != nil {
		t.Fatalf("SaveIfChanged snapB: %v", err)
	}
	loadedB, ok := store.LoadLatest("claude", "sess-sec")
	if !ok {
		t.Fatal("expected LoadLatest after switch to B")
	}
	if loadedB.CapturedAtUnix != tPlus2.Unix() {
		t.Fatalf("CWDDigest change within 5s must overwrite disk: got CapturedAtUnix=%d want=%d", loadedB.CapturedAtUnix, tPlus2.Unix())
	}
	if verifier.VerifyCWDDigest("/tmp/a@example.com/repo", loadedB.CWDDigest) {
		t.Fatal("old directory A must fail verification after switch to B")
	}
	if !verifier.VerifyCWDDigest("/tmp/b@example.com/repo", loadedB.CWDDigest) {
		t.Fatal("new directory B must pass verification")
	}

	// At t+4s (2s after snapB, <5s), saving identical content with different map insertion order MUST hit 5s dedupe.
	snapBSame := snapB
	snapBSame.State.Custom = map[string]string{
		"tag_b@example.com": "sk-secret987654321",
		"d":                 "/tmp/b@example.com/repo",
		"z_extra":           "safe-val",
	}
	tPlus4 := baseTime.Add(4 * time.Second)
	if err := store.SaveIfChanged(snapBSame, tPlus4); err != nil {
		t.Fatalf("SaveIfChanged snapBSame: %v", err)
	}
	loadedDedupe, ok := store.LoadLatest("claude", "sess-sec")
	if !ok || loadedDedupe.CapturedAtUnix != tPlus2.Unix() {
		t.Fatalf("expected 5s dedupe for identical content with different map order; got CapturedAtUnix=%d want=%d", loadedDedupe.CapturedAtUnix, tPlus2.Unix())
	}
}
