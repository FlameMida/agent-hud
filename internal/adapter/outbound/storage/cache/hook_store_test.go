package cache_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestHookStoreConcurrentProcessesNoLostUpdatesAndTombstonePreventsResurrection(t *testing.T) {
	cacheDir := t.TempDir()
	store := cache.NewHookEventStore(cacheDir)
	now := time.Unix(1797160000, 0)

	// 1. 4 concurrent goroutines applying distinct post-tool events for the same session -> exact +4 count, zero lost updates.
	var wg sync.WaitGroup
	for i := 1; i <= 4; i++ {
		wg.Add(1)
		id := fmt.Sprintf("tool-%d", i)
		go func(idx int, toolID string) {
			defer wg.Done()
			ev := port.HookEvent{
				HostID:          "claude",
				SessionID:       "sess-concurrent",
				Event:           "post-tool",
				TimestampUnixMs: now.UnixMilli() + int64(idx*10),
				ToolID:          toolID,
				ToolName:        "Bash",
				Target:          "curl -H 'Authorization: Bearer sk-secret123456' dev@example.com",
				Category:        "tool",
			}
			if err := store.Apply(ev, now); err != nil {
				t.Errorf("Apply(%s) failed: %v", toolID, err)
			}
		}(i, id)
	}
	wg.Wait()

	st, ok := store.LoadFresh("claude", "sess-concurrent", now.Add(time.Second))
	if !ok {
		t.Fatalf("LoadFresh returned ok=false")
	}
	if st.ToolsCompleted != 4 {
		t.Fatalf("ToolsCompleted = %d, want 4 (lost concurrent updates!)", st.ToolsCompleted)
	}

	// 2. Out-of-order tombstone guard: post-tool(id="x1") arrives BEFORE late pre-tool(id="x1") -> x1 MUST NOT resurrect as active.
	if err := store.Apply(port.HookEvent{
		HostID:          "claude",
		SessionID:       "sess-concurrent",
		Event:           "post-tool",
		TimestampUnixMs: now.UnixMilli() + 1000,
		ToolID:          "x1",
		ToolName:        "Read",
		Category:        "tool",
	}, now.Add(time.Second)); err != nil {
		t.Fatalf("post-tool x1: %v", err)
	}
	if err := store.Apply(port.HookEvent{
		HostID:          "claude",
		SessionID:       "sess-concurrent",
		Event:           "pre-tool",
		TimestampUnixMs: now.UnixMilli() + 900,
		ToolID:          "x1",
		ToolName:        "Read",
		Category:        "tool",
	}, now.Add(time.Second)); err != nil {
		t.Fatalf("late pre-tool x1: %v", err)
	}

	st2, ok := store.LoadFresh("claude", "sess-concurrent", now.Add(2*time.Second))
	if !ok {
		t.Fatalf("LoadFresh after tombstone failed")
	}
	if len(st2.ActiveTools) != 0 {
		t.Fatalf("late pre-tool resurrected completed tool x1: %+v", st2.ActiveTools)
	}
	if st2.ToolsCompleted != 5 {
		t.Fatalf("ToolsCompleted = %d, want 5", st2.ToolsCompleted)
	}

	// 3. Scan persisted sidecar file on disk: MUST NOT contain raw secret or email.
	hooksDir := filepath.Join(cacheDir, "hooks")
	entries, err := os.ReadDir(hooksDir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("expected sidecar file in %s: err=%v", hooksDir, err)
	}
	for _, ent := range entries {
		if !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(hooksDir, ent.Name()))
		if rErr != nil {
			t.Fatal(rErr)
		}
		text := string(raw)
		for _, secret := range []string{"sk-secret123456", "dev@example.com"} {
			if strings.Contains(text, secret) {
				t.Errorf("persisted hook sidecar leaked sensitive string %q:\n%s", secret, text)
			}
		}
	}
}

func TestHookStoreHighContentionSameSessionPreservesAllUpdates(t *testing.T) {
	cacheDir := t.TempDir()
	store := cache.NewHookEventStore(cacheDir)
	now := time.Unix(1797161000, 0)

	const workers = 16
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 1; i <= workers; i++ {
		wg.Add(1)
		id := fmt.Sprintf("burst-tool-%d", i)
		go func(idx int, toolID string) {
			defer wg.Done()
			<-start
			ev := port.HookEvent{
				HostID:          "claude",
				SessionID:       "sess-burst",
				Event:           "post-tool",
				TimestampUnixMs: now.UnixMilli() + int64(idx*5),
				ToolID:          toolID,
				ToolName:        "Read",
				Category:        "tool",
			}
			if err := store.Apply(ev, now); err != nil {
				t.Errorf("Apply(%s) failed: %v", toolID, err)
			}
		}(i, id)
	}
	close(start)
	wg.Wait()

	st, ok := store.LoadFresh("claude", "sess-burst", now.Add(time.Second))
	if !ok {
		t.Fatalf("LoadFresh returned ok=false")
	}
	if st.ToolsCompleted != workers {
		t.Fatalf("ToolsCompleted = %d, want %d (dropped concurrent hook updates)", st.ToolsCompleted, workers)
	}
}
