package transcript_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestAgyTranscriptCliPathCorrectionPlannerResponseAndTraversalGuard(t *testing.T) {
	home := t.TempDir()
	sessionID := "conv-abc-123"
	realTranscript := filepath.Join(home, ".gemini", "antigravity-cli", "brain", sessionID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(realTranscript), 0o700); err != nil {
		t.Fatal(err)
	}
	plannerLine := `{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-13T10:00:00.500Z","model":"MODEL_GOOGLE_GEMINI_INTERNAL_BYOM","input_tokens":3278,"cache_read_tokens":36923,"cache_write_tokens":0,"output_tokens":512,"tool_calls":[]}` + "\n"
	if err := os.WriteFile(realTranscript, []byte(plannerLine), 0o600); err != nil {
		t.Fatal(err)
	}

	env := map[string]string{"HOME": home}
	fc := cache.NewFileCache(t.TempDir())
	col := transcript.NewCollector(fc, transcript.WithEnv(env))

	// 1. Stdin passes missing "-cli" path (~/.gemini/antigravity/brain/...) -> must auto-correct to ~/.gemini/antigravity-cli/...
	missingCliPath := filepath.Join(home, ".gemini", "antigravity", "brain", sessionID, ".system_generated", "logs", "transcript.jsonl")
	st := &hud.CanonicalState{
		HostID: "agy",
		Model:  hud.ModelInfo{ID: "MODEL_GOOGLE_GEMINI_INTERNAL_BYOM"},
		Workspace: hud.WorkspaceInfo{
			TranscriptPath: missingCliPath,
			SessionID:      sessionID,
		},
	}
	if err := col.Collect(context.Background(), st); err != nil {
		t.Fatalf("Collect agy failed: %v", err)
	}
	if st.Context.Used != 40201 {
		t.Errorf("Context.Used = %d, want 40201 (3278+36923)", st.Context.Used)
	}
	if !st.Context.HasLimit || st.Context.Limit != 1_000_000 {
		t.Errorf("Context.Limit = %d (HasLimit=%v), want 1000000", st.Context.Limit, st.Context.HasLimit)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 4.0 {
		t.Errorf("Context.UsedPct = %.1f (HasPct=%v), want 4.0", st.Context.UsedPct, st.Context.HasPct)
	}
	if st.BillingMode != "api" {
		t.Errorf("BillingMode = %q, want api from MODEL_GOOGLE_GEMINI_INTERNAL_BYOM", st.BillingMode)
	}

	// 1b. Cross-family mismatch (active gemini-4-neon vs planner MODEL_GOOGLE_GEMINI_INTERNAL_BYOM):
	//     MUST reject context backfill while independently preserving BYOM BillingMode="api" & Quotas=nil.
	stMismatch := &hud.CanonicalState{
		HostID: "agy",
		Model:  hud.ModelInfo{ID: "magpie/google/models/gemini-4-neon"},
		Quotas: []hud.QuotaBucket{{ID: "5h", Label: "5h"}},
		Workspace: hud.WorkspaceInfo{
			TranscriptPath: missingCliPath,
			SessionID:      sessionID,
		},
	}
	if err := col.Collect(context.Background(), stMismatch); err != nil {
		t.Fatalf("Collect agy mismatch failed: %v", err)
	}
	if stMismatch.Context.Used != 0 || stMismatch.Context.HasPct {
		t.Errorf("cross-family transcript must reject context backfill, got %+v", stMismatch.Context)
	}
	if stMismatch.BillingMode != "api" || stMismatch.Quotas != nil {
		t.Errorf("cross-family mismatch must preserve BYOM api billing & clear quotas, got billing=%q quotas=%+v", stMismatch.BillingMode, stMismatch.Quotas)
	}

	// 2. Directory traversal session_id="../../etc/passwd" MUST be safely ignored with nil error.
	stBad := &hud.CanonicalState{
		HostID: "agy",
		Workspace: hud.WorkspaceInfo{
			SessionID: "../../etc/passwd",
		},
	}
	if err := col.Collect(context.Background(), stBad); err != nil {
		t.Fatalf("traversal session_id returned error: %v", err)
	}
	if stBad.Context.Used != 0 {
		t.Errorf("traversal session_id populated context: %+v", stBad.Context)
	}
}

func TestAgySubagentsSiblingDirCachingAndStateParsing(t *testing.T) {
	home := t.TempDir()
	sessionID := "conv-sub-1"
	sysGenDir := filepath.Join(home, ".gemini", "antigravity-cli", "brain", sessionID, ".system_generated")
	logsDir := filepath.Join(sysGenDir, "logs")
	subDir := filepath.Join(sysGenDir, "subagents")
	_ = os.MkdirAll(logsDir, 0o700)
	_ = os.MkdirAll(subDir, 0o700)

	txPath := filepath.Join(logsDir, "transcript.jsonl")
	_ = os.WriteFile(txPath, []byte(`{"step_index":1,"type":"PLANNER_RESPONSE","created_at":"2026-12-13T10:00:00Z","input_tokens":100,"output_tokens":50}`+"\n"), 0o600)

	now := time.Date(2026, 12, 13, 10, 1, 0, 0, time.UTC)
	aliveFile := filepath.Join(subDir, "sub-1.json")
	killed1 := filepath.Join(subDir, "sub-2.json")
	killed2 := filepath.Join(subDir, "sub-3.json")

	_ = os.WriteFile(aliveFile, []byte(`{"conversationId":"sub-1","subagentDescriptor":{"typeName":"explore","role":"Explorer"},"state":"SUBAGENT_STATE_ALIVE","spawnStepIndex":1}`), 0o600)
	_ = os.WriteFile(killed1, []byte(`{"conversationId":"sub-2","subagentDescriptor":{"typeName":"research"},"state":"SUBAGENT_STATE_KILLED","spawnStepIndex":1}`), 0o600)
	_ = os.WriteFile(killed2, []byte(`{"conversationId":"sub-3","subagentDescriptor":{"typeName":"research"},"state":"SUBAGENT_STATE_KILLED","spawnStepIndex":2}`), 0o600)
	for _, p := range []string{aliveFile, killed1, killed2} {
		_ = os.Chtimes(p, now.Add(-10*time.Second), now.Add(-10*time.Second))
	}

	col := transcript.NewCollector(
		cache.NewFileCache(t.TempDir()),
		transcript.WithEnv(map[string]string{"HOME": home}),
		transcript.WithNowFn(func() time.Time { return now }),
	)

	st1 := &hud.CanonicalState{
		HostID:    "agy",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath, SessionID: sessionID},
	}
	if err := col.Collect(context.Background(), st1); err != nil {
		t.Fatalf("first Collect: %v", err)
	}
	if st1.Agents == nil || st1.Agents.Running != 1 || len(st1.Agents.Roles) != 1 || st1.Agents.Roles[0] != "Explorer" {
		t.Fatalf("Agents = %+v, want Running=1 Roles=[Explorer]", st1.Agents)
	}
	if st1.Activity == nil || st1.Activity.AgentsCompleted != 2 {
		t.Fatalf("Activity = %+v, want AgentsCompleted=2", st1.Activity)
	}
	parsesAfterFirst := col.SubagentFileParses()
	if parsesAfterFirst != 3 {
		t.Fatalf("SubagentFileParses after first collect = %d, want 3", parsesAfterFirst)
	}

	// Second Collect with unchanged mtime/size MUST hit subagent file cache (zero additional parses).
	st2 := &hud.CanonicalState{
		HostID:    "agy",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath, SessionID: sessionID},
	}
	if err := col.Collect(context.Background(), st2); err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if got := col.SubagentFileParses(); got != parsesAfterFirst {
		t.Errorf("SubagentFileParses increased from %d to %d despite unchanged files", parsesAfterFirst, got)
	}
	if st2.Agents == nil || st2.Agents.Running != 1 || st2.Activity == nil || st2.Activity.AgentsCompleted != 2 {
		t.Errorf("cached second Collect returned wrong agent counts: agents=%+v activity=%+v", st2.Agents, st2.Activity)
	}
}

func TestClaudeTranscriptEffortMatchesCurrentModelOnly(t *testing.T) {
	dir := t.TempDir()
	txPath := filepath.Join(dir, "claude.jsonl")

	// Turn 1: model-old with effort "xhigh".
	// Turn 2: switches to model-new with NO effort -> must NOT carry over "xhigh"!
	lines1 := `{"type":"assistant","timestamp":"2026-12-13T10:00:00Z","effort":"xhigh","message":{"role":"assistant","model":"model-old","content":[{"type":"text","text":"a"}]}}` + "\n" +
		`{"type":"assistant","timestamp":"2026-12-13T10:01:00Z","message":{"role":"assistant","model":"model-new","content":[{"type":"text","text":"b"}]}}` + "\n"
	if err := os.WriteFile(txPath, []byte(lines1), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(cache.NewFileCache(t.TempDir()))
	st1 := &hud.CanonicalState{
		HostID:    "claude",
		Model:     hud.ModelInfo{ID: "model-new"},
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
	}
	if err := col.Collect(context.Background(), st1); err != nil {
		t.Fatal(err)
	}
	if st1.Model.Effort != "" {
		t.Fatalf("model-new inherited stale effort %q from model-old, want empty", st1.Model.Effort)
	}

	// Turn 3: model-new emits perTurnEffort="max" -> MUST backfill "max".
	af, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = af.WriteString(`{"type":"assistant","timestamp":"2026-12-13T10:02:00Z","perTurnEffort":"max","message":{"role":"assistant","model":"model-new","content":[{"type":"text","text":"c"}]}}` + "\n")
	_ = af.Close()

	st2 := &hud.CanonicalState{
		HostID:    "claude",
		Model:     hud.ModelInfo{ID: "model-new"},
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
	}
	if err := col.Collect(context.Background(), st2); err != nil {
		t.Fatal(err)
	}
	if st2.Model.Effort != "max" {
		t.Fatalf("model-new Effort = %q, want max", st2.Model.Effort)
	}
}

func TestCodexRolloutPersistedToolCallsAndThreadIDGuard(t *testing.T) {
	codexHome := t.TempDir()
	tid := "019ab123-thread-99"
	sessDir := filepath.Join(codexHome, "sessions", "2026", "12", "13")
	if err := os.MkdirAll(sessDir, 0o700); err != nil {
		t.Fatal(err)
	}
	rolloutPath := filepath.Join(sessDir, "rollout-2026-12-13T10-00-00-"+tid+".jsonl")
	rollout := strings.Join([]string{
		`{"type":"response_item","timestamp":"2026-12-13T10:00:00.100Z","payload":{"type":"custom_tool_call","name":"apply_patch","call_id":"c1"}}`,
		`{"type":"response_item","timestamp":"2026-12-13T10:00:00.600Z","payload":{"type":"custom_tool_call_output","call_id":"c1","output":"ok"}}`,
		`{"type":"response_item","timestamp":"2026-12-13T10:00:01.000Z","payload":{"type":"function_call","name":"mcp__codegraph__find","call_id":"c2"}}`,
		`{"type":"response_item","timestamp":"2026-12-13T10:00:01.250Z","payload":{"type":"function_call_output","call_id":"c2","output":"done"}}`,
		// Orphan started call without output before task_complete -> task_complete MUST sweep it.
		`{"type":"response_item","timestamp":"2026-12-13T10:00:02.000Z","payload":{"type":"function_call","name":"shell_command","call_id":"c3"}}`,
		`{"type":"event_msg","timestamp":"2026-12-13T10:00:03.000Z","payload":{"type":"task_complete"}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(rolloutPath, []byte(rollout), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(
		cache.NewFileCache(t.TempDir()),
		transcript.WithEnv(map[string]string{"CODEX_HOME": codexHome}),
	)

	// 1. Valid threadID reads exact rollout file, parses ms timestamps, mutually-exclusive counts, and sweeps c3 on task_complete.
	st := &hud.CanonicalState{
		HostID:    "codex",
		Workspace: hud.WorkspaceInfo{SessionID: tid},
	}
	if err := col.Collect(context.Background(), st); err != nil {
		t.Fatalf("Collect codex rollout: %v", err)
	}
	if st.Activity == nil || st.Activity.ToolsCompleted != 1 || st.Activity.MCPCompleted != 1 {
		t.Fatalf("Codex Activity = %+v, want ToolsCompleted=1 MCPCompleted=1", st.Activity)
	}
	for _, tc := range st.Tools {
		if tc.Running {
			t.Errorf("orphan running tool %+v was not swept by task_complete", tc)
		}
		if tc.ID == "c1" && (tc.StartedAtUnixMs == 0 || tc.CompletedAtUnixMs == 0 || tc.CompletedAtUnixMs <= tc.StartedAtUnixMs) {
			t.Errorf("c1 timestamps invalid: %+v", tc)
		}
		if tc.ID == "c2" && (!tc.IsMCP || tc.Category != "mcp") {
			t.Errorf("c2 should be classified as MCP: %+v", tc)
		}
	}

	// 2. Empty SessionID MUST NEVER wildcard-read another thread's rollout file!
	stEmpty := &hud.CanonicalState{
		HostID:    "codex",
		Workspace: hud.WorkspaceInfo{SessionID: ""},
	}
	if err := col.Collect(context.Background(), stEmpty); err != nil {
		t.Fatalf("Collect codex empty SessionID: %v", err)
	}
	if stEmpty.Activity != nil || len(stEmpty.Tools) > 0 {
		t.Fatalf("empty SessionID leaked another thread's rollout activity: activity=%+v tools=%+v", stEmpty.Activity, stEmpty.Tools)
	}
}

func TestTranscriptCursorV1AutoRebuildsAndRedactsSensitiveTargets(t *testing.T) {
	dir := t.TempDir()
	cacheDir := t.TempDir()
	txPath := filepath.Join(dir, "tx.jsonl")
	line := `{"type":"assistant","timestamp":"2026-12-13T10:00:00.250Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu-sec","name":"Bash","input":{"command":"curl -H 'Authorization: Bearer sk-secret123456' dev@example.com"}}]}}` + "\n" +
		`{"type":"user","timestamp":"2026-12-13T10:00:01.750Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu-sec"}]}}` + "\n"
	if err := os.WriteFile(txPath, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}

	fc := cache.NewFileCache(cacheDir)

	// Seed a legacy v1 cursor (missing SchemaVersion, claiming offset=len(line)) into cache.
	v1Cursor := map[string]any{
		"offset":       len(line),
		"prefixSha256": "matching-would-be-checked-only-if-schema-v2",
		"inputTokens":  999999,
	}
	rawV1, _ := json.Marshal(v1Cursor)
	_ = fc.WriteAtomic("transcript", txPath, rawV1)

	col := transcript.NewCollector(fc)
	st := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
	}
	if err := col.Collect(context.Background(), st); err != nil {
		t.Fatalf("Collect v1->v2 rebuild: %v", err)
	}

	// Must have rebuilt as SchemaVersion=2 (ignored v1 999999 tokens and populated ms timestamps + redacted target).
	if st.Tokens != nil && st.Tokens.Input == 999999 {
		t.Fatalf("v1 cursor was erroneously resumed instead of rebuilt")
	}
	if st.Activity == nil || st.Activity.ToolsCompleted != 1 || st.Activity.TranscriptLastTsMs == 0 {
		t.Fatalf("v2 Activity/LastTimestampMs not populated: %+v", st.Activity)
	}
	if len(st.Tools) == 0 {
		t.Fatalf("expected completed tool chip in state.Tools")
	}
	for _, chip := range st.Tools {
		if strings.Contains(chip.Target, "sk-secret123456") || strings.Contains(chip.Target, "dev@example.com") {
			t.Errorf("state.Tools leaked secret/email: %+v", chip)
		}
	}

	// Verify persisted cursor on disk has SchemaVersion=3 and contains NO raw secret/email.
	cachedRaw, _, ok := fc.Read("transcript", txPath)
	if !ok {
		t.Fatalf("expected v3 cursor persisted to cache")
	}
	cachedStr := string(cachedRaw)
	if !strings.Contains(cachedStr, `"schemaVersion":3`) {
		t.Errorf("persisted cursor missing schemaVersion:3: %s", cachedStr)
	}
	for _, secret := range []string{"sk-secret123456", "dev@example.com"} {
		if strings.Contains(cachedStr, secret) {
			t.Errorf("persisted cursor leaked sensitive string %q: %s", secret, cachedStr)
		}
	}
}
