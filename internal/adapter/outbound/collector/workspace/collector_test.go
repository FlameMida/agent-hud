package workspace_test

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestWorkspaceTrailingSpaceAndAbsCWDCacheIsolation(t *testing.T) {
	base := t.TempDir()
	if runtime.GOOS != "windows" {
		dirSpace := filepath.Join(base, "repo ")
		dirNoSpace := filepath.Join(base, "repo")
		if err := os.MkdirAll(dirSpace, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(dirNoSpace, 0o700); err != nil {
			t.Fatal(err)
		}
		// Trailing-space dir has 1 rule file; non-space dir has 2 rule files.
		if err := os.WriteFile(filepath.Join(dirSpace, "CLAUDE.md"), []byte("# space\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirNoSpace, "CLAUDE.md"), []byte("# main1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirNoSpace, "AGENTS.md"), []byte("# main2\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(t.TempDir())
		col := workspace.NewCollector(fc)

		// 1. Cold collection must distinguish "repo " (1 rule) vs "repo" (2 rules).
		stSpace := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirSpace}}
		if err := col.Collect(context.Background(), &stSpace); err != nil {
			t.Fatalf("Collect(dirSpace): %v", err)
		}
		if stSpace.Env == nil || stSpace.Env.RuleFiles != 1 {
			t.Fatalf("cold dirSpace RuleFiles = %+v, want 1", stSpace.Env)
		}

		stNoSpace := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirNoSpace}}
		if err := col.Collect(context.Background(), &stNoSpace); err != nil {
			t.Fatalf("Collect(dirNoSpace): %v", err)
		}
		if stNoSpace.Env == nil || stNoSpace.Env.RuleFiles != 2 {
			t.Fatalf("cold dirNoSpace RuleFiles = %+v, want 2", stNoSpace.Env)
		}

		// 2. SWR warm hits must also keep "repo " and "repo" strictly isolated.
		now := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
		swr := app.NewSWRCoordinator(nil, func() time.Time { return now })
		t.Cleanup(func() { _ = swr.Close(context.Background()) })

		res1, ok := swr.Collect(context.Background(), col, hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirSpace}}, false)
		if !ok || res1.Env == nil || res1.Env.RuleFiles != 1 {
			t.Fatalf("SWR cold dirSpace = ok:%v env:%+v, want 1", ok, res1.Env)
		}
		res2, ok := swr.Collect(context.Background(), col, hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirNoSpace}}, false)
		if !ok || res2.Env == nil || res2.Env.RuleFiles != 2 {
			t.Fatalf("SWR cold dirNoSpace = ok:%v env:%+v, want 2", ok, res2.Env)
		}
		// Warm hit check for both.
		res1Warm, ok := swr.Collect(context.Background(), col, hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirSpace}}, true)
		if !ok || res1Warm.Env == nil || res1Warm.Env.RuleFiles != 1 {
			t.Fatalf("SWR warm dirSpace = ok:%v env:%+v, want 1", ok, res1Warm.Env)
		}
		res2Warm, ok := swr.Collect(context.Background(), col, hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: dirNoSpace}}, true)
		if !ok || res2Warm.Env == nil || res2Warm.Env.RuleFiles != 2 {
			t.Fatalf("SWR warm dirNoSpace = ok:%v env:%+v, want 2", ok, res2Warm.Env)
		}
	}

	// 3. Shared FileCache across two working directories using relative CWD="." within 2s TTL must not collide on SHA256(".").
	projA := filepath.Join(base, "projectA")
	projB := filepath.Join(base, "projectB")
	if err := os.MkdirAll(projA, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(projB, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projA, "CLAUDE.md"), []byte("# A\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projB, "CLAUDE.md"), []byte("# B1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projB, "GEMINI.md"), []byte("# B2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	origWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	sharedFC := cache.NewFileCache(t.TempDir())
	colA := workspace.NewCollector(sharedFC)
	colB := workspace.NewCollector(sharedFC)

	if err := os.Chdir(projA); err != nil {
		t.Fatal(err)
	}
	stA := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: "."}}
	if err := colA.Collect(context.Background(), &stA); err != nil {
		t.Fatalf("Collect projA dot: %v", err)
	}
	if stA.Env == nil || stA.Env.RuleFiles != 1 {
		t.Fatalf("projA dot RuleFiles = %+v, want 1", stA.Env)
	}

	if err := os.Chdir(projB); err != nil {
		t.Fatal(err)
	}
	stB := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: "."}}
	if err := colB.Collect(context.Background(), &stB); err != nil {
		t.Fatalf("Collect projB dot: %v", err)
	}
	if stB.Env == nil || stB.Env.RuleFiles != 2 {
		t.Fatalf("projB dot RuleFiles = %+v, want 2 (must not collide with projA cache entry for '.')", stB.Env)
	}
}
