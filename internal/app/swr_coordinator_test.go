package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

type scriptedStatusCollector struct {
	name       string
	requiredBy []string
	calls      atomic.Int32
	fn         func(ctx context.Context, call int32, st *hud.CanonicalState) (port.CollectStatus, error)
}

func (s *scriptedStatusCollector) Name() string         { return s.name }
func (s *scriptedStatusCollector) RequiredBy() []string { return s.requiredBy }
func (s *scriptedStatusCollector) Collect(ctx context.Context, st *hud.CanonicalState) error {
	_, err := s.CollectWithStatus(ctx, st)
	return err
}
func (s *scriptedStatusCollector) CollectWithStatus(ctx context.Context, st *hud.CanonicalState) (port.CollectStatus, error) {
	n := s.calls.Add(1)
	return s.fn(ctx, n, st)
}

func TestSWRDomainScopedCircuitBreakerAndColdFirstProbe(t *testing.T) {
	tmp := t.TempDir()
	// Create a fake git repository with two subdirectories representing two distinct sessions.
	repoRoot := filepath.Join(tmp, "my-repo")
	subA := filepath.Join(repoRoot, "pkg", "a")
	subB := filepath.Join(repoRoot, "pkg", "b")
	if err := os.MkdirAll(filepath.Join(repoRoot, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(subB, 0o700); err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	// 1. Cold miss executes foreground probe and shares cache across different sessions in the SAME repoRoot.
	coldCol := &scriptedStatusCollector{
		name:       "git",
		requiredBy: []string{"git"},
		fn: func(_ context.Context, _ int32, st *hud.CanonicalState) (port.CollectStatus, error) {
			st.Git = &hud.GitInfo{Branch: "main-cold-ok"}
			return port.CollectStatusOK, nil
		},
	}
	swr := app.NewSWRCoordinator([]port.Collector{coldCol}, clock)
	defer func() { _ = swr.Close(context.Background()) }()

	resA, okA := swr.Collect(context.Background(), coldCol, hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{CWD: subA, SessionID: "sess-a"},
	}, false)
	if !okA || resA.Git == nil || resA.Git.Branch != "main-cold-ok" {
		t.Fatalf("cold first probe expected main-cold-ok, got ok=%v git=%+v", okA, resA.Git)
	}

	// Second session in subB of the SAME repoRoot MUST hit fresh SWR cache (0 additional probes).
	resB, okB := swr.Collect(context.Background(), coldCol, hud.CanonicalState{
		HostID:    "codex",
		Workspace: hud.WorkspaceInfo{CWD: subB, SessionID: "sess-b"},
	}, false)
	if !okB || resB.Git == nil || resB.Git.Branch != "main-cold-ok" {
		t.Fatalf("shared repoRoot fresh hit expected main-cold-ok, got ok=%v git=%+v", okB, resB.Git)
	}
	if coldCol.calls.Load() != 1 {
		t.Fatalf("expected 1 probe shared across subA and subB of same repoRoot, got %d", coldCol.calls.Load())
	}

	// 2. Non-failure statuses (StatusDegraded, StatusEmptyOrUnsupported) MUST NOT trip the circuit breaker.
	degradedCol := &scriptedStatusCollector{
		name:       "git",
		requiredBy: []string{"git"},
		fn: func(_ context.Context, call int32, st *hud.CanonicalState) (port.CollectStatus, error) {
			if call%2 == 1 {
				return port.CollectStatusEmptyOrUnsupported, nil
			}
			st.Git = &hud.GitInfo{Branch: "degraded"}
			return port.CollectStatusDegraded, nil
		},
	}
	swrDeg := app.NewSWRCoordinator([]port.Collector{degradedCol}, clock)
	defer func() { _ = swrDeg.Close(context.Background()) }()

	nonGitDir := filepath.Join(tmp, "not-a-repo")
	_ = os.MkdirAll(nonGitDir, 0o700)
	for i := 0; i < 5; i++ {
		now = now.Add(65 * time.Second) // advance past maxStale=60s so each call runs a foreground probe
		_, _ = swrDeg.Collect(context.Background(), degradedCol, hud.CanonicalState{
			Workspace: hud.WorkspaceInfo{CWD: nonGitDir},
		}, false)
	}
	if degradedCol.calls.Load() != 5 {
		t.Fatalf("benign EmptyOrUnsupported/Degraded MUST NOT trip breaker; calls=%d, want 5", degradedCol.calls.Load())
	}

	// 3. 3 consecutive StatusFailedOrTimeout on the same repoRoot opens 30s circuit breaker ->
	//    4th call skips immediately with 0 probes; after 30s single half-open probe recovers!
	failRepo := filepath.Join(tmp, "flaky-repo")
	_ = os.MkdirAll(filepath.Join(failRepo, ".git"), 0o700)
	flakyCol := &scriptedStatusCollector{
		name:       "git",
		requiredBy: []string{"git"},
		fn: func(_ context.Context, call int32, st *hud.CanonicalState) (port.CollectStatus, error) {
			if call <= 3 {
				return port.CollectStatusFailedOrTimeout, errors.New("git timeout")
			}
			st.Git = &hud.GitInfo{Branch: "recovered-branch"}
			return port.CollectStatusOK, nil
		},
	}
	swrFail := app.NewSWRCoordinator([]port.Collector{flakyCol}, clock)
	defer func() { _ = swrFail.Close(context.Background()) }()

	for i := 0; i < 3; i++ {
		_, _ = swrFail.Collect(context.Background(), flakyCol, hud.CanonicalState{
			Workspace: hud.WorkspaceInfo{CWD: failRepo},
		}, false)
	}
	if flakyCol.calls.Load() != 3 {
		t.Fatalf("expected 3 failure probes, got %d", flakyCol.calls.Load())
	}

	// 4th call within 30s cooldown MUST skip probe immediately (calls stays 3).
	now = now.Add(10 * time.Second)
	_, okSkip := swrFail.Collect(context.Background(), flakyCol, hud.CanonicalState{
		Workspace: hud.WorkspaceInfo{CWD: failRepo},
	}, false)
	if okSkip {
		t.Fatalf("expected circuit-open skip with no cached data")
	}
	if flakyCol.calls.Load() != 3 {
		t.Fatalf("expected 0 probes during 30s circuit cooldown, got %d", flakyCol.calls.Load())
	}

	// Advance past 30s cooldown -> single half-open probe succeeds and recovers!
	now = now.Add(25 * time.Second)
	resRec, okRec := swrFail.Collect(context.Background(), flakyCol, hud.CanonicalState{
		Workspace: hud.WorkspaceInfo{CWD: failRepo},
	}, false)
	if !okRec || resRec.Git == nil || resRec.Git.Branch != "recovered-branch" {
		t.Fatalf("expected half-open probe recovery to recovered-branch, got ok=%v git=%+v", okRec, resRec.Git)
	}
	if flakyCol.calls.Load() != 4 {
		t.Fatalf("expected exactly 1 half-open recovery probe (total 4), got %d", flakyCol.calls.Load())
	}
}
