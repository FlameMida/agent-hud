package transcript_test

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func TestTranscriptIncrementalCursorAndRewriteReset(t *testing.T) {
	tmpDir := t.TempDir()
	logPath := filepath.Join(tmpDir, "transcript.jsonl")

	// 1. Generate ~20 MiB simulated JSONL transcript.
	f, err := os.Create(logPath)
	if err != nil {
		t.Fatalf("create transcript: %v", err)
	}
	bw := bufio.NewWriterSize(f, 1<<20)
	padding := strings.Repeat("x", 900)
	const initialLines = 22000 // ~21 MiB
	const perLineInput = 10
	const perLineOutput = 5
	for i := 0; i < initialLines; i++ {
		_, _ = fmt.Fprintf(bw, `{"type":"assistant","timestamp":"2026-12-07T10:00:00Z","message":{"usage":{"input_tokens":%d,"output_tokens":%d},"content":[{"type":"text","text":"%s"}]}}`+"\n",
			perLineInput, perLineOutput, padding)
	}
	if err := bw.Flush(); err != nil {
		t.Fatalf("flush transcript: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close transcript: %v", err)
	}

	fi, err := os.Stat(logPath)
	if err != nil || fi.Size() < 18<<20 {
		t.Fatalf("expected >=18 MiB transcript, got %d (err=%v)", fi.Size(), err)
	}

	fc := cache.NewFileCache(t.TempDir())
	col := transcript.NewCollector(fc)

	state1 := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: logPath},
	}
	if err := col.Collect(context.Background(), state1); err != nil {
		t.Fatalf("first Collect: %v", err)
	}
	wantInitialTotal := int64(initialLines * (perLineInput + perLineOutput))
	if state1.Tokens == nil || state1.Tokens.Total != wantInitialTotal {
		t.Fatalf("initial Tokens = %+v, want Total=%d", state1.Tokens, wantInitialTotal)
	}

	// 2. Append ~4 KiB new turn with tokens + running tool call and re-collect incrementally.
	af, err := os.OpenFile(logPath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatalf("open for append: %v", err)
	}
	extraPad := strings.Repeat("y", 3500)
	appendLine := fmt.Sprintf(`{"type":"assistant","timestamp":"2026-12-07T10:05:00Z","message":{"usage":{"input_tokens":700,"output_tokens":300},"content":[{"type":"tool_use","id":"tu-1","name":"Bash","input":{"command":"go test ./..."}},{"type":"text","text":"%s"}]}}`+"\n", extraPad)
	if _, err := af.WriteString(appendLine); err != nil {
		t.Fatalf("append line: %v", err)
	}
	_ = af.Close()

	state2 := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: logPath},
	}
	if err := col.Collect(context.Background(), state2); err != nil {
		t.Fatalf("second Collect: %v", err)
	}
	if gotRead := col.LastBytesRead(); gotRead == 0 || gotRead > 8192 {
		t.Errorf("incremental LastBytesRead = %d, want >0 and <=8192", gotRead)
	}
	wantAfterAppend := wantInitialTotal + 1000
	if state2.Tokens == nil || state2.Tokens.Total != wantAfterAppend {
		t.Errorf("after append Tokens = %+v, want Total=%d", state2.Tokens, wantAfterAppend)
	}
	if len(state2.Tools) == 0 || state2.Tools[0].Name != "Bash" {
		t.Errorf("expected active Bash tool chip from appended turn, got %+v", state2.Tools)
	}

	// 3. Truncate & rewrite the file to ~2 KiB (simulating /compact rewrite) -> cursor must auto-reset.
	compactPad := strings.Repeat("z", 1800)
	rewritten := fmt.Sprintf(`{"type":"system","subtype":"compact_boundary","timestamp":"2026-12-07T10:06:00Z"}`+"\n"+
		`{"type":"assistant","timestamp":"2026-12-07T10:06:05Z","message":{"usage":{"input_tokens":1200,"output_tokens":300},"content":[{"type":"text","text":"%s"}]}}`+"\n", compactPad)
	if err := os.WriteFile(logPath, []byte(rewritten), 0o600); err != nil {
		t.Fatalf("rewrite compacted transcript: %v", err)
	}

	state3 := &hud.CanonicalState{
		HostID:    "claude",
		Workspace: hud.WorkspaceInfo{TranscriptPath: logPath},
	}
	if err := col.Collect(context.Background(), state3); err != nil {
		t.Fatalf("third Collect after rewrite: %v", err)
	}
	if state3.Tokens == nil || state3.Tokens.Total != 1500 {
		t.Errorf("after rewrite Tokens = %+v, want Total=1500", state3.Tokens)
	}
	if state3.Session == nil || state3.Session.Compactions != 1 {
		t.Errorf("expected Compactions=1 after compact_boundary, got %+v", state3.Session)
	}
}
