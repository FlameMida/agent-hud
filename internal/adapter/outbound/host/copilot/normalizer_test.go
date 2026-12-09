package copilot_test

import (
	"encoding/json"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/copilot"
)

// fullPayload follows the Claude-shaped superset GitHub Copilot CLI >= 1.0.51 writes to stdin.
const fullPayload = `{
  "cwd": "/Users/dev/proj",
  "session_id": "cp-9f1",
  "session_name": "Add host adapters",
  "transcript_path": "/Users/dev/.copilot/sessions/cp-9f1.jsonl",
  "version": "1.0.122",
  "model": { "id": "claude-sonnet-4.5", "display_name": "Claude Sonnet 4.5" },
  "workspace": { "current_dir": "/Users/dev/proj" },
  "cost": {
    "total_api_duration_ms": 30000,
    "total_lines_added": 420,
    "total_lines_removed": 88,
    "total_duration_ms": 95000,
    "total_premium_requests": 7
  },
  "context_window": {
    "total_input_tokens": 120000,
    "total_output_tokens": 15000,
    "total_cache_read_tokens": 70000,
    "total_cache_write_tokens": 20000,
    "total_reasoning_tokens": 3000,
    "total_tokens": 135000,
    "context_window_size": 200000,
    "last_call_input_tokens": 60000,
    "last_call_output_tokens": 900,
    "used_percentage": 38.5,
    "remaining_percentage": 61.5,
    "current_context_tokens": 77000
  },
  "remote": { "connected": false }
}`

func TestCopilotFullPayload(t *testing.T) {
	norm := copilot.NewNormalizer()
	if norm.ID() != "copilot" {
		t.Fatalf("ID() = %q, want copilot", norm.ID())
	}
	st, err := norm.Normalize([]byte(fullPayload), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.HostID != "copilot" {
		t.Fatalf("HostID = %q", st.HostID)
	}
	if st.Workspace.CWD != "/Users/dev/proj" || st.Workspace.ProjectName != "proj" || st.Workspace.SessionID != "cp-9f1" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Workspace.TranscriptPath == "" {
		t.Fatalf("transcript_path must be forwarded: %+v", st.Workspace)
	}
	if st.Model.ID != "claude-sonnet-4.5" || st.Model.DisplayName != "Claude Sonnet 4.5" || st.Model.Provider != "anthropic" {
		t.Fatalf("Model = %+v", st.Model)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 38.5 || st.Context.Used != 77000 || st.Context.Limit != 200000 {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Tokens == nil || st.Tokens.Input != 120000 || st.Tokens.Output != 15000 || st.Tokens.Total != 135000 {
		t.Fatalf("Tokens = %+v", st.Tokens)
	}
	// 70000 / (120000 + 70000 + 20000) = 33.3%.
	if st.Tokens.CacheRead != 70000 || st.Tokens.CacheRatio == nil || st.Tokens.CacheRatio.UsedPct != 33.3 || st.Tokens.CacheHot {
		t.Fatalf("cache = %+v", st.Tokens)
	}
	if st.DurationSec != 95 {
		t.Fatalf("DurationSec = %d, want 95", st.DurationSec)
	}
	// Copilot reports no USD cost.
	if st.Cost != nil {
		t.Fatalf("Copilot reports no USD cost, got %+v", st.Cost)
	}
	if st.Session == nil || st.Session.Title != "Add host adapters" || st.Session.HostVersion != "1.0.122" {
		t.Fatalf("Session = %+v", st.Session)
	}
	if st.Status.CycleMode != "" {
		t.Fatalf("disconnected remote must not set a cycle mode: %+v", st.Status)
	}
}

func TestCopilotContextFieldFallbacks(t *testing.T) {
	norm := copilot.NewNormalizer()
	t.Run("current_context_used_percentage wins", func(t *testing.T) {
		raw := `{"context_window":{"context_window_size":1000,"current_context_used_percentage":12.3,"used_percentage":99}}`
		st, _ := norm.Normalize([]byte(raw), nil)
		if st.Context.UsedPct != 12.3 || st.Context.Used != 123 {
			t.Fatalf("Context = %+v", st.Context)
		}
	})
	t.Run("remaining_tokens derives used", func(t *testing.T) {
		raw := `{"context_window":{"context_window_size":1000,"remaining_tokens":600}}`
		st, _ := norm.Normalize([]byte(raw), nil)
		if st.Context.Used != 400 || st.Context.UsedPct != 40 || !st.Context.HasPct {
			t.Fatalf("Context = %+v, want 400 / 40%%", st.Context)
		}
	})
	t.Run("displayed_context_limit used when size is zero", func(t *testing.T) {
		raw := `{"context_window":{"context_window_size":0,"displayed_context_limit":5000,"current_context_tokens":1000}}`
		st, _ := norm.Normalize([]byte(raw), nil)
		if st.Context.Limit != 5000 || !st.Context.HasLimit || st.Context.UsedPct != 20 {
			t.Fatalf("Context = %+v", st.Context)
		}
	})
	t.Run("remaining_percentage fallback", func(t *testing.T) {
		raw := `{"context_window":{"context_window_size":2000,"remaining_percentage":90.5}}`
		st, _ := norm.Normalize([]byte(raw), nil)
		if st.Context.UsedPct != 9.5 || st.Context.Used != 190 {
			t.Fatalf("Context = %+v", st.Context)
		}
	})
	t.Run("no context data fabricates nothing", func(t *testing.T) {
		st, _ := norm.Normalize([]byte(`{"context_window":{}}`), nil)
		if st.Context.HasPct || st.Context.HasLimit || st.Context.Used != 0 {
			t.Fatalf("Context = %+v", st.Context)
		}
	})
}

func TestCopilotCurrentUsageFallbackAndRemote(t *testing.T) {
	norm := copilot.NewNormalizer()
	// When cumulative totals are absent, current_usage supplies the token breakdown.
	raw := `{
	  "context_window": {
	    "current_usage": { "input_tokens": 1000, "output_tokens": 200, "cache_creation_input_tokens": 300, "cache_read_input_tokens": 5000 }
	  },
	  "remote": { "connected": true, "task_type": "copilot-coding-agent", "task_name": "fix-bug", "task_url": "https://github.com/org/repo/tasks/1" }
	}`
	st, err := norm.Normalize([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Tokens == nil || st.Tokens.Input != 6300 || st.Tokens.Output != 200 || st.Tokens.Total != 6500 {
		t.Fatalf("Tokens = %+v, want input 1000+300+5000", st.Tokens)
	}
	if st.Status.CycleMode != "COPILOT-CODING-AGENT" {
		t.Fatalf("connected remote task must surface as a cycle tag: %+v", st.Status)
	}

	// Connected without a task type -> generic REMOTE tag.
	st, _ = norm.Normalize([]byte(`{"remote":{"connected":true}}`), nil)
	if st.Status.CycleMode != "REMOTE" {
		t.Fatalf("CycleMode = %q, want REMOTE", st.Status.CycleMode)
	}
}

func TestCopilotProviderDerivation(t *testing.T) {
	norm := copilot.NewNormalizer()
	cases := map[string]string{
		"claude-sonnet-4.5": "anthropic",
		"gpt-5.4":           "openai",
		"gemini-3-pro":      "google",
		"grok-4":            "xai",
		"mystery-llm":       "",
	}
	for id, want := range cases {
		raw, _ := json.Marshal(map[string]any{"model": map[string]any{"id": id, "display_name": id}})
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", id, err)
		}
		if st.Model.Provider != want {
			t.Errorf("provider(%q) = %q, want %q", id, st.Model.Provider, want)
		}
	}
	// Missing display_name falls back to id.
	raw, _ := json.Marshal(map[string]any{"model": map[string]any{"id": "gpt-5.4"}})
	st, _ := norm.Normalize(raw, nil)
	if st.Model.DisplayName != "gpt-5.4" {
		t.Fatalf("DisplayName = %q, want gpt-5.4", st.Model.DisplayName)
	}
}

func TestCopilotDegenerateInputs(t *testing.T) {
	norm := copilot.NewNormalizer()

	st, err := norm.Normalize(nil, map[string]string{"PWD": "/tmp/copilot-pwd"})
	if err != nil {
		t.Fatalf("empty stdin must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/copilot-pwd" || st.Workspace.ProjectName != "copilot-pwd" {
		t.Fatalf("PWD fallback = %+v", st.Workspace)
	}

	if _, err := norm.Normalize([]byte(`{"cwd":"cut`), nil); err == nil {
		t.Fatalf("malformed JSON must return an error")
	}

	nulls := []byte(`{"cwd":null,"session_id":null,"session_name":null,"transcript_path":null,"version":null,"model":null,"workspace":null,"cost":null,"context_window":null,"remote":null}`)
	st, err = norm.Normalize(nulls, map[string]string{"PWD": "/tmp/nulls"})
	if err != nil {
		t.Fatalf("null payload must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/nulls" || st.Context.HasPct || st.Tokens != nil || st.Session != nil {
		t.Fatalf("null payload = %+v", st)
	}

	// workspace.current_dir preferred over cwd.
	raw, _ := json.Marshal(map[string]any{"cwd": "/from/cwd", "workspace": map[string]any{"current_dir": "/from/workspace"}})
	st, _ = norm.Normalize(raw, nil)
	if st.Workspace.CWD != "/from/workspace" {
		t.Fatalf("cwd precedence = %q", st.Workspace.CWD)
	}
}

func TestCopilotDetectWidth(t *testing.T) {
	norm := copilot.NewNormalizer()
	cases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{"default", nil, 0, 120},
		{"COLUMNS", map[string]string{"COLUMNS": "96"}, 0, 96},
		{"COLUMNS with padding", map[string]string{"COLUMNS": "96"}, 8, 80},
		{"clamps", map[string]string{"COLUMNS": "30"}, 10, 20},
		{"zero ignored", map[string]string{"COLUMNS": "0"}, 0, 120},
		{"garbage ignored", map[string]string{"COLUMNS": "n/a"}, 0, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm.DetectWidth([]byte(fullPayload), tc.env, tc.pad); got != tc.want {
				t.Fatalf("DetectWidth = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestCopilotWindowsPathProjectName(t *testing.T) {
	norm := copilot.NewNormalizer()
	st, err := norm.Normalize([]byte(`{"cwd":"C:\\Users\\dev\\proj"}`), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.ProjectName != "proj" {
		t.Fatalf("ProjectName = %q, want proj", st.Workspace.ProjectName)
	}
}

// TestCopilotUsedCappedAtLimit: a host reporting used > limit must not yield an impossible fraction.
func TestCopilotUsedCappedAtLimit(t *testing.T) {
	st, err := copilot.NewNormalizer().Normalize([]byte(`{"cwd":"/p","context_window":{"context_window_size":1000,"current_context_tokens":5000}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Context.Used != st.Context.Limit || st.Context.Limit != 1000 {
		t.Fatalf("context = %+v, want Used capped at Limit 1000", st.Context)
	}
	if st.Context.UsedPct < 99.9 || st.Context.UsedPct > 100 {
		t.Fatalf("pct = %v, want 100", st.Context.UsedPct)
	}
	if st.Context.Limit < 0 || st.Context.Used < 0 {
		t.Fatalf("negative context values: %+v", st.Context)
	}
}

// TestCopilotDetectWidthCapsBogusColumns: the emitter pads right-aligned rows out to the full
// width budget, so an unbounded COLUMNS would allocate a multi-megabyte line on every refresh.
// Measured before the cap: COLUMNS=1000000 produced a 1,000,247-byte status line.
func TestCopilotDetectWidthCapsBogusColumns(t *testing.T) {
	norm := copilot.NewNormalizer()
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
