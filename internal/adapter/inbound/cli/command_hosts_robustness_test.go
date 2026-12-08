package cli_test

import (
	"strings"
	"testing"
)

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
