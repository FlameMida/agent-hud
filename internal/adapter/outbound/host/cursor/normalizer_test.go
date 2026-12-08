package cursor_test

import (
	"encoding/json"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/cursor"
)

// liveCapturedShape mirrors the payload documented by Cursor's bundled statusline skill and
// independently measured by the telltale capture (cursor-agent 2026.08.04).
const liveCapturedShape = `{
  "session_id": "cur-abc123",
  "transcript_path": "/Users/dev/proj/.cursor/transcripts/cur-abc123.jsonl",
  "render_width_chars": 118,
  "cwd": "/Users/dev/proj",
  "model": { "id": "claude-sonnet-4-5", "display_name": "Sonnet 4.5", "param_summary": "High" },
  "workspace": { "current_dir": "/Users/dev/proj", "project_dir": "/Users/dev/proj/.cursor/transcripts", "added_dirs": [] },
  "version": "2026.08.11-e8db854",
  "output_style": { "name": "default" },
  "context_window": {
    "total_input_tokens": 69000,
    "total_output_tokens": null,
    "context_window_size": 200000,
    "used_percentage": 34.5,
    "remaining_percentage": 65.5,
    "current_usage": null
  },
  "vim": { "mode": "NORMAL" },
  "worktree": { "name": "main", "path": "/Users/dev/proj" },
  "autorun": false
}`

func TestCursorLiveCapturedPayload(t *testing.T) {
	norm := cursor.NewNormalizer()
	if norm.ID() != "cursor" {
		t.Fatalf("ID() = %q, want cursor", norm.ID())
	}
	st, err := norm.Normalize([]byte(liveCapturedShape), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.HostID != "cursor" {
		t.Fatalf("HostID = %q", st.HostID)
	}
	if st.Workspace.CWD != "/Users/dev/proj" || st.Workspace.ProjectName != "proj" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	// project_dir is the TRANSCRIPT directory, not the project root: it must NOT leak into ProjectDir.
	if st.Workspace.ProjectDir != "" {
		t.Fatalf("ProjectDir must stay empty (project_dir is the transcript dir), got %q", st.Workspace.ProjectDir)
	}
	if st.Workspace.TranscriptPath != "/Users/dev/proj/.cursor/transcripts/cur-abc123.jsonl" || st.Workspace.SessionID != "cur-abc123" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Model.ID != "claude-sonnet-4-5" || st.Model.DisplayName != "Sonnet 4.5" || st.Model.Provider != "anthropic" {
		t.Fatalf("Model = %+v", st.Model)
	}
	if st.Model.RouteTag != "" || st.Model.FastMode {
		t.Fatalf("param_summary High must not be treated as MAX/fast: %+v", st.Model)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 34.5 || st.Context.Limit != 200000 || !st.Context.HasLimit {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Context.Used != 69000 {
		t.Fatalf("Context.Used = %d, want 69000 (from percentage: 34.5%% of 200000)", st.Context.Used)
	}
	// total_output_tokens is null -> 0; tokens derive from total_input_tokens.
	if st.Tokens == nil || st.Tokens.Input != 69000 || st.Tokens.Output != 0 || st.Tokens.Total != 69000 {
		t.Fatalf("Tokens = %+v", st.Tokens)
	}
	if st.Status.VimMode != "N" || st.Status.OutputStyle != "default" {
		t.Fatalf("Status = %+v", st.Status)
	}
	if st.Status.CycleMode != "" {
		t.Fatalf("autorun=false must not set a cycle mode: %+v", st.Status)
	}
	if st.Session == nil || st.Session.HostVersion != "2026.08.11-e8db854" {
		t.Fatalf("Session = %+v", st.Session)
	}
	// Cursor never reports cost.
	if st.Cost != nil {
		t.Fatalf("Cursor reports no cost, got %+v", st.Cost)
	}
}

func TestCursorRenderWidthTakesPrecedence(t *testing.T) {
	norm := cursor.NewNormalizer()
	raw := []byte(`{"render_width_chars":118}`)
	// Payload width wins over COLUMNS and excludes agent-hud's own padding.
	if got := norm.DetectWidth(raw, map[string]string{"COLUMNS": "200"}, 0); got != 118 {
		t.Fatalf("DetectWidth(payload) = %d, want 118", got)
	}
	if got := norm.DetectWidth(raw, map[string]string{"COLUMNS": "200"}, 4); got != 110 {
		t.Fatalf("DetectWidth(payload,pad=4) = %d, want 110", got)
	}
	// Without a usable payload width, COLUMNS is used.
	if got := norm.DetectWidth([]byte(`{"render_width_chars":0}`), map[string]string{"COLUMNS": "100"}, 0); got != 100 {
		t.Fatalf("DetectWidth(COLUMNS) = %d, want 100", got)
	}
	// No payload, no COLUMNS -> 120.
	if got := norm.DetectWidth(nil, nil, 0); got != 120 {
		t.Fatalf("DetectWidth(default) = %d, want 120", got)
	}
	// Malformed payload must not break width detection.
	if got := norm.DetectWidth([]byte(`not json`), map[string]string{"COLUMNS": "80"}, 0); got != 80 {
		t.Fatalf("DetectWidth(malformed) = %d, want 80", got)
	}
	// Tiny render_width_chars clamps to the 20-column floor.
	if got := norm.DetectWidth([]byte(`{"render_width_chars":5}`), nil, 0); got != 20 {
		t.Fatalf("DetectWidth(tiny) = %d, want 20", got)
	}
}

func TestCursorVariants(t *testing.T) {
	norm := cursor.NewNormalizer()

	t.Run("max_mode and param_summary max set MAX route tag", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"model": map[string]any{"id": "gpt-5.4", "display_name": "GPT-5.4", "max_mode": true},
		})
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize: %v", err)
		}
		if st.Model.RouteTag != "MAX" || st.Model.Provider != "openai" {
			t.Fatalf("Model = %+v, want RouteTag=MAX provider=openai", st.Model)
		}
	})

	t.Run("autorun true sets AUTO and absent leaves cycle mode empty", func(t *testing.T) {
		on, _ := norm.Normalize([]byte(`{"autorun":true}`), nil)
		off, _ := norm.Normalize([]byte(`{"autorun":false}`), nil)
		absent, _ := norm.Normalize([]byte(`{}`), nil)
		if on.Status.CycleMode != "AUTO" || off.Status.CycleMode != "" || absent.Status.CycleMode != "" {
			t.Fatalf("cycle modes = %q / %q / %q, want AUTO / empty / empty", on.Status.CycleMode, off.Status.CycleMode, absent.Status.CycleMode)
		}
	})

	t.Run("remaining_percentage fallback and used tokens derived", func(t *testing.T) {
		st, _ := norm.Normalize([]byte(`{"context_window":{"context_window_size":1000,"remaining_percentage":80}}`), nil)
		if !st.Context.HasPct || st.Context.UsedPct != 20 || st.Context.Used != 200 {
			t.Fatalf("Context = %+v, want 20%% / 200", st.Context)
		}
	})

	t.Run("null used_percentage early in session leaves context unknown", func(t *testing.T) {
		st, _ := norm.Normalize([]byte(`{"context_window":{"context_window_size":200000,"used_percentage":null,"remaining_percentage":null,"current_usage":null}}`), nil)
		if st.Context.HasPct || st.Context.Used != 0 {
			t.Fatalf("Context = %+v, want no fabricated usage", st.Context)
		}
		if !st.Context.HasLimit || st.Context.Limit != 200000 {
			t.Fatalf("limit should still be known: %+v", st.Context)
		}
	})

	t.Run("added_dirs counted and session_name used as title", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{
			"session_name": "Refactor HUD",
			"workspace":    map[string]any{"current_dir": "/w", "added_dirs": []string{"/a", "/b", "/c"}},
		})
		st, _ := norm.Normalize(raw, nil)
		if st.Workspace.ExtraDirCount != 3 {
			t.Fatalf("ExtraDirCount = %d, want 3", st.Workspace.ExtraDirCount)
		}
		if st.Session == nil || st.Session.Title != "Refactor HUD" {
			t.Fatalf("Session = %+v", st.Session)
		}
	})

	t.Run("vim INSERT maps to I and compact output style is kept", func(t *testing.T) {
		raw, _ := json.Marshal(map[string]any{"vim": map[string]any{"mode": "INSERT"}, "output_style": map[string]any{"name": "compact"}})
		st, _ := norm.Normalize(raw, nil)
		if st.Status.VimMode != "I" || st.Status.OutputStyle != "compact" {
			t.Fatalf("Status = %+v", st.Status)
		}
	})

	t.Run("total_duration_ms maps to DurationSec", func(t *testing.T) {
		st, _ := norm.Normalize([]byte(`{"cost":{"total_duration_ms":45000}}`), nil)
		if st.DurationSec != 45 {
			t.Fatalf("DurationSec = %d, want 45", st.DurationSec)
		}
		if st.Cost != nil {
			t.Fatalf("duration alone must not create a Cost record: %+v", st.Cost)
		}
	})

	t.Run("display_name falls back to id", func(t *testing.T) {
		st, _ := norm.Normalize([]byte(`{"model":{"id":"gemini-3-pro"}}`), nil)
		if st.Model.DisplayName != "gemini-3-pro" || st.Model.Provider != "google" {
			t.Fatalf("Model = %+v", st.Model)
		}
	})
}

func TestCursorDegenerateInputs(t *testing.T) {
	norm := cursor.NewNormalizer()

	st, err := norm.Normalize(nil, map[string]string{"PWD": "/tmp/cursor-pwd"})
	if err != nil {
		t.Fatalf("empty stdin must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/cursor-pwd" || st.Workspace.ProjectName != "cursor-pwd" {
		t.Fatalf("PWD fallback = %+v", st.Workspace)
	}

	if _, err := norm.Normalize([]byte(`{"session_id":"cut`), nil); err == nil {
		t.Fatalf("malformed JSON must return an error")
	}

	nulls := []byte(`{"session_id":null,"session_name":null,"transcript_path":null,"cwd":null,"version":null,"model":null,"workspace":null,"output_style":null,"vim":null,"context_window":null,"cost":null,"autorun":null}`)
	st, err = norm.Normalize(nulls, map[string]string{"PWD": "/tmp/nulls"})
	if err != nil {
		t.Fatalf("null payload must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/nulls" || st.Context.HasPct || st.Tokens != nil {
		t.Fatalf("null payload = %+v", st)
	}

	// Workspace current_dir preferred over cwd, which is preferred over PWD.
	raw, _ := json.Marshal(map[string]any{
		"cwd":       "/from/cwd",
		"workspace": map[string]any{"current_dir": "/from/workspace"},
	})
	st, _ = norm.Normalize(raw, map[string]string{"PWD": "/from/pwd"})
	if st.Workspace.CWD != "/from/workspace" {
		t.Fatalf("cwd precedence = %q, want /from/workspace", st.Workspace.CWD)
	}
	raw, _ = json.Marshal(map[string]any{"cwd": "/from/cwd"})
	st, _ = norm.Normalize(raw, map[string]string{"PWD": "/from/pwd"})
	if st.Workspace.CWD != "/from/cwd" {
		t.Fatalf("cwd fallback = %q, want /from/cwd", st.Workspace.CWD)
	}
}

func TestCursorWindowsPathProjectName(t *testing.T) {
	norm := cursor.NewNormalizer()
	raw := []byte(`{"cwd":"C:\\Users\\dev\\proj"}`)
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.ProjectName != "proj" {
		t.Fatalf("ProjectName = %q, want proj", st.Workspace.ProjectName)
	}
}

// TestCursorRenderWidthCapped: a bogus render_width_chars must not force a gigantic padded line.
func TestCursorRenderWidthCapped(t *testing.T) {
	st, err := cursor.NewNormalizer().Normalize([]byte(`{"cwd":"/p","render_width_chars":999999999}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.WidthBudget > 1000 {
		t.Fatalf("WidthBudget = %d, want capped at 1000", st.WidthBudget)
	}
	if w := cursor.NewNormalizer().DetectWidth([]byte(`{"render_width_chars":999999999}`), nil, 0); w != 1000 {
		t.Fatalf("DetectWidth = %d, want 1000", w)
	}
}

// TestCursorDetectWidthCapsBogusColumns covers both width sources: the payload field was already
// capped, but the COLUMNS fallback was not, and the emitter pads to the full budget.
func TestCursorDetectWidthCapsBogusColumns(t *testing.T) {
	norm := cursor.NewNormalizer()
	if got := norm.DetectWidth(nil, map[string]string{"COLUMNS": "1000000"}, 0); got != 1000 {
		t.Fatalf("DetectWidth(COLUMNS=1000000) = %d, want 1000", got)
	}
	if got := norm.DetectWidth([]byte(`{"render_width_chars":1000000}`), nil, 0); got != 1000 {
		t.Fatalf("DetectWidth(render_width_chars=1000000) = %d, want 1000", got)
	}
	// A malformed payload falls through to the (capped) COLUMNS fallback.
	if got := norm.DetectWidth([]byte(`not json`), map[string]string{"COLUMNS": "1000000"}, 0); got != 1000 {
		t.Fatalf("DetectWidth(malformed, COLUMNS=1000000) = %d, want 1000", got)
	}
}
