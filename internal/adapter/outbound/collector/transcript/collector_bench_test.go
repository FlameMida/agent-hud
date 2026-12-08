package transcript_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/collector/transcript"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

func buildBenchTranscriptFile(b *testing.B, lineCount int) (string, int64) {
	b.Helper()
	var sb strings.Builder
	sb.Grow(lineCount * 600)
	for i := 0; i < lineCount; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sb,
				`{"type":"assistant","timestamp":"2026-12-08T00:%02d:%02dZ","model":"claude-opus-4-6","duration_ms":1450,"message":{"role":"assistant","model":"claude-opus-4-6","usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":2048},"content":[{"type":"text","text":"Analyzing hexagonal architecture boundaries across layout, emitter, and collector adapters for render pass %d..."},{"type":"tool_use","id":"toolu_%04d","name":"Read","input":{"file_path":"/Users/maverick/workspace/agent-hud/internal/domain/layout/segments.go","offset":1,"limit":200}}]}}`+"\n",
				i/60, i%60, 12000+i*150, 420+i*10, 88000+i*300, i, i)
		case 1:
			fmt.Fprintf(&sb,
				`{"type":"user","timestamp":"2026-12-08T00:%02d:%02dZ","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%04d","is_error":false,"content":"%s"}]}}`+"\n",
				i/60, i%60, i-1, strings.Repeat("func renderSegment(rc renderCtx) (SegmentNode, bool) { return SegmentNode{}, true } ", 6))
		case 2:
			fmt.Fprintf(&sb,
				`{"type":"assistant","timestamp":"2026-12-08T00:%02d:%02dZ","model":"claude-opus-4-6","duration_ms":980,"message":{"role":"assistant","usage":{"input_tokens":%d,"output_tokens":%d,"cache_read_input_tokens":%d,"cache_creation_input_tokens":512},"content":[{"type":"tool_use","id":"toolu_%04d","name":"Bash","input":{"command":"CGO_ENABLED=0 go test -race ./internal/domain/layout/...","timeout":60000,"extra_payload":"%s"}},{"type":"tool_use","id":"toolu_ag_%04d","name":"Agent","input":{"role":"Code Reviewer","description":"Audit layout and emitter invariants"}}]}}`+"\n",
				i/60, i%60, 14000+i*100, 310+i*8, 92000+i*250, i, strings.Repeat("x", 256), i)
		default:
			fmt.Fprintf(&sb,
				`{"type":"user","timestamp":"2026-12-08T00:%02d:%02dZ","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_%04d","is_error":false,"content":"ok github.com/FlameMida/agent-hud/internal/domain/layout 1.24s"}]}}`+"\n",
				i/60, i%60, i-1)
		}
	}
	path := filepath.Join(b.TempDir(), "session.jsonl")
	data := []byte(sb.String())
	if err := os.WriteFile(path, data, 0o600); err != nil {
		b.Fatal(err)
	}
	return path, int64(len(data))
}

func BenchmarkCollect(b *testing.B) {
	path, size := buildBenchTranscriptFile(b, 200)
	col := transcript.NewCollector(nil)
	ctx := context.Background()

	b.ReportAllocs()
	b.SetBytes(size)
	for b.Loop() {
		st := hud.CanonicalState{
			HostID:    "claude",
			Workspace: hud.WorkspaceInfo{TranscriptPath: path},
		}
		if err := col.Collect(ctx, &st); err != nil {
			b.Fatal(err)
		}
		if st.Tokens == nil || st.Tokens.Total == 0 {
			b.Fatal("expected parsed tokens")
		}
	}
}
