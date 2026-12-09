package cli

import "testing"

// TestExtractHostFlagForms pins which spellings of the host flag the render fast path recognizes.
// runRender's flag package accepts `-host x`, `--host x`, `-host=x` and `--host=x` in any case;
// a spelling extractHostFlag misses makes newFastRenderRunner build a normalizer map without that
// host, so runRender silently discards the host's stdin and renders a generic `model:--` line.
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
		{"first wins", []string{"--host", "kimi", "--host", "qwen"}, "kimi"},
		{"value that looks like a flag is still the value", []string{"--host", "--host"}, "--host"},
		{"not a flag", []string{"--hostname", "kimi"}, "claude"},
		{"missing value", []string{"--host"}, "claude"},
		{"value after terminator is positional", []string{"--", "--host", "kimi"}, "claude"},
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
