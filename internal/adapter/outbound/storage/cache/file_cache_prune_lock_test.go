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
