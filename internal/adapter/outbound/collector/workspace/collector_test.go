package workspace_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/workspace"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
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

func TestWorkspaceCollectorExtractsRedactedMCPNames(t *testing.T) {
	wsDir := t.TempDir()
	cacheDir := t.TempDir()

	mcpJSON := `{
		"mcpServers": {
			"agent-hud": {"command": "agent-hud"},
			"context7": {"command": "npx"},
			"blender": {"command": "uvx"},
			"sk-ant-dummy123456": {"command": "x"},
			"dev@example.com": {"command": "y"},
			"agy-0123456789ab": {"command": "z"}
		}
	}`
	if err := os.WriteFile(filepath.Join(wsDir, ".mcp.json"), []byte(mcpJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	fc := cache.NewFileCache(cacheDir)
	col := workspace.NewCollector(fc)
	st := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: wsDir}}
	if err := col.Collect(context.Background(), &st); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	if st.MCP == nil || len(st.MCP.ConfiguredServers) == 0 {
		t.Fatalf("expected non-empty MCP.ConfiguredServers, got %+v", st.MCP)
	}

	joined := strings.Join(st.MCP.ConfiguredServers, ",")
	if strings.Contains(strings.ToLower(joined), "agent-hud") {
		t.Fatalf("agent-hud must be filtered from ConfiguredServers, got %v", st.MCP.ConfiguredServers)
	}
	for _, want := range []string{"blender", "context7"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("ConfiguredServers %v missing %q", st.MCP.ConfiguredServers, want)
		}
	}
	for _, secret := range []string{"sk-ant-dummy123456", "dev@example.com", "agy-0123456789ab"} {
		if strings.Contains(joined, secret) {
			t.Fatalf("ConfiguredServers leaked secret %q: %v", secret, st.MCP.ConfiguredServers)
		}
	}

	// Verify persisted workspace cache bytes on disk contain ZERO cleartext secrets and exclude agent-hud.
	foundCacheFile := false
	_ = filepath.WalkDir(filepath.Join(cacheDir, "buckets", "workspace"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		foundCacheFile = true
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatal(rErr)
		}
		text := string(raw)
		for _, forbid := range []string{"sk-ant-dummy123456", "dev@example.com", "agy-0123456789ab", "agent-hud"} {
			if strings.Contains(text, forbid) {
				t.Errorf("persisted workspace cache leaked %q:\n%s", forbid, text)
			}
		}
		return nil
	})
	if !foundCacheFile {
		t.Fatalf("expected persisted workspace cache file in %s", cacheDir)
	}
}

func TestBoundedWorkspaceConfig(t *testing.T) {
	wsDir := t.TempDir()
	mcpPrefix := `{"mcpServers":{"context7":{"command":"npx"}}}`
	mcpOversized := mcpPrefix + strings.Repeat(" ", int(paths.MaxConfigFileBytes)-len(mcpPrefix)+1)
	if err := os.WriteFile(filepath.Join(wsDir, ".mcp.json"), []byte(mcpOversized), 0o600); err != nil {
		t.Fatal(err)
	}
	claudeDir := filepath.Join(wsDir, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	hooksPrefix := `{"hooks":{"PreToolUse":[{}]}}`
	hooksOversized := hooksPrefix + strings.Repeat(" ", int(paths.MaxConfigFileBytes)-len(hooksPrefix)+1)
	if err := os.WriteFile(filepath.Join(claudeDir, "settings.json"), []byte(hooksOversized), 0o600); err != nil {
		t.Fatal(err)
	}

	col := workspace.NewCollector(nil)
	st := hud.CanonicalState{Workspace: hud.WorkspaceInfo{CWD: wsDir}}
	if err := col.Collect(context.Background(), &st); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if st.MCP != nil && st.MCP.ServerCount > 0 {
		t.Fatalf("oversized >4MiB .mcp.json was not ignored: %+v", st.MCP)
	}
	if st.Env != nil && st.Env.HookCount > 0 {
		t.Fatalf("oversized >4MiB .claude/settings.json was not ignored: %+v", st.Env)
	}
}
