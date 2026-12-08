package git_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	gitcol "github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestGitCollectorConcurrentSameRepoSingleflight(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test User"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"add", "README.md"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v (%s)", args, err, string(out))
		}
	}

	var statusCalls atomic.Int64
	col := gitcol.NewCollector(
		cache.NewFileCache(t.TempDir()),
		2*time.Second,
		gitcol.WithExecHook(func(args []string) {
			for _, a := range args {
				if a == "status" {
					statusCalls.Add(1)
					time.Sleep(40 * time.Millisecond)
					break
				}
			}
		}),
	)

	const workers = 3
	states := make([]hud.CanonicalState, workers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		states[i] = hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repo}}
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			<-start
			_ = col.Collect(context.Background(), &states[idx])
		}(i)
	}
	close(start)
	wg.Wait()

	if got := statusCalls.Load(); got != 1 {
		t.Fatalf("concurrent git status calls = %d, want 1 (singleflight dedup)", got)
	}
	for i, st := range states {
		if st.Git == nil || st.Git.Branch != "main" {
			t.Fatalf("worker %d git state = %+v, want branch main", i, st.Git)
		}
	}
}
