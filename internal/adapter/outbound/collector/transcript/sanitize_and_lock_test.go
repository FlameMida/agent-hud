package transcript_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/app"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

func readAllTranscriptBucketJSON(t *testing.T, cacheDir string) string {
	t.Helper()
	var sb strings.Builder
	_ = filepath.WalkDir(filepath.Join(cacheDir, "buckets", "transcript"), func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".json") {
			return nil
		}
		raw, rErr := os.ReadFile(p)
		if rErr != nil {
			t.Fatal(rErr)
		}
		sb.Write(raw)
		sb.WriteByte('\n')
		return nil
	})
	return sb.String()
}

func TestTranscriptAnonCorrKeyAndCrossInstanceSanitizeRewrite(t *testing.T) {
	now := time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)

	t.Run("4 anonymous correlation boundaries and reload pairing", func(t *testing.T) {
		dir := t.TempDir()
		cacheDir := t.TempDir()
		txPath := filepath.Join(dir, "anon_claude.jsonl")

		// Part 1:
		//  - External ID literally "anon-1" must NOT collide with internal "__hud_anon:1".
		//  - Concurrent same-server tools mcp__codegraph__find & mcp__codegraph__search finish in reverse order.
		//  - Two sensitive tools whose redacted display names collide (both mcp:***) pair accurately via raw AnonToolCorrKey.
		//  - An unclosed anonymous tool survives cursor reload and closes cleanly afterward.
		linesPart1 := strings.Join([]string{
			`{"type":"assistant","timestamp":"2026-12-15T10:00:01.000Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"anon-1","name":"Read","input":{"path":"a.go"}},{"type":"tool_use","id":"","name":"mcp__codegraph__find","input":{"query":"q1"}},{"type":"tool_use","id":"","name":"mcp__codegraph__search","input":{"query":"q2"}},{"type":"tool_use","id":"","name":"mcp__sk-ant-aaa111111__find","input":{"query":"s1"}},{"type":"tool_use","id":"","name":"mcp__sk-ant-bbb222222__find","input":{"query":"s2"}}]}}`,
			// Finish search BEFORE find (reverse order) and finish bbb BEFORE aaa (reverse order for colliding redacted names).
			`{"type":"user","timestamp":"2026-12-15T10:00:02.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"","name":"mcp__codegraph__search","is_error":false},{"type":"tool_result","tool_use_id":"","name":"mcp__sk-ant-bbb222222__find","is_error":true}]}}`,
			// Unnamed tool_result while MULTIPLE anonymous calls are still running MUST NOT guess and close any!
			`{"type":"user","timestamp":"2026-12-15T10:00:02.500Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"","name":"","is_error":false}]}}`,
		}, "\n") + "\n"
		if err := os.WriteFile(txPath, []byte(linesPart1), 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(cacheDir)
		col1 := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
		st1 := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := col1.Collect(context.Background(), st1); err != nil {
			t.Fatalf("Collect part1: %v", err)
		}

		// Verify persisted cursor JSON on disk has ZERO cleartext secrets!
		raw1 := readAllTranscriptBucketJSON(t, cacheDir)
		for _, sec := range []string{"sk-ant-aaa111111", "sk-ant-bbb222222"} {
			if strings.Contains(raw1, sec) {
				t.Fatalf("cursor part1 leaked secret %q:\n%s", sec, raw1)
			}
		}

		// Expect 3 active tools remaining: external "anon-1", anonymous mcp__codegraph__find, anonymous mcp__sk-ant-aaa111111__find.
		activeCount := 0
		hasAnon1External := false
		for _, tool := range st1.Tools {
			if tool.Running {
				activeCount++
				if tool.ID == "anon-1" && tool.Name == "Read" {
					hasAnon1External = true
				}
			}
		}
		if activeCount != 3 || !hasAnon1External {
			t.Fatalf("part1 active tools mismatch: count=%d hasAnon1External=%v tools=%+v", activeCount, hasAnon1External, st1.Tools)
		}
		if st1.Activity == nil || st1.Activity.MCPCompleted != 2 || st1.Activity.MCPErrors != 1 {
			t.Fatalf("part1 activity = %+v, want MCPCompleted=2 MCPErrors=1", st1.Activity)
		}

		// Reload with a BRAND-NEW collector instance sharing same cacheDir and finish remaining tools:
		//  1) Finish external "anon-1" and named anonymous mcp__sk-ant-aaa111111__find.
		//  2) Now ONLY ONE anonymous call (__hud_anon for mcp__codegraph__find) remains -> unnamed end conservatively closes it!
		linesPart2 := linesPart1 + strings.Join([]string{
			`{"type":"user","timestamp":"2026-12-15T10:00:03.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"anon-1","name":"Read","is_error":false},{"type":"tool_result","tool_use_id":"","name":"mcp__sk-ant-aaa111111__find","is_error":false}]}}`,
			`{"type":"user","timestamp":"2026-12-15T10:00:04.000Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"","name":"","is_error":false}]}}`,
		}, "\n") + "\n"
		if err := os.WriteFile(txPath, []byte(linesPart2), 0o600); err != nil {
			t.Fatal(err)
		}

		col2 := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
		st2 := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := col2.Collect(context.Background(), st2); err != nil {
			t.Fatalf("Collect part2 after reload: %v", err)
		}
		for _, tool := range st2.Tools {
			if tool.Running {
				t.Fatalf("expected all tools closed after reload + unnamed conservative close, still running: %+v", tool)
			}
		}
		if st2.Activity == nil || st2.Activity.ToolsCompleted != 1 || st2.Activity.MCPCompleted != 4 || st2.Activity.MCPErrors != 1 {
			t.Fatalf("part2 activity = %+v, want ToolsCompleted=1 MCPCompleted=4 MCPErrors=1", st2.Activity)
		}
		if st2.MCP == nil || len(st2.MCP.UsedServers) == 0 || !strings.Contains(strings.Join(st2.MCP.UsedServers, ","), "codegraph") {
			t.Fatalf("expected UsedServers to contain codegraph, got %+v", st2.MCP)
		}
		raw2 := readAllTranscriptBucketJSON(t, cacheDir)
		for _, sec := range []string{"sk-ant-aaa111111", "sk-ant-bbb222222"} {
			if strings.Contains(raw2, sec) {
				t.Fatalf("cursor part2 leaked secret %q:\n%s", sec, raw2)
			}
		}
	})

	t.Run("Zero-delta dirty legacy cursor: ReadOnly zero write, cross-instance staging lock, and SWR no-pollution", func(t *testing.T) {
		dir := t.TempDir()
		cacheDir := t.TempDir()
		txPath := filepath.Join(dir, "dirty_zero_delta.jsonl")
		line1 := `{"type":"assistant","timestamp":"2026-12-15T10:00:01.000Z","message":{"id":"msg-1","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":100,"output_tokens":50}}}` + "\n"
		if err := os.WriteFile(txPath, []byte(line1), 0o600); err != nil {
			t.Fatal(err)
		}

		fc := cache.NewFileCache(cacheDir)
		seedCol := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
		stSeed := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := seedCol.Collect(context.Background(), stSeed); err != nil {
			t.Fatal(err)
		}
		curSeed, ok := seedCol.LoadCachedCursor(txPath)
		if !ok {
			t.Fatal("missing seeded cursor")
		}
		origOffset := curSeed.Offset
		origGen := curSeed.SourceGen

		// Inject dirty legacy secrets into persisted cursor JSON while keeping continuous anchors/offset.
		rawCur, err := json.Marshal(curSeed)
		if err != nil {
			t.Fatal(err)
		}
		var doc map[string]any
		if err := json.Unmarshal(rawCur, &doc); err != nil {
			t.Fatal(err)
		}
		doc["sanitizationVersion"] = 0
		doc["correlationEncodingVersion"] = 0
		doc["activeTools"] = map[string]any{
			"sk-ant-dirtytool123456": map[string]any{
				"id":       "sk-ant-dirtytool123456",
				"name":     "mcp__sk-ant-dirtytool123456__find",
				"running":  true,
				"isMcp":    true,
				"category": "mcp",
			},
		}
		dirtyBytes, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := fc.WriteAtomic("transcript", txPath, dirtyBytes); err != nil {
			t.Fatal(err)
		}

		// (a) ReadOnlyCacheStore (Inspect path): strict zero disk writes, memory state sanitized!
		roCache := cache.NewReadOnlyCacheStore(fc)
		roCol := transcript.NewCollector(roCache, transcript.WithNowFn(func() time.Time { return now }))
		stRO := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := roCol.Collect(context.Background(), stRO); err != nil {
			t.Fatal(err)
		}
		diskAfterRO, _, _ := fc.Read("transcript", txPath)
		if string(diskAfterRO) != string(dirtyBytes) {
			t.Fatalf("ReadOnlyCacheStore mutated dirty cursor on disk!")
		}
		roJSON, _ := json.Marshal(stRO)
		if strings.Contains(string(roJSON), "sk-ant-dirtytool123456") {
			t.Fatalf("ReadOnly memory state leaked dirty tool ID: %s", string(roJSON))
		}

		// (b) Shared SWRCoordinator: uncommitted PrepareRender (DeferBackground=true + StagingCacheStore) MUST NOT
		//     write disk AND MUST NOT pollute SWR fresh cache; subsequent writable Render within 1s sanitizes disk!
		swr := app.NewSWRCoordinator(nil, func() time.Time { return now })
		t.Cleanup(func() { _ = swr.Close(context.Background()) })

		stagingAbandoned := cache.NewStagingCacheStore(fc)
		colBase := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
		colStaged := colBase.WithCacheStore(stagingAbandoned)

		stPrep, _, hitPrep := swr.CollectWithOptions(
			context.Background(),
			colStaged,
			hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}},
			app.SWRCollectOptions{DeferBackground: true, BypassStaleOnChange: true, BgCollector: colBase},
		)
		if !hitPrep {
			t.Fatalf("PrepareRender SWR collect should succeed")
		}
		_ = stPrep
		// Staging read-your-writes must hold sanitized preview, while disk is STILL untouched dirtyBytes!
		stagedPreview, _, stagedHit := stagingAbandoned.Read("transcript", txPath)
		if !stagedHit || strings.Contains(string(stagedPreview), "sk-ant-dirtytool123456") {
			t.Fatalf("staged read-your-writes should contain sanitized preview, hit=%v preview=%s", stagedHit, string(stagedPreview))
		}
		diskAfterAbandoned, _, _ := fc.Read("transcript", txPath)
		if string(diskAfterAbandoned) != string(dirtyBytes) {
			t.Fatalf("abandoned PrepareRender wrote disk before Commit!")
		}

		// Writable Render 100ms later (well within 1s SWR fresh TTL) MUST bypass uncommitted PrepareRender and atomically rewrite dirty cursor!
		stWritable, _, hitWritable := swr.CollectWithOptions(
			context.Background(),
			colBase,
			hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}},
			app.SWRCollectOptions{DeferBackground: false, BypassStaleOnChange: true},
		)
		if !hitWritable {
			t.Fatalf("writable SWR collect failed")
		}
		_ = stWritable
		diskAfterWrite, _, _ := fc.Read("transcript", txPath)
		if strings.Contains(string(diskAfterWrite), "sk-ant-dirtytool123456") {
			t.Fatalf("writable Render within 1s after abandoned PrepareRender failed to sanitize dirty cursor (SWR polluted!):\n%s", string(diskAfterWrite))
		}
		cleanCur, ok := colBase.LoadCachedCursor(txPath)
		if !ok || cleanCur.Offset != origOffset || cleanCur.SourceGen != origGen {
			t.Fatalf("zero-delta sanitize altered anchors: got off=%d gen=%d, want off=%d gen=%d", cleanCur.Offset, cleanCur.SourceGen, origOffset, origGen)
		}

		// (c) Cross-instance staging interleaving: P PrepareRender -> Q (independent collector) advances cursor -> P Commit rejected with ErrStagedCommitConflict!
		line2 := `{"type":"assistant","timestamp":"2026-12-15T10:00:05.000Z","message":{"id":"msg-2","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"two"}],"usage":{"input_tokens":120,"output_tokens":60}}}` + "\n"
		if err := os.WriteFile(txPath, []byte(line1+line2), 0o600); err != nil {
			t.Fatal(err)
		}

		fcP := cache.NewFileCache(cacheDir)
		fcQ := cache.NewFileCache(cacheDir)
		colPBase := transcript.NewCollector(fcP, transcript.WithNowFn(func() time.Time { return now }))
		colQ := transcript.NewCollector(fcQ, transcript.WithNowFn(func() time.Time { return now }))

		stagingP := cache.NewStagingCacheStore(fcP)
		colPStaged := colPBase.WithCacheStore(stagingP)
		stP := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := colPStaged.Collect(context.Background(), stP); err != nil {
			t.Fatalf("colPStaged incremental Collect: %v", err)
		}

		// Q independently advances file + disk cursor to line3 BEFORE P commits!
		line3 := `{"type":"assistant","timestamp":"2026-12-15T10:00:09.000Z","message":{"id":"msg-3","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"three"}],"usage":{"input_tokens":140,"output_tokens":70}}}` + "\n"
		if err := os.WriteFile(txPath, []byte(line1+line2+line3), 0o600); err != nil {
			t.Fatal(err)
		}
		stQ := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
		if err := colQ.Collect(context.Background(), stQ); err != nil {
			t.Fatalf("colQ Collect: %v", err)
		}
		curQ, _ := colQ.LoadCachedCursor(txPath)

		// Now P calls stagingP.Commit -> MUST return port.ErrStagedCommitConflict and MUST NOT clobber Q's cursor!
		commitErr := stagingP.Commit(context.Background())
		if !errors.Is(commitErr, port.ErrStagedCommitConflict) {
			t.Fatalf("P stale incremental stagingP.Commit err = %v, want port.ErrStagedCommitConflict", commitErr)
		}
		curAfterP, _ := colQ.LoadCachedCursor(txPath)
		if curAfterP.Offset != curQ.Offset {
			t.Fatalf("P overwrote Q cursor progress: offset=%d, want %d", curAfterP.Offset, curQ.Offset)
		}
	})
}

func TestCodexTurnOpenToolsSanitizationAndReloadSpeedParity(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 1, 0, 0, time.UTC)
	rawFixture, err := os.ReadFile(filepath.Join("testdata", "codex_rollout_hybrid.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	baseLines := strings.Split(strings.TrimSpace(string(rawFixture)), "\n")
	// Replace lines 5..8 (indices 4..7):
	//  - Tool 1: missing call_id + mcp__dev@example.com__find
	//  - Tool 2: explicit sensitive call_id = mcp__sk-ant-dummy123456__find
	modLines := append([]string(nil), baseLines...)
	modLines[4] = `{"ordinal":5,"type":"response_item","timestamp":"2026-12-14T10:00:12.000Z","payload":{"type":"function_call","name":"mcp__dev@example.com__find","call_id":""}}`
	modLines[5] = `{"ordinal":6,"type":"response_item","timestamp":"2026-12-14T10:00:12.000Z","payload":{"type":"function_call","name":"shell_command","call_id":"mcp__sk-ant-dummy123456__find"}}`
	modLines[6] = `{"ordinal":7,"type":"response_item","timestamp":"2026-12-14T10:00:22.000Z","payload":{"type":"function_call_output","name":"mcp__dev@example.com__find","call_id":"","output":"ok"}}`
	modLines[7] = `{"ordinal":8,"type":"response_item","timestamp":"2026-12-14T10:00:22.000Z","payload":{"type":"function_call_output","call_id":"mcp__sk-ant-dummy123456__find","output":"ok"}}`

	// Full scan baseline.
	fullPath := filepath.Join(t.TempDir(), "rollout-full.jsonl")
	_ = os.WriteFile(fullPath, []byte(strings.Join(modLines, "\n")+"\n"), 0o600)
	colFull := transcript.NewCollector(cache.NewFileCache(t.TempDir()), transcript.WithNowFn(func() time.Time { return now }))
	stFull := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: fullPath}}
	if err := colFull.Collect(context.Background(), stFull); err != nil {
		t.Fatal(err)
	}
	if stFull.Speed == nil || math.Abs(stFull.Speed.CurrentTokSec-100.0) > 1e-6 {
		t.Fatalf("full scan Codex speed = %+v, want 100.0 tok/s", stFull.Speed)
	}

	// Split scan: persist cursor while both tools are OPEN (lines 0..5), assert zero cleartext in codex.turnOpenTools, then reload!
	splitPath := filepath.Join(t.TempDir(), "rollout-split.jsonl")
	splitCacheDir := t.TempDir()
	fc := cache.NewFileCache(splitCacheDir)
	_ = os.WriteFile(splitPath, []byte(strings.Join(modLines[:6], "\n")+"\n"), 0o600)
	colA := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
	stA := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: splitPath}}
	if err := colA.Collect(context.Background(), stA); err != nil {
		t.Fatal(err)
	}

	midDisk := readAllTranscriptBucketJSON(t, splitCacheDir)
	for _, sec := range []string{"dev@example.com", "sk-ant-dummy123456"} {
		if strings.Contains(midDisk, sec) {
			t.Fatalf("persisted codex.turnOpenTools leaked %q:\n%s", sec, midDisk)
		}
	}

	// Append output + task_complete lines and scan with a fresh collector instance.
	_ = os.WriteFile(splitPath, []byte(strings.Join(modLines, "\n")+"\n"), 0o600)
	colB := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
	stB := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: splitPath}}
	if err := colB.Collect(context.Background(), stB); err != nil {
		t.Fatal(err)
	}
	if stB.Speed == nil || math.Abs(stB.Speed.CurrentTokSec-stFull.Speed.CurrentTokSec) > 1e-6 {
		t.Fatalf("reloaded Codex speed %+v != full %+v", stB.Speed, stFull.Speed)
	}

	// Dirty legacy codex.turnOpenTools with zero delta triggers sanitize rewrite.
	dirtyCur, ok := colB.LoadCachedCursor(splitPath)
	if !ok {
		t.Fatal("missing split cursor")
	}
	rawCur, _ := json.Marshal(dirtyCur)
	var doc map[string]any
	_ = json.Unmarshal(rawCur, &doc)
	doc["sanitizationVersion"] = 0
	if cx, ok := doc["codex"].(map[string]any); ok {
		cx["turnOpenTools"] = map[string]any{"mcp__dev@example.com__find": 1700000000000}
	}
	dirtyBytes, _ := json.Marshal(doc)
	_ = fc.WriteAtomic("transcript", splitPath, dirtyBytes)

	stClean := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-hybrid-1", TranscriptPath: splitPath}}
	if err := colB.Collect(context.Background(), stClean); err != nil {
		t.Fatal(err)
	}
	cleanedDisk := readAllTranscriptBucketJSON(t, splitCacheDir)
	if strings.Contains(cleanedDisk, "dev@example.com") {
		t.Fatalf("zero-delta rewrite failed to sanitize dirty codex.turnOpenTools:\n%s", cleanedDisk)
	}
}

func TestClaudeAndCodexCorrelationIDsOpaqueSanitizationAndReloadParity(t *testing.T) {
	now := time.Date(2026, 12, 14, 10, 1, 0, 0, time.UTC)

	t.Run("Sensitive Claude and Codex correlation IDs zero cleartext with full/incremental parity", func(t *testing.T) {
		claudeRaw, err := os.ReadFile(filepath.Join("testdata", "claude_blocks.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		claudeSens := strings.NewReplacer(
			"req-001", "req-sk-ant-req111111",
			"msg-001", "msg-dev@example.com",
		).Replace(string(claudeRaw))
		cLines := strings.Split(strings.TrimSpace(claudeSens), "\n")

		cPath := filepath.Join(t.TempDir(), "claude_sens.jsonl")
		cCacheDir := t.TempDir()
		cFC := cache.NewFileCache(cCacheDir)
		var acc strings.Builder
		var stC *hud.CanonicalState
		for _, ln := range cLines {
			acc.WriteString(ln)
			acc.WriteByte('\n')
			_ = os.WriteFile(cPath, []byte(acc.String()), 0o600)
			col := transcript.NewCollector(cFC, transcript.WithNowFn(func() time.Time { return now }))
			stC = &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: cPath}}
			if err := col.Collect(context.Background(), stC); err != nil {
				t.Fatal(err)
			}
		}
		cDisk := readAllTranscriptBucketJSON(t, cCacheDir)
		for _, sec := range []string{"req-sk-ant-req111111", "msg-dev@example.com", "dev@example.com"} {
			if strings.Contains(cDisk, sec) {
				t.Fatalf("Claude cursor leaked correlation ID %q:\n%s", sec, cDisk)
			}
		}
		uC := stC.ModelUsage["claude-sonnet-4-5"].Normal
		if uC.UncachedInput != 1000 || uC.Output != 750 || stC.Speed == nil || stC.Speed.TTFTMs != 1500 || math.Abs(stC.Speed.CurrentTokSec-100.0) > 1e-6 {
			t.Fatalf("Claude sensitive ID parity failed: usage=%+v speed=%+v", uC, stC.Speed)
		}

		codexRaw, err := os.ReadFile(filepath.Join("testdata", "codex_rollout_hybrid.jsonl"))
		if err != nil {
			t.Fatal(err)
		}
		codexSens := strings.NewReplacer(
			"tid-hybrid-1", "tid-sk-ant-tid222222",
			"turn-1", "turn-agy-0123456789ab",
			"resp-1", "resp-sk-ant-resp333333",
		).Replace(string(codexRaw))
		xLines := strings.Split(strings.TrimSpace(codexSens), "\n")
		xPath := filepath.Join(t.TempDir(), "codex_sens.jsonl")
		xCacheDir := t.TempDir()
		xFC := cache.NewFileCache(xCacheDir)
		acc.Reset()
		var stX *hud.CanonicalState
		for _, ln := range xLines {
			acc.WriteString(ln)
			acc.WriteByte('\n')
			_ = os.WriteFile(xPath, []byte(acc.String()), 0o600)
			col := transcript.NewCollector(xFC, transcript.WithNowFn(func() time.Time { return now }))
			stX = &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "tid-sk-ant-tid222222", TranscriptPath: xPath}}
			if err := col.Collect(context.Background(), stX); err != nil {
				t.Fatal(err)
			}
		}
		xDisk := readAllTranscriptBucketJSON(t, xCacheDir)
		for _, sec := range []string{"tid-sk-ant-tid222222", "turn-agy-0123456789ab", "resp-sk-ant-resp333333"} {
			if strings.Contains(xDisk, sec) {
				t.Fatalf("Codex cursor leaked correlation ID %q:\n%s", sec, xDisk)
			}
		}
		uX := stX.ModelUsage["gpt-5.4"].Normal
		if uX.UncachedInput != 6000 || uX.CacheRead != 4000 || uX.Output != 500 || stX.Speed == nil || math.Abs(stX.Speed.CurrentTokSec-100.0) > 1e-6 {
			t.Fatalf("Codex sensitive ID parity failed: usage=%+v speed=%+v", uX, stX.Speed)
		}
	})

	t.Run("No collision between raw ID x and y = EncodeCorrelationID(x)", func(t *testing.T) {
		rawX := "resp-real-1"
		rawY := layout.EncodeCorrelationID(rawX)
		if rawY == rawX || !strings.HasPrefix(rawY, "cid-") {
			t.Fatalf("EncodeCorrelationID(%q) = %q, expected distinct cid-<16hex>", rawX, rawY)
		}

		// Codex: two token_usage_records with response_id = x and response_id = EncodeCorrelationID(x) MUST stay distinct (sum = 200 out, NOT deduplicated to 100)!
		codexLines := []string{
			`{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00.000Z","payload":{"id":"s-col","model_provider":"openai"}}`,
			fmt.Sprintf(`{"ordinal":2,"type":"token_usage_record","timestamp":"2026-12-14T10:00:01.000Z","payload":{"response_id":%q,"model":"gpt-5.4","usage":{"input_tokens":1000,"output_tokens":100}}}`, rawX),
			fmt.Sprintf(`{"ordinal":3,"type":"token_usage_record","timestamp":"2026-12-14T10:00:02.000Z","payload":{"response_id":%q,"model":"gpt-5.4","usage":{"input_tokens":1000,"output_tokens":100}}}`, rawY),
		}
		// Incremental with reload between line 2 and line 3!
		pCodex := filepath.Join(t.TempDir(), "codex_collision.jsonl")
		fcCodex := cache.NewFileCache(t.TempDir())
		_ = os.WriteFile(pCodex, []byte(strings.Join(codexLines[:2], "\n")+"\n"), 0o600)
		st1 := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "s-col", TranscriptPath: pCodex}}
		_ = transcript.NewCollector(fcCodex, transcript.WithNowFn(func() time.Time { return now })).Collect(context.Background(), st1)
		_ = os.WriteFile(pCodex, []byte(strings.Join(codexLines, "\n")+"\n"), 0o600)
		st2 := &hud.CanonicalState{HostID: "codex", Workspace: hud.WorkspaceInfo{SessionID: "s-col", TranscriptPath: pCodex}}
		_ = transcript.NewCollector(fcCodex, transcript.WithNowFn(func() time.Time { return now })).Collect(context.Background(), st2)
		if st2.ModelUsage["gpt-5.4"].Normal.Output != 200 {
			t.Fatalf("Codex collision merged x and EncodeCorrelationID(x): output=%d, want 200", st2.ModelUsage["gpt-5.4"].Normal.Output)
		}

		// Claude: two assistant messages with message.id = x and message.id = EncodeCorrelationID(x) MUST stay distinct (sum = 200 out)!
		claudeLines := []string{
			fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-14T10:00:01.000Z","message":{"id":%q,"role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"a"}],"usage":{"input_tokens":500,"output_tokens":100}}}`, rawX),
			fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-14T10:00:02.000Z","message":{"id":%q,"role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"b"}],"usage":{"input_tokens":500,"output_tokens":100}}}`, rawY),
		}
		pClaude := filepath.Join(t.TempDir(), "claude_collision.jsonl")
		fcClaude := cache.NewFileCache(t.TempDir())
		_ = os.WriteFile(pClaude, []byte(claudeLines[0]+"\n"), 0o600)
		_ = transcript.NewCollector(fcClaude, transcript.WithNowFn(func() time.Time { return now })).Collect(context.Background(), &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: pClaude}})
		_ = os.WriteFile(pClaude, []byte(strings.Join(claudeLines, "\n")+"\n"), 0o600)
		stC2 := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: pClaude}}
		_ = transcript.NewCollector(fcClaude, transcript.WithNowFn(func() time.Time { return now })).Collect(context.Background(), stC2)
		if stC2.ModelUsage["claude-sonnet-4-5"].Normal.Output != 200 {
			t.Fatalf("Claude collision merged x and EncodeCorrelationID(x): output=%d, want 200", stC2.ModelUsage["claude-sonnet-4-5"].Normal.Output)
		}
	})

	t.Run("Every controllable cursor text field individually triggers NeedsSanitizeRewrite", func(t *testing.T) {
		type dirtyCase struct {
			name   string
			mutate func(doc map[string]any)
			secret string
		}
		cases := []dirtyCase{
			{
				name: "Codex.ModelProvider",
				mutate: func(doc map[string]any) {
					doc["codex"] = map[string]any{"modelProvider": "https://u:p@evil.example/openai"}
				},
				secret: "u:p@evil.example",
			},
			{
				name: "Codex.CurrentModel",
				mutate: func(doc map[string]any) {
					doc["codex"] = map[string]any{"currentModel": "https://u:p@evil.example/v1/gpt-5.4"}
				},
				secret: "u:p@evil.example",
			},
			{
				name: "LatestModel",
				mutate: func(doc map[string]any) {
					doc["latestModel"] = "openrouter/sk-ant-latest111111/claude-sonnet-4-5"
				},
				secret: "sk-ant-latest111111",
			},
			{
				name: "LatestEffortModel",
				mutate: func(doc map[string]any) {
					doc["latestEffortModel"] = "vendor/dev@example.com/opus"
				},
				secret: "dev@example.com",
			},
			{
				name: "LatestEffort",
				mutate: func(doc map[string]any) {
					doc["latestEffort"] = "sk-ant-effort123456"
				},
				secret: "sk-ant-effort123456",
			},
			{
				name: "AgyStepResponses.Model",
				mutate: func(doc map[string]any) {
					doc["agyStepResponses"] = []any{
						map[string]any{"stepIndex": 1, "hasStepIndex": true, "model": "https://alice:secret@host/gemini-2.5-pro", "outputTokens": 50},
					}
				},
				secret: "alice:secret",
			},
			{
				name: "ClaudeTrack.Messages.Model",
				mutate: func(doc map[string]any) {
					cid := layout.EncodeCorrelationID("m1")
					doc["claudeTrack"] = map[string]any{
						"messages": map[string]any{
							cid: map[string]any{"key": cid, "model": "vendor__Bearer secretTok1234/claude-sonnet-4-5", "sampleIdx": -1},
						},
						"messageOrder": []any{cid},
					}
				},
				secret: "secretTok1234",
			},
			{
				name: "DistinctSensitiveModelUsageKeysNoMerge",
				mutate: func(doc map[string]any) {
					doc["modelUsage"] = map[string]any{
						"https://u1:p1@gw/claude-sonnet-4-5": map[string]any{"normal": map[string]any{"uncachedInput": 100, "output": 10}},
						"https://u2:p2@gw/claude-sonnet-4-5": map[string]any{"normal": map[string]any{"uncachedInput": 200, "output": 20}},
					}
				},
				secret: "u1:p1@gw",
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				txPath := filepath.Join(t.TempDir(), "field.jsonl")
				line := `{"type":"assistant","timestamp":"2026-12-14T10:00:01.000Z","message":{"id":"m-clean","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
				_ = os.WriteFile(txPath, []byte(line), 0o600)

				cacheDir := t.TempDir()
				fc := cache.NewFileCache(cacheDir)
				col := transcript.NewCollector(fc, transcript.WithNowFn(func() time.Time { return now }))
				_ = col.Collect(context.Background(), &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}})
				cur, _ := col.LoadCachedCursor(txPath)
				raw, _ := json.Marshal(cur)
				var doc map[string]any
				_ = json.Unmarshal(raw, &doc)
				// Keep versions=1 so ONLY field-level detection can trigger NeedsSanitizeRewrite!
				doc["sanitizationVersion"] = 1
				doc["correlationEncodingVersion"] = 1
				tc.mutate(doc)
				dirtyBytes, _ := json.Marshal(doc)
				_ = fc.WriteAtomic("transcript", txPath, dirtyBytes)

				stAfter := &hud.CanonicalState{HostID: "claude", Workspace: hud.WorkspaceInfo{TranscriptPath: txPath}}
				if err := col.Collect(context.Background(), stAfter); err != nil {
					t.Fatal(err)
				}
				disk := readAllTranscriptBucketJSON(t, cacheDir)
				if strings.Contains(disk, tc.secret) {
					t.Fatalf("%s: dirty field was not sanitized on zero-delta rewrite (secret %q leaked):\n%s", tc.name, tc.secret, disk)
				}
				if tc.name == "DistinctSensitiveModelUsageKeysNoMerge" {
					if strings.Contains(disk, "u2:p2@gw") {
						t.Fatalf("second secret leaked:\n%s", disk)
					}
					if len(stAfter.ModelUsage) != 2 {
						t.Fatalf("expected 2 distinct sanitized ModelUsage keys, got %d: %+v", len(stAfter.ModelUsage), stAfter.ModelUsage)
					}
				}
			})
		}
	})
}
