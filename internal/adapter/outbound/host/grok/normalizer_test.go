package grok_test

import (
	"encoding/json"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/grok"
)

// fullPayload follows xai-org/grok-build docs/25-status-line.md (schema_version 1).
const fullPayload = `{
  "cwd": "/Users/dev/proj",
  "session_id": "grok-sess-7",
  "session_name": "Fix status row",
  "prompt_id": "p-42",
  "transcript_path": "/Users/dev/.grok/sessions/grok-sess-7/updates.jsonl",
  "model": { "id": "grok-4.20", "display_name": "Grok 4.20" },
  "workspace": {
    "current_dir": "/Users/dev/proj",
    "repo_root": "/Users/dev/proj",
    "branch": "main",
    "git_worktree": "/Users/dev/proj"
  },
  "schema_version": 1,
  "version": "2.0.13",
  "cost": { "total_duration_ms": 120000, "total_cost_usd": 0.4213, "total_api_duration_ms": 80000 },
  "context_window": {
    "context_window_size": 256000,
    "context_tokens": 64000,
    "session_input_tokens": 90000,
    "session_output_tokens": 12000,
    "used_percentage": 25,
    "remaining_percentage": 75,
    "session_usage": {
      "input_tokens": 20000,
      "output_tokens": 12000,
      "cache_creation_input_tokens": 10000,
      "cache_read_input_tokens": 60000
    },
    "auto_compact_threshold_percent": 90
  },
  "effort": { "level": "high" },
  "turn": { "started_at_ms": 1765280000000 },
  "trigger": "state"
}`

func TestGrokFullPayload(t *testing.T) {
	norm := grok.NewNormalizer()
	if norm.ID() != "grok" {
		t.Fatalf("ID() = %q, want grok", norm.ID())
	}
	st, err := norm.Normalize([]byte(fullPayload), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.HostID != "grok" {
		t.Fatalf("HostID = %q", st.HostID)
	}
	// repo_root is the real project root, so it feeds both ProjectDir and the project name.
	if st.Workspace.CWD != "/Users/dev/proj" || st.Workspace.ProjectDir != "/Users/dev/proj" || st.Workspace.ProjectName != "proj" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Workspace.TranscriptPath == "" || st.Workspace.SessionID != "grok-sess-7" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Model.ID != "grok-4.20" || st.Model.DisplayName != "Grok 4.20" || st.Model.Provider != "xai" || st.Model.Effort != "high" {
		t.Fatalf("Model = %+v", st.Model)
	}
	// Integer used_percentage wins; context_tokens is the live window.
	if !st.Context.HasPct || st.Context.UsedPct != 25 || st.Context.Used != 64000 || st.Context.Limit != 256000 {
		t.Fatalf("Context = %+v", st.Context)
	}
	if st.Tokens == nil || st.Tokens.Input != 90000 || st.Tokens.Output != 12000 || st.Tokens.Total != 102000 {
		t.Fatalf("Tokens = %+v (input includes cache read+write)", st.Tokens)
	}
	if st.Tokens.CacheRead != 60000 || st.Tokens.CacheWrite != 10000 || st.Tokens.CacheRatio == nil || st.Tokens.CacheRatio.UsedPct != 66.7 || !st.Tokens.CacheHot {
		t.Fatalf("cache = %+v (60000/90000 = 66.7%%)", st.Tokens)
	}
	if st.Cost == nil || !st.Cost.HasSession || st.Cost.SessionUSD != 0.4213 {
		t.Fatalf("Cost = %+v", st.Cost)
	}
	if st.DurationSec != 120 {
		t.Fatalf("DurationSec = %d, want 120", st.DurationSec)
	}
	// prompt_id present with a state trigger => working.
	if st.Status.State != "working" {
		t.Fatalf("Status.State = %q, want working", st.Status.State)
	}
	if st.Git == nil || st.Git.Branch != "main" || st.Git.IsWorktree {
		t.Fatalf("Git = %+v, want main / not a worktree", st.Git)
	}
	if st.Session == nil || st.Session.Title != "Fix status row" || st.Session.HostVersion != "2.0.13" {
		t.Fatalf("Session = %+v", st.Session)
	}
}

func TestGrokPromptIdMarksWorkingRegardlessOfTrigger(t *testing.T) {
	norm := grok.NewNormalizer()
	var doc map[string]any
	if err := json.Unmarshal([]byte(fullPayload), &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	// Grok re-invokes the command on every refresh interval *during* a turn, each time carrying
	// the live prompt_id. Treating refresh_interval as a stale replay would hide the WORKING badge
	// for most of the turn, so a non-empty prompt_id is the "turn in progress" signal on both triggers.
	for _, trigger := range []string{"state", "refresh_interval"} {
		doc["trigger"] = trigger
		raw, _ := json.Marshal(doc)
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("trigger %q: %v", trigger, err)
		}
		if st.Status.State != "working" {
			t.Fatalf("trigger %q with prompt_id: State = %q, want working", trigger, st.Status.State)
		}
	}
	// No prompt_id => idle, whatever the trigger.
	delete(doc, "prompt_id")
	for _, trigger := range []string{"state", "refresh_interval", "", "unknown"} {
		doc["trigger"] = trigger
		raw, _ := json.Marshal(doc)
		st, _ := norm.Normalize(raw, nil)
		if st.Status.State == "working" {
			t.Fatalf("no prompt_id (trigger %q) must not be working: %+v", trigger, st.Status)
		}
	}
	// A blank prompt_id is not a turn either.
	for _, blank := range []any{"  ", "", nil} {
		doc["prompt_id"] = blank
		raw, _ := json.Marshal(doc)
		if st, _ := norm.Normalize(raw, nil); st.Status.State == "working" {
			t.Fatalf("prompt_id %v must not be working: %+v", blank, st.Status)
		}
	}
}

func TestGrokEarlySessionOmitsOptionals(t *testing.T) {
	norm := grok.NewNormalizer()
	// Before the first priced turn: model, cost, percentages, effort and turn are all absent,
	// and the branch is absent on a detached HEAD.
	raw := `{
	  "cwd": "/Users/dev/proj",
	  "session_id": "early",
	  "transcript_path": "/Users/dev/.grok/sessions/early/updates.jsonl",
	  "workspace": { "current_dir": "/Users/dev/proj", "repo_root": "/Users/dev/proj", "git_worktree": "/Users/dev/proj" },
	  "schema_version": 1,
	  "version": "2.0.13",
	  "context_window": { "context_window_size": 256000, "context_tokens": 0 },
	  "trigger": "state"
	}`
	st, err := norm.Normalize([]byte(raw), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Model.DisplayName != "" || st.Cost != nil || st.Session != nil && st.Session.Title != "" {
		t.Fatalf("early session must omit model/cost/title: %+v / %+v / %+v", st.Model, st.Cost, st.Session)
	}
	if st.Context.HasPct || st.Context.Used != 0 || !st.Context.HasLimit || st.Context.Limit != 256000 {
		t.Fatalf("Context = %+v, want limit known but no usage", st.Context)
	}
	if st.Tokens != nil {
		t.Fatalf("no session_usage must leave Tokens nil, got %+v", st.Tokens)
	}
	if st.Git != nil && st.Git.Branch != "" {
		t.Fatalf("detached HEAD must not report a branch: %+v", st.Git)
	}
	if st.Status.State == "working" {
		t.Fatalf("idle session must not be working: %+v", st.Status)
	}
	if st.Session == nil || st.Session.HostVersion != "2.0.13" {
		t.Fatalf("version should still be recorded: %+v", st.Session)
	}
}

func TestGrokWorktreeAndRemainingFallback(t *testing.T) {
	norm := grok.NewNormalizer()
	raw, _ := json.Marshal(map[string]any{
		"workspace":      map[string]any{"current_dir": "/wt/feature", "repo_root": "/repo", "branch": "main"},
		"worktree":       map[string]any{"name": "feature-x", "path": "/wt/feature", "branch": "feature-x"},
		"context_window": map[string]any{"context_window_size": 1000, "remaining_percentage": 60},
	})
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Git == nil || st.Git.Branch != "feature-x" || !st.Git.IsWorktree {
		t.Fatalf("Git = %+v, want worktree branch feature-x", st.Git)
	}
	if st.Context.UsedPct != 40 || st.Context.Used != 400 {
		t.Fatalf("Context = %+v, want 40%% / 400", st.Context)
	}
	// ProjectDir is the repo root; the display name is the repo name.
	if st.Workspace.ProjectDir != "/repo" || st.Workspace.ProjectName != "repo" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
}

func TestGrokContextTokensFallbackWithoutPercentages(t *testing.T) {
	norm := grok.NewNormalizer()
	// Percentages are omitted when the window size is unknown; when the size IS known but the
	// percentages are missing, derive from context_tokens.
	st, _ := norm.Normalize([]byte(`{"context_window":{"context_window_size":200000,"context_tokens":50000}}`), nil)
	if !st.Context.HasPct || st.Context.UsedPct != 25 || st.Context.Used != 50000 {
		t.Fatalf("Context = %+v, want 25%% / 50000", st.Context)
	}
	// Unknown window size: no percentage may be fabricated.
	st, _ = norm.Normalize([]byte(`{"context_window":{"context_tokens":50000}}`), nil)
	if st.Context.HasPct || st.Context.HasLimit {
		t.Fatalf("Context = %+v, want unknown limit and no pct", st.Context)
	}
	if st.Context.Used != 50000 {
		t.Fatalf("raw context_tokens should still be surfaced: %+v", st.Context)
	}
}

func TestGrokProviderDerivation(t *testing.T) {
	norm := grok.NewNormalizer()
	cases := map[string]string{
		"grok-4.20":          "xai",
		"claude-opus-4-6":    "anthropic",
		"gpt-5.4":            "openai",
		"gemini-3-pro":       "google",
		"some-unknown-model": "",
	}
	for id, want := range cases {
		raw, _ := json.Marshal(map[string]any{"model": map[string]any{"id": id, "display_name": titleCase(id)}})
		st, err := norm.Normalize(raw, nil)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", id, err)
		}
		if st.Model.Provider != want {
			t.Errorf("provider(%q) = %q, want %q", id, st.Model.Provider, want)
		}
	}
	// Empty display_name falls back to the id.
	raw, _ := json.Marshal(map[string]any{"model": map[string]any{"id": "grok-4"}})
	st, _ := norm.Normalize(raw, nil)
	if st.Model.DisplayName != "grok-4" {
		t.Fatalf("DisplayName = %q, want grok-4", st.Model.DisplayName)
	}
}

func titleCase(s string) string { return s }

func TestGrokDegenerateInputs(t *testing.T) {
	norm := grok.NewNormalizer()

	st, err := norm.Normalize(nil, map[string]string{"PWD": "/tmp/grok-pwd"})
	if err != nil {
		t.Fatalf("empty stdin must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/grok-pwd" || st.Workspace.ProjectName != "grok-pwd" {
		t.Fatalf("PWD fallback = %+v", st.Workspace)
	}

	if _, err := norm.Normalize([]byte(`{"cwd":"cut`), nil); err == nil {
		t.Fatalf("malformed JSON must return an error")
	}

	nulls := []byte(`{"cwd":null,"session_id":null,"session_name":null,"prompt_id":null,"transcript_path":null,"version":null,"model":null,"workspace":null,"context_window":null,"cost":null,"effort":null,"turn":null,"worktree":null,"trigger":null}`)
	st, err = norm.Normalize(nulls, map[string]string{"PWD": "/tmp/nulls"})
	if err != nil {
		t.Fatalf("null payload must not error: %v", err)
	}
	if st.Workspace.CWD != "/tmp/nulls" || st.Context.HasPct || st.Tokens != nil || st.Git != nil {
		t.Fatalf("null payload = %+v", st)
	}

	// Negative cost is rejected rather than shown as a negative dollar amount.
	neg, _ := json.Marshal(map[string]any{"cost": map[string]any{"total_cost_usd": -1.5}})
	st, _ = norm.Normalize(neg, nil)
	if st.Cost != nil {
		t.Fatalf("negative cost must be ignored: %+v", st.Cost)
	}
}

func TestGrokDetectWidth(t *testing.T) {
	norm := grok.NewNormalizer()
	cases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{"default", nil, 0, 120},
		{"COLUMNS already excludes host padding", map[string]string{"COLUMNS": "110"}, 0, 110},
		{"COLUMNS minus agent-hud padding", map[string]string{"COLUMNS": "110"}, 3, 104},
		{"clamps to 20", map[string]string{"COLUMNS": "22"}, 10, 20},
		{"zero ignored", map[string]string{"COLUMNS": "0"}, 0, 120},
		{"garbage ignored", map[string]string{"COLUMNS": "x"}, 0, 120},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm.DetectWidth([]byte(fullPayload), tc.env, tc.pad); got != tc.want {
				t.Fatalf("DetectWidth = %d, want %d", got, tc.want)
			}
		})
	}
	// Grok exports COLUMNS itself, so a render_width_chars in the payload is NOT consulted.
	if got := norm.DetectWidth([]byte(`{"render_width_chars":500}`), nil, 0); got != 120 {
		t.Fatalf("payload width must be ignored for grok, got %d", got)
	}
}

// TestGrokFractionalPercentagesDecodeWithoutBlanking guards against a float-typed percentage
// failing the whole payload decode (which would hide the entire HUD).
func TestGrokFractionalPercentagesDecodeWithoutBlanking(t *testing.T) {
	for name, payload := range map[string]string{
		"float-used":      `{"cwd":"/p","model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":12.5}}`,
		"float-remaining": `{"cwd":"/p","model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"remaining_percentage":87.5}}`,
		"int-used":        `{"cwd":"/p","model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":13}}`,
	} {
		t.Run(name, func(t *testing.T) {
			st, err := grok.NewNormalizer().Normalize([]byte(payload), nil)
			if err != nil {
				t.Fatalf("Normalize: %v", err)
			}
			if st.Model.DisplayName != "Grok 4.20" {
				t.Fatalf("model lost: %+v", st.Model)
			}
			if !st.Context.HasPct || st.Context.UsedPct < 12 || st.Context.UsedPct > 13.5 {
				t.Fatalf("context pct = %+v, want ~12.5", st.Context)
			}
		})
	}
	// A genuinely non-numeric percentage must still surface as a decode error, not a silent zero.
	if _, err := grok.NewNormalizer().Normalize([]byte(`{"context_window":{"used_percentage":"lots"}}`), nil); err == nil {
		t.Fatal("expected decode error for a non-numeric percentage")
	}
}

// TestGrokEmptyWorktreeBranchKeepsWorkspaceBranch: an empty worktree.branch must not hide a valid branch.
func TestGrokEmptyWorktreeBranchKeepsWorkspaceBranch(t *testing.T) {
	st, err := grok.NewNormalizer().Normalize([]byte(`{"cwd":"/p","workspace":{"current_dir":"/p","branch":"main"},"worktree":{"path":"/p","branch":""}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Git == nil || st.Git.Branch != "main" || !st.Git.IsWorktree {
		t.Fatalf("git = %+v, want branch main + IsWorktree", st.Git)
	}
}

// TestGrokNegativeLimitIsDropped verifies the shared context sanitizer.
func TestGrokNegativeLimitIsDropped(t *testing.T) {
	st, err := grok.NewNormalizer().Normalize([]byte(`{"context_window":{"context_window_size":-1000,"context_tokens":500,"used_percentage":50}}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Context.Limit != 0 || st.Context.HasLimit || st.Context.UsedPct != 50 {
		t.Fatalf("context = %+v, want Limit 0 / HasLimit false / pct 50", st.Context)
	}
}

// TestGrokDetectWidthCapsBogusColumns: the emitter pads right-aligned rows out to the full
// width budget, so an unbounded COLUMNS would allocate a multi-megabyte line on every refresh.
// Measured before the cap: COLUMNS=1000000 produced a 1,000,247-byte status line.
func TestGrokDetectWidthCapsBogusColumns(t *testing.T) {
	norm := grok.NewNormalizer()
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
