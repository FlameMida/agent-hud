package cache_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestFileCachePruneAndTranscriptEntryLockInterleaving(t *testing.T) {
	t.Run("Prune rechecks identity and mtime under entry lock and never deletes fresh committed cursor", func(t *testing.T) {
		cacheDir := t.TempDir()
		fcPrune := cache.NewFileCache(cacheDir)
		fcCollector := cache.NewFileCache(cacheDir)

		lockedStore, ok := any(fcCollector).(port.LockedCacheStore)
		if !ok {
			t.Fatalf("*cache.FileCache must implement port.LockedCacheStore")
		}

		const transcriptKey = "/workspace/project/session-prune-race.jsonl"
		oldPayload := []byte(`{"schemaVersion":3,"sourceGen":1,"offset":100}`)
		if err := fcPrune.WriteAtomic("transcript", transcriptKey, oldPayload); err != nil {
			t.Fatalf("seed old cursor: %v", err)
		}

		// Backdate seeded transcript cursor to 16 days ago (>14d transcript retention).
		trDir := filepath.Join(cacheDir, "buckets", "transcript")
		entries, err := os.ReadDir(trDir)
		if err != nil || len(entries) == 0 {
			t.Fatalf("expected transcript cache file: err=%v", err)
		}
		var cursorFile string
		for _, ent := range entries {
			if strings.HasSuffix(ent.Name(), ".json") {
				cursorFile = filepath.Join(trDir, ent.Name())
				break
			}
		}
		if cursorFile == "" {
			t.Fatalf("missing seeded transcript cursor json")
		}
		sixteenDaysAgo := time.Now().Add(-16 * 24 * time.Hour)
		if err := os.Chtimes(cursorFile, sixteenDaysAgo, sixteenDaysAgo); err != nil {
			t.Fatalf("chtimes old cursor: %v", err)
		}

		prunePaused := make(chan struct{})
		releasePrune := make(chan struct{})
		fcPrune.SetTestBeforePruneEntryLockHook(func(bucket, entryName string) {
			if bucket == "transcript" && strings.HasSuffix(entryName, ".json") {
				close(prunePaused)
				<-releasePrune
			}
		})

		pruneDone := make(chan error, 1)
		go func() {
			pruneDone <- fcPrune.PruneOlderThan(7 * 24 * time.Hour)
		}()

		select {
		case <-prunePaused:
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for prune hook")
		}

		// Independent FileCache instance commits a fresh cursor under WithEntryLock while prune is paused before entry lock.
		newPayload := []byte(`{"schemaVersion":3,"sourceGen":2,"offset":500}`)
		if err := lockedStore.WithEntryLock("transcript", transcriptKey, func(locked port.CacheStore) error {
			return locked.WriteAtomic("transcript", transcriptKey, newPayload)
		}); err != nil {
			close(releasePrune)
			t.Fatalf("independent collector WithEntryLock commit failed: %v", err)
		}

		close(releasePrune)
		select {
		case pErr := <-pruneDone:
			if pErr != nil {
				t.Fatalf("PruneOlderThan failed: %v", pErr)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("PruneOlderThan timed out")
		}

		got, _, hit := fcCollector.Read("transcript", transcriptKey)
		if !hit || string(got) != string(newPayload) {
			t.Fatalf("Prune deleted or corrupted newly committed cursor! hit=%v got=%q want=%q", hit, string(got), string(newPayload))
		}
	})

	t.Run("Repeated same-key writes triggering maybePruneLocked never deadlock", func(t *testing.T) {
		cacheDir := t.TempDir()
		fc := cache.NewFileCache(cacheDir)
		lockedStore, ok := any(fc).(port.LockedCacheStore)
		if !ok {
			t.Fatalf("*cache.FileCache must implement port.LockedCacheStore")
		}

		const key = "/workspace/project/same-key-prune.jsonl"
		done := make(chan error, 1)
		go func() {
			for i := 0; i < 5; i++ {
				// Backdate .last-prune before every write so maybePruneLocked runs on every write!
				marker := filepath.Join(cacheDir, "buckets", ".last-prune")
				_ = os.Chtimes(marker, time.Now().Add(-48*time.Hour), time.Now().Add(-48*time.Hour))
				if err := lockedStore.WithEntryLock("transcript", key, func(locked port.CacheStore) error {
					return locked.WriteAtomic("transcript", key, []byte(`{"schemaVersion":3,"sourceGen":1,"offset":200}`))
				}); err != nil {
					done <- err
					return
				}
			}
			done <- nil
		}()

		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("same-key repeated WithEntryLock writes failed: %v", err)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("deadlock detected on same-key repeated WithEntryLock writes triggering maybePruneLocked")
		}
	})
}

func TestFileCachePruneAgyDBHoldsEntryLock(t *testing.T) {
	cacheDir := t.TempDir()
	fcPrune := cache.NewFileCache(cacheDir)
	fcCollector := cache.NewFileCache(cacheDir)

	const agyKey = "conv-root-agy-prune-lock-test"
	oldPayload := []byte(`{"schemaVersion":1,"physicalRowCount":1}`)
	if err := fcPrune.WriteAtomic("agydb", agyKey, oldPayload); err != nil {
		t.Fatalf("seed old agydb cache: %v", err)
	}

	agyDir := filepath.Join(cacheDir, "buckets", "agydb")
	entries, err := os.ReadDir(agyDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected agydb cache file: err=%v", err)
	}
	var entryFile string
	for _, ent := range entries {
		if strings.HasSuffix(ent.Name(), ".json") {
			entryFile = filepath.Join(agyDir, ent.Name())
			break
		}
	}
	tenDaysAgo := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(entryFile, tenDaysAgo, tenDaysAgo); err != nil {
		t.Fatalf("chtimes agydb cache: %v", err)
	}

	prunePaused := make(chan struct{})
	releasePrune := make(chan struct{})
	fcPrune.SetTestBeforePruneEntryLockHook(func(bucket, entryName string) {
		if bucket == "agydb" && strings.HasSuffix(entryName, ".json") {
			close(prunePaused)
			<-releasePrune
		}
	})

	pruneDone := make(chan error, 1)
	go func() {
		pruneDone <- fcPrune.PruneOlderThan(7 * 24 * time.Hour)
	}()

	select {
	case <-prunePaused:
	case <-time.After(3 * time.Second):
		t.Fatalf("timed out waiting for agydb prune hook")
	}

	newPayload := []byte(`{"schemaVersion":1,"physicalRowCount":9}`)
	if err := fcCollector.WithEntryLock("agydb", agyKey, func(locked port.CacheStore) error {
		return locked.WriteAtomic("agydb", agyKey, newPayload)
	}); err != nil {
		close(releasePrune)
		t.Fatalf("WithEntryLock agydb commit failed: %v", err)
	}
	close(releasePrune)

	if pErr := <-pruneDone; pErr != nil {
		t.Fatalf("PruneOlderThan failed: %v", pErr)
	}
	got, _, hit := fcCollector.Read("agydb", agyKey)
	if !hit || string(got) != string(newPayload) {
		t.Fatalf("Prune deleted freshly committed agydb entry: hit=%v got=%q want=%q", hit, string(got), string(newPayload))
	}
}

func TestBoundedCacheStoreRejectsOversizedAndNearlyExhaustedBudgetBeforeAllocation(t *testing.T) {
	cacheDir := t.TempDir()
	fc := cache.NewFileCache(cacheDir)
	ro := cache.NewReadOnlyCacheStore(fc)
	staging := cache.NewStagingCacheStore(fc)

	// 1. 100 MiB sparse/malformed agydb cache file rejected pre-allocation with 0 BytesRead and 0 AllocBytes.
	const hugeKey = "huge-100mib"
	if err := fc.WriteAtomic("agydb", hugeKey, []byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	agyDir := filepath.Join(cacheDir, "buckets", "agydb")
	ents, _ := os.ReadDir(agyDir)
	var hugePath string
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".json") {
			hugePath = filepath.Join(agyDir, e.Name())
		}
	}
	if err := os.Truncate(hugePath, 100<<20); err != nil {
		t.Fatalf("truncate 100 MiB: %v", err)
	}

	for _, tc := range []struct {
		name  string
		store port.BoundedCacheStore
	}{
		{"FileCache", fc},
		{"ReadOnlyCacheStore", ro},
		{"StagingCacheStore", staging},
	} {
		res := tc.store.ReadBounded("agydb", hugeKey, 4<<20)
		if !res.Oversized || res.Found || res.BytesRead != 0 || res.AllocBytes != 0 {
			t.Fatalf("%s 100MiB ReadBounded = %+v, want Oversized=true Found=false BytesRead=0 AllocBytes=0", tc.name, res)
		}
	}

	// 2. StagingCacheStore defensive copy rejected pre-allocation when staged entry exceeds remaining 1 MiB cap.
	threeMiB := make([]byte, 3<<20)
	_ = staging.WriteAtomic("agydb", "staged-3mib", threeMiB)
	resStaged := staging.ReadBounded("agydb", "staged-3mib", 1<<20)
	if !resStaged.Oversized || resStaged.Found || resStaged.BytesRead != 0 || resStaged.AllocBytes != 0 {
		t.Fatalf("StagingCacheStore 3MiB under 1MiB cap = %+v, want pre-alloc reject", resStaged)
	}

	// 3. Exact 512 KiB boundary:
	// (a) Stat == 524288 under cap == 524287 (RemainingRead=524288 minus 1B sentinel) -> zero-alloc reject.
	const key512 = "exact-512k"
	buf512 := make([]byte, 524288)
	if err := fc.WriteAtomic("agydb", key512, buf512); err != nil {
		t.Fatal(err)
	}
	resOver := fc.ReadBounded("agydb", key512, 524287)
	if !resOver.Oversized || resOver.Found || resOver.BytesRead != 0 || resOver.AllocBytes != 0 {
		t.Fatalf("524288B under cap 524287 = %+v, want zero-alloc Oversized", resOver)
	}
	// Exact single allocation within cap (524288B under cap 524288).
	resFit := fc.ReadBounded("agydb", key512, 524288)
	if !resFit.Found || resFit.Oversized || resFit.BytesRead != 524288 || resFit.AllocBytes != 524288 || int64(cap(resFit.Data)) != 524288 {
		t.Fatalf("524288B exact fit = %+v cap=%d, want exact single 524288 alloc/read", resFit, cap(resFit.Data))
	}
	// Also verify locked entry handle implements BoundedCacheStore!
	if err := fc.WithEntryLock("agydb", key512, func(locked port.CacheStore) error {
		bs, ok := locked.(port.BoundedCacheStore)
		if !ok {
			t.Fatalf("locked entry handle must implement port.BoundedCacheStore")
		}
		lr := bs.ReadBounded("agydb", key512, 524288)
		if !lr.Found || lr.BytesRead != 524288 || lr.AllocBytes != 524288 {
			t.Fatalf("locked ReadBounded = %+v", lr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	// (b) 524287B grows to 524288B mid-read -> sentinel catches growth with total BytesRead == 524288 (NEVER 524289!).
	const keyGrow = "grow-524287"
	if err := fc.WriteAtomic("agydb", keyGrow, make([]byte, 524287)); err != nil {
		t.Fatal(err)
	}
	fc.SetTestAfterReadBoundedFullHook(func(path string) {
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
		if err == nil {
			_, _ = f.Write([]byte{'X'})
			_ = f.Close()
		}
	})
	resGrow := fc.ReadBounded("agydb", keyGrow, 524287)
	fc.SetTestAfterReadBoundedFullHook(nil)
	if !resGrow.Oversized || resGrow.Found || resGrow.BytesRead != 524288 || resGrow.AllocBytes != 524287 {
		t.Fatalf("mid-read growth 524287->524288 = %+v, want Oversized=true Found=false BytesRead=524288 AllocBytes=524287", resGrow)
	}

	// (c) Mid-read shrink triggers short read -> Found=false with accurate BytesRead & AllocBytes accounting.
	const keyShrink = "shrink-4096"
	if err := fc.WriteAtomic("agydb", keyShrink, make([]byte, 4096)); err != nil {
		t.Fatal(err)
	}
	fc.SetTestAfterReadBoundedStatHook(func(path string) {
		_ = os.Truncate(path, 1024)
	})
	resShrink := fc.ReadBounded("agydb", keyShrink, 4096)
	fc.SetTestAfterReadBoundedStatHook(nil)
	if resShrink.Found || resShrink.Oversized || resShrink.BytesRead != 1024 || resShrink.AllocBytes != 4096 {
		t.Fatalf("mid-read shrink 4096->1024 = %+v, want Found=false Oversized=false BytesRead=1024 AllocBytes=4096", resShrink)
	}
}
