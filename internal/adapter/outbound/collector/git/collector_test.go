package git_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	gitcol "github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/git"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func runGitCmd(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
}

func TestMalformedInputOrGitTimeoutDegradesZeroExitWithoutIndexLock(t *testing.T) {
	// 1. Real temp Git repo with staged (+), modified (!), untracked (?) files, cache hit, and index invalidation.
	repoDir := t.TempDir()
	runGitCmd(t, repoDir, "init", "-b", "feat/safe-git")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatalf("write base.txt: %v", err)
	}
	runGitCmd(t, repoDir, "add", "base.txt")
	runGitCmd(t, repoDir, "commit", "-m", "initial")

	// Create staged file (+), modified tracked file (!), untracked file (?).
	if err := os.WriteFile(filepath.Join(repoDir, "staged.txt"), []byte("a\nb\nc\n"), 0o600); err != nil {
		t.Fatalf("write staged.txt: %v", err)
	}
	runGitCmd(t, repoDir, "add", "staged.txt")
	if err := os.WriteFile(filepath.Join(repoDir, "base.txt"), []byte("line1\nchanged\nextra\n"), 0o600); err != nil {
		t.Fatalf("modify base.txt: %v", err)
	}
	if err := os.WriteFile(filepath.Join(repoDir, "untracked.txt"), []byte("u\n"), 0o600); err != nil {
		t.Fatalf("write untracked.txt: %v", err)
	}

	fc := cache.NewFileCache(t.TempDir())
	var execCalls atomic.Int32
	col := gitcol.NewCollector(fc, 200*time.Millisecond,
		gitcol.WithTTL(2*time.Second),
		gitcol.WithExecHook(func(_ []string) {
			execCalls.Add(1)
		}),
	)

	state1 := &hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repoDir}}
	if err := col.Collect(context.Background(), state1); err != nil {
		t.Fatalf("first Collect failed: %v", err)
	}
	if state1.Git == nil {
		t.Fatalf("expected non-nil state.Git on first Collect")
	}
	if state1.Git.Branch != "feat/safe-git" {
		t.Errorf("Branch = %q, want feat/safe-git", state1.Git.Branch)
	}
	if state1.Git.Staged != 1 || state1.Git.Modified != 1 || state1.Git.Untracked != 1 {
		t.Errorf("counts = (+%d !%d ?%d), want (+1 !1 ?1)", state1.Git.Staged, state1.Git.Modified, state1.Git.Untracked)
	}
	if state1.Git.AddedLines <= 0 {
		t.Errorf("expected AddedLines > 0, got %d", state1.Git.AddedLines)
	}
	if _, err := os.Stat(filepath.Join(repoDir, ".git", "index.lock")); !os.IsNotExist(err) {
		t.Errorf(".git/index.lock must not exist after Collect")
	}

	callsAfterFirst := execCalls.Load()
	if callsAfterFirst == 0 {
		t.Fatalf("expected git to be invoked on first Collect")
	}

	// Second Collect within 2s TTL without index changes must hit cache (0 additional git calls).
	state2 := &hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repoDir}}
	if err := col.Collect(context.Background(), state2); err != nil {
		t.Fatalf("second Collect failed: %v", err)
	}
	if execCalls.Load() != callsAfterFirst {
		t.Errorf("expected cache hit with 0 extra git calls; calls went from %d to %d", callsAfterFirst, execCalls.Load())
	}
	if state2.Git == nil || state2.Git.Branch != "feat/safe-git" {
		t.Errorf("cached Git info mismatch: %+v", state2.Git)
	}

	// Stage a new file to mutate .git/index -> cache must invalidate immediately even within 2s TTL.
	if err := os.WriteFile(filepath.Join(repoDir, "staged2.txt"), []byte("hello\n"), 0o600); err != nil {
		t.Fatalf("write staged2.txt: %v", err)
	}
	runGitCmd(t, repoDir, "add", "staged2.txt")

	state3 := &hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repoDir}}
	if err := col.Collect(context.Background(), state3); err != nil {
		t.Fatalf("third Collect after index change failed: %v", err)
	}
	if execCalls.Load() <= callsAfterFirst {
		t.Errorf("expected cache invalidation after .git/index change, git calls remained %d", execCalls.Load())
	}
	if state3.Git == nil || state3.Git.Staged != 2 {
		t.Errorf("expected Staged == 2 after staging staged2.txt, got %+v", state3.Git)
	}

	// 2. Slow fake git executable sleeping 2s with 200ms timeout must degrade in <500ms and read .git/HEAD branch.
	if runtime.GOOS != "windows" {
		slowGit := filepath.Join(t.TempDir(), "slow-git")
		script := "#!/bin/sh\nsleep 2\n"
		if err := os.WriteFile(slowGit, []byte(script), 0o700); err != nil {
			t.Fatalf("write slow-git: %v", err)
		}

		slowCol := gitcol.NewCollector(cache.NewFileCache(t.TempDir()), 200*time.Millisecond,
			gitcol.WithGitBinary(slowGit),
		)
		start := time.Now()
		stateSlow := &hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repoDir}}
		err := slowCol.Collect(context.Background(), stateSlow)
		elapsed := time.Since(start)

		if err != nil {
			t.Fatalf("timeout Collect should degrade gracefully without fatal error, got: %v", err)
		}
		if elapsed >= 500*time.Millisecond {
			t.Errorf("timeout Collect took %v, expected < 500ms", elapsed)
		}
		if stateSlow.Git == nil || stateSlow.Git.Branch != "feat/safe-git" {
			t.Errorf("expected fallback .git/HEAD branch 'feat/safe-git', got %+v", stateSlow.Git)
		}
	}
}

func TestGitCollectorConcurrentStatusAndDiffWithCleanEarlyReturn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell wrapper fake git test runs on POSIX")
	}

	repoDir := t.TempDir()
	runGitCmd(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "a.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatalf("write a.txt: %v", err)
	}
	runGitCmd(t, repoDir, "add", "a.txt")
	runGitCmd(t, repoDir, "commit", "-m", "init")
	// Stage a new file so lock-free git diff-index --numstat HEAD reports AddedLines == 2.
	if err := os.WriteFile(filepath.Join(repoDir, "b.txt"), []byte("two\nthree\n"), 0o600); err != nil {
		t.Fatalf("write b.txt: %v", err)
	}
	runGitCmd(t, repoDir, "add", "b.txt")

	// Fake git wrapper that sleeps 150ms per subcommand and emits deterministic porcelain/numstat output
	// (no real git/xcrun overhead). Sequential execution takes >= 300ms; concurrent finishes in ~155-200ms.
	delayGit := filepath.Join(t.TempDir(), "delay-git")
	script := `#!/bin/sh
sleep 0.15
for arg in "$@"; do
  case "$arg" in
    status)
      printf '# branch.head main\n1 A. N... 000000 100644 100644 0000000000000000000000000000000000000000 1111111111111111111111111111111111111111 b.txt\n'
      exit 0
      ;;
    diff-index)
      printf '2\t0\tb.txt\n'
      exit 0
      ;;
  esac
done
`
	if err := os.WriteFile(delayGit, []byte(script), 0o700); err != nil {
		t.Fatalf("write delay-git: %v", err)
	}
	// Warm OS script execution cache once (macOS first-exec EndpointSecurity scan can add ~300ms).
	_ = exec.Command(delayGit).Run()

	var firstStart, secondStart atomic.Int64
	col := gitcol.NewCollector(cache.NewFileCache(t.TempDir()), 700*time.Millisecond,
		gitcol.WithGitBinary(delayGit),
		gitcol.WithExecHook(func(_ []string) {
			now := time.Now().UnixNano()
			if !firstStart.CompareAndSwap(0, now) {
				secondStart.CompareAndSwap(0, now)
			}
		}),
	)
	start := time.Now()
	st := &hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: repoDir}}
	if err := col.Collect(context.Background(), st); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	elapsed := time.Since(start)
	if st.Git == nil || st.Git.Branch != "main" || st.Git.Staged != 1 || st.Git.AddedLines != 2 {
		t.Fatalf("unexpected Git info: %+v", st.Git)
	}
	t1, t2 := firstStart.Load(), secondStart.Load()
	if t1 == 0 || t2 == 0 {
		t.Fatalf("expected both status and diff-index to be invoked concurrently (t1=%d, t2=%d)", t1, t2)
	}
	delta := time.Duration(t2 - t1)
	if delta < 0 {
		delta = -delta
	}
	if delta >= 120*time.Millisecond {
		t.Errorf("expected status and diff-index to launch concurrently (delta < 120ms), got delta=%v (total=%v)", delta, elapsed)
	}
	if elapsed >= 290*time.Millisecond {
		t.Errorf("expected concurrent status+diff-index < 290ms (each 150ms), took %v", elapsed)
	}
}
