package kimi_test

import (
	"encoding/json"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/host/kimi"
)

const fullPayload = `{
  "model": "Kimi K2 Thinking",
  "cwd": "/Users/dev/projects/agent-hud",
  "gitBranch": "feat/mainstream-host-adapters",
  "permissionMode": "yolo",
  "planMode": false,
  "contextUsage": 0.42,
  "contextTokens": 105000,
  "maxContextTokens": 262144,
  "sessionId": "sess_kimi_123",
  "version": "2.9.1"
}`

func TestKimiFullPayload(t *testing.T) {
	norm := kimi.NewNormalizer()
	if norm.ID() != "kimi" {
		t.Fatalf("ID() = %q, want kimi", norm.ID())
	}

	st, err := norm.Normalize([]byte(fullPayload), nil)
	if err != nil {
		t.Fatalf("Normalize returned error: %v", err)
	}
	if st.HostID != "kimi" {
		t.Fatalf("HostID = %q, want kimi", st.HostID)
	}
	if st.Model.DisplayName != "Kimi K2 Thinking" || st.Model.ID != "Kimi K2 Thinking" {
		t.Fatalf("Model = %+v", st.Model)
	}
	if st.Model.Provider != "moonshot" {
		t.Fatalf("Provider = %q, want moonshot", st.Model.Provider)
	}
	if st.Workspace.CWD != "/Users/dev/projects/agent-hud" || st.Workspace.ProjectName != "agent-hud" || st.Workspace.SessionID != "sess_kimi_123" {
		t.Fatalf("Workspace = %+v", st.Workspace)
	}
	if st.Status.CycleMode != "YOLO" {
		t.Fatalf("CycleMode = %q, want YOLO", st.Status.CycleMode)
	}
	// Absolute tokens are authoritative over the 0..1 fraction.
	if st.Context.Used != 105000 || st.Context.Limit != 262144 || !st.Context.HasLimit {
		t.Fatalf("Context = %+v", st.Context)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 40.1 {
		t.Fatalf("Context.UsedPct = %v, want 40.1 (tokens/limit, rounded to 0.1)", st.Context.UsedPct)
	}
	if st.Git == nil || st.Git.Branch != "feat/mainstream-host-adapters" {
		t.Fatalf("Git = %+v", st.Git)
	}
	if st.Session == nil || st.Session.HostVersion != "2.9.1" {
		t.Fatalf("Session = %+v", st.Session)
	}
	if st.Tokens != nil || st.Cost != nil || len(st.Quotas) != 0 {
		t.Fatalf("Kimi reports no tokens/cost/quotas, got tokens=%+v cost=%+v quotas=%+v", st.Tokens, st.Cost, st.Quotas)
	}
}

func TestKimiContextUsageFractionFallback(t *testing.T) {
	norm := kimi.NewNormalizer()
	// No maxContextTokens: only the 0..1 fraction is known, so no token counts should be invented.
	st, err := norm.Normalize([]byte(`{"model":"Kimi K2","contextUsage":0.25}`), nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if !st.Context.HasPct || st.Context.UsedPct != 25 {
		t.Fatalf("Context = %+v, want HasPct=true UsedPct=25", st.Context)
	}
	if st.Context.HasLimit || st.Context.Used != 0 {
		t.Fatalf("Context must not invent tokens without a limit: %+v", st.Context)
	}

	// With a limit but no contextTokens, back-compute used from the fraction.
	st2, _ := norm.Normalize([]byte(`{"model":"Kimi K2","contextUsage":0.5,"maxContextTokens":1000}`), nil)
	if st2.Context.Used != 500 || st2.Context.UsedPct != 50 {
		t.Fatalf("Context = %+v, want Used=500 UsedPct=50", st2.Context)
	}
}

func TestKimiPermissionAndPlanModes(t *testing.T) {
	norm := kimi.NewNormalizer()
	cases := []struct {
		name string
		json string
		want string
	}{
		{"manual", `{"permissionMode":"manual"}`, ""},
		{"auto", `{"permissionMode":"auto"}`, "AUTO"},
		{"yolo", `{"permissionMode":"yolo"}`, "YOLO"},
		{"plan overrides permission", `{"permissionMode":"yolo","planMode":true}`, "PLAN"},
		{"null gitBranch", `{"gitBranch":null,"permissionMode":"manual"}`, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, err := norm.Normalize([]byte(tc.json), nil)
			if err != nil {
				t.Fatalf("Normalize: %v", err)
			}
			if st.Status.CycleMode != tc.want {
				t.Fatalf("CycleMode = %q, want %q", st.Status.CycleMode, tc.want)
			}
		})
	}
}

func TestKimiProviderDerivation(t *testing.T) {
	norm := kimi.NewNormalizer()
	cases := map[string]string{
		"Kimi K2 Thinking": "moonshot",
		"kimi-latest":      "moonshot",
		"DeepSeek V3":      "deepseek",
		"claude-sonnet-4":  "anthropic",
		"gpt-5":            "openai",
		"Qwen3-Max":        "alibaba",
		"GLM-4.6":          "zhipu",
	}
	for model, want := range cases {
		st, err := norm.Normalize([]byte(`{"model":"`+model+`"}`), nil)
		if err != nil {
			t.Fatalf("Normalize(%q): %v", model, err)
		}
		if st.Model.Provider != want {
			t.Errorf("provider(%q) = %q, want %q", model, st.Model.Provider, want)
		}
	}
	st, _ := norm.Normalize([]byte(`{}`), nil)
	if st.Model.Provider != "" || st.Model.DisplayName != "" {
		t.Fatalf("empty payload must leave model empty, got %+v", st.Model)
	}
}

func TestKimiDegenerateInputs(t *testing.T) {
	norm := kimi.NewNormalizer()

	// Empty stdin -> PWD fallback only.
	st, err := norm.Normalize(nil, map[string]string{"PWD": "/tmp/pwd-only"})
	if err != nil {
		t.Fatalf("empty stdin must not error, got %v", err)
	}
	if st.Workspace.CWD != "/tmp/pwd-only" || st.Workspace.ProjectName != "pwd-only" {
		t.Fatalf("PWD fallback = %+v", st.Workspace)
	}
	if st.Context.HasPct || st.Context.HasLimit {
		t.Fatalf("empty stdin must not fabricate context: %+v", st.Context)
	}

	// Whitespace-only stdin behaves like empty.
	st, _ = norm.Normalize([]byte("  \n\t"), nil)
	if st.HostID != "kimi" || st.Context.HasPct {
		t.Fatalf("whitespace stdin = %+v", st)
	}

	// Malformed JSON returns the error (the render service degrades to PWD fallback).
	if _, err := norm.Normalize([]byte(`{"model":"cut`), nil); err == nil {
		t.Fatalf("malformed JSON must return an error")
	}

	// Null fields must not panic.
	st, err = norm.Normalize([]byte(`{"model":null,"cwd":null,"gitBranch":null,"permissionMode":null,"contextUsage":null,"version":null}`), map[string]string{"PWD": "/tmp/nulls"})
	if err != nil {
		t.Fatalf("null fields must not error, got %v", err)
	}
	if st.Workspace.CWD != "/tmp/nulls" {
		t.Fatalf("null cwd must fall back to PWD, got %q", st.Workspace.CWD)
	}

	// Out-of-range fraction clamps instead of rendering >100%.
	st, _ = norm.Normalize([]byte(`{"model":"Kimi K2","contextUsage":1.7,"maxContextTokens":1000}`), nil)
	if st.Context.UsedPct != 100 || st.Context.Used != 1000 {
		t.Fatalf("contextUsage > 1 must clamp: %+v", st.Context)
	}
	// Negative token count is ignored.
	st, _ = norm.Normalize([]byte(`{"model":"Kimi K2","contextTokens":-5,"maxContextTokens":1000}`), nil)
	if st.Context.HasPct || st.Context.Used != 0 {
		t.Fatalf("negative contextTokens must be ignored: %+v", st.Context)
	}
}

func TestKimiDetectWidth(t *testing.T) {
	norm := kimi.NewNormalizer()
	cases := []struct {
		name string
		env  map[string]string
		pad  int
		want int
	}{
		{"no env", nil, 0, 120},
		{"no env with padding", nil, 4, 112},
		{"COLUMNS", map[string]string{"COLUMNS": "100"}, 0, 100},
		{"COLUMNS with padding", map[string]string{"COLUMNS": "100"}, 5, 90},
		{"tiny COLUMNS clamps", map[string]string{"COLUMNS": "30"}, 10, 20},
		{"non-numeric COLUMNS ignored", map[string]string{"COLUMNS": "wide"}, 0, 120},
		{"negative COLUMNS ignored", map[string]string{"COLUMNS": "-1"}, 0, 120},
		{"empty COLUMNS ignored", map[string]string{"COLUMNS": "  "}, 0, 120},
		{"huge padding clamps", nil, 500, 20},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := norm.DetectWidth([]byte(fullPayload), tc.env, tc.pad); got != tc.want {
				t.Fatalf("DetectWidth = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestKimiProjectNameHandlesWindowsAndRootPaths(t *testing.T) {
	norm := kimi.NewNormalizer()
	// A real host JSON-escapes backslashes, so the decoded cwd is C:\Users\dev\proj.
	raw := []byte(`{"model":"Kimi K2","cwd":"C:\\Users\\dev\\proj"}`)
	st, err := norm.Normalize(raw, nil)
	if err != nil {
		t.Fatalf("Normalize: %v", err)
	}
	if st.Workspace.ProjectName != "proj" {
		t.Fatalf("ProjectName = %q, want proj", st.Workspace.ProjectName)
	}
	// POSIX root and empty cwd degrade to empty names.
	for _, cwd := range []string{"/", ""} {
		raw, _ := json.Marshal(map[string]string{"model": "Kimi K2", "cwd": cwd})
		st, _ := norm.Normalize(raw, nil)
		if st.Workspace.ProjectName != "" {
			t.Errorf("ProjectName(%q) = %q, want empty", cwd, st.Workspace.ProjectName)
		}
	}
}

// TestKimiUnknownModelHasNoProviderGuess: a third-party model routed through Kimi Code must not be
// attributed to Moonshot (that would mis-scope cross-host quota snapshots).
func TestKimiUnknownModelHasNoProviderGuess(t *testing.T) {
	cases := map[string]string{
		"kimi-k2-thinking": "moonshot",
		"Kimi K2":          "moonshot",
		"moonshot-v1":      "moonshot",
		"deepseek-v3":      "deepseek",
		"Grok 4":           "",
		"gemini-2.5-pro":   "",
	}
	for model, want := range cases {
		st, err := kimi.NewNormalizer().Normalize([]byte(`{"model":"`+model+`"}`), nil)
		if err != nil {
			t.Fatalf("Normalize %q: %v", model, err)
		}
		if st.Model.Provider != want {
			t.Errorf("provider(%q) = %q, want %q", model, st.Model.Provider, want)
		}
	}
}

// TestKimiAbsoluteTokensWithoutLimit: contextTokens must surface even when maxContextTokens is unknown.
func TestKimiAbsoluteTokensWithoutLimit(t *testing.T) {
	st, err := kimi.NewNormalizer().Normalize([]byte(`{"model":"Kimi K2","contextTokens":105000}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Context.Used != 105000 || st.Context.HasLimit || st.Context.Limit != 0 {
		t.Fatalf("context = %+v, want Used 105000 without limit", st.Context)
	}
}

// TestKimiMixedSeparatorPath: backslashes are split even when the path also contains forward slashes.
func TestKimiMixedSeparatorPath(t *testing.T) {
	raw, _ := json.Marshal(map[string]string{"model": "k2", "cwd": `C:\Users\dev\proj/mix\x`})
	st, err := kimi.NewNormalizer().Normalize(raw, nil)
	if err != nil {
		t.Fatal(err)
	}
	if st.Workspace.ProjectName != "x" {
		t.Fatalf("ProjectName = %q, want x", st.Workspace.ProjectName)
	}
}

// TestKimiDetectWidthCapsBogusColumns: the emitter pads right-aligned rows out to the full
// width budget, so an unbounded COLUMNS would allocate a multi-megabyte line on every refresh.
// Measured before the cap: COLUMNS=1000000 produced a 1,000,247-byte status line.
func TestKimiDetectWidthCapsBogusColumns(t *testing.T) {
	norm := kimi.NewNormalizer()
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
