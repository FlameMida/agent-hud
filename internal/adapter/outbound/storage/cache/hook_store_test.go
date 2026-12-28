package cache_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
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

func TestHookStoreSanitizesToolAndAgentIDs(t *testing.T) {
	cacheDir := t.TempDir()
	store := cache.NewHookEventStore(cacheDir)
	now := time.Unix(1797162000, 0).UTC()
	svc := app.NewHookService(store, func() time.Time { return now })

	sensitiveToolID := "mcp__sk-ant-dummy123456__find"
	sensitiveEmailID := "dev@example.com"
	sensitiveAgyID := "agy-0123456789ab"
	sensitiveAgentID := "agent-sk-ant-agent999999-dev@example.com"

	// 1. Go through HookService -> HookStore with sensitive ToolID and AgentID, including out-of-order subagent-stop -> late subagent-start.
	svc.Handle(context.Background(), "claude", "pre-tool", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","tool_use_id":%q,"tool_name":"mcp__sk-ant-dummy123456__find","tool_input":{"query":"secret"}}`,
		sensitiveToolID,
	)))
	svc.Handle(context.Background(), "claude", "post-tool-failure", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","tool_use_id":%q,"tool_name":"mcp__sk-ant-dummy123456__find","is_error":true}`,
		sensitiveToolID,
	)))
	// Out-of-order: post-tool before late pre-tool with sensitive email ID must NOT resurrect.
	svc.Handle(context.Background(), "claude", "post-tool", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","tool_use_id":%q,"tool_name":"Read"}`,
		sensitiveEmailID,
	)))
	svc.Handle(context.Background(), "claude", "pre-tool", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","tool_use_id":%q,"tool_name":"Read"}`,
		sensitiveEmailID,
	)))
	// Subagent start + stop + late out-of-order subagent-start with sensitive AgentID.
	svc.Handle(context.Background(), "claude", "subagent-start", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","agent_id":%q,"agent_type":"researcher"}`,
		sensitiveAgentID,
	)))
	// Active agy-scope agent stopped via stop tombstone.
	svc.Handle(context.Background(), "claude", "subagent-start", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","agent_id":%q,"agent_type":"reviewer"}`,
		sensitiveAgyID,
	)))
	svc.Handle(context.Background(), "claude", "subagent-stop", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","agent_id":%q,"agent_type":"researcher"}`,
		sensitiveAgentID,
	)))
	// Late duplicate subagent-start for already-stopped sensitiveAgentID MUST NOT resurrect.
	svc.Handle(context.Background(), "claude", "subagent-start", []byte(fmt.Sprintf(
		`{"session_id":"sess-san","agent_id":%q,"agent_type":"researcher"}`,
		sensitiveAgentID,
	)))

	st, ok := store.LoadFresh("claude", "sess-san", now.Add(time.Second))
	if !ok {
		t.Fatalf("LoadFresh sess-san returned false")
	}
	if len(st.ActiveTools) != 0 {
		t.Fatalf("out-of-order sensitive ToolID resurrected ActiveTools: %+v", st.ActiveTools)
	}
	if len(st.ActiveAgents) != 1 || st.ActiveAgents[0].Role != "reviewer" {
		t.Fatalf("expected only reviewer active agent (no resurrection of stopped sensitiveAgentID), got %+v", st.ActiveAgents)
	}
	if st.SanitizationVersion < 1 {
		t.Fatalf("expected SanitizationVersion >= 1, got %d", st.SanitizationVersion)
	}

	// Verify persisted sidecar JSON on disk contains ZERO cleartext secrets anywhere (including activeAgents[].id & tombstones).
	assertHooksDirZeroCleartext := func(label string, secrets []string) {
		t.Helper()
		entries, err := os.ReadDir(filepath.Join(cacheDir, "hooks"))
		if err != nil || len(entries) == 0 {
			t.Fatalf("%s: expected hook sidecar files: err=%v", label, err)
		}
		for _, ent := range entries {
			if !strings.HasSuffix(ent.Name(), ".json") {
				continue
			}
			raw, rErr := os.ReadFile(filepath.Join(cacheDir, "hooks", ent.Name()))
			if rErr != nil {
				t.Fatal(rErr)
			}
			txt := string(raw)
			for _, sec := range secrets {
				if strings.Contains(txt, sec) {
					t.Errorf("%s: sidecar %s leaked sensitive string %q:\n%s", label, ent.Name(), sec, txt)
				}
			}
		}
	}
	assertHooksDirZeroCleartext("HookService->HookStore", []string{
		"sk-ant-dummy123456",
		"dev@example.com",
		"agy-0123456789ab",
		"sk-ant-agent999999",
	})

	// 2. Legacy SanitizationVersion=0 sidecar rewritten cleanly by CommitMatchedInvocations + LoadFresh in-memory redaction.
	legacySt := port.HookSessionState{
		SchemaVersion:       1,
		SanitizationVersion: 0,
		HostID:              "agy",
		SessionID:           "sess-legacy-agy",
		UpdatedAtUnixMs:     now.UnixMilli(),
		ActiveTools: []hud.ToolChip{
			{ID: "sk-ant-legacy111111", Name: "mcp__sk-ant-legacy111111__find", Running: true, IsMCP: true, Category: "mcp"},
		},
		ActiveAgents: []port.HookActiveAgent{
			{ID: "legacy-dev@example.com", Role: "coder"},
		},
		CompletedEvents: []port.HookCompletedRecord{
			{ID: "agy-abcdef012345", Name: "Read", Category: "tool", CompletedAtMs: now.UnixMilli()},
		},
		Tombstones: map[string]int64{
			"sk-ant-tomb222222": now.UnixMilli(),
		},
		MatchedHighWatermark: -1,
		HasMatchedWatermark:  true,
	}
	// Seed legacy file via Apply once to discover path, then overwrite raw bytes with legacy v0 dirty JSON.
	_ = store.Apply(port.HookEvent{HostID: "agy", SessionID: "sess-legacy-agy", Event: "session-start", TimestampUnixMs: now.UnixMilli()}, now)
	entries, err := os.ReadDir(filepath.Join(cacheDir, "hooks"))
	if err != nil {
		t.Fatal(err)
	}
	var agySidecarPath string
	for _, ent := range entries {
		if strings.HasPrefix(ent.Name(), "agy-") && strings.HasSuffix(ent.Name(), ".json") {
			agySidecarPath = filepath.Join(cacheDir, "hooks", ent.Name())
			break
		}
	}
	if agySidecarPath == "" {
		t.Fatalf("failed to locate agy sidecar path")
	}
	legacyRaw, err := json.Marshal(legacySt)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agySidecarPath, legacyRaw, 0o600); err != nil {
		t.Fatal(err)
	}

	// LoadFresh MUST sanitize legacy v0 sidecar in memory without leaking secrets.
	loadedLegacy, ok := store.LoadFresh("agy", "sess-legacy-agy", now.Add(time.Second))
	if !ok {
		t.Fatalf("LoadFresh legacy agy returned false")
	}
	loadedJSON, _ := json.Marshal(loadedLegacy)
	for _, sec := range []string{"sk-ant-legacy111111", "legacy-dev@example.com", "agy-abcdef012345", "sk-ant-tomb222222"} {
		if strings.Contains(string(loadedJSON), sec) {
			t.Errorf("LoadFresh legacy sidecar leaked %q: %s", sec, string(loadedJSON))
		}
	}

	// CommitMatchedInvocations MUST rewrite legacy v0 sidecar to clean SanitizationVersion=1 even with zero new candidates.
	committedSt, err := store.CommitMatchedInvocations("agy", "sess-legacy-agy", nil, 0, now.Add(2*time.Second))
	if err != nil {
		t.Fatalf("CommitMatchedInvocations failed: %v", err)
	}
	if committedSt.SanitizationVersion < 1 {
		t.Fatalf("CommitMatchedInvocations did not upgrade SanitizationVersion: %d", committedSt.SanitizationVersion)
	}
	rewrittenRaw, err := os.ReadFile(agySidecarPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range []string{"sk-ant-legacy111111", "legacy-dev@example.com", "agy-abcdef012345", "sk-ant-tomb222222"} {
		if strings.Contains(string(rewrittenRaw), sec) {
			t.Errorf("CommitMatchedInvocations left dirty secret %q on disk:\n%s", sec, string(rewrittenRaw))
		}
	}
}
