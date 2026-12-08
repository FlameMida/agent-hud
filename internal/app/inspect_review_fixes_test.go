package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

func TestReviewFixesInspectNoDoubleMCPErrorAndExpiredSnapshotFilter(t *testing.T) {
	tmp := t.TempDir()
	cacheDir := filepath.Join(tmp, "cache")
	fileCache := cache.NewFileCache(cacheDir)
	sessionSnap := cache.NewSessionSnapshotStore(cacheDir)
	ledger := cache.NewCostLedger(cacheDir)
	quotaSnap := cache.NewQuotaSnapshotStore(cacheDir, 5*time.Minute)

	// Transcript with 2 MCP errors and 1 TodoWrite item.
	tp := filepath.Join(tmp, "sess.jsonl")
	lines := `{"type":"assistant","timestamp":"2026-12-07T10:00:00Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"m1","name":"mcp__demo__a","input":{}},{"type":"tool_use","id":"m2","name":"mcp__demo__b","input":{}},{"type":"tool_use","id":"t1","name":"TodoWrite","input":{"todos":[{"content":"Step 1","status":"in_progress"}]}}]}}` + "\n" +
		`{"type":"user","timestamp":"2026-12-07T10:00:01Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"m1","is_error":true},{"type":"tool_result","tool_use_id":"m2","is_error":true}]}}` + "\n"
	if err := os.WriteFile(tp, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	now := time.Now()
	// Snapshot already contains MCP.ErrorCount = 2 and Tasks Done=0/1.
	if err := sessionSnap.SaveIfChanged(port.SessionSnapshot{
		HostID:    "claude",
		SessionID: "mcp-s1",
		CWD:       tmp,
		State: hud.CanonicalState{
			HostID: "claude",
			Workspace: hud.WorkspaceInfo{
				CWD:            tmp,
				SessionID:      "mcp-s1",
				TranscriptPath: tp,
			},
			MCP:   &hud.MCPInfo{ServerCount: 1, ErrorCount: 2},
			Tasks: &hud.TaskCounts{Done: 0, Total: 1, Items: []hud.TaskItem{{Text: "Step 1", Done: false}}},
		},
	}, now); err != nil {
		t.Fatal(err)
	}

	// Update transcript so Step 1 becomes completed.
	updatedLines := lines + `{"type":"assistant","timestamp":"2026-12-07T10:00:05Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"TodoWrite","input":{"todos":[{"content":"Step 1","status":"completed"}]}}]}}` + "\n"
	if err := os.WriteFile(tp, []byte(updatedLines), 0o600); err != nil {
		t.Fatal(err)
	}

	inspectSvc := app.NewInspectService(sessionSnap, []port.Collector{transcript.NewCollector(fileCache)}, ledger, quotaSnap)
	rep, err := inspectSvc.Inspect(context.Background(), port.InspectRequest{CWD: tmp})
	if err != nil {
		t.Fatal(err)
	}
	if rep.State.MCP == nil || rep.State.MCP.ErrorCount != 2 {
		t.Fatalf("expected MCP.ErrorCount to stay 2 (not doubled to 4), got %+v", rep.State.MCP)
	}
	if rep.State.Tasks == nil || rep.State.Tasks.Done != 1 || !rep.State.Tasks.Items[0].Done {
		t.Fatalf("expected supplemented transcript TodoWrite progress Done=1, got %+v", rep.State.Tasks)
	}

	// Expired (>24h) snapshot MUST be ignored by LoadLatest just like List.
	expiredDir := filepath.Join(tmp, "expired-cache")
	expSnap := cache.NewSessionSnapshotStore(expiredDir)
	if err := expSnap.SaveIfChanged(port.SessionSnapshot{
		HostID:    "claude",
		SessionID: "old-s1",
		State:     hud.CanonicalState{HostID: "claude"},
	}, time.Now().Add(-30*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, ok := expSnap.LoadLatest("claude", "old-s1"); ok {
		t.Fatalf("expected LoadLatest to filter out >24h expired snapshot")
	}
}
