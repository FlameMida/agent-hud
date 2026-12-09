package qwen_test

import (
	"encoding/json"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/qwen"
)

// classicPayload is the 0.x (@qwen-code/qwen-code) status-line schema.
const classicPayload = `{
  "session_id": "qwen-sess-001",
  "version": "0.29.6",
  "model": { "display_name": "Qwen3-Coder-480B-A35B-Instruct" },
  "context_window": {
    "context_window_size": 262144,
    "used_percentage": 34.5,
    "remaining_percentage": 65.5,
    "current_usage": 1200,
    "total_input_tokens": 81000,
    "total_output_tokens": 9400
  },
  "workspace": { "current_dir": "/Users/dev/repos/agent-hud" },
  "git": { "branch": "feat/mainstream-host-adapters" },
  "vim": { "mode": "NORMAL" },
  "metrics": {
    "models": {
      "qwen3-coder-480b": {
        "api": { "total_requests": 12, "total_errors": 1, "total_latency_ms": 4500 },
        "tokens": { "prompt": 50000, "completion": 8000, "total": 58000, "cached": 30000, "thoughts": 1200 },
        "files": { "total_lines_added": 310, "total_lines_removed": 45 }
      },
      "qwen3-max": {
        "api": { "total_requests": 1, "total_errors": 0, "total_latency_ms": 900 },
        "tokens": { "prompt": 2000, "completion": 300, "total": 2300, "cached": 0, "thoughts": 0 }
      }
    }
  }
}`

func TestQwenClassicPayload(t *testing.T) {
	norm := qwen.NewNormalizer()
	if norm.ID() != "qwen" {
		t.Fatalf("ID() = %q, want qwen", norm.ID())
	}
	st, err := norm.Normalize([]byte(classicPayload), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.HostID != "qwen" {
		t.Fatalf("HostID = %q", st.HostID)
	}
	if st.Model.DisplayName != "Qwen3-Coder-480B-A35B-Instruct" || st.Model.Provider != "alibaba" {
		t.Fatalf("Model = %+v", st.Model)
	}
	if st.Workspace.CWD != "/Users/dev/repos/agent-hud" || st.Workspace.ProjectName != "agent-hud" || st.Workspace.SessionID != "qwen-sess-001" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Status.VimMode != "N" {
		t.Fatalf("VimMode = %q, want N", st.Status.VimMode)
	}
	// used_percentage wins; current_usage (last prompt token count) must NOT drive the context ratio.
	if !st.Context.HasPct || st.Context.UsedPct != 34.5 {
		t.Fatalf("Context = %+v, want UsedPct=34.5", st.Context)
	}
	if st.Context.Limit != 262144 || !st.Context.HasLimit {
		t.Fatalf("Context limit = %+v", st.Context)
	}
	// 34.5% of 262144 = 90439.68 -> 90440.
	if st.Context.Used != 90440 {
		t.Fatalf("Context.Used = %d, want 90440", st.Context.Used)
	}
	// The model with the most tokens (qwen3-coder-480b) wins.
	if st.Tokens == nil || st.Tokens.Input != 50000 || st.Tokens.Output != 8000 || st.Tokens.Total != 58000 {
		t.Fatalf("Tokens = %+v", st.Tokens)
	}
	if st.Tokens.CacheRead != 30000 || st.Tokens.CacheRatio == nil || st.Tokens.CacheRatio.UsedPct != 51.7 || !st.Tokens.CacheHot {
		t.Fatalf("cache = %+v (want 30000/58000 = 51.7%% hot)", st.Tokens)
	}
	if st.Git == nil || st.Git.Branch != "feat/mainstream-host-adapters" {
		t.Fatalf("Git = %+v", st.Git)
	}
	if st.Session == nil || st.Session.HostVersion != "0.29.6" {
		t.Fatalf("Session = %+v", st.Session)
	}
	if st.Cost != nil {
		t.Fatalf("classic schema reports no cost, got %+v", st.Cost)
	}
}

func TestQwenNextGenClaudeShapedPayload(t *testing.T) {
	norm := qwen.NewNormalizer()
	// @qwen-code/cli 1.0 switches to a Claude-shaped payload with root-level statusLine config.
	raw := `{
	  "session_id": "ng-1",
	  "cwd": "/work/next-gen",
	  "transcript_path": "/home/dev/.qwen/projects/x/ng-1.jsonl",
	  "permission_mode": "yolo",
	  "output_style": { "name": "compact" },
	  "model": { "id": "qwen3.5-plus", "display_name": "Qwen 3.5 Plus" },
	  "context_window": { "context_window_size": 1000000, "used_percentage": 12.5 },
	  "cost": { "total_cost_usd": 0.1842, "total_duration_ms": 74000 }
	}`
	st, err := norm.Normalize([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.CWD != "/work/next-gen" || st.Workspace.ProjectName != "next-gen" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Workspace.TranscriptPath == "" {
		t.Fatalf("transcript_path must be forwarded: %+v", st.Workspace)
	}
	if st.Model.ID != "qwen3.5-plus" || st.Model.DisplayName != "Qwen 3.5 Plus" {
		t.Fatalf("Model = %+v", st.Model)
	}
	if st.Status.CycleMode != "AUTO" || st.Status.OutputStyle != "compact" {
		t.Fatalf("Status = %+v, want AUTO / compact", st.Status)
	}
	if st.Context.UsedPct != 12.5 || st.Context.Used != 125000 {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Cost == nil || !st.Cost.HasSession || st.Cost.SessionUSD != 0.1842 {
		t.Fatalf("Cost = %+v", st.Cost)
	}
	if st.DurationSec != 74 {
		t.Fatalf("DurationSec = %d, want 74", st.DurationSec)
	}
}

func TestQwenOutsideRepositoryAndMinimalPayload(t *testing.T) {
	norm := qwen.NewNormalizer()
	// Outside a repo the git object is absent entirely; context fields may be missing early on.
	raw, _ := json.Marshal(map[string]any{
		"session_id": "min",
		"model":      map[string]any{"display_name": "Qwen3-Coder"},
		"workspace":  map[string]any{"current_dir": "/tmp/no-repo"},
		"context_window": map[string]any{
			"context_window_size": 1000000,
		},
	})
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Git != nil {
		t.Fatalf("git must stay nil outside a repository, got %+v", st.Git)
	}
	if st.Context.HasLimit && st.Context.Limit != 1000000 {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Context.HasPct || st.Context.Used != 0 {
		t.Fatalf("no usage data yet must not fabricate a percentage: %+v", st.Context)
	}
	if st.Tokens != nil {
		t.Fatalf("no metrics must leave Tokens nil, got %+v", st.Tokens)
	}
}

func TestQwenRemainingPercentageFallback(t *testing.T) {
	norm := qwen.NewNormalizer()
	st, err := norm.Normalize([]byte(`{"context_window":{"context_window_size":200000,"remaining_percentage":87.3}}`), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 12.7 {
		t.Fatalf("Context = %+v, want UsedPct=12.7 from 100-87.3", st.Context)
	}
	if st.Context.Used != 25400 {
		t.Fatalf("Context.Used = %d, want 25400", st.Context.Used)
	}
}

func TestQwenTotalCountersFallbackWithoutMetrics(t *testing.T) {
	norm := qwen.NewNormalizer()
	st, err := norm.Normalize([]byte(`{"context_window":{"total_input_tokens":100,"total_output_tokens":40}}`), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Tokens == nil || st.Tokens.Total != 140 || st.Tokens.Input != 100 || st.Tokens.Output != 40 {
		t.Fatalf("Tokens = %+v, want 100/40/140", st.Tokens)
	}
}

func TestQwenDegenerateInputs(t *testing.T) {
	norm := qwen.NewNormalizer()

	st, err := norm.Normalize(nil, map[string]string{"PWD": "/tmp/qwen-pwd"})
	if err != nil {
		t.Fatalf("empty stdin must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/qwen-pwd" || st.Workspace.ProjectName != "qwen-pwd" {
		t.Fatalf("PWD fallback = %+v", st.Workspace)
	}

	if _, err := norm.Normalize([]byte(`{"model":{"display_name":"cut`), nil); err == nil {
		t.Fatalf("malformed JSON must return an error")
	}

	// Nulls everywhere must not panic and must fall back to PWD.
	nulls := []byte(`{"session_id":null,"version":null,"model":null,"context_window":null,"workspace":null,"git":null,"vim":null,"metrics":null,"cwd":null,"permission_mode":null,"output_style":null,"cost":null}`)
	st, err = norm.Normalize(nulls, map[string]string{"PWD": "/tmp/nulls"})
	if err != nil {
		t.Fatalf("null payload must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/nulls" || st.Context.HasPct || st.Tokens != nil {
		t.Fatalf("null payload = %+v", st)
	}

	// Empty object: everything optional.
	st, err = norm.Normalize([]byte(`{}`), nil)
	if err != nil || st.Context.HasPct || st.Model.DisplayName != "" {
		t.Fatalf("empty object = %+v err=%v", st, err)
	}
}

func TestQwenDetectWidth(t *testing.T) {
	norm := qwen.NewNormalizer()
	cases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{"default", nil, 0, 120},
		{"default with padding", nil, 6, 108},
		{"COLUMNS", map[string]string{"COLUMNS": "88"}, 0, 88},
		{"COLUMNS with padding", map[string]string{"COLUMNS": "88"}, 4, 80},
		{"clamps to 20", map[string]string{"COLUMNS": "24"}, 10, 20},
		{"zero COLUMNS ignored", map[string]string{"COLUMNS": "0"}, 0, 120},
		{"garbage COLUMNS ignored", map[string]string{"COLUMNS": "abc"}, 0, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm.DetectWidth([]byte(classicPayload), tc.env, tc.pad); got != tc.want {
				t.Fatalf("DetectWidth = %d, want %d", got, tc.want)
			}
		})
	}
}

// TestQwenNegativeCostIgnored: negative or non-finite cost values must not become a negative spend.
func TestQwenNegativeCostIgnored(t *testing.T) {
	for name, cost := range map[string]string{"negative": `-1.5`, "nan-like": `1e400`} {
		t.Run(name, func(t *testing.T) {
			raw := `{"cwd":"/p","cost":{"total_cost_usd":` + cost + `}}`
			st, err := qwen.NewNormalizer().Normalize([]byte(raw), nil)
			if err != nil {
				t.Fatalf("Normalize: %v", err)
			}
			if st.Cost != nil {
				t.Fatalf("cost = %+v, want nil for %s", st.Cost, cost)
			}
		})
	}
}

// TestQwenCurrentUsageAcceptsBothShapes guards the context_window.current_usage contract: a number
// in classic Qwen Code (the last-prompt token count, used only as a fallback) but an object in
// Claude-shaped payloads. A type mismatch here used to fail the whole decode and blank the HUD.
func TestQwenCurrentUsageAcceptsBothShapes(t *testing.T) {
	norm := qwen.NewNormalizer()

	// Object shape (Claude-shaped payload): must decode, and must not fabricate a percentage.
	obj := `{"cwd":"/p","model":{"display_name":"Qwen3.5 Plus","id":"qwen3.5-plus"},"context_window":{"context_window_size":1000000,"current_usage":{"input_tokens":64000,"output_tokens":1200,"cache_read_input_tokens":8000}}}`
	st, err := norm.Normalize([]byte(obj), nil)
	if err != nil {
		t.Fatalf("object current_usage must not fail the decode: %v", err)
	}
	if st.Model.DisplayName != "Qwen3.5 Plus" {
		t.Fatalf("model lost: %+v", st.Model)
	}
	if st.Context.HasPct || st.Context.Used != 0 || !st.Context.HasLimit || st.Context.Limit != 1000000 {
		t.Fatalf("object current_usage must not drive the ratio: %+v", st.Context)
	}

	// Numeric shape without a percentage: the fallback estimate still applies.
	num := `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":50000}}`
	st, err = norm.Normalize([]byte(num), nil)
	if err != nil {
		t.Fatalf("numeric current_usage: %v", err)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 25 || st.Context.Used != 50000 {
		t.Fatalf("numeric fallback = %+v, want 25%% / 50000", st.Context)
	}

	// A percentage always wins over the numeric fallback.
	withPct := `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":50000,"used_percentage":60}}`
	st, err = norm.Normalize([]byte(withPct), nil)
	if err != nil {
		t.Fatalf("current_usage + used_percentage: %v", err)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 60 {
		t.Fatalf("used_percentage must win: %+v", st.Context)
	}

	// Degenerate shapes: null, a string, a negative number and an overflowing literal are "no number".
	for name, raw := range map[string]string{
		"null":     `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":null}}`,
		"string":   `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":"64000"}}`,
		"negative": `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":-5}}`,
		"array":    `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":[1,2]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			st, err := norm.Normalize([]byte(raw), nil)
			if err != nil {
				t.Fatalf("Normalize(%s): %v", name, err)
			}
			if st.Context.HasPct || st.Context.Used != 0 {
				t.Fatalf("%s current_usage must not fabricate usage: %+v", name, st.Context)
			}
		})
	}

	// An overflowing number literal (1e400) is neutralized by the tolerant decoder rather than
	// blanking the HUD; the fallback then simply sees no number.
	over := `{"cwd":"/p","context_window":{"context_window_size":200000,"current_usage":1e400}}`
	st, err = norm.Normalize([]byte(over), nil)
	if err != nil {
		t.Fatalf("1e400 current_usage must not fail the decode: %v", err)
	}
	if st.Context.HasPct {
		t.Fatalf("1e400 must not fabricate usage: %+v", st.Context)
	}
}

// TestQwenDetectWidthCapsBogusColumns: the emitter pads right-aligned rows out to the full
// width budget, so an unbounded COLUMNS would allocate a multi-megabyte line on every refresh.
// Measured before the cap: COLUMNS=1000000 produced a 1,000,247-byte status line.
func TestQwenDetectWidthCapsBogusColumns(t *testing.T) {
	norm := qwen.NewNormalizer()
	if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": "1000000"}, 0); got != 1000 {
		t.Fatalf("DetectWidth(COLUMNS=1000000) = %d, want 1000", got)
	}
	if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": "1000000"}, 900); got != 1000 {
		t.Fatalf("DetectWidth(COLUMNS=1000000, pad=900) = %d, want 1000 (cap applied after padding)", got)
	}
	// A normal width is untouched by the cap.
	if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": "88"}, 4); got != 80 {
		t.Fatalf("DetectWidth(COLUMNS=88, pad=4) = %d, want 80", got)
	}
}
