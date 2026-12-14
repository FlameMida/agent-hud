package cli

import "testing"

// TestExtractHostFlagForms pins which host the render fast path preloads for a given argv.
// extractHostFlag parses through the same renderFlags definition runRender uses, so it must agree
// with the flag package on every form: `-host x`, `--host x`, `-host=x`, `--host=x`, any case, the
// last occurrence wins, and parsing stops at the first positional argument, at `--` and at the first
// unknown flag. A disagreement makes newFastRenderRunner build a normalizer map with the wrong host,
// so runRender silently discards the real host's stdin and renders a generic `model:--` line.
// A value that names no registered host yields "" (the full normalizer set), never a wrong guess.
func TestExtractHostFlagForms(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"double dash", []string{"--host", "kimi"}, "kimi"},
		{"double dash equals", []string{"--host=kimi"}, "kimi"},
		{"single dash", []string{"-host", "kimi"}, "kimi"},
		{"single dash equals", []string{"-host=kimi"}, "kimi"},
		{"upper case", []string{"--host", "KIMI"}, "kimi"},
		{"padded", []string{"--host= grok "}, "grok"},
		{"after other flags", []string{"--format", "ansi", "--host", "grok", "--width", "80"}, "grok"},
		{"last wins", []string{"--host", "kimi", "--host", "qwen"}, "qwen"},
		{"last wins across forms", []string{"--host=kimi", "-host", "qwen"}, "qwen"},
		{"value that looks like a flag names no host", []string{"--host", "--host"}, ""},
		{"not a flag", []string{"--hostname", "kimi"}, "claude"},
		{"unknown host names no host", []string{"--host", "deepseek"}, ""},
		{"missing value keeps default", []string{"--host"}, "claude"},
		{"last occurrence has no value keeps previous", []string{"--host", "kimi", "--host"}, "kimi"},
		{"empty value names no host", []string{"--host", ""}, ""},
		{"empty equals then host", []string{"--host", "kimi", "--host=", "qwen"}, ""},
		{"value after terminator is positional", []string{"--", "--host", "kimi"}, "claude"},
		{"after terminator stays previous", []string{"--host", "kimi", "--", "--host", "qwen"}, "kimi"},
		{"positional before host stops parsing", []string{"positional", "--host", "kimi"}, "claude"},
		{"positional then equals host stops parsing", []string{"x", "--host=kimi"}, "claude"},
		{"unknown flag before host stops parsing", []string{"--bogus", "--host", "kimi"}, "claude"},
		{"unknown flag with value before host stops parsing", []string{"--bogus=1", "--host", "kimi"}, "claude"},
		{"host then positional then host", []string{"--host", "kimi", "extra", "--host", "qwen"}, "kimi"},
		{"no args", nil, "claude"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractHostFlag(tc.args); got != tc.want {
				t.Fatalf("extractHostFlag(%q) = %q, want %q", tc.args, got, tc.want)
			}
		})
	}
}
