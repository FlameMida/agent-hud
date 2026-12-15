package cache_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
)

func listAllFiles(t *testing.T, root string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, rErr := filepath.Rel(root, path)
		if rErr != nil {
			return nil
		}
		b, _ := os.ReadFile(path)
		out[filepath.ToSlash(rel)] = b
		return nil
	})
	return out
}

func TestStagingCacheStoreIsolatesWritesAndSkipsLastPruneUntilCommit(t *testing.T) {
	dir := t.TempDir()
	base := cache.NewFileCache(dir)

	staging := cache.NewStagingCacheStore(base)
	if err := staging.WriteAtomic("transcript", "session-a", []byte(`{"offset":100}`)); err != nil {
		t.Fatalf("WriteAtomic staged: %v", err)
	}
	if err := staging.WriteAtomic("git", "repo-a", []byte(`{"branch":"main"}`)); err != nil {
		t.Fatalf("WriteAtomic staged 2: %v", err)
	}
	if staging.StagedCount() != 2 {
		t.Fatalf("StagedCount = %d, want 2", staging.StagedCount())
	}

	// Read-your-writes works in memory.
	got, _, ok := staging.Read("transcript", "session-a")
	if !ok || string(got) != `{"offset":100}` {
		t.Fatalf("staged Read mismatch: ok=%v got=%q", ok, string(got))
	}

	// Zero disk files and zero .last-prune before Commit!
	if files := listAllFiles(t, dir); len(files) != 0 {
		t.Fatalf("StagingCacheStore leaked disk writes before Commit: %v", files)
	}

	// Dropping a second staging instance without Commit leaves disk unchanged.
	abandoned := cache.NewStagingCacheStore(base)
	_ = abandoned.WriteAtomic("transcript", "abandoned", []byte(`{"offset":999}`))
	if files := listAllFiles(t, dir); len(files) != 0 {
		t.Fatalf("abandoned StagingCacheStore leaked disk writes: %v", files)
	}

	// Commit flushes all staged writes atomically to base.
	if err := staging.Commit(context.Background()); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	gotDisk, _, ok := base.Read("transcript", "session-a")
	if !ok || !bytes.Equal(gotDisk, []byte(`{"offset":100}`)) {
		t.Fatalf("base.Read after Commit failed: ok=%v got=%q", ok, string(gotDisk))
	}
	gotGit, _, ok := base.Read("git", "repo-a")
	if !ok || !bytes.Equal(gotGit, []byte(`{"branch":"main"}`)) {
		t.Fatalf("base.Read git after Commit failed: ok=%v got=%q", ok, string(gotGit))
	}
}

func TestReadOnlyCacheStoreRejectsAllWritesAndFileCacheRetainsTranscript14Days(t *testing.T) {
	dir := t.TempDir()
	base := cache.NewFileCache(dir)
	ro := cache.NewReadOnlyCacheStore(base)

	if !ro.IsReadOnly() {
		t.Fatalf("expected IsReadOnly() == true")
	}
	if err := ro.WriteAtomic("transcript", "should-not-write", []byte("data")); err != nil {
		t.Fatalf("ReadOnlyCacheStore.WriteAtomic should return nil no-op, got %v", err)
	}
	if err := ro.PruneOlderThan(time.Second); err != nil {
		t.Fatalf("ReadOnlyCacheStore.PruneOlderThan should return nil no-op, got %v", err)
	}
	if files := listAllFiles(t, dir); len(files) != 0 {
		t.Fatalf("ReadOnlyCacheStore mutated disk: %v", files)
	}

	// Populate FileCache with transcript (10d & 15d old) and git (10d old) entries.
	if err := base.WriteAtomic("transcript", "keep-10d", []byte("t10")); err != nil {
		t.Fatal(err)
	}
	if err := base.WriteAtomic("transcript", "drop-15d", []byte("t15")); err != nil {
		t.Fatal(err)
	}
	if err := base.WriteAtomic("git", "drop-git-10d", []byte("g10")); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	tenDaysAgo := now.Add(-10 * 24 * time.Hour)
	fifteenDaysAgo := now.Add(-15 * 24 * time.Hour)

	// Backdate each file according to its content tag.
	err := filepath.WalkDir(filepath.Join(dir, "buckets"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if d.Name() == ".last-prune" {
			// Backdate .last-prune so maybePrune triggers cleanly.
			_ = os.Chtimes(path, now.Add(-48*time.Hour), now.Add(-48*time.Hour))
			return nil
		}
		b, _ := os.ReadFile(path)
		switch string(b) {
		case "t10", "g10":
			_ = os.Chtimes(path, tenDaysAgo, tenDaysAgo)
		case "t15":
			_ = os.Chtimes(path, fifteenDaysAgo, fifteenDaysAgo)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	// Trigger prune via WriteAtomic -> maybePrune (7d defaultMaxAge, 14d for buckets/transcript/).
	if err := base.WriteAtomic("git", "fresh-trigger", []byte("fresh")); err != nil {
		t.Fatal(err)
	}

	if _, _, ok := base.Read("transcript", "keep-10d"); !ok {
		t.Errorf("10-day-old buckets/transcript/ entry was prematurely pruned (must retain 14d)")
	}
	if _, _, ok := base.Read("git", "drop-git-10d"); ok {
		t.Errorf("10-day-old buckets/git/ entry should have been pruned (>7d)")
	}
	if _, _, ok := base.Read("transcript", "drop-15d"); ok {
		t.Errorf("15-day-old buckets/transcript/ entry should have been pruned (>14d)")
	}
}
