package cli_test

import (
	"strings"
	"testing"
)

// TestCLIGrokFallbackKeepsModelUnderOverridesAndNarrowLayout pins the fix for a blank Grok status
// row: the model+context fallback row used to be replaced again by the very config that emptied the
// layout (hostOverrides.<host>.layout.rows, or layout.narrow.rows / narrow.hideSegments below the
// narrow breakpoint), leaving the host with a bare space. A byte-count or non-empty check passes on
// " \n", so every case asserts the model name from the payload.
func TestCLIGrokFallbackKeepsModelUnderOverridesAndNarrowLayout(t *testing.T) {
	payload := `{"model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":7}}`
	cases := []struct {
		name  string
		set   []string // `config set` key=value pairs
		width string
	}{
		{
			name:  "hostOverrides.grok.layout.rows at 80",
			set:   []string{`hostOverrides.grok.layout.rows=[["git"]]`},
			width: "80",
		},
		{
			name:  "hostOverrides.grok.layout.rows at 120",
			set:   []string{`hostOverrides.grok.layout.rows=[["git"]]`},
			width: "120",
		},
		{
			name:  "layout.narrow.rows at 80",
			set:   []string{`layout.rows=[["git"]]`, `layout.narrow.rows=[["git"]]`},
			width: "80",
		},
		{
			name:  "layout.narrow.hideSegments at 80",
			set:   []string{`layout.rows=[["git"]]`, `layout.narrow.hideSegments=["model","context"]`},
			width: "80",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			env := commandHostCLIEnv(t, home)
			if code, out, errStr := runCLI(t, env, "", append([]string{"config", "set"}, tc.set...)...); code != 0 {
				t.Fatalf("config set %v: code=%d out=%q err=%q", tc.set, code, out, errStr)
			}

			code, out, errStr := runCLI(t, env, payload, "render", "--host", "grok", "--format", "ansi", "--width", tc.width)
			if code != 0 {
				t.Fatalf("grok render: exit %d err=%q", code, errStr)
			}
			plain := piAnsiRe.ReplaceAllString(out, "")
			if !strings.Contains(plain, "Grok 4.20") {
				t.Fatalf("fallback lost the model name under %v; output = %q", tc.set, plain)
			}
			if n := strings.Count(strings.TrimRight(plain, "\n"), "\n") + 1; strings.TrimSpace(plain) == "" || n != 1 {
				t.Fatalf("fallback must be a single line, got %d: %q", n, plain)
			}
		})
	}
}

// TestCLICommandHostsOneBadNumberDoesNotBlankHUD guards the hard contract that a single
// unrepresentable number in a host payload (float where int expected, int64/float64 overflow)
// degrades to a missing field instead of blanking the whole status line.
func TestCLICommandHostsOneBadNumberDoesNotBlankHUD(t *testing.T) {
	home := t.TempDir()
	env := commandHostCLIEnv(t, home)
	cases := map[string]struct{ host, payload, mustContain string }{
		"grok float pct":       {"grok", `{"model":{"id":"grok-4","display_name":"Grok 4.20"},"context_window":{"context_window_size":256000,"used_percentage":12.5}}`, "Grok 4.20"},
		"grok overflow cost":   {"grok", `{"model":{"id":"grok-4","display_name":"Grok 4.20"},"cost":{"total_cost_usd":1e400},"context_window":{"context_window_size":256000,"used_percentage":7}}`, "Grok 4.20"},
		"qwen overflow cost":   {"qwen", `{"model":{"display_name":"Qwen3-Coder","id":"qwen3-coder"},"cost":{"total_cost_usd":1e400},"context_window":{"context_window_size":262144,"used_percentage":12.5}}`, "Qwen3-Coder"},
		"kimi float tokens":    {"kimi", `{"model":"kimi-k2-thinking","contextTokens":110000.5,"maxContextTokens":262144,"contextUsage":0.42}`, "kimi-k2-thinking"},
		"cursor float width":   {"cursor", `{"model":{"display_name":"Sonnet 4.5"},"render_width_chars":100.5,"context_window":{"context_window_size":200000,"used_percentage":33}}`, "Sonnet 4.5"},
		"copilot overflow tok": {"copilot", `{"model":{"display_name":"Claude Sonnet 4.5"},"context_window":{"context_window_size":200000,"total_input_tokens":9223372036854775700,"total_output_tokens":900,"used_percentage":21.4}}`, "Claude Sonnet 4.5"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			code, out, errStr := runCLI(t, env, tc.payload, "render", "--host", tc.host, "--format", "ansi", "--width", "120")
			if code != 0 {
				t.Fatalf("exit = %d, want 0 (stderr=%q)", code, errStr)
			}
			plain := piAnsiRe.ReplaceAllString(out, "")
			if !strings.Contains(plain, tc.mustContain) {
				t.Fatalf("a single bad number blanked the HUD; output = %q", plain)
			}
			if strings.Contains(out, "$") && strings.Contains(out, "Inf") {
				t.Fatalf("non-finite cost leaked into output: %q", plain)
			}
		})
	}
}
