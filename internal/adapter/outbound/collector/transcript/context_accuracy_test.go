package transcript_test

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestTranscriptContextAccuracyAgyBackfillAndCheckpoint(t *testing.T) {
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "transcript.jsonl")
	lines := "" +
		`{"step_index":1,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T10:00:00Z","model":"gemini-4-neon-xhigh","input_tokens":5762,"cache_read_tokens":217027,"output_tokens":908}` + "\n"
	if err := os.WriteFile(txPath, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(cache.NewFileCache(filepath.Join(tmp, "cache")))

	// 1. Agy stdin had context_window_size=1048576 + used_percentage=45.0 (compaction pct), UsedUnknown=true.
	// Transcript MUST replace UsedUnknown with real prompt tokens (222789) and recalculate UsedPct = 21.2% (derived).
	st := &hud.CanonicalState{
		HostID: "agy",
		Model:  hud.ModelInfo{ID: "gemini-4-neon-xhigh"},
		Workspace: hud.WorkspaceInfo{
			TranscriptPath: txPath,
		},
		Context: hud.MetricRatio{
			Used:        0,
			Limit:       1_048_576,
			HasLimit:    true,
			UsedPct:     45.0,
			HasPct:      true,
			UsedUnknown: true,
			LimitSource: "host",
			PctSource:   "host",
		},
	}
	if err := col.Collect(context.Background(), st); err != nil {
		t.Fatalf("Collect Agy failed: %v", err)
	}
	if st.Context.Used != 222_789 || st.Context.UsedUnknown {
		t.Fatalf("Agy backfill Used=%d UsedUnknown=%v, want 222789, false", st.Context.Used, st.Context.UsedUnknown)
	}
	if math.Abs(st.Context.UsedPct-21.2) > 1e-6 || st.Context.PctSource != "derived" {
		t.Fatalf("Agy backfill UsedPct=%.1f (src=%q), want 21.2 (derived)", st.Context.UsedPct, st.Context.PctSource)
	}

	// 2. Append Agy CHECKPOINT compaction -> MUST increment Compactions and reset LatestContextUsed to 0.
	f, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"step_index":2,"source":"SYSTEM","type":"CHECKPOINT","status":"DONE","created_at":"2026-12-14T10:05:00Z","input_tokens":5410,"cache_read_tokens":511141,"output_tokens":4872}` + "\n")
	_ = f.Close()

	stAfterCkpt := &hud.CanonicalState{
		HostID:    "agy",
		Model:     hud.ModelInfo{ID: "gemini-4-neon-xhigh"},
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		Context: hud.MetricRatio{
			Limit:       1_048_576,
			HasLimit:    true,
			UsedUnknown: true,
			LimitSource: "host",
		},
	}
	if err := col.Collect(context.Background(), stAfterCkpt); err != nil {
		t.Fatalf("Collect after CHECKPOINT failed: %v", err)
	}
	if stAfterCkpt.Session == nil || stAfterCkpt.Session.Compactions != 1 {
		t.Fatalf("expected Agy CHECKPOINT to increment Compactions=1, got %+v", stAfterCkpt.Session)
	}
	if stAfterCkpt.Context.Used != 0 || !stAfterCkpt.Context.UsedUnknown {
		t.Fatalf("post-CHECKPOINT context MUST remain Used=0 UsedUnknown=true (no pre-compaction bleed), got %+v", stAfterCkpt.Context)
	}

	// 3. Append post-CHECKPOINT PLANNER_RESPONSE (28020 tokens) -> populates real 28020.
	f2, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f2.WriteString(`{"step_index":3,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-14T10:06:00Z","model":"gemini-4-neon-xhigh","input_tokens":28020,"cache_read_tokens":0,"output_tokens":498}` + "\n")
	_ = f2.Close()

	stPost := &hud.CanonicalState{
		HostID:    "agy",
		Model:     hud.ModelInfo{ID: "gemini-4-neon-xhigh"},
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		Context: hud.MetricRatio{
			Limit:       1_048_576,
			HasLimit:    true,
			UsedPct:     5.4,
			HasPct:      true,
			UsedUnknown: true,
			LimitSource: "host",
			PctSource:   "host",
		},
	}
	if err := col.Collect(context.Background(), stPost); err != nil {
		t.Fatalf("Collect post-CHECKPOINT turn failed: %v", err)
	}
	if stPost.Context.Used != 28_020 || stPost.Context.UsedUnknown || math.Abs(stPost.Context.UsedPct-2.7) > 1e-6 {
		t.Fatalf("post-CHECKPOINT turn context = %+v, want Used=28020 UsedPct=2.7", stPost.Context)
	}
}

func TestTranscriptClaudeCompactionExplicitZeroAndSidechainFilter(t *testing.T) {
	tmp := t.TempDir()
	txPath := filepath.Join(tmp, "claude.jsonl")
	initial := "" +
		`{"type":"assistant","timestamp":"2026-12-14T10:00:00Z","message":{"id":"m1","role":"assistant","model":"claude-opus-4-6","usage":{"input_tokens":50000,"cache_read_input_tokens":100000,"output_tokens":200}}}` + "\n" +
		`{"type":"assistant","isSidechain":true,"timestamp":"2026-12-14T10:00:05Z","message":{"id":"m-sub","role":"assistant","model":"claude-haiku-4-5","usage":{"input_tokens":800,"output_tokens":50}}}` + "\n"
	if err := os.WriteFile(txPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(cache.NewFileCache(filepath.Join(tmp, "cache")))

	// 1. Sidechain subagent message MUST NOT overwrite LatestContextUsed (150k) or LatestModel (opus).
	stMain := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
	}
	if err := col.Collect(context.Background(), stMain); err != nil {
		t.Fatalf("Collect claude sidechain failed: %v", err)
	}
	if stMain.Context.Used != 150_000 {
		t.Fatalf("sidechain corrupted Context.Used = %d, want 150000", stMain.Context.Used)
	}
	if stMain.Context.LimitSource != "builtin" || stMain.Context.PctSource != "derived" {
		t.Fatalf("transcript builtin fallback MUST set LimitSource=builtin PctSource=derived, got (%q, %q)", stMain.Context.LimitSource, stMain.Context.PctSource)
	}

	// 2. Host explicitly reports 0% (Used=0, UsedUnknown=false, HasPct=true, UsedPct=0) -> MUST NOT backfill 150k!
	stZero := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		Context: hud.MetricRatio{
			Used:        0,
			Limit:       200_000,
			HasLimit:    true,
			UsedPct:     0,
			HasPct:      true,
			UsedUnknown: false,
			LimitSource: "host",
			PctSource:   "host",
		},
	}
	if err := col.Collect(context.Background(), stZero); err != nil {
		t.Fatalf("Collect explicit zero failed: %v", err)
	}
	if stZero.Context.Used != 0 || stZero.Context.UsedPct != 0 {
		t.Fatalf("explicit 0%% was overwritten by transcript: %+v", stZero.Context)
	}

	// 3. Append compact_boundary -> MUST reset LatestContextUsed to 0 so post-compact unknown stays unknown.
	f, err := os.OpenFile(txPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"system","subtype":"compact_boundary","timestamp":"2026-12-14T10:01:00Z"}` + "\n")
	_ = f.Close()

	stCompact := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: txPath},
		Context: hud.MetricRatio{
			Limit:       200_000,
			HasLimit:    true,
			UsedUnknown: true,
			LimitSource: "host",
		},
	}
	if err := col.Collect(context.Background(), stCompact); err != nil {
		t.Fatalf("Collect post-compact failed: %v", err)
	}
	if stCompact.Context.Used != 0 || !stCompact.Context.UsedUnknown || stCompact.Context.HasPct {
		t.Fatalf("post-compact unknown polluted by pre-compaction context: %+v", stCompact.Context)
	}
	if stCompact.Session == nil || stCompact.Session.Compactions != 1 {
		t.Fatalf("expected Compactions=1, got %+v", stCompact.Session)
	}
}

func TestTranscriptCodexTotalTokenGuardModelContextWindowAndCompaction(t *testing.T) {
	tmp := t.TempDir()
	rollout := filepath.Join(tmp, "rollout-thr-ctx.jsonl")
	// Event 1: token_count with ONLY total_token_usage (2.5M cumulative!) and model_context_window=258400, NO last_token_usage.
	line1 := `{"ordinal":1,"type":"session_meta","timestamp":"2026-12-14T10:00:00Z","payload":{"id":"thr-ctx"}}` + "\n" +
		`{"ordinal":2,"type":"turn_context","timestamp":"2026-12-14T10:00:01Z","payload":{"turn_id":"t1","model":"gpt-5.4"}}` + "\n" +
		`{"ordinal":3,"type":"event_msg","timestamp":"2026-12-14T10:00:02Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":2500000,"cached_input_tokens":2000000,"output_tokens":50000},"last_token_usage":null,"model_context_window":258400}}}` + "\n"
	if err := os.WriteFile(rollout, []byte(line1), 0o600); err != nil {
		t.Fatal(err)
	}

	col := transcript.NewCollector(cache.NewFileCache(filepath.Join(tmp, "cache")))

	stTotalOnly := &hud.CanonicalState{
		HostID: "codex",
		Model:  hud.ModelInfo{ID: "gpt-5.4"},
		Workspace: hud.WorkspaceInfo{
			SessionID:      "thr-ctx",
			TranscriptPath: rollout,
		},
	}
	if err := col.Collect(context.Background(), stTotalOnly); err != nil {
		t.Fatalf("Collect codex total-only failed: %v", err)
	}
	if stTotalOnly.Context.Used != 0 {
		t.Fatalf("Codex cumulative total_token_usage poisoned Context.Used = %d, want 0", stTotalOnly.Context.Used)
	}
	if stTotalOnly.Context.Limit != 258_400 || !stTotalOnly.Context.HasLimit || stTotalOnly.Context.LimitSource != "host" {
		t.Fatalf("Codex model_context_window not applied: %+v", stTotalOnly.Context)
	}

	// Event 2: token_count WITH last_token_usage (64600 input_tokens) + model_context_window=258400 -> 25.0%.
	f, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"ordinal":4,"type":"event_msg","timestamp":"2026-12-14T10:00:05Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":2564600,"cached_input_tokens":2050000,"output_tokens":51000},"last_token_usage":{"input_tokens":64600,"cached_input_tokens":50000,"output_tokens":1000},"model_context_window":258400}}}` + "\n")
	_ = f.Close()

	stLast := &hud.CanonicalState{
		HostID: "codex",
		Model:  hud.ModelInfo{ID: "gpt-5.4"},
		Workspace: hud.WorkspaceInfo{
			SessionID:      "thr-ctx",
			TranscriptPath: rollout,
		},
	}
	if err := col.Collect(context.Background(), stLast); err != nil {
		t.Fatalf("Collect codex last_token_usage failed: %v", err)
	}
	if stLast.Context.Used != 64_600 || stLast.Context.Limit != 258_400 || math.Abs(stLast.Context.UsedPct-25.0) > 1e-6 {
		t.Fatalf("Codex last_token_usage context = %+v, want Used=64600 Limit=258400 Pct=25.0", stLast.Context)
	}

	// Event 3: context_compacted -> MUST increment Compactions and reset LatestContextUsed to 0.
	f2, err := os.OpenFile(rollout, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f2.WriteString(`{"ordinal":5,"type":"event_msg","timestamp":"2026-12-14T10:01:00Z","payload":{"type":"context_compacted"}}` + "\n")
	_ = f2.Close()

	stCompacted := &hud.CanonicalState{
		HostID: "codex",
		Model:  hud.ModelInfo{ID: "gpt-5.4"},
		Workspace: hud.WorkspaceInfo{
			SessionID:      "thr-ctx",
			TranscriptPath: rollout,
		},
		Context: hud.MetricRatio{UsedUnknown: true},
	}
	if err := col.Collect(context.Background(), stCompacted); err != nil {
		t.Fatalf("Collect codex context_compacted failed: %v", err)
	}
	if stCompacted.Session == nil || stCompacted.Session.Compactions != 1 {
		t.Fatalf("Codex context_compacted Compactions = %+v, want 1", stCompacted.Session)
	}
	if stCompacted.Context.Used != 0 || !stCompacted.Context.UsedUnknown {
		t.Fatalf("Codex post-compaction context polluted: %+v", stCompacted.Context)
	}
}
